package yard

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

// GitState is one worktree's position relative to the repository's local
// default branch — the answer to "is this lane ready to merge".
type GitState struct {
	Base   string `json:"base"` // the local default branch it was measured against
	Ahead  int    `json:"ahead"`
	Behind int    `json:"behind"`
	Dirty  bool   `json:"dirty"`
	IsBase bool   `json:"isBase"` // this lane IS the default branch
}

// gitOutput runs git in dir and returns its trimmed stdout. There is no
// shared git-running helper in this package today — LoadWorktrees and
// RepoRoot each build their own exec.Command — but this file adds enough new
// call sites of its own to earn one.
func gitOutput(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// localBranchExists reports whether dir's repository has a local branch
// named name.
func localBranchExists(dir, name string) bool {
	_, err := gitOutput(dir, "rev-parse", "--verify", "--quiet", "refs/heads/"+name)
	return err == nil
}

// DefaultBranch resolves the repository's LOCAL default branch. Order:
// origin/HEAD's name, if a local branch of that name exists; else local
// main; else local master. origin/HEAD supplies only the candidate name —
// every comparison in LoadGitStates runs against the matching refs/heads/
// ref, never origin/HEAD itself, so yard stays accurate without a fetch.
func DefaultBranch(dir string) (string, error) {
	if ref, err := gitOutput(dir, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil {
		// ref looks like "origin/main". Branch names can themselves contain
		// slashes, so only the first segment (the remote name) is stripped.
		_, name, ok := strings.Cut(ref, "/")
		if ok && name != "" && localBranchExists(dir, name) {
			return name, nil
		}
	}
	for _, name := range []string{"main", "master"} {
		if localBranchExists(dir, name) {
			return name, nil
		}
	}
	return "", fmt.Errorf("yard: no local default branch found in %s", dir)
}

// parseAheadBehind reads the output of
// `git rev-list --left-right --count <base>...HEAD`, which prints
// "<left>\t<right>": left counts commits reachable from <base> but not HEAD
// (how far HEAD is behind base), right counts commits reachable from HEAD
// but not <base> (how far HEAD is ahead of base). Left is behind, right is
// ahead.
func parseAheadBehind(out string) (ahead, behind int, err error) {
	fields := strings.Fields(out)
	if len(fields) != 2 {
		return 0, 0, fmt.Errorf("parseAheadBehind: want 2 fields, got %q", out)
	}
	behind, err = strconv.Atoi(fields[0])
	if err != nil {
		return 0, 0, fmt.Errorf("parseAheadBehind: bad behind count %q: %w", fields[0], err)
	}
	ahead, err = strconv.Atoi(fields[1])
	if err != nil {
		return 0, 0, fmt.Errorf("parseAheadBehind: bad ahead count %q: %w", fields[1], err)
	}
	return ahead, behind, nil
}

// LoadGitStates sweeps every non-bare worktree for its position against the
// repository's local default branch. It never returns an error: if the
// default branch cannot be resolved, or one worktree's state cannot be read,
// that worktree is simply absent from the result. A git failure blanks a
// lane's cell — it never fails the refresh.
func LoadGitStates(dir string, worktrees []Worktree) map[string]GitState {
	base, err := DefaultBranch(dir)
	if err != nil {
		return nil
	}

	states := make(map[string]GitState)
	for _, wt := range worktrees {
		if wt.Bare {
			continue // no working copy to measure
		}
		if wt.Branch == base {
			states[wt.Path] = GitState{Base: base, IsBase: true}
			continue
		}

		rangeOut, err := gitOutput(wt.Path, "rev-list", "--left-right", "--count", base+"...HEAD")
		if err != nil {
			continue
		}
		ahead, behind, err := parseAheadBehind(rangeOut)
		if err != nil {
			continue
		}
		// --no-optional-locks: yard polls this every 30s across every
		// worktree while the user is working in them, and plain `git status`
		// opportunistically rewrites the index stat cache. This is git's own
		// flag for "a tool is polling me" and keeps yard from ever
		// contending for index.lock.
		statusOut, err := gitOutput(wt.Path, "--no-optional-locks", "status", "--porcelain")
		if err != nil {
			continue
		}

		states[wt.Path] = GitState{
			Base:   base,
			Ahead:  ahead,
			Behind: behind,
			Dirty:  statusOut != "",
		}
	}
	return states
}
