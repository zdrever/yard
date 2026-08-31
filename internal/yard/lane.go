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
	PR       *PR       `json:"pr,omitempty"`
	Git      *GitState `json:"git,omitempty"`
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

// Snapshot is the slow-moving half of the join: the sources that cost a
// subprocess and rarely change between ticks. The TUI reloads it on its own,
// slower cadence and re-joins the cheap sources against the copy it already
// holds, so a tracker with hundreds of beads is not re-read every few seconds.
// Slow per-repo state that later joins onto lanes belongs in here too.
type Snapshot struct {
	Beads []Bead              `json:"beads"`
	Git   map[string]GitState `json:"git,omitempty"`
	// PRs is the repo's pull request state keyed by headRefName. It is
	// loaded on the slow tick with the rest of the snapshot precisely so the
	// fast-tick join never spawns `gh`: a network round trip is the slowest
	// thing yard does, and it changes no faster than beads do.
	PRs map[string]PR `json:"prs,omitempty"`
}

// BuildOption configures the one-shot Build and BuildAll entry points. The
// zero value fetches no PR state — see WithPullRequests. Kept as a variadic
// option rather than a new parameter so every existing call site keeps
// compiling untouched (decision 3 pins Build's positional signature).
type BuildOption func(*buildConfig)

type buildConfig struct {
	withPRs bool
}

// WithPullRequests opts a one-shot Build or BuildAll call into fetching PR
// state from `gh`. Without it, neither spawns `gh` at all: the network round
// trip a one-shot invocation can never amortise (the TTL cache lived at
// process lifetime, see pr.go) is now paid only when asked for. LoadSnapshot
// and LoadMultiSnapshot — the TUI's slow tick — always fetch PR state and
// take no option, because they ride one cadence for the life of the process.
func WithPullRequests() BuildOption {
	return func(c *buildConfig) { c.withPRs = true }
}

func resolveBuildConfig(opts []BuildOption) buildConfig {
	var c buildConfig
	for _, opt := range opts {
		opt(&c)
	}
	return c
}

// Build assembles the joined view for the repository containing dir.
//
// Its signature is pinned (decision 3), but not its work: it loads the same
// slow snapshot LoadSnapshot does — one bd list, one git sweep per repo
// (decision 12) — so --plain and --json carry git state for free. It reuses
// the worktrees loadFast already read rather than asking `git worktree list`
// a second time.
//
// PR state is opt-in (WithPullRequests): by default Build never spawns `gh`,
// so the agent-facing --json surface stays fast and offline.
func Build(dir string, includeClosed bool, opts ...BuildOption) (*Yard, error) {
	cfg := resolveBuildConfig(opts)
	root, worktrees, sessions, err := loadFast(dir, nil)
	if err != nil {
		return nil, err
	}
	snap, err := loadSnapshot(dir, includeClosed, worktrees, cfg.withPRs)
	if err != nil {
		return nil, err
	}
	// The one-shot paths scan transcripts inline: they have no slow tick to
	// ride, and agents/yard.md documents sessions[].contextTokens, so --json
	// must still carry a figure.
	scanContextTokens(sessions)
	return join(root, worktrees, sessions, snap), nil
}

// LoadSnapshot gathers the expensive, slow-tick sources for the repository
// containing dir: the tracker, then per-lane git state. Beads load first —
// a tracker failure fails the snapshot outright — but a worktree listing
// failure must not: it just yields no git state, per decision 6.
//
// This feeds the TUI's slow tick, so it always fetches PR state — the TUI
// pays that cost once per slow tick, never per fast tick, and must not
// regress just because the one-shot paths went opt-in.
func LoadSnapshot(dir string, includeClosed bool) (*Snapshot, error) {
	worktrees, err := LoadWorktrees(dir)
	if err != nil {
		worktrees = nil // decision 6: a git failure never fails the snapshot
	}
	return loadSnapshot(dir, includeClosed, worktrees, true)
}

// loadSnapshot is the shared body of LoadSnapshot: it takes worktrees the
// caller already resolved so a Build call does not spawn `git worktree list`
// twice in a row. withPRs gates the one `gh` spawn per repo: false for the
// one-shot paths by default, true for anything feeding the TUI.
func loadSnapshot(dir string, includeClosed bool, worktrees []Worktree, withPRs bool) (*Snapshot, error) {
	beads, err := LoadBeads(dir, includeClosed)
	if err != nil {
		return nil, err
	}
	snap := &Snapshot{Beads: beads}
	if worktrees != nil {
		snap.Git = LoadGitStates(dir, worktrees)
	}
	if withPRs {
		// Last, and deliberately: LoadBeads returning early on a tracker
		// failure must not have already paid for a gh spawn.
		snap.PRs = LoadPullRequests(dir)
	}
	return snap, nil
}

// BuildFrom assembles the joined view from the cheap sources plus a snapshot
// that was loaded earlier. A nil snapshot joins against no beads and no git
// state, which is what the first paint does while the first tracker read is
// still in flight.
func BuildFrom(dir string, snap *Snapshot) (*Yard, error) {
	root, worktrees, sessions, err := loadFast(dir, nil)
	if err != nil {
		return nil, err
	}
	return join(root, worktrees, sessions, snap), nil
}

// loadFast gathers the sources cheap enough to re-read every fast tick:
// registry files, attention signals, and `git worktree list`. No subprocess
// here costs more than a git plumbing call, and no file read here is
// unbounded — the transcript scan behind contextTokens is slow-tick work and
// no longer happens inside LoadSessions, so it is handed in instead. Nil is
// the honest answer on the paths that have no snapshot yet.
func loadFast(dir string, contextTokens map[string]*int) (root string, worktrees []Worktree, sessions []Session, err error) {
	root, err = RepoRoot(dir)
	if err != nil {
		return "", nil, nil, err
	}
	worktrees, err = LoadWorktrees(dir)
	if err != nil {
		return "", nil, nil, err
	}
	sessions, err = LoadSessions(contextTokens)
	if err != nil {
		return "", nil, nil, err
	}
	return root, worktrees, sessions, nil
}

// join assembles the joined view, taking PR state from the snapshot the slow
// tick already loaded. A nil snapshot — or one loaded before PRs were
// gathered — simply joins no PRs, the same way it joins no beads.
func join(root string, worktrees []Worktree, sessions []Session, snap *Snapshot) *Yard {
	var prs map[string]PR
	if snap != nil {
		prs = snap.PRs
	}
	return joinWith(root, worktrees, sessions, snap, prs)
}

// joinWith is join with the PR set supplied, so the join itself can be
// tested without shelling out to gh.
func joinWith(root string, worktrees []Worktree, sessions []Session, snap *Snapshot, prs map[string]PR) *Yard {
	y := &Yard{Root: root}

	var beads []Bead
	var git map[string]GitState
	if snap != nil {
		beads = snap.Beads
		git = snap.Git
	}

	for _, wt := range worktrees {
		if wt.Bare {
			continue // a bare worktree has no working copy to occupy
		}
		branch := wt.Branch
		if branch == "" {
			branch = "(detached) " + shortSHA(wt.Head)
		}
		lane := Lane{Branch: branch, Worktree: wt}
		if state, ok := git[wt.Path]; ok {
			lane.Git = &state
		}
		y.Lanes = append(y.Lanes, lane)
	}

	// Index only once the slice has stopped growing; pointers taken during the
	// append loop above would dangle after a reallocation.
	byBranch := make(map[string]*Lane, len(y.Lanes))
	for i := range y.Lanes {
		byBranch[y.Lanes[i].Branch] = &y.Lanes[i]
	}

	for branch, pr := range prs {
		if lane, ok := byBranch[branch]; ok {
			pr := pr
			lane.PR = &pr
		}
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
	sortOrphans(y.Orphans)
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

// sortOrphans orders orphan sessions attention-first, mirroring sortLanes'
// rank precedence — attention, then busy, then shell, then everything else —
// so a session buried in a long orphan block still surfaces near the top
// when it needs a human, matching the header's attention badge. Within a
// rank, most recently updated first; Name breaks a tie deterministically so
// the block does not reorder between ticks when two sessions share a
// StatusUpdatedAt (LoadSessions' own sort is not stable).
func sortOrphans(sessions []Session) {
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
	sort.SliceStable(sessions, func(i, j int) bool {
		ri, rj := rank(sessions[i]), rank(sessions[j])
		if ri != rj {
			return ri < rj
		}
		if sessions[i].StatusUpdatedAt != sessions[j].StatusUpdatedAt {
			return sessions[i].StatusUpdatedAt > sessions[j].StatusUpdatedAt
		}
		return sessions[i].Name < sessions[j].Name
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
