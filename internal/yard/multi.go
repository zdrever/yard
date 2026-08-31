package yard

import (
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

// Multi is the joined view across several repositories: the shape --all-repos
// emits. A NEW OUTER SHAPE, deliberately: agents/yard.md documents lanes[],
// beads[], untagged[], orphans[] at the TOP LEVEL of --json and the
// orchestrator agent reads that contract, so Yard's own JSON must not change.
type Multi struct {
	Repos []*Yard `json:"repos"`
}

// MultiSnapshot is the slow-moving half of the join for several repositories:
// the discovered repo list, plus one Snapshot per repo root. It extends the
// existing Snapshot mechanism rather than adding a second cache.
type MultiSnapshot struct {
	Roots []string             `json:"roots"`
	Repos map[string]*Snapshot `json:"repos,omitempty"`
	// Failed is the set of repo roots whose tracker read failed on this load,
	// so a consumer can tell which repo the joined error came from rather
	// than treating every repo as suspect. A nil map reads as false for any
	// root, so a MultiSnapshot built without it — zero value, or an older
	// caller that never set it — behaves as "nothing failed".
	Failed map[string]bool `json:"failed,omitempty"`
	// Context is the per-session context-window occupancy gathered on this
	// slow tick, keyed by session id. LoadSessions takes it rather than
	// scanning for it, so the bounded-but-expensive transcript tail read is
	// paid once per slow tick instead of once per fast tick per session.
	Context map[string]*int `json:"context,omitempty"`
}

// For returns the snapshot for a repo root, or nil. Nil-receiver safe so a
// caller mid-first-paint (no snapshot loaded yet) can call ms.For(root)
// without a nil check of its own, the same way BuildFrom tolerates a nil
// Snapshot today.
func (ms *MultiSnapshot) For(root string) *Snapshot {
	if ms == nil {
		return nil
	}
	return ms.Repos[root]
}

// ContextTokens returns the occupancy figures this snapshot gathered, or nil.
// Nil-receiver safe for the same reason For is: a caller mid-first-paint has
// no snapshot yet, and a nil map simply yields no figures.
func (ms *MultiSnapshot) ContextTokens() map[string]*int {
	if ms == nil {
		return nil
	}
	return ms.Context
}

// prefixRepoErr labels a per-repo error with the repo's directory name, but
// only when there is more than one repo in play (decision 12's footer rule).
// A single-repo error must stay byte-identical to what Build's callers see
// today, since the single-repo TUI path now runs through these functions.
func prefixRepoErr(root string, multi bool, err error) error {
	if !multi {
		return err
	}
	return fmt.Errorf("%s: %w", filepath.Base(root), err)
}

// gitOnlySnapshot stands in for a repo whose tracker read failed. loadSnapshot
// reads beads first and returns before it ever reaches git, so joining against
// its nil result would blank every lane's GIT cell — which decision 6 reserves
// for "git could not be read", when git was never asked. It costs nothing
// extra: this is the one sweep per repo decision 12 allows, the very sweep
// loadSnapshot would have run itself had `bd` answered.
// PR state gets the same treatment for the same reason when withPRs is set:
// the join now reads PRs off the snapshot, so a repo with no `bd` database
// would otherwise silently lose its PR column — state GitHub can still answer
// for. withPRs mirrors loadSnapshot's gate: false keeps the one-shot paths
// from spawning `gh` even on a degraded repo.
func gitOnlySnapshot(root string, worktrees []Worktree, withPRs bool) *Snapshot {
	snap := &Snapshot{}
	if worktrees != nil {
		snap.Git = LoadGitStates(root, worktrees)
	}
	if withPRs {
		snap.PRs = LoadPullRequests(root)
	}
	return snap
}

// insideGitDir reports whether a resolved repo root lies within a .git
// directory. RepoRoot answers --git-common-dir and strips a trailing "/.git",
// but a submodule's common dir is <super>/.git/modules/<name>, which survives
// that strip and then behaves like a repository: `git worktree list` there
// succeeds and names the internal path. See DiscoverRepos for why grouping a
// session under it is never what the user meant.
func insideGitDir(root string) bool {
	return strings.Contains(filepath.ToSlash(root), "/.git/")
}

// DiscoverRepos resolves the set of repositories --all-repos shows (decision
// 10): the repo yard was started in, plus the repo behind every live
// session's cwd, deduped.
//
// A RepoRoot failure on dir is fatal — yard was started outside a repo, same
// as today. A RepoRoot failure on a session's cwd is not: the session may sit
// outside any repo, or in a directory that no longer exists, and one such
// session must not take down the whole multi-repo view.
//
// A session inside a git submodule resolves to <super>/.git/modules/<name>,
// which is a working repository as far as git is concerned but a path no user
// thinks of as one. Such a session contributes no repo at all: a group header
// naming a directory inside .git, carrying one phantom lane, is worse than the
// session going ungrouped. The startup repo is deliberately exempt — dropping
// it would leave --all-repos with nothing to show rather than with one repo
// fewer.
func DiscoverRepos(dir string, sessions []Session) ([]string, error) {
	start, err := RepoRoot(dir)
	if err != nil {
		return nil, err
	}

	roots := map[string]bool{start: true}

	// Dedup by cwd before resolving it: ten sessions sitting in worktrees of
	// one repo would otherwise cost ten RepoRoot calls a tick just to land on
	// the same answer. A distinct cwd still costs its own call — this only
	// removes the duplicate ones.
	seenCWD := make(map[string]bool, len(sessions))
	for _, s := range sessions {
		if s.CWD == "" || seenCWD[s.CWD] {
			continue
		}
		seenCWD[s.CWD] = true
		root, err := RepoRoot(s.CWD)
		if err != nil {
			continue // not a repo, or the directory is gone — never fatal
		}
		if insideGitDir(root) {
			continue // a submodule's internal common dir, not a repository
		}
		roots[root] = true
	}

	// Startup repo pinned first (the Terminal tab stays on it, decision 11),
	// the rest sorted for a deterministic render.
	others := make([]string, 0, len(roots))
	for r := range roots {
		if r != start {
			others = append(others, r)
		}
	}
	sort.Strings(others)
	return append([]string{start}, others...), nil
}

// BuildAll is the one-shot --all-repos build, for --plain and --json.
//
// Sessions load once, before the per-repo loop: the registry is global, join
// already scopes sessions to a repo by path containment, and LoadSessions
// runs pruneAttention, which must not fire once per repo on every tick.
//
// A failure in one repo degrades rather than fails the whole view (mirrors
// decision 6's git rule): a LoadWorktrees failure drops that repo entirely
// (no git state, no beads, nothing to join against), while a loadSnapshot
// failure still joins the repo, just with no beads. Both kinds of failure are
// collected and returned alongside whatever did join.
//
// PR state is opt-in (WithPullRequests), same as Build: by default no repo's
// loop iteration spawns `gh`.
func BuildAll(dir string, includeClosed bool, opts ...BuildOption) (*Multi, error) {
	cfg := resolveBuildConfig(opts)
	sessions, err := LoadSessions(nil)
	if err != nil {
		return nil, err
	}
	// One-shot: no slow tick to ride, and --json documents
	// sessions[].contextTokens, so the scan happens here instead.
	scanContextTokens(sessions)
	roots, err := DiscoverRepos(dir, sessions)
	if err != nil {
		return nil, err
	}
	multi := len(roots) > 1

	var yards []*Yard
	var errs []error
	for _, root := range roots {
		// roots came out of DiscoverRepos already canonical, so LoadWorktrees
		// directly — loadFast would re-run RepoRoot for nothing.
		worktrees, err := LoadWorktrees(root)
		if err != nil {
			errs = append(errs, prefixRepoErr(root, multi, err))
			continue
		}
		snap, err := loadSnapshot(root, includeClosed, worktrees, cfg.withPRs)
		if err != nil {
			errs = append(errs, prefixRepoErr(root, multi, err))
			// Join anyway so a `bd`-less repo still shows its lanes, with
			// zero beads but its git state intact — under --all-repos that
			// is the ordinary case, and ahead/behind/dirty is most of the
			// reason to look at another repo's lanes at all.
			snap = gitOnlySnapshot(root, worktrees, cfg.withPRs)
		}
		yards = append(yards, join(root, worktrees, sessions, snap))
	}

	if len(yards) == 0 {
		return nil, errors.Join(errs...)
	}
	return &Multi{Repos: yards}, errors.Join(errs...)
}

// LoadMultiSnapshot gathers the slow-tick sources. allRepos false means the
// startup repo only, which is what the single-repo TUI uses.
//
// This feeds the TUI, so every repo's snapshot always fetches PR state
// (loadSnapshot's withPRs is always true here) — the TUI pays that cost once
// per slow tick regardless of repo count, unlike the opt-in one-shot paths.
//
// Both branches call LoadSessions. That was once forbidden here — the
// single-repo slow tick had never paid for a registry read (and the
// pruneAttention it triggers), and the multi-repo code was not to add one.
// Reversed 2026-08-28 by user decision: the slow tick now pays for that read
// because the transcript scan rides it. The original objection priced in a
// per-fast-tick 8MB-bounded scan that no longer lives in LoadSessions at all,
// so the trade it was weighing no longer exists.
func LoadMultiSnapshot(dir string, includeClosed, allRepos bool) (*MultiSnapshot, error) {
	sessions, err := LoadSessions(nil)
	if err != nil {
		return nil, err
	}

	var roots []string
	if allRepos {
		roots, err = DiscoverRepos(dir, sessions)
		if err != nil {
			return nil, err
		}
	} else {
		root, rerr := RepoRoot(dir)
		if rerr != nil {
			return nil, rerr
		}
		roots = []string{root}
	}
	multi := len(roots) > 1

	ms := &MultiSnapshot{
		Roots:   roots,
		Repos:   make(map[string]*Snapshot, len(roots)),
		Context: contextMap(sessions),
	}
	var errs []error
	for _, root := range roots {
		// A LoadWorktrees failure here means no git state, per decision 6 —
		// not a reason to skip the repo's beads too, so pass nil worktrees on
		// to loadSnapshot exactly as LoadSnapshot already does for one repo.
		worktrees, err := LoadWorktrees(root)
		if err != nil {
			worktrees = nil
		}
		snap, err := loadSnapshot(root, includeClosed, worktrees, true)
		if err != nil {
			errs = append(errs, prefixRepoErr(root, multi, err))
			// The repo still gets an entry, carrying git state and no beads:
			// dropping it entirely would leave every lane's GIT cell blank,
			// which decision 6 reserves for a git failure. The error is still
			// collected, so the footer says the tracker read failed.
			snap = gitOnlySnapshot(root, worktrees, true)
			// Record which root failed, so a consumer's recovery loop can
			// restore beads only for this repo instead of every repo whose
			// fresh read happens to be empty.
			if ms.Failed == nil {
				ms.Failed = make(map[string]bool, len(roots))
			}
			ms.Failed[root] = true
		}
		ms.Repos[root] = snap
	}
	return ms, errors.Join(errs...)
}

// BuildAllFrom joins the cheap sources against an already-loaded snapshot.
//
// A nil snapshot, or one with no roots yet, falls back to the startup repo
// alone — mirroring how BuildFrom(dir, nil) paints before the first snapshot
// has loaded. dir may be a linked worktree path in that case, so it is
// resolved through RepoRoot rather than used raw.
func BuildAllFrom(dir string, snap *MultiSnapshot) (*Multi, error) {
	var roots []string
	if snap != nil && len(snap.Roots) > 0 {
		roots = snap.Roots
	} else {
		root, err := RepoRoot(dir)
		if err != nil {
			return nil, err
		}
		roots = []string{root}
	}
	multi := len(roots) > 1

	// Sessions load once, up front — same reasoning as BuildAll: the registry
	// is global and join scopes sessions to a repo on its own. Occupancy comes
	// off the snapshot rather than being scanned here; snap may be nil on the
	// first paint, which is why the accessor is nil-receiver safe.
	sessions, err := LoadSessions(snap.ContextTokens())
	if err != nil {
		return nil, err
	}

	var yards []*Yard
	var errs []error
	for _, root := range roots {
		worktrees, err := LoadWorktrees(root)
		if err != nil {
			errs = append(errs, prefixRepoErr(root, multi, err))
			continue
		}
		yards = append(yards, join(root, worktrees, sessions, snap.For(root)))
	}

	if len(yards) == 0 {
		return nil, errors.Join(errs...)
	}
	return &Multi{Repos: yards}, errors.Join(errs...)
}
