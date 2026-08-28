package ui

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/zachdrever/yard/internal/yard"
)

func fixture() *yard.Yard {
	return &yard.Yard{
		Root: "/repo",
		Lanes: []yard.Lane{
			{
				Branch:   "feat/manifest-run-sheet",
				Worktree: yard.Worktree{Path: "/repo.feat-manifest-run-sheet", Head: "20f082031122334455"},
				Sessions: []yard.Session{{
					Name: "manifest-routing-pdf", Status: "idle",
					Attention: &yard.Attention{Message: "needs permission to use Bash"},
				}},
				Beads: []yard.Bead{
					{ID: "conduit-tms-cbl.13", Title: "Fan-out has no audience filter", Priority: 1, Status: "in_progress"},
				},
				Git: &yard.GitState{Base: "main", Ahead: 3, Behind: 1, Dirty: true},
			},
			{
				Branch:   "main",
				Worktree: yard.Worktree{Path: "/repo"},
				Sessions: []yard.Session{{Name: "a", Status: "busy"}, {Name: "b", Status: "idle"}},
				Git:      &yard.GitState{Base: "main", IsBase: true},
			},
			{
				// Git left nil: a lane whose git state could not be read
				// (decision 6). No sessions or beads either, so its row
				// exercises the blank cell without any other column's
				// content masking a shear.
				Branch:   "chore/cleanup-orphans",
				Worktree: yard.Worktree{Path: "/repo.chore-cleanup-orphans"},
			},
		},
		Untagged: []yard.Bead{
			{ID: "conduit-tms-ohxu", Title: "Bound GitHub Actions job runtime", Priority: 0, Status: "open"},
		},
		Orphans: []yard.Session{
			{Name: "loose-context", Status: "idle", CWD: "/repo/scratch"},
		},
	}
}

// otherRepoFixture is a second repository for the multi-repo cases: a distinct
// root, its own lanes, and a trailing orphan so G has a non-header row to land
// on at the very end of the table.
func otherRepoFixture() *yard.Yard {
	return &yard.Yard{
		Root: "/work/freight-ops",
		Lanes: []yard.Lane{
			{
				Branch:   "fix/tender-rate-rounding",
				Worktree: yard.Worktree{Path: "/work/freight-ops.fix-tender-rate-rounding"},
				Sessions: []yard.Session{{Name: "rates", Status: "busy"}},
				Beads: []yard.Bead{
					{ID: "fops-zz.1", Title: "Rounding drifts on split tenders", Priority: 2, Status: "open"},
				},
			},
		},
		Untagged: []yard.Bead{
			{ID: "fops-qq", Title: "Retire the legacy rate cache", Priority: 3, Status: "open"},
		},
		Orphans: []yard.Session{
			{Name: "rates-scratch", Status: "idle", CWD: "/work/freight-ops/scratch",
				Attention: &yard.Attention{Message: "waiting on a decision"}},
		},
	}
}

// multiOf wraps yards in the outer shape the fast path now delivers, so a
// test that only cares about one repo does not have to spell it out.
func multiOf(ys ...*yard.Yard) *yard.Multi { return &yard.Multi{Repos: ys} }

// snapOf builds a MultiSnapshot the model will adopt — one with at least one
// repo in it, since an empty one is what a total failure looks like.
func snapOf(root string, beads ...yard.Bead) *yard.MultiSnapshot {
	return &yard.MultiSnapshot{
		Roots: []string{root},
		Repos: map[string]*yard.Snapshot{root: {Beads: beads}},
	}
}

// render drives the model the way Bubble Tea would: size it, hand it data,
// then apply the given keys.
func render(t *testing.T, keys ...string) string {
	t.Helper()
	var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(fixture())})
	for _, k := range keys {
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)})
	}
	return m.View()
}

func TestLanesViewShowsJoinedRow(t *testing.T) {
	out := render(t)
	for _, want := range []string{
		"feat/manifest-run-sheet", // the lane
		"manifest-routing-pdf",    // its session
		"attention",               // raised by the attention signal
		"+1",                      // main carries a second session
		"untagged",                // the backlog hint
	} {
		if !strings.Contains(out, want) {
			t.Errorf("lanes view missing %q\n---\n%s", want, out)
		}
	}
}

// The attention lane must sort above the busy one, or the dashboard buries
// the only row that actually needs a human.
func TestLanesViewOrdersAttentionFirst(t *testing.T) {
	out := render(t)
	att := strings.Index(out, "feat/manifest-run-sheet")
	main := strings.Index(out, "main")
	if att < 0 || main < 0 || att > main {
		t.Errorf("attention lane should come first\n---\n%s", out)
	}
}

func TestLanesViewShowsGitColumn(t *testing.T) {
	out := render(t)
	for _, want := range []string{
		"up3 down1 *", // the feature lane: 3 ahead, 1 behind, dirty
		"—",           // main is the default branch's own lane
	} {
		if !strings.Contains(out, want) {
			t.Errorf("lanes view missing %q\n---\n%s", want, out)
		}
	}
}

// A lane whose git state could not be read must blank the GIT cell without
// shearing the columns after it. This is the case the project's CLAUDE.md
// warns about: padding a lipgloss-styled string counts its ANSI escapes as
// visible columns, so a bug here would misplace SESSION on exactly this row
// while leaving substring checks alone none the wiser.
func TestLanesViewBlankGitCellStaysAligned(t *testing.T) {
	out := render(t)
	lines := strings.Split(out, "\n")

	var header string
	for _, line := range lines {
		if strings.Contains(line, "SESSION") {
			header = line
			break
		}
	}
	if header == "" {
		t.Fatalf("no header row found\n---\n%s", out)
	}
	sessionCol := ansi.StringWidth(header[:strings.Index(header, "SESSION")])

	cases := []struct {
		branch  string
		session string // expected content starting at the SESSION column
	}{
		{"feat/manifest-run-sheet", "manifest-routing-pdf"}, // populated git cell
		{"main", "a +1"},               // em-dash git cell
		{"chore/cleanup-orphans", "-"}, // blank git cell
	}
	for _, c := range cases {
		var row string
		for _, line := range lines {
			if strings.Contains(line, c.branch) {
				row = line
				break
			}
		}
		if row == "" {
			t.Fatalf("no row found for %q\n---\n%s", c.branch, out)
		}
		got := ansi.Strip(ansi.Cut(row, sessionCol, sessionCol+len(c.session)+8))
		if !strings.HasPrefix(got, c.session) {
			t.Errorf("row for %q: SESSION column at %d = %q, want prefix %q (row: %q)",
				c.branch, sessionCol, got, c.session, row)
		}
	}
}

// A GIT cell wide enough to overflow the 12-column budget must be truncated,
// not left to shear every column after it. "up342 down128 *" is 15
// characters — three past gitW — and a long-lived branch reaching
// three-digit ahead/behind counts is ordinary, not a pathological edge case.
func TestLanesViewOverflowingGitCellStaysAligned(t *testing.T) {
	y := &yard.Yard{
		Root: "/repo",
		Lanes: []yard.Lane{
			{
				Branch:   "feat/long-lived-branch",
				Worktree: yard.Worktree{Path: "/repo.feat-long-lived-branch"},
				Sessions: []yard.Session{{Name: "worker", Status: "idle"}},
				Git:      &yard.GitState{Base: "main", Ahead: 342, Behind: 128, Dirty: true},
			},
		},
	}

	var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(y)})
	out := m.View()

	lines := strings.Split(out, "\n")
	var header string
	for _, line := range lines {
		if strings.Contains(line, "SESSION") {
			header = line
			break
		}
	}
	if header == "" {
		t.Fatalf("no header row found\n---\n%s", out)
	}
	sessionCol := ansi.StringWidth(header[:strings.Index(header, "SESSION")])

	var row string
	for _, line := range lines {
		if strings.Contains(line, "feat/long-lived-branch") {
			row = line
			break
		}
	}
	if row == "" {
		t.Fatalf("no row found for the overflowing lane\n---\n%s", out)
	}
	got := ansi.Strip(ansi.Cut(row, sessionCol, sessionCol+len("worker")+8))
	if !strings.HasPrefix(got, "worker") {
		t.Errorf("overflowing git cell sheared the row: SESSION column at %d = %q, want prefix %q (row: %q)",
			sessionCol, got, "worker", row)
	}
}

// Orphans render as trailing pseudo-lane rows in the same table (decision 8),
// not as a footer line. The BRANCH column on that row must read the em dash,
// faint, and stay aligned with every other column.
func TestLanesViewShowsOrphanRow(t *testing.T) {
	out := render(t)
	if !strings.Contains(out, "loose-context") {
		t.Fatalf("lanes view missing orphan session name\n---\n%s", out)
	}

	lines := strings.Split(out, "\n")
	var header string
	for _, line := range lines {
		if strings.Contains(line, "SESSION") {
			header = line
			break
		}
	}
	if header == "" {
		t.Fatalf("no header row found\n---\n%s", out)
	}
	branchCol := ansi.StringWidth(header[:strings.Index(header, "BRANCH")])
	gitCol := ansi.StringWidth(header[:strings.Index(header, "GIT")])

	var row string
	for _, line := range lines {
		if strings.Contains(line, "loose-context") {
			row = line
			break
		}
	}
	if row == "" {
		t.Fatalf("no row found for the orphan session\n---\n%s", out)
	}
	got := ansi.Strip(ansi.Cut(row, branchCol, gitCol))
	if strings.TrimSpace(got) != "—" {
		t.Errorf("orphan row BRANCH column = %q, want the em dash", got)
	}
}

// The lane cursor must be able to reach the orphan row rather than clamping
// at the last real lane — decision 8's whole point is that an orphan session
// can need attention, so it has to be selectable.
func TestLaneCursorReachesOrphanRow(t *testing.T) {
	y := &yard.Yard{
		Root: "/repo",
		Lanes: []yard.Lane{
			{
				Branch:   "feat/only-lane",
				Worktree: yard.Worktree{Path: "/repo.feat-only-lane"},
			},
		},
		Orphans: []yard.Session{
			{Name: "stray", Status: "idle", CWD: "/var/tmp/stray-repo"},
		},
	}

	// Jump to the end with "G".
	var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(y)})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("G")})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	out := m.View()
	if !strings.Contains(out, "/var/tmp/stray-repo") {
		t.Errorf("G should reach the orphan row\n---\n%s", out)
	}

	// From the top, a single "j" should land on the same row.
	var m2 tea.Model = New(Config{Dir: "/repo", Interval: time.Second})
	m2, _ = m2.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m2, _ = m2.Update(refreshedMsg{multi: multiOf(y)})
	m2, _ = m2.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	m2, _ = m2.Update(tea.KeyMsg{Type: tea.KeyEnter})
	out2 := m2.View()
	if !strings.Contains(out2, "/var/tmp/stray-repo") {
		t.Errorf("j from the top should reach the orphan row\n---\n%s", out2)
	}
}

// The detail view for an orphan pseudo-lane row shows the session's cwd,
// since there is no worktree, branch, or git state to show instead.
func TestDetailViewShowsOrphanCWD(t *testing.T) {
	y := &yard.Yard{
		Root: "/repo",
		Orphans: []yard.Session{
			{Name: "stray", Status: "idle", CWD: "/var/tmp/stray-repo"},
		},
	}
	var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(y)})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	out := m.View()
	if !strings.Contains(out, "/var/tmp/stray-repo") {
		t.Errorf("orphan detail view missing cwd\n---\n%s", out)
	}
}

// An orphan session with an outstanding Attention must carry a status of
// "attention" on its row, not its underlying idle/busy status, and must be
// counted by the header's "need you" badge.
func TestLanesViewOrphanCarriesAttention(t *testing.T) {
	y := &yard.Yard{
		Root: "/repo",
		Orphans: []yard.Session{
			{Name: "stray", Status: "idle", CWD: "/var/tmp/stray-repo",
				Attention: &yard.Attention{Message: "needs a human"}},
		},
	}
	var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(y)})
	out := m.View()

	lines := strings.Split(out, "\n")
	var row string
	for _, line := range lines {
		if strings.Contains(line, "stray") {
			row = line
			break
		}
	}
	if row == "" {
		t.Fatalf("no row found for the orphan session\n---\n%s", out)
	}
	if !strings.Contains(row, "attention") {
		t.Errorf("orphan row status should read \"attention\", got row: %q", row)
	}

	mm := m.(Model)
	if n := mm.attentionCount(); n != 1 {
		t.Errorf("attentionCount() = %d, want 1", n)
	}
	if !strings.Contains(out, "1 need you") {
		t.Errorf("header should reflect the orphan's attention\n---\n%s", out)
	}
}

// The Lanes tab's count must reflect what the table actually renders —
// real lanes plus trailing orphan pseudo-lane rows (decision 8) — the same
// way the Beads tab's count already reflects visibleBeads().
func TestHeaderLanesCountIncludesOrphans(t *testing.T) {
	y := &yard.Yard{
		Root: "/repo",
		Lanes: []yard.Lane{
			{
				Branch:   "feat/manifest-run-sheet",
				Worktree: yard.Worktree{Path: "/repo.feat-manifest-run-sheet"},
				Sessions: []yard.Session{{Name: "worker", Status: "idle"}},
				Git:      &yard.GitState{Base: "main"},
			},
		},
		Orphans: []yard.Session{
			{Name: "loose-context", Status: "idle", CWD: "/repo/scratch"},
			{Name: "stray", Status: "idle", CWD: "/var/tmp/stray-repo"},
		},
	}
	var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(y)})
	out := m.View()

	if !strings.Contains(out, "Lanes (3)") {
		t.Errorf("header should count real lanes plus orphans as 3\n---\n%s", out)
	}
}

func TestGitCell(t *testing.T) {
	cases := []struct {
		name string
		g    *yard.GitState
		want string
	}{
		{"nil state blanks the cell", nil, ""},
		{"the default branch's own lane is an em dash", &yard.GitState{IsBase: true}, "—"},
		{"a clean, in-sync lane still renders its counts", &yard.GitState{Ahead: 0, Behind: 0}, "up0 down0"},
		{"ahead, behind, and dirty", &yard.GitState{Ahead: 3, Behind: 1, Dirty: true}, "up3 down1 *"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := GitCell(c.g); got != c.want {
				t.Errorf("GitCell(%+v) = %q, want %q", c.g, got, c.want)
			}
		})
	}
}

func TestBeadsViewListsTaggedAndUntagged(t *testing.T) {
	out := render(t, "2")
	for _, want := range []string{
		"conduit-tms-cbl.13",      // tagged onto a lane
		"conduit-tms-ohxu",        // untagged backlog
		"feat/manifest-run-sheet", // shown as the bead's lane
	} {
		if !strings.Contains(out, want) {
			t.Errorf("beads view missing %q\n---\n%s", want, out)
		}
	}
}

func TestFilterNarrowsBeads(t *testing.T) {
	var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(fixture())})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("2")})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/")})
	for _, r := range "ohxu" {
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	out := m.View()
	if !strings.Contains(out, "conduit-tms-ohxu") {
		t.Errorf("filter should keep the match\n---\n%s", out)
	}
	if strings.Contains(out, "conduit-tms-cbl.13") {
		t.Errorf("filter should drop non-matches\n---\n%s", out)
	}
}

func TestDetailViewShowsAttentionMessage(t *testing.T) {
	var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(fixture())})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	out := m.View()
	if !strings.Contains(out, "needs permission to use Bash") {
		t.Errorf("lane detail should surface the attention message\n---\n%s", out)
	}
}

// The lane detail view spells the git state out in full (decision 5's "full
// breakdown"), naming the base branch rather than repeating the compact cell.
func TestDetailViewShowsGitBreakdown(t *testing.T) {
	var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(fixture())})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	out := m.View()
	for _, want := range []string{"3 ahead, 1 behind main", "uncommitted changes"} {
		if !strings.Contains(out, want) {
			t.Errorf("lane detail missing %q\n---\n%s", want, out)
		}
	}

	// Move to the base lane and check it reads as the default branch, not a
	// zero-ahead-zero-behind breakdown.
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	out = m.View()
	if !strings.Contains(out, "default branch") {
		t.Errorf("base lane detail missing %q\n---\n%s", "default branch", out)
	}
}

// The bead detail view must render real blocker ids for "blocks" dependency
// entries, but not for a "parent-child" entry — that relationship is already
// shown via the parent field, per decision 7.
func TestDetailViewShowsBlockedBy(t *testing.T) {
	y := &yard.Yard{
		Root: "/repo",
		Untagged: []yard.Bead{
			{
				ID:     "conduit-tms-cbl.13",
				Title:  "Fan-out has no audience filter",
				Status: "open",
				Dependencies: []yard.Dependency{
					{DependsOnID: "conduit-tms-cbl.9", Type: "blocks"},
					{DependsOnID: "conduit-tms-par.1", Type: "parent-child"},
				},
			},
		},
	}
	var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(y)})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("2")})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	out := m.View()

	if !strings.Contains(out, "blocked by: conduit-tms-cbl.9") {
		t.Errorf("detail view missing blocked-by id\n---\n%s", out)
	}
	if strings.Contains(out, "conduit-tms-par.1") {
		t.Errorf("parent-child dependency must not be rendered as a blocker\n---\n%s", out)
	}
}

// A refresh error must not blank a good snapshot — a transient `bd` failure
// should degrade to a footer message, not an empty dashboard.
func TestRefreshErrorKeepsLastSnapshot(t *testing.T) {
	var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(fixture())})
	m, _ = m.Update(refreshedMsg{err: errBoom{}})
	out := m.View()
	if !strings.Contains(out, "feat/manifest-run-sheet") {
		t.Errorf("snapshot should survive a failed refresh\n---\n%s", out)
	}
	if !strings.Contains(out, "boom") {
		t.Errorf("error should appear in the footer\n---\n%s", out)
	}
}

type errBoom struct{}

func (errBoom) Error() string { return "boom" }

// A failed slow-path (tracker) read must not blank the lanes the fast path
// already painted — it only has to show up in the footer.
func TestSlowPathErrorKeepsLanes(t *testing.T) {
	var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(fixture())})
	m, _ = m.Update(snapshotMsg{err: errBoom{}})
	out := m.View()
	if !strings.Contains(out, "feat/manifest-run-sheet") {
		t.Errorf("lanes should survive a failed snapshot read\n---\n%s", out)
	}
	if !strings.Contains(out, "boom") {
		t.Errorf("error should appear in the footer\n---\n%s", out)
	}
}

// A refresh built from a snapshot that a newer snapshot has already
// superseded must be dropped, since the snapshot handler already issued its
// own refresh for the newer one.
func TestStaleRefreshIsDropped(t *testing.T) {
	m := New(Config{Dir: "/repo", Interval: time.Second})
	m2, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m = m2.(Model)

	current := snapOf("/repo", yard.Bead{ID: "current"})
	m2, _ = m.Update(snapshotMsg{snap: current})
	m = m2.(Model)
	if m.snap != current {
		t.Fatalf("snapshot should have been adopted")
	}

	stale := snapOf("/repo", yard.Bead{ID: "stale"})
	m2, _ = m.Update(refreshedMsg{multi: multiOf(fixture()), snap: stale})
	m = m2.(Model)
	if m.repos != nil {
		t.Errorf("a refresh carrying a superseded snapshot must not be adopted")
	}

	m2, _ = m.Update(refreshedMsg{multi: multiOf(fixture()), snap: current})
	m = m2.(Model)
	if m.repos == nil {
		t.Errorf("a refresh carrying the current snapshot must be adopted")
	}
}

func TestViewSurvivesEmptyYard(t *testing.T) {
	var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m, _ = m.Update(refreshedMsg{multi: multiOf(&yard.Yard{Root: "/repo"})})
	if out := m.View(); out == "" {
		t.Error("empty yard should still render")
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("2")})
	if out := m.View(); !strings.Contains(out, "no beads match") {
		t.Errorf("empty beads tab should say so, got:\n%s", out)
	}
}

// A narrow terminal must not panic the column arithmetic.
func TestViewSurvivesTinyTerminal(t *testing.T) {
	var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 20, Height: 5})
	m, _ = m.Update(refreshedMsg{multi: multiOf(fixture())})
	_ = m.View()
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("2")})
	_ = m.View()
}

// The GIT column landed without a matching cut to the width budget, pinning
// the header at 81 columns for every terminal 90 columns and under — every
// row wrapped instead of fitting. TestLanesViewOverflowingGitCellStaysAligned
// only runs at Width:120 and TestViewSurvivesTinyTerminal only asserts no
// panic at Width:20, so neither test would have caught it. This test measures
// the rendered width of the header and every lane row across the band those
// two tests miss, and fails with the offending line and its measured width.
//
// The bound checked is max(width, laneFixedW+laneBranchMinW), not a bare
// <= width. laneFixedW+laneBranchMinW is the table's own physical floor —
// BRANCH already at laneBranchMinW, BEADS already at zero — so below it the
// row is wider than the terminal by design, not by bug; a bare <= width
// would fail on every narrow terminal a five-column table can't fit. The
// added widths 56, 60, 67, 68, 70, 73, 74 straddle that floor and the point
// above it where laneBeadsMinW starts being honoured, so both are pinned as
// stated properties instead of being left to accident.
func TestLanesViewFitsWidthBudget(t *testing.T) {
	widths := []int{56, 60, 67, 68, 70, 73, 74, 80, 90, 100, 120}
	for _, width := range widths {
		t.Run(fmt.Sprintf("width=%d", width), func(t *testing.T) {
			var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second})
			m, _ = m.Update(tea.WindowSizeMsg{Width: width, Height: 40})
			m, _ = m.Update(refreshedMsg{multi: multiOf(fixture())})
			out := m.View()

			bound := max(width, laneFixedW+laneBranchMinW)

			header, rows := laneTableBlock(t, out)
			if w := ansi.StringWidth(header); w > bound {
				t.Errorf("header line %q is %d columns wide, want <= %d (bound exceeded is max(width=%d, laneFixedW+laneBranchMinW=%d))", header, w, bound, width, laneFixedW+laneBranchMinW)
			}
			if width == 80 {
				for _, want := range []string{"BRANCH", "GIT", "SESSION"} {
					if !strings.Contains(header, want) {
						t.Errorf("header collapsed at width 80: missing %q\nheader: %q", want, header)
					}
				}
			}

			for _, row := range rows {
				if w := ansi.StringWidth(row); w > bound {
					t.Errorf("row %q is %d columns wide, want <= %d (bound exceeded is max(width=%d, laneFixedW+laneBranchMinW=%d))", row, w, bound, width, laneFixedW+laneBranchMinW)
				}
			}
		})
	}

	// Multi-repo mode adds a row kind — the repo group header (decision 11) —
	// and it is bound by the same budget as every other row. The floor does
	// not move: decision 11 gives the Lanes tab a header *row*, not a REPO
	// column, so laneFixedW is unchanged and so is the table's 68-column
	// floor. The group label's repo path is deliberately longer than the
	// narrow widths here, so a missing Truncate fails this outright.
	for _, width := range widths {
		t.Run(fmt.Sprintf("multi-repo/width=%d", width), func(t *testing.T) {
			var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second})
			m, _ = m.Update(tea.WindowSizeMsg{Width: width, Height: 40})
			m, _ = m.Update(refreshedMsg{multi: multiOf(fixture(), otherRepoFixture())})
			out := m.View()

			bound := max(width, laneFixedW+laneBranchMinW)

			header, rows := laneTableBlock(t, out)
			if w := ansi.StringWidth(header); w > bound {
				t.Errorf("header line %q is %d columns wide, want <= %d", header, w, bound)
			}
			// Both repos' group headers must be in the block, or the scan
			// stopped early and the assertion below is vacuous.
			groups := 0
			for _, row := range rows {
				// A repo root appears only on a group header — no lane row
				// renders a path — so this counts headers without guessing.
				if strings.Contains(row, "/repo") || strings.Contains(row, "/work/freight-ops") {
					groups++
				}
				if w := ansi.StringWidth(row); w > bound {
					t.Errorf("row %q is %d columns wide, want <= %d", row, w, bound)
				}
			}
			if groups < 2 {
				t.Errorf("expected both repo group headers in the table block, found %d\n---\n%s", groups, out)
			}
		})
	}

	// The unbounded-last-column case: BEADS carries P0, P1 and P2 tallies at
	// once, so its raw content is far wider than the six columns left over at
	// width 80. That row must still fit, truncated rather than overflowing.
	t.Run("width=80/beads overflow", func(t *testing.T) {
		y := &yard.Yard{
			Root: "/repo",
			Lanes: []yard.Lane{
				{
					Branch:   "feat/manifest-run-sheet",
					Worktree: yard.Worktree{Path: "/repo.feat-manifest-run-sheet"},
					Beads: []yard.Bead{
						{ID: "a.1", Title: "one", Priority: 0, Status: "open"},
						{ID: "a.2", Title: "two", Priority: 1, Status: "open"},
						{ID: "a.3", Title: "three", Priority: 2, Status: "open"},
					},
				},
			},
		}

		var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second})
		m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 40})
		m, _ = m.Update(refreshedMsg{multi: multiOf(y)})
		out := m.View()

		lines := strings.Split(out, "\n")
		var row string
		for _, line := range lines {
			if strings.Contains(line, "feat/manifest-run") {
				row = line
				break
			}
		}
		if row == "" {
			t.Fatalf("no row found for the bead-carrying lane\n---\n%s", out)
		}
		if w := ansi.StringWidth(row); w > 80 {
			t.Errorf("bead-overflow row %q is %d columns wide, want <= 80", row, w)
		}
	})
}

// laneTableBlock returns the Lanes table's header line and every contiguous
// row after it. It scans to the end of the block rather than counting rows:
// with group headers in the mix the row count is no longer derivable from the
// fixture, and a count that drifts silently stops testing anything.
func laneTableBlock(t *testing.T, out string) (string, []string) {
	t.Helper()
	lines := strings.Split(out, "\n")
	headerIdx := -1
	for i, line := range lines {
		if strings.Contains(line, "SESSION") {
			headerIdx = i
			break
		}
	}
	if headerIdx < 0 {
		t.Fatalf("no header row found\n---\n%s", out)
	}
	var rows []string
	for i := headerIdx + 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "" {
			break
		}
		rows = append(rows, lines[i])
	}
	return lines[headerIdx], rows
}

func TestTruncateAndPad(t *testing.T) {
	if got := Truncate("abcdef", 4); got != "abc…" {
		t.Errorf("Truncate = %q, want abc…", got)
	}
	if got := Truncate("abc", 10); got != "abc" {
		t.Errorf("Truncate should leave short strings alone, got %q", got)
	}
	if got := pad("ab", 5); got != "ab   " {
		t.Errorf("pad = %q, want %q", got, "ab   ")
	}
	if got := pad("abcdef", 3); got != "abcdef" {
		t.Errorf("pad must never truncate, got %q", got)
	}
}

// A negative --interval or --slow-interval would otherwise reach tea.Tick,
// which fires immediately on a non-positive duration — turning the slow tick
// into a hot loop that re-runs the whole tracker read as fast as it can spawn.
func TestNonPositiveIntervalsFallBackToDefaults(t *testing.T) {
	cases := []struct {
		name         string
		interval     time.Duration
		slowInterval time.Duration
	}{
		{"zero", 0, 0},
		{"negative", -1, -1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := New(Config{Dir: "/repo", Interval: c.interval, SlowInterval: c.slowInterval})
			if m.interval != DefaultInterval {
				t.Errorf("interval = %v, want default %v", m.interval, DefaultInterval)
			}
			if m.slowInterval != DefaultSlowInterval {
				t.Errorf("slowInterval = %v, want default %v", m.slowInterval, DefaultSlowInterval)
			}
		})
	}

	// A positive value must still be honoured, so a guard that clobbers real
	// configuration would be caught here.
	m := New(Config{Dir: "/repo", Interval: 7 * time.Second, SlowInterval: 90 * time.Second})
	if m.interval != 7*time.Second {
		t.Errorf("interval = %v, want %v", m.interval, 7*time.Second)
	}
	if m.slowInterval != 90*time.Second {
		t.Errorf("slowInterval = %v, want %v", m.slowInterval, 90*time.Second)
	}
}

// --- multi-repo (decision 11) ---

// renderMulti sizes a model, hands it several repos, then applies keys.
func renderMulti(t *testing.T, keys []string, ys ...*yard.Yard) (Model, string) {
	t.Helper()
	var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second, AllRepos: true})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(ys...)})
	for _, k := range keys {
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)})
	}
	return m.(Model), m.View()
}

// The Lanes tab groups by repo with a header row (decision 11) — a group
// label, carrying the repo's path plus what it costs the reader to tot up by
// eye: how many lanes it has and how many of them want a human.
func TestLanesViewGroupsByRepo(t *testing.T) {
	_, out := renderMulti(t, nil, fixture(), otherRepoFixture())
	for _, want := range []string{
		"/repo",             // the startup repo's group label
		"/work/freight-ops", // the second repo's
		"4 lanes",           // three lanes plus an orphan
		"need you",          // each repo's own attention tally
	} {
		if !strings.Contains(out, want) {
			t.Errorf("grouped lanes view missing %q\n---\n%s", want, out)
		}
	}
}

// With one repo the group header must not appear at all: the header exists to
// separate repos, and a single-repo table that grew a label would no longer be
// the table the rest of these tests pin.
func TestLanesViewOmitsGroupHeaderForOneRepo(t *testing.T) {
	out := render(t)
	_, rows := laneTableBlock(t, out)
	for _, row := range rows {
		if strings.Contains(row, "/repo") {
			t.Errorf("single-repo lanes table must carry no group header, got row %q\n---\n%s", row, out)
		}
	}
}

// Group header rows are rendered but never selectable. Every way of moving the
// cursor has to skip them, or enter opens a detail view for a row that stands
// for nothing.
func TestLaneCursorNeverSelectsGroupHeader(t *testing.T) {
	repos := []*yard.Yard{fixture(), otherRepoFixture()}

	m, _ := renderMulti(t, nil, repos...)
	rows := m.laneRows()
	if rows[m.laneCur].header {
		t.Fatalf("the initial cursor landed on a group header (row %d of %d)", m.laneCur, len(rows))
	}

	// Walk the whole table one row at a time in each direction.
	for _, key := range []string{"j", "k"} {
		var mm tea.Model = m
		if key == "k" {
			mm, _ = mm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("G")})
		}
		for i := 0; i < len(rows)+2; i++ {
			mm, _ = mm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
			cur := mm.(Model)
			if cur.laneRows()[cur.laneCur].header {
				t.Fatalf("%q landed on a group header at row %d after %d presses", key, cur.laneCur, i+1)
			}
		}
	}
}

// G must land on the last *selectable* row — the final repo's orphan — not on
// a header, and g on the first.
func TestLaneCursorEndsLandOnRealRows(t *testing.T) {
	repos := []*yard.Yard{fixture(), otherRepoFixture()}

	m, _ := renderMulti(t, []string{"G"}, repos...)
	rows := m.laneRows()
	last := rows[m.laneCur]
	if last.header || last.orphan < 0 || last.repo != 1 {
		t.Errorf("G should select the last repo's orphan row, got %+v", last)
	}
	// enter carries no rune, so drive the detail view explicitly.
	var mm tea.Model = m
	mm, _ = mm.Update(tea.KeyMsg{Type: tea.KeyEnter})
	out := mm.View()
	if !strings.Contains(out, "/work/freight-ops/scratch") {
		t.Errorf("G then enter should show the last orphan's cwd\n---\n%s", out)
	}

	m2, _ := renderMulti(t, []string{"G", "g"}, repos...)
	first := m2.laneRows()[m2.laneCur]
	if first.header || first.repo != 0 || first.lane != 0 {
		t.Errorf("g should select the first repo's first lane, got %+v", first)
	}
}

// The nasty case: a header immediately followed by another header, because the
// first repo has nothing in it at all. A skip that only stepped over one row
// would stop on the second header.
func TestLaneCursorSkipsLeadingEmptyRepo(t *testing.T) {
	empty := &yard.Yard{Root: "/empty"}
	repos := []*yard.Yard{empty, otherRepoFixture()}

	for _, keys := range [][]string{nil, {"j"}, {"G"}, {"g"}, {"k"}} {
		m, _ := renderMulti(t, keys, repos...)
		row := m.laneRows()[m.laneCur]
		if row.header {
			t.Errorf("keys %v left the cursor on a group header (row %d)", keys, m.laneCur)
		}
		if row.repo != 1 {
			t.Errorf("keys %v selected repo %d, but only repo 1 has rows", keys, row.repo)
		}
	}
}

// A repo with no lanes still gets its header row: the user needs to see that
// the repo is present and empty, rather than wonder where it went.
func TestLanesViewRendersEmptyRepoHeader(t *testing.T) {
	_, out := renderMulti(t, nil, &yard.Yard{Root: "/empty"}, otherRepoFixture())
	if !strings.Contains(out, "/empty") {
		t.Errorf("an empty repo must still render its group header\n---\n%s", out)
	}
	if !strings.Contains(out, "0 lanes") {
		t.Errorf("the empty repo's header should say it has no lanes\n---\n%s", out)
	}
}

// Every repo empty means every row is a header, so nothing is selectable at
// all. The detail view must say so rather than index a header row's -1s.
func TestDetailViewWithOnlyGroupHeaders(t *testing.T) {
	m, _ := renderMulti(t, []string{"G"}, &yard.Yard{Root: "/empty"}, &yard.Yard{Root: "/also-empty"})
	var mm tea.Model = m
	mm, _ = mm.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if out := mm.View(); !strings.Contains(out, "nothing selected") {
		t.Errorf("a table of nothing but headers should select nothing\n---\n%s", out)
	}
}

// The Lanes tab label counts rows that stand for something — lanes and orphans
// — never the group headers, which are chrome.
func TestHeaderLanesCountExcludesGroupHeaders(t *testing.T) {
	_, out := renderMulti(t, nil, fixture(), otherRepoFixture())
	// fixture: 3 lanes + 1 orphan. otherRepoFixture: 1 lane + 1 orphan.
	if !strings.Contains(out, "Lanes (6)") {
		t.Errorf("Lanes label should count 6 selectable rows, not 8 with headers\n---\n%s", out)
	}
}

// The header line names the startup repo and counts the rest (decision 10 pins
// the startup repo first), and the attention badge sums across every repo.
func TestHeaderShowsRepoCountAndSummedAttention(t *testing.T) {
	m, out := renderMulti(t, nil, fixture(), otherRepoFixture())
	if !strings.Contains(out, "+1 repo") {
		t.Errorf("header should count the repos beyond the startup one\n---\n%s", out)
	}
	if strings.Contains(out, "+1 repos") {
		t.Errorf("header should not pluralise a count of one\n---\n%s", out)
	}
	if n := m.attentionCount(); n != 2 {
		t.Errorf("attentionCount() = %d, want 2 summed across repos", n)
	}
	if !strings.Contains(out, "2 need you") {
		t.Errorf("attention badge should sum across repos\n---\n%s", out)
	}

	// One repo must read exactly as it did before --all-repos existed.
	if out := render(t); strings.Contains(out, "repos") || strings.Contains(out, "+1 repo") {
		t.Errorf("single-repo header must carry no repo count\n---\n%s", out)
	}
}

// The Beads tab gains a REPO column in multi-repo mode (decision 11), between
// ID and LANE, carrying the repo's short name.
func TestBeadsViewShowsRepoColumn(t *testing.T) {
	_, out := renderMulti(t, []string{"2"}, fixture(), otherRepoFixture())
	if !strings.Contains(out, "REPO") {
		t.Fatalf("beads view missing the REPO column header\n---\n%s", out)
	}
	for _, want := range []string{"repo", "freight-ops", "fops-zz.1", "fops-qq"} {
		if !strings.Contains(out, want) {
			t.Errorf("beads view missing %q\n---\n%s", want, out)
		}
	}

	lines := strings.Split(out, "\n")
	var header string
	for _, line := range lines {
		if strings.Contains(line, "TITLE") {
			header = line
			break
		}
	}
	idIdx := strings.Index(header, "ID")
	repoIdx := strings.Index(header, "REPO")
	laneIdx := strings.Index(header, "LANE")
	if !(idIdx < repoIdx && repoIdx < laneIdx) {
		t.Errorf("REPO must sit between ID and LANE, header: %q", header)
	}
}

// With one repo the column is a single repeated value and must not appear.
func TestBeadsViewOmitsRepoColumnForOneRepo(t *testing.T) {
	out := render(t, "2")
	if strings.Contains(out, "REPO") {
		t.Errorf("single-repo beads view must carry no REPO column\n---\n%s", out)
	}
}

// The beads table must not overflow the terminal once REPO joins it.
func TestBeadsViewFitsWidthBudgetWithRepoColumn(t *testing.T) {
	for _, width := range []int{80, 100, 120} {
		var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second, AllRepos: true})
		m, _ = m.Update(tea.WindowSizeMsg{Width: width, Height: 40})
		m, _ = m.Update(refreshedMsg{multi: multiOf(fixture(), otherRepoFixture())})
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("2")})
		out := m.View()
		for _, line := range strings.Split(out, "\n") {
			if w := ansi.StringWidth(line); w > width {
				t.Errorf("width %d: beads line %q is %d columns wide", width, line, w)
			}
		}
	}
}

// "show me everything in conduit-tms" is the obvious query once the tab spans
// repos, so the filter matches the repo name too.
func TestFilterMatchesRepoName(t *testing.T) {
	var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second, AllRepos: true})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(fixture(), otherRepoFixture())})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("2")})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/")})
	for _, r := range "freight-ops" {
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	out := m.View()
	if !strings.Contains(out, "fops-zz.1") {
		t.Errorf("filtering by repo name should keep that repo's beads\n---\n%s", out)
	}
	if strings.Contains(out, "conduit-tms-ohxu") {
		t.Errorf("filtering by repo name should drop the other repo's beads\n---\n%s", out)
	}
}

// A failing repo must not freeze the repos that succeeded: partial success is
// a non-nil result alongside a non-nil error, and the result still gets
// adopted. Single-repo mode is unaffected because a failure there always
// yields an empty result — TestRefreshErrorKeepsLastSnapshot pins that.
func TestPartialRefreshIsAdoptedWithItsError(t *testing.T) {
	var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second, AllRepos: true})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(fixture(), otherRepoFixture())})
	m, _ = m.Update(refreshedMsg{multi: multiOf(fixture()), err: errBoom{}})
	out := m.View()
	if !strings.Contains(out, "feat/manifest-run-sheet") {
		t.Errorf("the repos that did load should be adopted\n---\n%s", out)
	}
	if strings.Contains(out, "fix/tender-rate-rounding") {
		t.Errorf("the failing repo's stale lanes should be gone\n---\n%s", out)
	}
	if !strings.Contains(out, "boom") {
		t.Errorf("the partial failure should still reach the footer\n---\n%s", out)
	}
}

// errors.Join renders its messages one per line, and a multi-repo tick
// contributes one per failing repo. Embedded raw in the footer that breaks it
// across rows and strands "? help · q quit" on the last of them.
func TestFooterFlattensJoinedError(t *testing.T) {
	joined := errors.Join(
		errors.New("repo-a: bd list: exit status 1"),
		errors.New("repo-b: bd list: exit status 1"),
	)
	var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second, AllRepos: true})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(fixture(), otherRepoFixture())})
	m, _ = m.Update(refreshedMsg{multi: multiOf(fixture()), err: joined})

	line := footerLineOf(t, m.View())
	for _, want := range []string{
		"repo-a: bd list: exit status 1",
		"repo-b: bd list: exit status 1",
		"? help · q quit",
	} {
		if !strings.Contains(line, want) {
			t.Errorf("the whole footer should be one line carrying %q, got %q", want, line)
		}
	}
}

// A long error must not push the footer past the frame either.
func TestFooterFitsLongErrorToWidth(t *testing.T) {
	long := errors.New(strings.Repeat("a very long tracker failure. ", 20))
	var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(fixture())})
	m, _ = m.Update(refreshedMsg{multi: multiOf(fixture()), err: long})

	if w := ansi.StringWidth(footerLineOf(t, m.View())); w > 120 {
		t.Errorf("footer is %d columns wide, want at most 120", w)
	}
}

// footerLineOf returns the rendered footer row — the one carrying the tail.
func footerLineOf(t *testing.T, out string) string {
	t.Helper()
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "q quit") {
			return line
		}
	}
	t.Fatalf("no footer line in output\n---\n%s", out)
	return ""
}

// Repos is empty whenever every repo's tracker read failed. Dropping the
// snapshot for that would drop the discovered roots with it, and the fast tick
// would fall back to the startup repo alone for the rest of the run.
func TestSnapshotWithoutReposStillKeepsItsRoots(t *testing.T) {
	m := New(Config{Dir: "/repo", Interval: time.Second, AllRepos: true})
	m2, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m = m2.(Model)

	snap := &yard.MultiSnapshot{Roots: []string{"/repo", "/work/freight-ops"}}
	m2, _ = m.Update(snapshotMsg{snap: snap, err: errBoom{}})
	m = m2.(Model)

	if m.snap != snap {
		t.Fatalf("a snapshot with roots must be adopted even with no per-repo entries")
	}
	if len(m.snap.Roots) != 2 {
		t.Errorf("roots = %v, want both of them", m.snap.Roots)
	}
}

// The single-repo rule — a transient `bd` failure leaves the beads on screen
// alone — generalized one repo at a time. A failing repo now arrives carrying
// git state and no beads, which must not blank what it had.
func TestFailedRepoKeepsItsBeadsWhileSiblingUpdates(t *testing.T) {
	const repoA, repoB = "/repo", "/work/freight-ops"
	m := New(Config{Dir: repoA, Interval: time.Second, AllRepos: true})
	m2, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m = m2.(Model)

	m2, _ = m.Update(snapshotMsg{snap: &yard.MultiSnapshot{
		Roots: []string{repoA, repoB},
		Repos: map[string]*yard.Snapshot{
			repoA: {Beads: []yard.Bead{{ID: "a-1"}}},
			repoB: {Beads: []yard.Bead{{ID: "b-1"}}},
		},
	}})
	m = m2.(Model)

	// repoA's tracker read failed this tick: git state, no beads. repoB
	// answered, with a different bead than before.
	m2, _ = m.Update(snapshotMsg{err: errBoom{}, snap: &yard.MultiSnapshot{
		Roots:  []string{repoA, repoB},
		Failed: map[string]bool{repoA: true},
		Repos: map[string]*yard.Snapshot{
			repoA: {Git: map[string]yard.GitState{repoA: {Base: "main", Ahead: 2}}},
			repoB: {Beads: []yard.Bead{{ID: "b-2"}}},
		},
	}})
	m = m2.(Model)

	gotA := m.snap.For(repoA)
	if len(gotA.Beads) != 1 || gotA.Beads[0].ID != "a-1" {
		t.Errorf("the failing repo should keep the beads it had, got %+v", gotA.Beads)
	}
	if _, ok := gotA.Git[repoA]; !ok {
		t.Errorf("the failing repo should still take the new git state, got %+v", gotA.Git)
	}
	if gotB := m.snap.For(repoB); len(gotB.Beads) != 1 || gotB.Beads[0].ID != "b-2" {
		t.Errorf("the healthy repo's beads should update in the same tick, got %+v", gotB.Beads)
	}
}

// The other half of the same rule: a repo that answered and legitimately has
// zero beads (they were all closed) must keep its zero, not have its own
// previous list restored to it. The restore belongs only to the repo that
// actually failed.
func TestHealthyRepoKeepsItsZeroBeadsWhenSiblingFails(t *testing.T) {
	const repoA, repoB = "/repo", "/work/freight-ops"
	m := New(Config{Dir: repoA, Interval: time.Second, AllRepos: true})
	m2, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m = m2.(Model)

	m2, _ = m.Update(snapshotMsg{snap: &yard.MultiSnapshot{
		Roots: []string{repoA, repoB},
		Repos: map[string]*yard.Snapshot{
			repoA: {Beads: []yard.Bead{{ID: "a-1"}}},
			repoB: {Beads: []yard.Bead{{ID: "b-1"}}},
		},
	}})
	m = m2.(Model)

	// repoA's tracker read failed this tick: git state, no beads. repoB
	// answered and legitimately has zero beads now — they were all closed.
	m2, _ = m.Update(snapshotMsg{err: errBoom{}, snap: &yard.MultiSnapshot{
		Roots:  []string{repoA, repoB},
		Failed: map[string]bool{repoA: true},
		Repos: map[string]*yard.Snapshot{
			repoA: {Git: map[string]yard.GitState{repoA: {Base: "main", Ahead: 2}}},
			repoB: {Beads: []yard.Bead{}},
		},
	}})
	m = m2.(Model)

	if gotB := m.snap.For(repoB); len(gotB.Beads) != 0 {
		t.Errorf("a repo that answered and legitimately has zero beads must show zero, not its previous list, got %+v", gotB.Beads)
	}
	gotA := m.snap.For(repoA)
	if len(gotA.Beads) != 1 || gotA.Beads[0].ID != "a-1" {
		t.Errorf("the failing repo should still keep the beads it had, got %+v", gotA.Beads)
	}
}
