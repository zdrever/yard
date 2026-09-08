package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/mattn/go-runewidth"

	"github.com/zachdrever/yard/internal/ui"
	"github.com/zachdrever/yard/internal/yard"
)

// sessionCol is the display column at which the SESSION cell begins, for
// every line printPlain emits. It is computed from the same constants
// printPlain lays rows out with, rather than hardcoded, so this test tracks
// internal/ui's shared widths instead of pinning a number that would go
// stale the moment those constants change.
const sessionCol = ui.LaneStatusW + len(ui.LaneGap) + ui.LanePlainBranchW + len(ui.LaneGap) + ui.LaneGitW + len(ui.LaneGap)

// testYard builds a small *yard.Yard covering the cases that used to break
// --plain's column alignment: a normal lane with a git-ahead/behind cell, the
// default branch's own lane (whose GIT cell is a bare em dash), and a lane
// with no git state and no session at all.
func testYard() *yard.Yard {
	return &yard.Yard{
		Root: "/repo",
		Lanes: []yard.Lane{
			{
				Branch:   "feat/widget",
				Sessions: []yard.Session{{Name: "widget-session", Status: "busy"}},
				Beads:    []yard.Bead{{ID: "a.1", Priority: 1, Status: "open"}},
				Git:      &yard.GitState{Base: "main", Ahead: 3, Behind: 1, Dirty: true},
			},
			{
				Branch: "main",
				Git:    &yard.GitState{Base: "main", IsBase: true},
			},
			{
				Branch: "chore/cleanup",
				Git:    nil,
			},
		},
	}
}

// column checks that line's SESSION cell begins exactly at sessionCol display
// columns in, and that the text right after it starts with wantSession. It
// is the alignment assertion this test is built around: printPlain used to
// pad with %-Ns, which counts runes rather than columns, so a wide rune in
// an earlier cell could shear every column after it without any substring
// assertion ever catching it.
func column(t *testing.T, line, wantSession string) {
	t.Helper()
	prefix := runewidth.Truncate(line, sessionCol, "")
	if w := runewidth.StringWidth(prefix); w != sessionCol {
		t.Fatalf("line %q: prefix width = %d, want %d", line, w, sessionCol)
	}
	rest := line[len(prefix):]
	if !strings.HasPrefix(rest, wantSession) {
		t.Fatalf("line %q: session cell = %q, want prefix %q", line, rest, wantSession)
	}
}

func TestPrintPlainAlignsSessionColumn(t *testing.T) {
	y := testYard()

	var buf bytes.Buffer
	printPlain(&buf, y)
	lines := strings.Split(buf.String(), "\n")

	// lines[0] is "yard: <root>", lines[1] is blank, lines[2] is the header,
	// then one line per lane.
	column(t, lines[2], "SESSION")
	column(t, lines[3], "widget-session")
	column(t, lines[4], "-") // the default-branch lane: em dash in GIT, no session
	column(t, lines[5], "-") // no git state, no session
}

// TestPrintPlainMultiOneHeadingPerRepo pins the multi-repo --plain shape
// (decision 9/11): printPlainMulti reuses printPlain's own "yard: <root>"
// opening line as the per-repo group header, in repo order, rather than
// inventing a second heading style. Regression coverage for the boundary
// between repos matters here too, since a missing blank line would run one
// repo's "N untagged open cars" straight into the next repo's heading.
func TestPrintPlainMultiOneHeadingPerRepo(t *testing.T) {
	m := &yard.Multi{Repos: []*yard.Yard{
		testYard(),
		{Root: "/other-repo"},
	}}
	m.Repos[0].Root = "/repo-a"

	var buf bytes.Buffer
	printPlainMulti(&buf, m)
	lines := strings.Split(buf.String(), "\n")

	var headings []string
	for _, l := range lines {
		if strings.HasPrefix(l, "yard: ") {
			headings = append(headings, l)
		}
	}
	want := []string{"yard: /repo-a", "yard: /other-repo"}
	if len(headings) != len(want) {
		t.Fatalf("headings = %v, want %v", headings, want)
	}
	for i, h := range headings {
		if h != want[i] {
			t.Fatalf("heading[%d] = %q, want %q", i, h, want[i])
		}
	}

	// The boundary between repos: the first repo's own trailing summary line,
	// then exactly one blank separator, then the second repo's heading.
	joined := buf.String()
	sep := "\n0 untagged open cars\n\nyard: /other-repo\n"
	if !strings.Contains(joined, sep) {
		t.Fatalf("output missing expected repo boundary %q; got:\n%s", sep, joined)
	}
}

// TestPrintPlainSingleRepoUnchanged confirms printPlain on its own — the path
// --plain (without --all-repos) still takes — emits exactly one heading and
// nothing from the multi-repo separator logic, i.e. adding printPlainMulti
// left the single-repo shape untouched.
func TestPrintPlainSingleRepoUnchanged(t *testing.T) {
	var buf bytes.Buffer
	printPlain(&buf, testYard())
	out := buf.String()

	if n := strings.Count(out, "yard: "); n != 1 {
		t.Fatalf("got %d \"yard: \" headings, want 1:\n%s", n, out)
	}
	if !strings.HasPrefix(out, "yard: /repo\n") {
		t.Fatalf("output does not open with the expected heading:\n%s", out)
	}
}

// TestPrintPlainAlignsSessionColumnEastAsianWidth re-runs the same alignment
// assertions with go-runewidth's EastAsianWidth condition flipped on, which
// is exactly the condition under which the em dash GitCell renders for the
// default branch's lane measures two display columns instead of one. The
// old code padded with %-12s, which counts runes rather than columns, so
// under this condition it would leave that row's SESSION cell one column
// short of every other row's. --plain had no coverage of this at all.
func TestPrintPlainAlignsSessionColumnEastAsianWidth(t *testing.T) {
	if w := runewidth.StringWidth("—"); w != 1 {
		t.Fatalf("em dash width under default condition = %d, want 1 (test assumption is stale)", w)
	}
	defer func() { runewidth.DefaultCondition.EastAsianWidth = false }()
	runewidth.DefaultCondition.EastAsianWidth = true
	if w := runewidth.StringWidth("—"); w != 2 {
		t.Fatalf("em dash width under EastAsianWidth = %d, want 2 (this module's go-runewidth no longer treats U+2014 as ambiguous — the mechanism this test relies on is gone)", w)
	}

	y := testYard()

	var buf bytes.Buffer
	printPlain(&buf, y)
	lines := strings.Split(buf.String(), "\n")

	column(t, lines[2], "SESSION")
	column(t, lines[3], "widget-session")
	column(t, lines[4], "-")
	column(t, lines[5], "-")
}

// TestWantPullRequestsPlainNeverFetches pins the rule the opt-in flag must
// never break: --plain has no PR column, so it must never spawn gh, flag or
// not. --json only fetches when the flag is set too. Deliberately exercised
// through the boolean decision function rather than the flag's own spelling,
// so a rename of the flag cannot silently stop covering this contract.
func TestWantPullRequestsPlainNeverFetches(t *testing.T) {
	cases := []struct {
		name           string
		asJSON, prFlag bool
		want           bool
	}{
		{"json with flag", true, true, true},
		{"json without flag", true, false, false},
		{"plain with flag", false, true, false},
		{"plain without flag", false, false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := wantPullRequests(c.asJSON, c.prFlag); got != c.want {
				t.Errorf("wantPullRequests(asJSON=%v, prFlag=%v) = %v, want %v", c.asJSON, c.prFlag, got, c.want)
			}
		})
	}
}

// TestPrintPlainShowsOrphanRows pins yard-zgg's shape: an orphan session gets
// its own row in --plain, column-for-column with a real lane's (both go
// through plainLaneRow), rather than being visible only as a count in the
// trailing summary clause. STATUS comes from ui.OrphanStatus — the TUI's own
// attention-first collapse, exported so this table and the TUI's pseudo-lane
// row derive the same word rather than restating it — and BRANCH/GIT/CARS
// keep the TUI's own placeholders so an orphan reads as visibly not a lane.
func TestPrintPlainShowsOrphanRows(t *testing.T) {
	y := testYard()
	y.Orphans = []yard.Session{
		{Name: "yard-0c", Status: "busy"},
		{Name: "yard-attn", Status: "idle", Attention: &yard.Attention{Message: "needs a human"}},
	}

	var buf bytes.Buffer
	printPlain(&buf, y)
	out := buf.String()
	lines := strings.Split(out, "\n")

	// lines[0..1] are the heading and blank line, [2] the header, [3..5] the
	// three testYard lanes, then one row per orphan in y.Orphans' own order —
	// the join already sorted it attention-first, so this test does not.
	column(t, lines[6], "yard-0c")
	column(t, lines[7], "yard-attn")

	if !strings.HasPrefix(lines[6], "busy") {
		t.Fatalf("orphan row STATUS = %q, want to start with %q", lines[6], "busy")
	}
	if !strings.HasPrefix(lines[7], "attention") {
		t.Fatalf("orphan row STATUS = %q, want to start with %q (attention-first collapse)", lines[7], "attention")
	}
	for _, l := range []string{lines[6], lines[7]} {
		if !strings.Contains(l, "—") {
			t.Fatalf("orphan row missing the TUI's BRANCH placeholder (em dash): %q", l)
		}
	}

	// Additive, not a replacement: the pre-existing trailing count clause
	// still appears alongside the new per-orphan rows.
	if !strings.Contains(out, "2 sessions outside any worktree") {
		t.Fatalf("output dropped the trailing orphan-count clause:\n%s", out)
	}
}

// Decision 8's "meaning must survive with colour off", pinned at the one
// place it can regress. --plain is what a pipe, a script, and the
// orchestrator agent read: a status carried by a colour or an icon rather
// than by a word would arrive there as nothing at all. Assert both halves —
// no escape sequences in the stream, and every status still spelled out.
func TestPrintPlainCarriesNoEscapes(t *testing.T) {
	var buf bytes.Buffer
	printPlain(&buf, testYard())
	out := buf.String()

	if i := strings.IndexByte(out, 0x1b); i >= 0 {
		t.Errorf("--plain emitted an escape sequence at byte %d:\n%q", i, out)
	}
	for _, word := range []string{"busy", "unattended"} {
		if !strings.Contains(out, word) {
			t.Errorf("status %q missing from --plain output:\n%s", word, out)
		}
	}
}

// The TUI's pane borders (internal/ui's paneRule) never reach --plain: it is
// the degradation path for terminals without box-drawing support, and it
// stays border-free by construction — printPlain never touches paneRule —
// rather than by an explicit flag check. This pins that down.
func TestPrintPlainCarriesNoBorderGlyphs(t *testing.T) {
	var buf bytes.Buffer
	printPlain(&buf, testYard())
	out := buf.String()

	for _, glyph := range []string{"│", "─"} {
		if strings.Contains(out, glyph) {
			t.Errorf("--plain output contains border glyph %q:\n%s", glyph, out)
		}
	}
}

// TestCrewCommandSplitsLikeTerminalCommand pins crewCommand's reuse of
// terminalCommand's own strings.Fields splitting for a configured override —
// the two must agree on how a multi-word command splits, since a crew
// override and --term are documented as mirroring each other.
func TestCrewCommandSplitsLikeTerminalCommand(t *testing.T) {
	spec := "claude --agent yard-crew --model opus"
	got := crewCommand(spec)
	want := []string{"claude", "--agent", "yard-crew", "--model", "opus"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("crewCommand(%q) = %v, want %v", spec, got, want)
	}
}

// TestCrewCommandEmptyMeansNoOverride is the empty-value decision this bead
// made explicit: unlike terminalCommand, which falls back to $SHELL on an
// empty spec, crewCommand has no shell fallback — a crew is a specific
// identity, not an arbitrary hosted terminal, so an empty flag has to mean
// "no override" (a zero-length slice) rather than "run a shell as this
// crew". ui.Config.CrewCommand reads a zero-length slice as exactly that.
func TestCrewCommandEmptyMeansNoOverride(t *testing.T) {
	if got := crewCommand(""); len(got) != 0 {
		t.Fatalf("crewCommand(\"\") = %v, want empty", got)
	}
}

// TestCrewCommandFlagKeysMatchResidentCrews pins crewCommandFlags' map keys
// against ui.CrewNames() so the two cannot silently drift: a resident renamed
// or added in internal/ui's registry without a matching flag key here (or a
// flag key here naming no resident) fails this test instead of quietly
// discarding a flag's override at runtime with nothing to say so.
func TestCrewCommandFlagKeysMatchResidentCrews(t *testing.T) {
	got := crewCommandFlags("", "")

	gotNames := make(map[string]bool, len(got))
	for name := range got {
		gotNames[name] = true
	}

	wantNames := make(map[string]bool)
	for _, name := range ui.CrewNames() {
		wantNames[name] = true
	}

	if len(gotNames) != len(wantNames) {
		t.Fatalf("crewCommandFlags key set = %v, want exactly ui.CrewNames() = %v", got, ui.CrewNames())
	}
	for name := range wantNames {
		if !gotNames[name] {
			t.Fatalf("crewCommandFlags is missing key %q from ui.CrewNames() = %v", name, ui.CrewNames())
		}
	}
}
