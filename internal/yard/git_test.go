package yard

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// noGlobalGitConfig keeps the host's own git config (a global
// init.defaultBranch that is not "main", for instance) from leaking into
// these fixtures and making them non-deterministic.
func noGlobalGitConfig(t *testing.T) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)
}

// testRunGit runs git against dir, failing the test on error. Author identity
// is passed via -c so commits work with no user.email/user.name configured
// anywhere on the host.
func testRunGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	full := append([]string{"-c", "user.email=t@example.com", "-c", "user.name=t"}, args...)
	cmd := exec.Command("git", full...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestParseAheadBehind(t *testing.T) {
	cases := []struct {
		name       string
		in         string
		wantAhead  int
		wantBehind int
		wantErr    bool
	}{
		// left is behind, right is ahead: do not swap these.
		{"basic", "1\t3", 3, 1, false},
		{"extra whitespace", "  2   5  \n", 5, 2, false},
		{"zeroes", "0\t0", 0, 0, false},
		{"empty", "", 0, 0, true},
		{"one field", "1", 0, 0, true},
		{"three fields", "1\t2\t3", 0, 0, true},
		{"non-numeric left", "x\t3", 0, 0, true},
		{"non-numeric right", "1\tx", 0, 0, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ahead, behind, err := parseAheadBehind(c.in)
			if c.wantErr {
				if err == nil {
					t.Fatalf("parseAheadBehind(%q) = %d, %d, nil; want error", c.in, ahead, behind)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseAheadBehind(%q) unexpected error: %v", c.in, err)
			}
			if ahead != c.wantAhead || behind != c.wantBehind {
				t.Errorf("parseAheadBehind(%q) = ahead %d, behind %d; want ahead %d, behind %d",
					c.in, ahead, behind, c.wantAhead, c.wantBehind)
			}
		})
	}
}

// newMainBranchRepo creates a temp git repo with a "main" branch carrying one
// commit, using -b/checkout explicitly so the fixture does not depend on the
// host's init.defaultBranch.
func newMainBranchRepo(t *testing.T) string {
	t.Helper()
	noGlobalGitConfig(t)
	dir := t.TempDir()
	testRunGit(t, dir, "init", "-b", "main")
	testRunGit(t, dir, "commit", "--allow-empty", "-m", "init")
	return dir
}

func TestDefaultBranchFallsBackToLocalMain(t *testing.T) {
	dir := newMainBranchRepo(t)
	got, err := DefaultBranch(dir)
	if err != nil {
		t.Fatalf("DefaultBranch: %v", err)
	}
	if got != "main" {
		t.Errorf("DefaultBranch = %q, want main", got)
	}
}

func TestDefaultBranchFallsBackToLocalMaster(t *testing.T) {
	noGlobalGitConfig(t)
	dir := t.TempDir()
	testRunGit(t, dir, "init", "-b", "master")
	testRunGit(t, dir, "commit", "--allow-empty", "-m", "init")

	got, err := DefaultBranch(dir)
	if err != nil {
		t.Fatalf("DefaultBranch: %v", err)
	}
	if got != "master" {
		t.Errorf("DefaultBranch = %q, want master", got)
	}
}

func TestDefaultBranchErrorsWithNoCandidate(t *testing.T) {
	noGlobalGitConfig(t)
	dir := t.TempDir()
	testRunGit(t, dir, "init", "-b", "trunk")
	testRunGit(t, dir, "commit", "--allow-empty", "-m", "init")

	if _, err := DefaultBranch(dir); err == nil {
		t.Fatal("DefaultBranch should error when neither origin/HEAD, main, nor master exist")
	}
}

// TestDefaultBranchUsesOriginHead proves the origin/HEAD path specifically:
// the local branch is named "trunk" (neither main nor master exists), so the
// fallback path cannot succeed. Only resolving origin/HEAD -> refs/remotes/
// origin/trunk -> local "trunk" can produce a result here.
func TestDefaultBranchUsesOriginHead(t *testing.T) {
	noGlobalGitConfig(t)
	dir := t.TempDir()
	testRunGit(t, dir, "init", "-b", "trunk")
	testRunGit(t, dir, "commit", "--allow-empty", "-m", "init")
	sha := testRunGit(t, dir, "rev-parse", "HEAD")

	testRunGit(t, dir, "update-ref", "refs/remotes/origin/trunk", sha)
	testRunGit(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")

	got, err := DefaultBranch(dir)
	if err != nil {
		t.Fatalf("DefaultBranch: %v", err)
	}
	if got != "trunk" {
		t.Errorf("DefaultBranch = %q, want trunk", got)
	}
}

// aheadBehindWorktree builds a main-branch repo plus a linked worktree on a
// feature branch that is deliberately ahead and behind by different counts,
// so a swapped left/right in the implementation cannot pass the assertions
// that use it.
func aheadBehindWorktree(t *testing.T, ahead, behind int) (repoDir, wtDir string) {
	t.Helper()
	repoDir = newMainBranchRepo(t)
	wtDir = filepath.Join(t.TempDir(), "feature")
	testRunGit(t, repoDir, "worktree", "add", "-b", "feat/x", wtDir, "main")

	for i := 0; i < behind; i++ {
		testRunGit(t, repoDir, "commit", "--allow-empty", "-m", "main only")
	}
	for i := 0; i < ahead; i++ {
		testRunGit(t, wtDir, "commit", "--allow-empty", "-m", "feature only")
	}
	return repoDir, wtDir
}

func TestLoadGitStatesAheadBehind(t *testing.T) {
	repoDir, _ := aheadBehindWorktree(t, 3, 2)

	worktrees, err := LoadWorktrees(repoDir)
	if err != nil {
		t.Fatalf("LoadWorktrees: %v", err)
	}
	states := LoadGitStates(repoDir, worktrees)

	// Matched by branch, not by the path this test constructed: LoadWorktrees
	// reports whatever git resolves the path to, which is not guaranteed to
	// be byte-identical to what filepath.Join produced (e.g. symlinks under
	// a temp dir), and paths are the map key.
	var state GitState
	var ok bool
	for _, wt := range worktrees {
		if wt.Branch == "feat/x" {
			state, ok = states[wt.Path]
		}
	}
	if !ok {
		t.Fatalf("no git state recorded for the feature worktree; states = %+v", states)
	}
	if state.Ahead != 3 || state.Behind != 2 {
		t.Errorf("state = %+v, want Ahead 3, Behind 2", state)
	}
	if state.Base != "main" {
		t.Errorf("state.Base = %q, want main", state.Base)
	}
	if state.IsBase {
		t.Error("feature worktree should not be IsBase")
	}
	if state.Dirty {
		t.Error("freshly committed worktree should not be dirty")
	}
}

func TestLoadGitStatesDirty(t *testing.T) {
	repoDir, wtDir := aheadBehindWorktree(t, 1, 0)

	if err := os.WriteFile(filepath.Join(wtDir, "untracked.txt"), []byte("scratch"), 0o644); err != nil {
		t.Fatalf("write untracked file: %v", err)
	}

	worktrees, err := LoadWorktrees(repoDir)
	if err != nil {
		t.Fatalf("LoadWorktrees: %v", err)
	}
	states := LoadGitStates(repoDir, worktrees)

	var state GitState
	var found bool
	for _, wt := range worktrees {
		if wt.Branch == "feat/x" {
			state, found = states[wt.Path]
		}
	}
	if !found {
		t.Fatalf("no git state recorded for the feature worktree; states = %+v", states)
	}
	if !state.Dirty {
		t.Error("worktree with an untracked file should be Dirty")
	}
}

func TestLoadGitStatesBaseLane(t *testing.T) {
	repoDir, _ := aheadBehindWorktree(t, 1, 1)

	worktrees, err := LoadWorktrees(repoDir)
	if err != nil {
		t.Fatalf("LoadWorktrees: %v", err)
	}
	states := LoadGitStates(repoDir, worktrees)

	var mainState GitState
	var found bool
	for _, wt := range worktrees {
		if wt.Branch == "main" {
			mainState, found = states[wt.Path]
		}
	}
	if !found {
		t.Fatalf("no git state recorded for the main worktree; states = %+v", states)
	}
	if !mainState.IsBase {
		t.Error("the default branch's own lane should have IsBase = true")
	}
	if mainState.Base != "main" {
		t.Errorf("mainState.Base = %q, want main", mainState.Base)
	}
}

// TestLoadGitStatesNonGitDir covers decision 6: a directory that is not a
// git repository yields no entries, no panic, and (since LoadGitStates
// returns no error at all) nothing that could be mistaken for one.
func TestLoadGitStatesNonGitDir(t *testing.T) {
	noGlobalGitConfig(t)
	dir := t.TempDir()
	states := LoadGitStates(dir, []Worktree{{Path: dir, Branch: "main"}})
	if states != nil {
		t.Errorf("states = %+v, want nil for a non-git directory", states)
	}
}

// TestLoadGitStatesSkipsUnreadableWorktree covers decision 6 the other way:
// the repo itself is fine, but one worktree entry cannot be read (its path
// does not exist). It is simply absent from the map rather than panicking or
// poisoning the whole sweep.
func TestLoadGitStatesSkipsUnreadableWorktree(t *testing.T) {
	repoDir := newMainBranchRepo(t)
	worktrees := []Worktree{
		{Path: repoDir, Branch: "main"},
		{Path: filepath.Join(repoDir, "does-not-exist"), Branch: "feat/ghost"},
	}
	states := LoadGitStates(repoDir, worktrees)
	if _, ok := states[filepath.Join(repoDir, "does-not-exist")]; ok {
		t.Error("unreadable worktree should not produce a git state entry")
	}
	if state, ok := states[repoDir]; !ok || !state.IsBase {
		t.Errorf("main worktree should still resolve correctly, got %+v (ok=%v)", state, ok)
	}
}

// TestLoadGitStatesSkipsBareWorktree covers the same skip as join's own bare
// check, since LoadGitStates walks worktrees independently.
func TestLoadGitStatesSkipsBareWorktree(t *testing.T) {
	repoDir := newMainBranchRepo(t)
	worktrees := []Worktree{
		{Path: repoDir, Branch: "main"},
		{Path: filepath.Join(repoDir, "bare"), Bare: true},
	}
	states := LoadGitStates(repoDir, worktrees)
	if _, ok := states[filepath.Join(repoDir, "bare")]; ok {
		t.Error("a bare worktree has no working copy and should not be measured")
	}
}
