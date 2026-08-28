package yard

import (
	"context"
	"encoding/json"
	"os/exec"
	"sync"
	"time"
)

// prFetchTimeout bounds how long a single `gh pr list` invocation may run.
// A stalled gh process (e.g. hung on an interactive auth prompt) must not be
// allowed to hang a dashboard refresh indefinitely.
const prFetchTimeout = 10 * time.Second

// prCacheTTL bounds how often gh is actually invoked. yard-gcm.3 carries its
// own cache rather than waiting on a shared refresh cadence (that lands
// later, in a different epic, and can absorb this one).
const prCacheTTL = 60 * time.Second

// prNow is time.Now, swappable in tests so the TTL can be exercised without a
// real 60-second sleep.
var prNow = time.Now

// PR is the pull request state joined onto a lane, from `gh pr list`.
type PR struct {
	Number         int    `json:"number"`
	State          string `json:"state"`
	IsDraft        bool   `json:"isDraft"`
	ReviewDecision string `json:"reviewDecision"`
	// ChecksState is yard's own summary of statusCheckRollup, collapsed to
	// one of "failure", "pending", "success", or "" for an empty rollup.
	ChecksState string `json:"checksState"`
}

// rawPR mirrors one entry of `gh pr list --json ...` output, including the
// headRefName used to join onto a lane and the raw check rollup used to
// derive ChecksState.
type rawPR struct {
	Number            int             `json:"number"`
	State             string          `json:"state"`
	IsDraft           bool            `json:"isDraft"`
	ReviewDecision    string          `json:"reviewDecision"`
	HeadRefName       string          `json:"headRefName"`
	StatusCheckRollup []rawCheckEntry `json:"statusCheckRollup"`
}

// rawCheckEntry covers both shapes gh's statusCheckRollup can hold: a modern
// GitHub Actions CheckRun (status + conclusion) or an older commit-status
// StatusContext (state only). Unused fields simply decode to "".
type rawCheckEntry struct {
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	State      string `json:"state"`
}

var prCacheMu sync.Mutex
var prCache = map[string]prCacheEntry{}

type prCacheEntry struct {
	prs map[string]PR
	at  time.Time
}

// LoadPullRequests returns the PRs for the repository at dir, keyed by
// headRefName. Any failure — gh missing, unauthenticated, no remote,
// non-zero exit, timeout, or malformed output — degrades to an empty,
// non-nil map. It never returns an error and never panics: PR state is
// decoration, not something a refresh may block or fail over.
//
// Results are cached per dir for prCacheTTL; a cache hit does not spawn gh.
func LoadPullRequests(dir string) map[string]PR {
	prCacheMu.Lock()
	if entry, ok := prCache[dir]; ok && prNow().Sub(entry.at) < prCacheTTL {
		prCacheMu.Unlock()
		return entry.prs
	}
	prCacheMu.Unlock()

	prs := fetchPullRequests(dir)

	prCacheMu.Lock()
	prCache[dir] = prCacheEntry{prs: prs, at: prNow()}
	prCacheMu.Unlock()

	return prs
}

// fetchPullRequests runs gh pr list and parses its output, degrading to an
// empty map on any failure. It never writes to stdout or stderr itself, and
// leaves the child's stderr unconnected so a gh failure stays silent.
func fetchPullRequests(dir string) map[string]PR {
	ctx, cancel := context.WithTimeout(context.Background(), prFetchTimeout)
	defer cancel()

	// --state all: gh pr list defaults to open PRs only, which makes a merged
	// or closed PR indistinguishable from a branch that never opened one —
	// exactly the answer this join exists to give correctly.
	// --limit 500: --state all makes the result set unbounded by default (gh
	// caps at 30 otherwise), and gh pr list --state all returns newest-created
	// first with no state-aware sort available, so a numeric cap can crowd an
	// old still-open PR out of the fetched set entirely. 500 is a heuristic
	// raise, not a guarantee — an extremely active repo could still crowd out
	// an old open PR, just at a much higher bar than before. Going higher
	// trades against prFetchTimeout: gh paginates internally to fill a large
	// --limit within this one process, and too large a value risks not
	// finishing within the timeout, which degrades to no PR state for the
	// whole repo — worse than dropping a single stale PR. 500 is a middle
	// ground, not derived from a formula.
	cmd := exec.CommandContext(ctx, "gh", "pr", "list", "--state", "all", "--limit", "500", "--json",
		"number,state,isDraft,reviewDecision,statusCheckRollup,headRefName")
	cmd.Dir = dir

	out, err := cmd.Output()
	if err != nil {
		return map[string]PR{}
	}
	return parsePRList(out)
}

// parsePRList decodes `gh pr list --json ...` output into a map keyed by
// headRefName. Malformed input degrades to an empty, non-nil map rather than
// an error — this is the pure half of LoadPullRequests, unit-testable on
// fixture bytes with no process involved.
func parsePRList(data []byte) map[string]PR {
	var raw []rawPR
	if err := json.Unmarshal(data, &raw); err != nil {
		return map[string]PR{}
	}

	out := make(map[string]PR, len(raw))
	for _, r := range raw {
		if r.HeadRefName == "" {
			continue
		}
		candidate := PR{
			Number:         r.Number,
			State:          r.State,
			IsDraft:        r.IsDraft,
			ReviewDecision: r.ReviewDecision,
			ChecksState:    summarizeChecks(r.StatusCheckRollup),
		}
		if existing, ok := out[r.HeadRefName]; ok && !prOutranks(candidate, existing) {
			continue
		}
		out[r.HeadRefName] = candidate
	}
	return out
}

// prStateRank orders PR states for precedence when a branch name matches more
// than one PR (a reused branch: an old merged/closed PR and a newer open
// one). Higher ranks win. OPEN (draft included — a draft is still live) beats
// MERGED beats CLOSED beats anything unrecognized, so a live PR is never
// shadowed by a stale one.
func prStateRank(state string) int {
	switch state {
	case "OPEN":
		return 2
	case "MERGED":
		return 1
	case "CLOSED":
		return 0
	default:
		return -1
	}
}

// prOutranks reports whether candidate should replace existing when both
// match the same headRefName. State precedence decides first (OPEN beats
// MERGED beats CLOSED); within the same state the higher PR number wins, as
// the more recently opened PR.
func prOutranks(candidate, existing PR) bool {
	cr, er := prStateRank(candidate.State), prStateRank(existing.State)
	if cr != er {
		return cr > er
	}
	return candidate.Number > existing.Number
}

// summarizeChecks collapses a heterogeneous statusCheckRollup into one of
// "failure", "pending", "success", or "" for an empty rollup. Failure beats
// pending beats success: one red check makes the whole PR red, and one
// still-running check keeps it yellow even if everything else is green.
func summarizeChecks(checks []rawCheckEntry) string {
	if len(checks) == 0 {
		return ""
	}

	sawFailure := false
	sawPending := false
	sawSuccess := false

	for _, c := range checks {
		switch {
		case c.State != "": // older commit-status StatusContext
			switch c.State {
			case "SUCCESS":
				sawSuccess = true
			case "FAILURE", "ERROR":
				sawFailure = true
			case "PENDING":
				sawPending = true
			default: // e.g. EXPECTED, REQUESTED: unrecognized, treat as pending, never success
				sawPending = true
			}
		case c.Status != "": // modern GitHub Actions CheckRun
			switch c.Status {
			case "IN_PROGRESS", "QUEUED":
				sawPending = true
			case "COMPLETED":
				switch c.Conclusion {
				case "SUCCESS", "SKIPPED", "NEUTRAL":
					sawSuccess = true
				case "FAILURE", "CANCELLED", "TIMED_OUT", "ACTION_REQUIRED", "STALE":
					sawFailure = true
				default: // e.g. STARTUP_FAILURE: unrecognized, treat as pending, never success
					sawPending = true
				}
			}
		default: // neither shape recognized; not believed reachable given rawCheckEntry's
			// three string fields, but a silent no-op here is the same false-green risk
			// as the two arms above, so it gets the same non-green treatment.
			sawPending = true
		}
	}

	switch {
	case sawFailure:
		return "failure"
	case sawPending:
		return "pending"
	case sawSuccess:
		return "success"
	default:
		return ""
	}
}
