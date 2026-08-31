package yard

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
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
