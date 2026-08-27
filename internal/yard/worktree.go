package yard

import (
	"os/exec"
	"strings"
)

// Worktree is one entry from `git worktree list --porcelain`.
type Worktree struct {
	Path     string `json:"path"`
	Head     string `json:"head"`
	Branch   string `json:"branch"` // short name, e.g. "feat/quote-email"
	Bare     bool   `json:"bare"`
	Detached bool   `json:"detached"`
}

// LoadWorktrees lists the worktrees of the repository containing dir.
func LoadWorktrees(dir string) ([]Worktree, error) {
	cmd := exec.Command("git", "worktree", "list", "--porcelain")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	return parseWorktrees(string(out)), nil
}

// parseWorktrees reads the porcelain format: records separated by blank lines,
// each a series of "key value" lines, where "bare" and "detached" are bare keys.
func parseWorktrees(s string) []Worktree {
	var out []Worktree
	var cur *Worktree

	flush := func() {
		if cur != nil && cur.Path != "" {
			out = append(out, *cur)
		}
		cur = nil
	}

	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			flush()
			continue
		}
		key, value, _ := strings.Cut(line, " ")
		switch key {
		case "worktree":
			flush()
			cur = &Worktree{Path: value}
		case "HEAD":
			if cur != nil {
				cur.Head = value
			}
		case "branch":
			if cur != nil {
				cur.Branch = strings.TrimPrefix(value, "refs/heads/")
			}
		case "bare":
			if cur != nil {
				cur.Bare = true
			}
		case "detached":
			if cur != nil {
				cur.Detached = true
			}
		}
	}
	flush()
	return out
}

// RepoRoot returns the main worktree of the repository containing dir. Beads
// discovery and lane scoping both hang off this, so a worktree and its parent
// resolve to the same yard.
func RepoRoot(dir string) (string, error) {
	cmd := exec.Command("git", "rev-parse", "--path-format=absolute", "--git-common-dir")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	common := strings.TrimSpace(string(out))
	return strings.TrimSuffix(strings.TrimSuffix(common, "/.git"), "/.git/"), nil
}
