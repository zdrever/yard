package yard

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// runGit runs git in dir and fails the test on error. Mirrors the inline
// helper lane_test.go builds for TestBuildFromDoesNotShellOutToTracker; this
// file has enough call sites of its own to earn a shared one.
func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// initGitRepo makes dir a git repo with one commit — enough for RepoRoot,
// LoadWorktrees and LoadSnapshot to all succeed against it.
func initGitRepo(t *testing.T, dir string) {
	t.Helper()
	runGit(t, dir, "init")
	runGit(t, dir, "-c", "user.email=t@example.com", "-c", "user.name=t", "commit", "--allow-empty", "-m", "init")
}

// addWorktree adds a linked worktree of the repo at mainDir, at path, on a
// new branch.
func addWorktree(t *testing.T, mainDir, path, branch string) {
	t.Helper()
	runGit(t, mainDir, "worktree", "add", "-b", branch, path)
}

// writeSessionCWD drops a registry file naming a live session (this test
// process's own pid, so Session.Live() reports true) at the given cwd.
// attention_test.go's writeSession has no cwd parameter, so this is its own
// helper rather than a reuse.
func writeSessionCWD(t *testing.T, sessionID, cwd string) {
	t.Helper()
	dir := SessionsDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(Session{PID: os.Getpid(), SessionID: sessionID, CWD: cwd})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, sessionID+".json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

// Decision 10's load-bearing claim: a linked worktree resolves to its main
// repo via --git-common-dir. Everything DiscoverRepos does to dedup rests on
// this being true.
func TestRepoRootResolvesLinkedWorktree(t *testing.T) {
	main := t.TempDir()
	initGitRepo(t, main)
	mainRoot, err := RepoRoot(main)
	if err != nil {
		t.Fatal(err)
	}

	linked := filepath.Join(t.TempDir(), "linked")
	addWorktree(t, main, linked, "feat/y")

	linkedRoot, err := RepoRoot(linked)
	if err != nil {
		t.Fatal(err)
	}
	if linkedRoot != mainRoot {
		t.Errorf("RepoRoot(linked) = %q, want the main repo %q", linkedRoot, mainRoot)
	}
}

func TestDiscoverReposDedupsOrdersAndSkipsNonRepos(t *testing.T) {
	base := t.TempDir()

	zeta := filepath.Join(base, "zeta")
	if err := os.MkdirAll(zeta, 0o755); err != nil {
		t.Fatal(err)
	}
	initGitRepo(t, zeta)
	zetaRoot, err := RepoRoot(zeta)
	if err != nil {
		t.Fatal(err)
	}

	alpha := filepath.Join(base, "alpha")
	if err := os.MkdirAll(alpha, 0o755); err != nil {
		t.Fatal(err)
	}
	initGitRepo(t, alpha)
	alphaRoot, err := RepoRoot(alpha)
	if err != nil {
		t.Fatal(err)
	}

	// A linked worktree of alpha: two session cwds that must dedup to one root.
	alphaFeat := filepath.Join(base, "alpha.feat")
	addWorktree(t, alpha, alphaFeat, "feat/x")

	beta := filepath.Join(base, "beta")
	if err := os.MkdirAll(beta, 0o755); err != nil {
		t.Fatal(err)
	}
	initGitRepo(t, beta)
	betaRoot, err := RepoRoot(beta)
	if err != nil {
		t.Fatal(err)
	}

	notRepo := filepath.Join(base, "not-a-repo")
	if err := os.MkdirAll(notRepo, 0o755); err != nil {
		t.Fatal(err)
	}

	sessions := []Session{
		{CWD: alpha},     // resolves to alphaRoot
		{CWD: alphaFeat}, // also resolves to alphaRoot -> must dedup with above
		{CWD: beta},      // resolves to betaRoot
		{CWD: notRepo},   // not a repo -> skipped silently
		{CWD: ""},        // empty -> skipped silently
	}

	roots, err := DiscoverRepos(zeta, sessions)
	if err != nil {
		t.Fatal(err)
	}

	want := []string{zetaRoot, alphaRoot, betaRoot}
	if len(roots) != len(want) {
		t.Fatalf("roots = %v, want %v", roots, want)
	}
	for i, w := range want {
		if roots[i] != w {
			t.Errorf("roots[%d] = %q, want %q (roots = %v)", i, roots[i], w, roots)
		}
	}
}

func TestMultiSnapshotForIsNilReceiverSafe(t *testing.T) {
	var ms *MultiSnapshot
	if got := ms.For("/repo"); got != nil {
		t.Errorf("nil *MultiSnapshot.For should return nil, got %+v", got)
	}

	ms2 := &MultiSnapshot{Roots: []string{"/repo-a"}, Repos: map[string]*Snapshot{"/repo-a": {Beads: []Bead{{ID: "b-1"}}}}}
	if got := ms2.For("/repo-unknown"); got != nil {
		t.Errorf("For(unknown root) should return nil, got %+v", got)
	}
	if got := ms2.For("/repo-a"); got == nil || len(got.Beads) != 1 {
		t.Errorf("For(known root) should return its snapshot, got %+v", got)
	}
}

func TestBuildAllFromJoinsMultipleReposWithoutCrossAttachingSessions(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	repoADir := t.TempDir()
	initGitRepo(t, repoADir)
	repoA, err := RepoRoot(repoADir)
	if err != nil {
		t.Fatal(err)
	}

	repoBDir := t.TempDir()
	initGitRepo(t, repoBDir)
	repoB, err := RepoRoot(repoBDir)
	if err != nil {
		t.Fatal(err)
	}

	writeSessionCWD(t, "s-a", repoA)
	writeSessionCWD(t, "s-b", repoB)

	snap := &MultiSnapshot{Roots: []string{repoA, repoB}}
	m, err := BuildAllFrom(repoA, snap)
	if err != nil {
		t.Fatalf("BuildAllFrom: %v", err)
	}
	if len(m.Repos) != 2 {
		t.Fatalf("got %d repos, want 2: %+v", len(m.Repos), m.Repos)
	}

	sessionNamesIn := func(y *Yard) []string {
		var names []string
		for _, l := range y.Lanes {
			for _, s := range l.Sessions {
				names = append(names, s.SessionID)
			}
		}
		return names
	}

	for _, y := range m.Repos {
		switch y.Root {
		case repoA:
			got := sessionNamesIn(y)
			if len(got) != 1 || got[0] != "s-a" {
				t.Errorf("repo A sessions = %v, want [s-a]", got)
			}
		case repoB:
			got := sessionNamesIn(y)
			if len(got) != 1 || got[0] != "s-b" {
				t.Errorf("repo B sessions = %v, want [s-b]", got)
			}
		default:
			t.Errorf("unexpected repo root %q", y.Root)
		}
	}
}

// The degradation rule: a repo with no entry in MultiSnapshot.Repos (its
// loadSnapshot failed, or just hasn't loaded yet) still joins with its lanes
// intact and zero beads, rather than dropping the repo from the view.
func TestBuildAllFromDegradesMissingSnapshotToZeroBeads(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	repoDir := t.TempDir()
	initGitRepo(t, repoDir)
	root, err := RepoRoot(repoDir)
	if err != nil {
		t.Fatal(err)
	}

	snap := &MultiSnapshot{Roots: []string{root}} // no Repos entry for root

	m, err := BuildAllFrom(root, snap)
	if err != nil {
		t.Fatalf("BuildAllFrom: %v", err)
	}
	if len(m.Repos) != 1 {
		t.Fatalf("got %d repos, want 1", len(m.Repos))
	}
	y := m.Repos[0]
	if len(y.Lanes) == 0 {
		t.Fatal("expected at least the repo's own lane")
	}
	for _, l := range y.Lanes {
		if len(l.Beads) != 0 {
			t.Errorf("lane %q should carry zero beads with no snapshot, got %+v", l.Branch, l.Beads)
		}
	}
}

// The orchestrator's contract (agents/yard.md) is lanes/untagged/orphans at
// the top level of a single-repo Yard's JSON. Multi wraps repos in a NEW
// outer "repos" key rather than changing that shape.
func TestMultiJSONShapeVsPlainYard(t *testing.T) {
	y := &Yard{Root: "/repo", Lanes: []Lane{{Branch: "main"}}}

	rawYard, err := json.Marshal(y)
	if err != nil {
		t.Fatal(err)
	}
	var decodedYard map[string]any
	if err := json.Unmarshal(rawYard, &decodedYard); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"root", "lanes", "untagged", "orphans"} {
		if _, ok := decodedYard[key]; !ok {
			t.Errorf("plain Yard JSON missing %q: %s", key, rawYard)
		}
	}
	if _, ok := decodedYard["repos"]; ok {
		t.Errorf("plain Yard JSON must not gain a repos key: %s", rawYard)
	}

	m := &Multi{Repos: []*Yard{y}}
	rawMulti, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var decodedMulti map[string]any
	if err := json.Unmarshal(rawMulti, &decodedMulti); err != nil {
		t.Fatal(err)
	}
	reposAny, ok := decodedMulti["repos"]
	if !ok {
		t.Fatalf("Multi JSON missing top-level repos key: %s", rawMulti)
	}
	repos, ok := reposAny.([]any)
	if !ok || len(repos) != 1 {
		t.Fatalf("Multi.repos = %v, want a one-element array", reposAny)
	}
	first, ok := repos[0].(map[string]any)
	if !ok {
		t.Fatalf("Multi.repos[0] is not an object: %v", repos[0])
	}
	for _, key := range []string{"root", "lanes", "untagged", "orphans"} {
		if _, ok := first[key]; !ok {
			t.Errorf("Multi.repos[0] missing %q: %s", key, rawMulti)
		}
	}
}

// stubFailingBd puts a `bd` on PATH that always exits non-zero, so LoadBeads
// fails deterministically without depending on whether the real bd is
// installed or what an empty database makes it do. git stays reachable: the
// stub directory is prepended, not substituted.
func stubFailingBd(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\necho 'bd: no database' >&2\nexit 1\n"
	if err := os.WriteFile(filepath.Join(dir, "bd"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// A tracker read failure must not cost the repo its git state too: loadSnapshot
// reads beads first and returns before it reaches git, so the caller has to
// substitute the sweep itself. Without it every lane renders a blank GIT cell,
// which decision 6 reserves for a git failure that never happened.
func TestLoadMultiSnapshotKeepsGitStateWhenTrackerFails(t *testing.T) {
	repoDir := t.TempDir()
	initGitRepo(t, repoDir)
	root, err := RepoRoot(repoDir)
	if err != nil {
		t.Fatal(err)
	}
	stubFailingBd(t)

	ms, err := LoadMultiSnapshot(root, false, false)
	if err == nil {
		t.Fatal("a failing tracker read must still be reported")
	}
	if ms == nil {
		t.Fatal("LoadMultiSnapshot must still return the snapshot it could build")
	}
	snap := ms.For(root)
	if snap == nil {
		t.Fatalf("the failing repo must still have an entry, got Repos = %+v", ms.Repos)
	}
	if len(snap.Beads) != 0 {
		t.Errorf("a failed tracker read must yield no beads, got %+v", snap.Beads)
	}
	if _, ok := snap.Git[root]; !ok {
		t.Errorf("git state should have been swept anyway, got Git = %+v", snap.Git)
	}
	if !ms.Failed[root] {
		t.Errorf("the failing root must be recorded in Failed, got %+v", ms.Failed)
	}
}

// BuildAll's half of the same rule: --plain/--json across repos must still
// carry ahead/behind/dirty for a repo with no tracker database.
func TestBuildAllKeepsGitStateWhenTrackerFails(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	repoDir := t.TempDir()
	initGitRepo(t, repoDir)
	root, err := RepoRoot(repoDir)
	if err != nil {
		t.Fatal(err)
	}
	stubFailingBd(t)

	multi, err := BuildAll(root, false)
	if err == nil {
		t.Fatal("a failing tracker read must still be reported")
	}
	if multi == nil || len(multi.Repos) != 1 {
		t.Fatalf("the repo should still have joined, got %+v", multi)
	}
	y := multi.Repos[0]
	if len(y.Lanes) == 0 {
		t.Fatal("expected the repo's own lane")
	}
	if y.Lanes[0].Git == nil {
		t.Errorf("lane %q should carry git state despite the tracker failure", y.Lanes[0].Branch)
	}
}

// addSubmodule adds the repo at subDir as a submodule of the repo at superDir,
// under name. protocol.file.allow: git refuses a file:// submodule by default
// since CVE-2022-39253, and this fixture is entirely local by design.
func addSubmodule(t *testing.T, superDir, subDir, name string) {
	t.Helper()
	runGit(t, superDir,
		"-c", "protocol.file.allow=always",
		"-c", "user.email=t@example.com", "-c", "user.name=t",
		"submodule", "add", subDir, name)
}

// A session inside a submodule resolves, through --git-common-dir, to
// <super>/.git/modules/<name> — a path git treats as a working repository but
// no user thinks of as one. Left alone it becomes a repo group of its own,
// labelled with an internal path and carrying one phantom lane.
func TestDiscoverReposSkipsSubmoduleSessions(t *testing.T) {
	base := t.TempDir()

	sub := filepath.Join(base, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	initGitRepo(t, sub)

	super := filepath.Join(base, "super")
	if err := os.MkdirAll(super, 0o755); err != nil {
		t.Fatal(err)
	}
	initGitRepo(t, super)
	addSubmodule(t, super, sub, "mod")

	superRoot, err := RepoRoot(super)
	if err != nil {
		t.Fatal(err)
	}

	// The premise this guard rests on: confirm git really does report the
	// internal modules path, so the test fails loudly if that ever changes.
	modRoot, err := RepoRoot(filepath.Join(super, "mod"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(filepath.ToSlash(modRoot), "/.git/") {
		t.Skipf("git no longer resolves a submodule to an internal path (got %q)", modRoot)
	}

	roots, err := DiscoverRepos(super, []Session{{CWD: filepath.Join(super, "mod")}})
	if err != nil {
		t.Fatal(err)
	}
	if len(roots) != 1 || roots[0] != superRoot {
		t.Errorf("roots = %v, want just the superproject %q", roots, superRoot)
	}
}
