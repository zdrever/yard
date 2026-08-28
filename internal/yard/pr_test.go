package yard

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestParsePRListJoinsByHeadRefName(t *testing.T) {
	const data = `[
		{"number": 7, "state": "OPEN", "isDraft": false, "reviewDecision": "APPROVED", "headRefName": "feat/a", "statusCheckRollup": []},
		{"number": 8, "state": "OPEN", "isDraft": true, "reviewDecision": "", "headRefName": "feat/b", "statusCheckRollup": []}
	]`

	got := parsePRList([]byte(data))
	if len(got) != 2 {
		t.Fatalf("got %d PRs, want 2", len(got))
	}
	pr, ok := got["feat/a"]
	if !ok {
		t.Fatalf("missing feat/a, got %+v", got)
	}
	if pr.Number != 7 || pr.State != "OPEN" || pr.IsDraft || pr.ReviewDecision != "APPROVED" {
		t.Errorf("feat/a PR = %+v, want number 7, state OPEN, not draft, approved", pr)
	}
	if b := got["feat/b"]; b.Number != 8 || !b.IsDraft {
		t.Errorf("feat/b PR = %+v, want number 8, draft", b)
	}
}

func TestParsePRListReturnsMergedPR(t *testing.T) {
	const data = `[{"number": 5, "state": "MERGED", "headRefName": "feat/done", "statusCheckRollup": []}]`

	got := parsePRList([]byte(data))
	pr, ok := got["feat/done"]
	if !ok {
		t.Fatalf("MERGED PR was dropped, got %+v", got)
	}
	if pr.State != "MERGED" {
		t.Errorf("State = %q, want MERGED", pr.State)
	}
}

func TestParsePRListOpenBeatsMergedRegardlessOfOrder(t *testing.T) {
	mergedFirst := `[
		{"number": 1, "state": "MERGED", "headRefName": "feat/reused", "statusCheckRollup": []},
		{"number": 2, "state": "OPEN", "headRefName": "feat/reused", "statusCheckRollup": []}
	]`
	openFirst := `[
		{"number": 2, "state": "OPEN", "headRefName": "feat/reused", "statusCheckRollup": []},
		{"number": 1, "state": "MERGED", "headRefName": "feat/reused", "statusCheckRollup": []}
	]`

	for name, data := range map[string]string{"merged-first": mergedFirst, "open-first": openFirst} {
		t.Run(name, func(t *testing.T) {
			got := parsePRList([]byte(data))
			pr, ok := got["feat/reused"]
			if !ok || pr.State != "OPEN" || pr.Number != 2 {
				t.Errorf("got %+v, want the OPEN PR (number 2) to win", pr)
			}
		})
	}
}

func TestParsePRListHigherNumberWinsWithinSameState(t *testing.T) {
	const data = `[
		{"number": 10, "state": "CLOSED", "headRefName": "feat/reused", "statusCheckRollup": []},
		{"number": 3, "state": "CLOSED", "headRefName": "feat/reused", "statusCheckRollup": []}
	]`

	got := parsePRList([]byte(data))
	if pr := got["feat/reused"]; pr.Number != 10 {
		t.Errorf("got PR number %d, want the higher number (10) to win", pr.Number)
	}
}

func TestParsePRListDraftOpenBeatsMerged(t *testing.T) {
	const data = `[
		{"number": 1, "state": "MERGED", "headRefName": "feat/reused", "statusCheckRollup": []},
		{"number": 2, "state": "OPEN", "isDraft": true, "headRefName": "feat/reused", "statusCheckRollup": []}
	]`

	got := parsePRList([]byte(data))
	pr := got["feat/reused"]
	if pr.State != "OPEN" || !pr.IsDraft {
		t.Errorf("got %+v, want the draft OPEN PR to win over MERGED", pr)
	}
}

func TestParsePRListChecksStateFailure(t *testing.T) {
	const data = `[{
		"number": 1, "headRefName": "feat/a",
		"statusCheckRollup": [
			{"__typename": "CheckRun", "status": "COMPLETED", "conclusion": "SUCCESS"},
			{"__typename": "CheckRun", "status": "COMPLETED", "conclusion": "FAILURE"}
		]
	}]`
	got := parsePRList([]byte(data))
	if pr := got["feat/a"]; pr.ChecksState != "failure" {
		t.Errorf("ChecksState = %q, want failure", pr.ChecksState)
	}
}

func TestParsePRListChecksStatePending(t *testing.T) {
	const data = `[{
		"number": 1, "headRefName": "feat/a",
		"statusCheckRollup": [
			{"__typename": "CheckRun", "status": "COMPLETED", "conclusion": "SUCCESS"},
			{"__typename": "CheckRun", "status": "IN_PROGRESS", "conclusion": ""},
			{"__typename": "CheckRun", "status": "QUEUED", "conclusion": ""}
		]
	}]`
	got := parsePRList([]byte(data))
	if pr := got["feat/a"]; pr.ChecksState != "pending" {
		t.Errorf("ChecksState = %q, want pending", pr.ChecksState)
	}
}

func TestParsePRListChecksStateSuccess(t *testing.T) {
	const data = `[{
		"number": 1, "headRefName": "feat/a",
		"statusCheckRollup": [
			{"__typename": "CheckRun", "status": "COMPLETED", "conclusion": "SUCCESS"},
			{"__typename": "CheckRun", "status": "COMPLETED", "conclusion": "SKIPPED"},
			{"__typename": "CheckRun", "status": "COMPLETED", "conclusion": "NEUTRAL"},
			{"__typename": "StatusContext", "state": "SUCCESS"}
		]
	}]`
	got := parsePRList([]byte(data))
	if pr := got["feat/a"]; pr.ChecksState != "success" {
		t.Errorf("ChecksState = %q, want success", pr.ChecksState)
	}
}

func TestParsePRListChecksStateUnhandledStateValue(t *testing.T) {
	for _, state := range []string{"EXPECTED", "REQUESTED"} {
		t.Run(state, func(t *testing.T) {
			data := `[{
				"number": 1, "headRefName": "feat/a",
				"statusCheckRollup": [
					{"__typename": "StatusContext", "state": "` + state + `"},
					{"__typename": "CheckRun", "status": "COMPLETED", "conclusion": "SUCCESS"}
				]
			}]`
			got := parsePRList([]byte(data))
			if pr := got["feat/a"]; pr.ChecksState != "pending" {
				t.Errorf("ChecksState = %q, want pending (unhandled state %q must not collapse to success)", pr.ChecksState, state)
			}
		})
	}
}

func TestParsePRListChecksStateStartupFailureReproduction(t *testing.T) {
	// The bug's own exact reproduction: an unhandled conclusion (STARTUP_FAILURE)
	// mixed with a SUCCESS entry must never summarize to "success" — GitHub is
	// blocking the merge on that startup failure.
	const data = `[{
		"number": 1, "headRefName": "feat/a",
		"statusCheckRollup": [
			{"__typename": "CheckRun", "status": "COMPLETED", "conclusion": "STARTUP_FAILURE"},
			{"__typename": "CheckRun", "status": "COMPLETED", "conclusion": "SUCCESS"}
		]
	}]`
	got := parsePRList([]byte(data))
	if pr := got["feat/a"]; pr.ChecksState != "pending" {
		t.Errorf("ChecksState = %q, want pending, not success", pr.ChecksState)
	}
}

func TestParsePRListChecksStateUnhandledConclusionAlone(t *testing.T) {
	const data = `[{
		"number": 1, "headRefName": "feat/a",
		"statusCheckRollup": [
			{"__typename": "CheckRun", "status": "COMPLETED", "conclusion": "STARTUP_FAILURE"}
		]
	}]`
	got := parsePRList([]byte(data))
	if pr := got["feat/a"]; pr.ChecksState != "pending" {
		t.Errorf("ChecksState = %q, want pending", pr.ChecksState)
	}
}

func TestParsePRListChecksStateUnhandledStateAlone(t *testing.T) {
	const data = `[{
		"number": 1, "headRefName": "feat/a",
		"statusCheckRollup": [
			{"__typename": "StatusContext", "state": "EXPECTED"}
		]
	}]`
	got := parsePRList([]byte(data))
	if pr := got["feat/a"]; pr.ChecksState != "pending" {
		t.Errorf("ChecksState = %q, want pending", pr.ChecksState)
	}
}

func TestParsePRListChecksStateEmpty(t *testing.T) {
	const data = `[{"number": 1, "headRefName": "feat/a", "statusCheckRollup": []}]`
	got := parsePRList([]byte(data))
	if pr := got["feat/a"]; pr.ChecksState != "" {
		t.Errorf("ChecksState = %q, want empty", pr.ChecksState)
	}
}

func TestParsePRListMalformedDegradesToEmptyMap(t *testing.T) {
	got := parsePRList([]byte("not json"))
	if got == nil {
		t.Fatal("parsePRList should never return a nil map")
	}
	if len(got) != 0 {
		t.Errorf("got %d PRs from malformed input, want 0", len(got))
	}
}

// writeFakeGH writes an executable shell script named "gh" into dir and
// returns dir, ready to be prepended onto PATH.
func writeFakeGH(t *testing.T, script string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "gh")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatalf("write fake gh: %v", err)
	}
	return dir
}

func TestLoadPullRequestsGHMissingFromPATH(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake-gh scripts are POSIX shell")
	}
	emptyDir := t.TempDir()
	t.Setenv("PATH", emptyDir)

	got := LoadPullRequests(t.TempDir())
	if got == nil {
		t.Fatal("LoadPullRequests should never return a nil map")
	}
	if len(got) != 0 {
		t.Errorf("got %d PRs with no gh on PATH, want 0", len(got))
	}
}

func TestLoadPullRequestsGHFails(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake-gh scripts are POSIX shell")
	}
	ghDir := writeFakeGH(t, "exit 1")
	t.Setenv("PATH", ghDir)

	got := LoadPullRequests(t.TempDir())
	if got == nil {
		t.Fatal("LoadPullRequests should never return a nil map")
	}
	if len(got) != 0 {
		t.Errorf("got %d PRs from a failing gh, want 0", len(got))
	}
}

func TestLoadPullRequestsSuccess(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake-gh scripts are POSIX shell")
	}
	const canned = `[{"number": 3, "state": "OPEN", "isDraft": false, "reviewDecision": "APPROVED", "headRefName": "feat/x", "statusCheckRollup": []}]`
	ghDir := writeFakeGH(t, `echo '`+canned+`'`)
	t.Setenv("PATH", ghDir)

	got := LoadPullRequests(t.TempDir())
	pr, ok := got["feat/x"]
	if !ok || pr.Number != 3 || pr.ReviewDecision != "APPROVED" {
		t.Errorf("got %+v, want feat/x -> PR 3 approved", got)
	}
}

func TestLoadPullRequestsInvokesGHWithLimit500(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake-gh scripts are POSIX shell")
	}
	argsFile := filepath.Join(t.TempDir(), "args")
	t.Setenv("GH_ARGS_FILE", argsFile)
	ghDir := writeFakeGH(t, `echo "$@" > "$GH_ARGS_FILE"; echo '[]'`)
	t.Setenv("PATH", ghDir)

	LoadPullRequests(t.TempDir())

	data, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("read args file: %v", err)
	}
	args := string(data)
	if !strings.Contains(args, "--state all") {
		t.Errorf("gh invoked without --state all, got args: %q", args)
	}
	if !strings.Contains(args, "--limit 500") {
		t.Errorf("gh invoked without --limit 500, got args: %q", args)
	}
}

func TestLoadPullRequestsCachesWithinTTL(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake-gh scripts are POSIX shell")
	}
	counter := filepath.Join(t.TempDir(), "counter")
	t.Setenv("GH_COUNTER_FILE", counter)
	ghDir := writeFakeGH(t, `echo x >> "$GH_COUNTER_FILE"; echo '[]'`)
	t.Setenv("PATH", ghDir)

	dir := t.TempDir() // distinct dir so this test's cache entry can't collide with another's
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	prNow = func() time.Time { return base }
	defer func() { prNow = time.Now }()

	LoadPullRequests(dir)
	prNow = func() time.Time { return base.Add(1 * time.Second) } // well under the 60s TTL
	LoadPullRequests(dir)

	count := countLines(t, counter)
	if count != 1 {
		t.Fatalf("gh invoked %d times within TTL, want 1", count)
	}

	prNow = func() time.Time { return base.Add(61 * time.Second) } // past the 60s TTL
	LoadPullRequests(dir)

	count = countLines(t, counter)
	if count != 2 {
		t.Fatalf("gh invoked %d times after TTL expiry, want 2", count)
	}
}

func countLines(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return 0
		}
		t.Fatalf("read counter file: %v", err)
	}
	n := 0
	for _, b := range data {
		if b == '\n' {
			n++
		}
	}
	return n
}
