package yard

import (
	"path/filepath"
	"sort"
	"strings"
)

// Lane is one unit of parallel work: a branch, the worktree checked out on it,
// the Claude Code sessions sitting in that worktree, and the beads tagged onto
// the branch. It is the join that the whole dashboard is built from.
//
// The three sources agree because of an existing convention — the branch, the
// worktree directory, and the agent session are all named from the same slug —
// but yard never relies on the names matching. Sessions attach by filesystem
// containment and beads by explicit metadata, so a renamed session or a
// hand-made worktree still lands in the right lane.
type Lane struct {
	Branch   string    `json:"branch"`
	Worktree Worktree  `json:"worktree"`
	Sessions []Session `json:"sessions"`
	Beads    []Bead    `json:"beads"`
}

// Primary is the session that best represents the lane: one needing attention
// first, then a working one, then the most recently active.
func (l Lane) Primary() *Session {
	if len(l.Sessions) == 0 {
		return nil
	}
	best := 0
	rank := func(s Session) int {
		switch {
		case s.Attention != nil:
			return 0
		case s.Status == "busy":
			return 1
		case s.Status == "shell":
			return 2
		default:
			return 3
		}
	}
	for i := range l.Sessions {
		if rank(l.Sessions[i]) < rank(l.Sessions[best]) {
			best = i
		}
	}
	return &l.Sessions[best]
}

// NeedsAttention reports whether any session in the lane is blocked on a human.
func (l Lane) NeedsAttention() bool {
	for _, s := range l.Sessions {
		if s.Attention != nil {
			return true
		}
	}
	return false
}

// Status collapses the lane into one word for the dashboard's status column.
func (l Lane) Status() string {
	if l.NeedsAttention() {
		return "attention"
	}
	p := l.Primary()
	if p == nil {
		return "unattended"
	}
	return p.Status
}

// CountByPriority tallies open beads per priority, indexed P0..P4.
func (l Lane) CountByPriority() [5]int {
	var counts [5]int
	for _, b := range l.Beads {
		if !b.Open() {
			continue
		}
		if b.Priority >= 0 && b.Priority < len(counts) {
			counts[b.Priority]++
		}
	}
	return counts
}

// Yard is the full joined view for one repository.
type Yard struct {
	Root string `json:"root"`
	// Lanes are worktrees, ordered most-urgent first.
	Lanes []Lane `json:"lanes"`
	// Untagged are open beads carrying no branch metadata — the backlog, and
	// the pool the orchestrator assigns from.
	Untagged []Bead `json:"untagged"`
	// Orphans are live sessions inside the repo that sit in no worktree we
	// know about, so they are visible rather than silently dropped.
	Orphans []Session `json:"orphans"`
}

// Build assembles the joined view for the repository containing dir.
func Build(dir string, includeClosed bool) (*Yard, error) {
	root, err := RepoRoot(dir)
	if err != nil {
		return nil, err
	}
	worktrees, err := LoadWorktrees(dir)
	if err != nil {
		return nil, err
	}
	sessions, err := LoadSessions()
	if err != nil {
		return nil, err
	}
	beads, err := LoadBeads(dir, includeClosed)
	if err != nil {
		return nil, err
	}
	return join(root, worktrees, sessions, beads), nil
}

func join(root string, worktrees []Worktree, sessions []Session, beads []Bead) *Yard {
	y := &Yard{Root: root}

	for _, wt := range worktrees {
		if wt.Bare {
			continue // a bare worktree has no working copy to occupy
		}
		branch := wt.Branch
		if branch == "" {
			branch = "(detached) " + shortSHA(wt.Head)
		}
		y.Lanes = append(y.Lanes, Lane{Branch: branch, Worktree: wt})
	}

	// Index only once the slice has stopped growing; pointers taken during the
	// append loop above would dangle after a reallocation.
	byBranch := make(map[string]*Lane, len(y.Lanes))
	for i := range y.Lanes {
		byBranch[y.Lanes[i].Branch] = &y.Lanes[i]
	}

	// Sessions attach to the worktree that contains their cwd. Longest-prefix
	// wins: a session cd'd into api/ inside a worktree still belongs to that
	// worktree, and nested worktree paths resolve to the innermost one.
	for _, s := range sessions {
		var best *Lane
		bestLen := -1
		for i := range y.Lanes {
			p := y.Lanes[i].Worktree.Path
			if containsPath(p, s.CWD) && len(p) > bestLen {
				best, bestLen = &y.Lanes[i], len(p)
			}
		}
		switch {
		case best != nil:
			best.Sessions = append(best.Sessions, s)
		case containsPath(root, s.CWD):
			y.Orphans = append(y.Orphans, s)
		}
	}

	for _, b := range beads {
		branch := b.Branch()
		if branch == "" {
			if b.Open() {
				y.Untagged = append(y.Untagged, b)
			}
			continue
		}
		if lane, ok := byBranch[branch]; ok {
			lane.Beads = append(lane.Beads, b)
			continue
		}
		// Tagged onto a branch with no live worktree — the lane was closed out
		// but the bead never moved on. Surfaced as backlog so it is not lost.
		if b.Open() {
			y.Untagged = append(y.Untagged, b)
		}
	}

	sortLanes(y.Lanes)
	sortBeads(y.Untagged)
	for i := range y.Lanes {
		sortBeads(y.Lanes[i].Beads)
	}
	return y
}

// sortLanes puts the lanes that want a human first: attention, then working,
// then idle-with-work, then everything else. Within a rank, most recent first.
func sortLanes(lanes []Lane) {
	rank := func(l Lane) int {
		switch {
		case l.NeedsAttention():
			return 0
		case l.Status() == "busy":
			return 1
		case l.Status() == "shell":
			return 2
		case len(l.Sessions) > 0:
			return 3
		case len(l.Beads) > 0:
			return 4
		default:
			return 5
		}
	}
	sort.SliceStable(lanes, func(i, j int) bool {
		ri, rj := rank(lanes[i]), rank(lanes[j])
		if ri != rj {
			return ri < rj
		}
		pi, pj := lanes[i].Primary(), lanes[j].Primary()
		if pi != nil && pj != nil {
			return pi.StatusUpdatedAt > pj.StatusUpdatedAt
		}
		return lanes[i].Branch < lanes[j].Branch
	})
}

// sortBeads orders by priority, then by most recently updated.
func sortBeads(beads []Bead) {
	sort.SliceStable(beads, func(i, j int) bool {
		if beads[i].Priority != beads[j].Priority {
			return beads[i].Priority < beads[j].Priority
		}
		return beads[i].UpdatedAt > beads[j].UpdatedAt
	})
}

// containsPath reports whether child is dir itself or lies beneath it. It
// compares cleaned paths segment-wise so that "/a/b" does not swallow "/a/bc".
func containsPath(dir, child string) bool {
	if dir == "" || child == "" {
		return false
	}
	dir = filepath.Clean(dir)
	child = filepath.Clean(child)
	if dir == child {
		return true
	}
	return strings.HasPrefix(child, dir+string(filepath.Separator))
}

func shortSHA(sha string) string {
	if len(sha) > 8 {
		return sha[:8]
	}
	return sha
}
