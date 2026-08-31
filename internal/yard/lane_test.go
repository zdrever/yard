package yard

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

func TestParseWorktrees(t *testing.T) {
	const porcelain = `worktree /repo
HEAD 31b3fd7e8fa8d59507371cad2941238ac5cdb969
branch refs/heads/main

worktree /repo.feat-quote-email
HEAD 00003254e4f69a0d72b21e0cd7bd8766b583062e
branch refs/heads/feat/quote-email

worktree /repo.detached
HEAD aabbccddeeff00112233445566778899aabbccdd
detached
`
	got := parseWorktrees(porcelain)
	if len(got) != 3 {
		t.Fatalf("got %d worktrees, want 3", len(got))
	}
	if got[1].Branch != "feat/quote-email" {
		t.Errorf("branch = %q, want refs/heads/ stripped", got[1].Branch)
	}
	if !got[2].Detached {
		t.Error("third worktree should be detached")
	}
	if got[2].Branch != "" {
		t.Errorf("detached worktree should have no branch, got %q", got[2].Branch)
	}
}

// A sibling worktree is a string-prefix of its parent's path but not a path
// prefix. Getting this wrong silently files every session under the parent.
func TestContainsPathRespectsSegmentBoundaries(t *testing.T) {
	cases := []struct {
		dir, child string
		want       bool
	}{
		{"/repo", "/repo", true},
		{"/repo", "/repo/api", true},
		{"/repo", "/repo.feat-quote-email", false},
		{"/repo", "/repo.feat-quote-email/api", false},
		{"/repo/api", "/repo", false},
		{"", "/repo", false},
		{"/repo", "", false},
	}
	for _, c := range cases {
		if got := containsPath(c.dir, c.child); got != c.want {
			t.Errorf("containsPath(%q, %q) = %v, want %v", c.dir, c.child, got, c.want)
		}
	}
}

func TestSessionsAttachToInnermostWorktree(t *testing.T) {
	worktrees := []Worktree{
		{Path: "/repo", Branch: "main"},
		{Path: "/repo.feat-a", Branch: "feat/a"},
	}
	sessions := []Session{
		{PID: 1, Name: "at-root", CWD: "/repo"},
		{PID: 2, Name: "in-subdir", CWD: "/repo/api/src"},
		{PID: 3, Name: "sibling", CWD: "/repo.feat-a"},
		{PID: 4, Name: "elsewhere", CWD: "/somewhere/else"},
	}

	y := joinWith("/repo", worktrees, sessions, nil, nil)

	byBranch := map[string][]string{}
	for _, l := range y.Lanes {
		for _, s := range l.Sessions {
			byBranch[l.Branch] = append(byBranch[l.Branch], s.Name)
		}
	}
	if len(byBranch["main"]) != 2 {
		t.Errorf("main lane got %v, want at-root and in-subdir", byBranch["main"])
	}
	if len(byBranch["feat/a"]) != 1 || byBranch["feat/a"][0] != "sibling" {
		t.Errorf("feat/a lane got %v, want [sibling]", byBranch["feat/a"])
	}
	// A session outside the repo belongs to no lane and is not an orphan.
	if len(y.Orphans) != 0 {
		t.Errorf("orphans = %v, want none", y.Orphans)
	}
}

func TestBeadsJoinByBranchMetadata(t *testing.T) {
	worktrees := []Worktree{{Path: "/repo", Branch: "main"}, {Path: "/repo.feat-a", Branch: "feat/a"}}
	beads := []Bead{
		{ID: "b-1", Status: "open", Metadata: Metadata{"branch": "feat/a"}},
		{ID: "b-2", Status: "open", Metadata: Metadata{"branch": "feat/a"}},
		{ID: "b-3", Status: "open"},
		// Tagged onto a branch with no worktree — must resurface as backlog
		// rather than vanish from the dashboard entirely.
		{ID: "b-4", Status: "open", Metadata: Metadata{"branch": "feat/gone"}},
		// Empty string is how bd leaves a cleared tag; treat it as untagged.
		{ID: "b-5", Status: "open", Metadata: Metadata{"branch": ""}},
	}

	y := join("/repo", worktrees, nil, &Snapshot{Beads: beads})

	var laneA *Lane
	for i := range y.Lanes {
		if y.Lanes[i].Branch == "feat/a" {
			laneA = &y.Lanes[i]
		}
	}
	if laneA == nil || len(laneA.Beads) != 2 {
		t.Fatalf("feat/a should carry 2 beads, got %+v", laneA)
	}

	untagged := map[string]bool{}
	for _, b := range y.Untagged {
		untagged[b.ID] = true
	}
	for _, want := range []string{"b-3", "b-4", "b-5"} {
		if !untagged[want] {
			t.Errorf("%s should be untagged backlog, got %v", want, untagged)
		}
	}
}

// bd serialises metadata as an object in some commands and as a string holding
// encoded JSON in others, so the decoder has to accept both.
func TestMetadataAcceptsObjectAndString(t *testing.T) {
	cases := []struct {
		name, input, want string
	}{
		{"object", `{"metadata":{"branch":"feat/a"}}`, "feat/a"},
		{"encoded string", `{"metadata":"{\"branch\":\"feat/a\"}"}`, "feat/a"},
		{"null", `{"metadata":null}`, ""},
		{"empty string", `{"metadata":""}`, ""},
		{"absent", `{}`, ""},
		{"non-string value", `{"metadata":{"branch":42}}`, "42"},
		{"malformed", `{"metadata":"not json"}`, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var b Bead
			if err := json.Unmarshal([]byte(c.input), &b); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if got := b.Branch(); got != c.want {
				t.Errorf("Branch() = %q, want %q", got, c.want)
			}
		})
	}
}

func TestBlockedByFiltersToBlocksType(t *testing.T) {
	cases := []struct {
		name, input string
		want        []string
	}{
		{
			"blocks entry surfaces",
			`{"dependencies":[{"depends_on_id":"proj.1","type":"blocks"}]}`,
			[]string{"proj.1"},
		},
		{
			"parent-child entry is excluded",
			`{"dependencies":[{"depends_on_id":"proj.1","type":"parent-child"}]}`,
			nil,
		},
		{
			"other relationship types are excluded",
			`{"dependencies":[{"depends_on_id":"proj.1","type":"related"},{"depends_on_id":"proj.2","type":"discovered-from"}]}`,
			nil,
		},
		{
			"mixed entries keep only blocks, in order",
			`{"dependencies":[{"depends_on_id":"proj.1","type":"parent-child"},{"depends_on_id":"proj.2","type":"blocks"},{"depends_on_id":"proj.3","type":"blocks"}]}`,
			[]string{"proj.2", "proj.3"},
		},
		{
			// bd's JSON omits the dependencies key entirely when a bead has
			// none — this must decode cleanly rather than erroring.
			"absent dependencies key decodes to nil",
			`{}`,
			nil,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var b Bead
			if err := json.Unmarshal([]byte(c.input), &b); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			got := b.BlockedBy()
			if len(got) != len(c.want) {
				t.Fatalf("BlockedBy() = %v, want %v", got, c.want)
			}
			for i := range got {
				if got[i] != c.want[i] {
					t.Errorf("BlockedBy()[%d] = %q, want %q", i, got[i], c.want[i])
				}
			}
		})
	}
}

func TestLaneStatusPrefersAttention(t *testing.T) {
	l := Lane{Sessions: []Session{
		{Name: "a", Status: "busy"},
		{Name: "b", Status: "idle", Attention: &Attention{Message: "needs you"}},
	}}
	if got := l.Status(); got != "attention" {
		t.Errorf("Status() = %q, want attention", got)
	}
	if p := l.Primary(); p == nil || p.Name != "b" {
		t.Errorf("Primary() should be the session needing attention, got %+v", p)
	}
}

func TestLaneStatusUnattended(t *testing.T) {
	if got := (Lane{}).Status(); got != "unattended" {
		t.Errorf("empty lane Status() = %q, want unattended", got)
	}
}

func TestSortLanesPutsUrgentFirst(t *testing.T) {
	lanes := []Lane{
		{Branch: "quiet"},
		{Branch: "idle-one", Sessions: []Session{{Status: "idle"}}},
		{Branch: "needy", Sessions: []Session{{Status: "idle", Attention: &Attention{}}}},
		{Branch: "working", Sessions: []Session{{Status: "busy"}}},
	}
	sortLanes(lanes)
	want := []string{"needy", "working", "idle-one", "quiet"}
	for i, w := range want {
		if lanes[i].Branch != w {
			t.Fatalf("order = %v, want %v", branches(lanes), want)
		}
	}
}

func TestSortOrphansPutsAttentionFirst(t *testing.T) {
	sessions := []Session{
		{Name: "quiet", Status: "idle", StatusUpdatedAt: 400},
		{Name: "idle-one", Status: "idle", StatusUpdatedAt: 300},
		{Name: "needy", Status: "idle", StatusUpdatedAt: 100, Attention: &Attention{Message: "needs you"}},
		{Name: "working", Status: "busy", StatusUpdatedAt: 200},
	}
	sortOrphans(sessions)
	want := []string{"needy", "working", "quiet", "idle-one"}
	for i, w := range want {
		if sessions[i].Name != w {
			t.Fatalf("order = %v, want %v", sessionNames(sessions), want)
		}
	}
}

// Equal-ranked, equal-StatusUpdatedAt orphans must land in a deterministic
// order — Name ascending — regardless of input order, or the block would
// visibly reshuffle between ticks even though nothing about the sessions
// changed. LoadSessions' own sort is not stable, so sortOrphans cannot lean
// on input order to break this tie.
func TestSortOrphansTiebreakIsDeterministic(t *testing.T) {
	build := func(order []string) []Session {
		sessions := make([]Session, len(order))
		for i, name := range order {
			sessions[i] = Session{Name: name, Status: "idle", StatusUpdatedAt: 100}
		}
		return sessions
	}
	want := []string{"alpha", "bravo", "charlie"}

	a := build([]string{"charlie", "alpha", "bravo"})
	sortOrphans(a)
	if got := sessionNames(a); !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}

	b := build([]string{"bravo", "charlie", "alpha"})
	sortOrphans(b)
	if got := sessionNames(b); !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
}

func TestJoinSortsOrphansByAttention(t *testing.T) {
	// No worktree contains these sessions' cwd, so both land as orphans.
	worktrees := []Worktree{{Path: "/repo.feat-a", Branch: "feat/a"}}
	sessions := []Session{
		{PID: 1, Name: "quiet", CWD: "/repo", Status: "idle"},
		{PID: 2, Name: "needy", CWD: "/repo", Status: "idle", Attention: &Attention{Message: "needs you"}},
	}
	y := joinWith("/repo", worktrees, sessions, nil, nil)
	if len(y.Orphans) != 2 {
		t.Fatalf("orphans = %v, want 2", y.Orphans)
	}
	if y.Orphans[0].Name != "needy" {
		t.Errorf("orphans[0] = %q, want needy first", y.Orphans[0].Name)
	}
}

func sessionNames(sessions []Session) []string {
	names := make([]string, len(sessions))
	for i, s := range sessions {
		names[i] = s.Name
	}
	return names
}

func TestJoinAttachesPRByHeadRefName(t *testing.T) {
	worktrees := []Worktree{
		{Path: "/repo", Branch: "main"},
		{Path: "/repo.feat-a", Branch: "feat/a"},
	}
	prs := map[string]PR{
		"feat/a": {Number: 42, State: "OPEN", ChecksState: "success"},
	}

	y := joinWith("/repo", worktrees, nil, nil, prs)

	var laneMain, laneA *Lane
	for i := range y.Lanes {
		switch y.Lanes[i].Branch {
		case "main":
			laneMain = &y.Lanes[i]
		case "feat/a":
			laneA = &y.Lanes[i]
		}
	}

	if laneA == nil || laneA.PR == nil || laneA.PR.Number != 42 {
		t.Fatalf("feat/a should carry PR 42, got %+v", laneA)
	}
	if laneMain == nil || laneMain.PR != nil {
		t.Errorf("main should have no matching PR, got %+v", laneMain)
	}
}

// BuildFrom exists so the TUI can re-join fresh sessions and worktrees on its
// fast tick without re-reading the whole tracker every time. This proves that
// path really is tracker-free: with a `bd` on PATH that always fails,
// BuildFrom still succeeds while Build still fails, so a fast tick does not
// pay for a subprocess over the whole beads database.
func TestBuildFromDoesNotShellOutToTracker(t *testing.T) {
	// Build's transcript scan and LoadSessions' attention prune both read
	// under $HOME; neither may touch the real ~/.claude from a test.
	t.Setenv("HOME", t.TempDir())

	repo := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init")
	runGit("-c", "user.email=t@example.com", "-c", "user.name=t", "commit", "--allow-empty", "-m", "init")

	stubDir := t.TempDir()
	stub := filepath.Join(stubDir, "bd")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatalf("write bd stub: %v", err)
	}
	t.Setenv("PATH", stubDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	y, err := BuildFrom(repo, &Snapshot{Beads: []Bead{{ID: "b-1", Status: "open"}}})
	if err != nil {
		t.Fatalf("BuildFrom with a snapshot should not call bd, got: %v", err)
	}
	found := false
	for _, b := range y.Untagged {
		if b.ID == "b-1" {
			found = true
		}
	}
	if !found {
		t.Errorf("b-1 should be untagged, got %+v", y.Untagged)
	}

	if _, err := BuildFrom(repo, nil); err != nil {
		t.Fatalf("BuildFrom with a nil snapshot should succeed with no beads, got: %v", err)
	}

	if _, err := Build(repo, false); err == nil {
		t.Fatal("Build should still read the tracker, so a failing bd must fail it")
	}
}

func branches(lanes []Lane) []string {
	out := make([]string, len(lanes))
	for i, l := range lanes {
		out[i] = l.Branch
	}
	return out
}

// PR state now rides the snapshot the slow tick loaded, so the fast-tick join
// must read it rather than fetch it. The fake gh writes a marker file: the
// join is proved gh-free by that marker never appearing, not merely by the
// field being wired.
func TestJoinReadsPRsFromSnapshotWithoutSpawningGH(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake-gh scripts are POSIX shell")
	}
	marker := filepath.Join(t.TempDir(), "spawned")
	t.Setenv("GH_MARKER_FILE", marker)
	ghDir := writeFakeGH(t, `echo x > "$GH_MARKER_FILE"; echo '[]'`)
	t.Setenv("PATH", ghDir)

	worktrees := []Worktree{
		{Path: "/repo", Branch: "main"},
		{Path: "/repo.feat-a", Branch: "feat/a"},
	}
	snap := &Snapshot{PRs: map[string]PR{"feat/a": {Number: 42, State: "OPEN"}}}

	y := join("/repo", worktrees, nil, snap)
	if pr := laneNamed(t, y, "feat/a").PR; pr == nil || pr.Number != 42 {
		t.Errorf("feat/a should carry the snapshot's PR 42, got %+v", pr)
	}
	if pr := laneNamed(t, y, "main").PR; pr != nil {
		t.Errorf("main has no PR in the snapshot, got %+v", pr)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Errorf("join must not spawn gh; marker stat err = %v", err)
	}

	// Nothing to read from is not an error: it attaches no PRs, the same way
	// a nil snapshot joins no beads.
	for name, empty := range map[string]*Snapshot{
		"nil snapshot":            nil,
		"snapshot without PRs":    {},
		"snapshot with empty PRs": {PRs: map[string]PR{}},
	} {
		y := join("/repo", worktrees, nil, empty)
		for _, l := range y.Lanes {
			if l.PR != nil {
				t.Errorf("%s: lane %q should carry no PR, got %+v", name, l.Branch, l.PR)
			}
		}
	}
}

// The other half of the move: the fetch did not simply vanish, it happens on
// the slow tick now, so a snapshot load carries the PR set the join reads —
// when the caller asks for it. withPRs true is what LoadSnapshot (the TUI's
// slow tick) always passes.
func TestLoadSnapshotFetchesPRs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake tool scripts are POSIX shell")
	}
	const canned = `[{"number": 7, "state": "OPEN", "headRefName": "feat/x", "statusCheckRollup": []}]`
	stubTools(t, map[string]string{
		"bd": "echo '[]'",
		"gh": `echo '` + canned + `'`,
	})

	snap, err := loadSnapshot(t.TempDir(), false, nil, true)
	if err != nil {
		t.Fatalf("loadSnapshot: %v", err)
	}
	pr, ok := snap.PRs["feat/x"]
	if !ok || pr.Number != 7 {
		t.Errorf("snapshot should carry feat/x -> PR 7, got %+v", snap.PRs)
	}
}

// The opt-in half of the same move: with withPRs false — what every one-shot
// Build/BuildAll call passes by default — loadSnapshot must not spawn `gh` at
// all, marker-file style so the guard holds even against a repo with a real
// remote gh would happily talk to.
func TestLoadSnapshotWithoutPRsDoesNotSpawnGH(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake tool scripts are POSIX shell")
	}
	marker := filepath.Join(t.TempDir(), "gh-was-invoked")
	stubTools(t, map[string]string{
		"bd": "echo '[]'",
		"gh": "touch " + marker + "\necho '[]'",
	})

	snap, err := loadSnapshot(t.TempDir(), false, nil, false)
	if err != nil {
		t.Fatalf("loadSnapshot: %v", err)
	}
	if len(snap.PRs) != 0 {
		t.Errorf("withPRs=false should carry no PRs, got %+v", snap.PRs)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Errorf("loadSnapshot must not spawn gh when withPRs is false; marker stat err = %v", err)
	}
}

// agents/yard.md documents sessions[].contextTokens, and --plain/--json have
// no slow tick to ride, so Build scans transcripts inline. This is the
// contract that stops the move onto the slow tick from silently emptying the
// one-shot output.
func TestBuildPopulatesContextTokens(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake tool scripts are POSIX shell")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)

	repoDir := t.TempDir()
	initGitRepo(t, repoDir)
	root, err := RepoRoot(repoDir)
	if err != nil {
		t.Fatal(err)
	}
	writeSessionCWD(t, "s-json", root)
	writeTranscript(t, transcriptPath(home, root, "s-json"), []string{
		userLine(),
		assistantLine(false, 10, 20, 30),
	})
	stubTools(t, map[string]string{"bd": "echo '[]'", "gh": "echo '[]'"})

	y, err := Build(root, false)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	var found *Session
	for i := range y.Lanes {
		for j := range y.Lanes[i].Sessions {
			if y.Lanes[i].Sessions[j].SessionID == "s-json" {
				found = &y.Lanes[i].Sessions[j]
			}
		}
	}
	if found == nil {
		t.Fatalf("s-json should have joined a lane, got %+v", y.Lanes)
	}
	if found.ContextTokens == nil {
		t.Fatal("Build must still carry contextTokens, got nil")
	}
	if want := 60; *found.ContextTokens != want {
		t.Errorf("contextTokens = %d, want %d", *found.ContextTokens, want)
	}
}

// The real regression guard: Build must not spawn gh at all by default, even
// against a repo with a working remote gh would happily talk to. A marker
// file, not a timing measurement — this holds regardless of network speed.
func TestBuildDoesNotSpawnGHByDefault(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake tool scripts are POSIX shell")
	}
	t.Setenv("HOME", t.TempDir())

	repoDir := t.TempDir()
	initGitRepo(t, repoDir)
	root, err := RepoRoot(repoDir)
	if err != nil {
		t.Fatal(err)
	}

	marker := filepath.Join(t.TempDir(), "gh-was-invoked")
	stubTools(t, map[string]string{
		"bd": "echo '[]'",
		"gh": "touch " + marker + "\necho '[]'",
	})

	if _, err := Build(root, false); err != nil {
		t.Fatalf("Build: %v", err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Errorf("Build must not spawn gh by default; marker stat err = %v", err)
	}
}

// The opt-in half: WithPullRequests makes Build spawn gh, and the PR it
// returns reaches Yard.Lanes[].PR.
func TestBuildWithPullRequestsSpawnsGH(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake tool scripts are POSIX shell")
	}
	t.Setenv("HOME", t.TempDir())

	repoDir := t.TempDir()
	initGitRepo(t, repoDir)
	root, err := RepoRoot(repoDir)
	if err != nil {
		t.Fatal(err)
	}
	branch := currentBranch(t, repoDir)

	canned := `[{"number": 9, "state": "OPEN", "headRefName": "` + branch + `", "statusCheckRollup": []}]`
	stubTools(t, map[string]string{
		"bd": "echo '[]'",
		"gh": "echo '" + canned + "'",
	})

	y, err := Build(root, false, WithPullRequests())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	lane := laneNamed(t, y, branch)
	if lane.PR == nil || lane.PR.Number != 9 {
		t.Errorf("lane %q PR = %+v, want number 9", branch, lane.PR)
	}
}

func laneNamed(t *testing.T, y *Yard, branch string) *Lane {
	t.Helper()
	for i := range y.Lanes {
		if y.Lanes[i].Branch == branch {
			return &y.Lanes[i]
		}
	}
	t.Fatalf("no lane %q in %v", branch, branches(y.Lanes))
	return nil
}
