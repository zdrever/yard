package ui

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"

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
					{ID: "conduit-tms-cbl", Title: "Broadcast fan-out", Priority: 1, Status: "in_progress"},
					{ID: "conduit-tms-cbl.13", Title: "Fan-out has no audience filter", Priority: 1, Status: "in_progress", Parent: "conduit-tms-cbl"},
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

// renderAt is render with the terminal size under the test's control, which is
// what the width policy needs.
func renderAt(t *testing.T, width, height int, keys ...tea.KeyMsg) string {
	t.Helper()
	var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second})
	m, _ = m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	m, _ = m.Update(refreshedMsg{multi: multiOf(fixture())})
	for _, k := range keys {
		m, _ = m.Update(k)
	}
	return m.View()
}

func runeKey(s string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)} }

var enterKey = tea.KeyMsg{Type: tea.KeyEnter}

func TestLanesViewShowsJoinedRow(t *testing.T) {
	// Narrow enough that the list carries its own SESSION column: above the
	// split threshold a status card takes the right-hand pane and the list
	// drops that column, so the session name and the "+N more" marker live in
	// the card instead and only the selected train would carry them.
	out := renderAt(t, 95, 40)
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
	// Below the split threshold, so the list is the whole tab and still
	// carries the SESSION column this test measures against.
	out := renderAt(t, 99, 40)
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
	// List-only, so SESSION is still the column the shear would land in.
	m, _ = m.Update(tea.WindowSizeMsg{Width: 99, Height: 40})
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
	// List-only, so the row carries every column including SESSION.
	out := renderAt(t, 99, 40)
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
	// List-only: beside a detail pane the orphan's name is on the card too,
	// and the first line carrying it would not be its table row.
	m, _ = m.Update(tea.WindowSizeMsg{Width: 99, Height: 40})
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

	if !strings.Contains(out, "Trains (3)") {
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
	// Narrow enough that the list carries its own TRAIN column, so the
	// assertion does not depend on which row the sort order happens to put
	// under the cursor (and therefore in the split view's detail pane) —
	// but wide enough that the branch name in that column isn't truncated.
	out := renderAt(t, 95, 40, runeKey("2"))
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

// The attention message must reach the user without a keypress. This test used
// to press enter to open a full-width detail; above the split threshold enter
// is now inert (decision 2), so what it actually proves is that the status card
// beside the list carries the message anyway — which is the stronger claim, and
// the one the rename records. The enter press stays to pin the inertness: it
// must neither hide the message nor swap the list out for a modal.
func TestTrainCardSurfacesAttentionWithoutAKeypress(t *testing.T) {
	var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(fixture())})
	if out := m.View(); !strings.Contains(out, "needs permission to use Bash") {
		t.Errorf("the status card should surface the attention message\n---\n%s", out)
	}

	m, _ = m.Update(enterKey)
	out := m.View()
	if !strings.Contains(out, "needs permission to use Bash") {
		t.Errorf("enter must not hide the attention message\n---\n%s", out)
	}
	if !strings.Contains(out, "BRANCH") {
		t.Errorf("enter must leave the split list in place\n---\n%s", out)
	}
}

// The lane detail view spells the git state out in full (decision 5's "full
// breakdown"), naming the base branch rather than repeating the compact cell.
func TestDetailViewShowsGitBreakdown(t *testing.T) {
	var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second})
	// Below the split threshold, where enter opens the card full-width and
	// the git line has room to render whole rather than being cut to the
	// side pane's budget.
	m, _ = m.Update(tea.WindowSizeMsg{Width: 99, Height: 40})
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

// The list row's "(under yard-tst)" marker names a fact the detail pane must
// not go quiet about just because there is no real Parent field to read: a
// detached dotted-id child's detail pane should say the same thing the list
// row already showed, not omit the parent field entirely.
func TestDetailViewShowsInferredAncestry(t *testing.T) {
	y := &yard.Yard{
		Root: "/repo",
		Untagged: []yard.Bead{
			{ID: "yard-tst.9", Title: "Per-lane git sweep spawns two subprocesses", Status: "open"},
		},
	}
	var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(y)})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("2")})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	out := m.View()

	if !strings.Contains(out, "yard-tst (inferred from id)") {
		t.Errorf("detail pane should surface the inferred ancestor\n---\n%s", out)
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

// A first refresh that fails before any snapshot ever existed must render an
// explicit error state in the body, on both tabs — not the same "nothing
// here" text a genuinely empty repo would show. m.repos stays nil in this
// case (see the refreshedMsg handler), which is exactly the case the two
// tabs' own empty-state guards cannot tell apart from an empty repo.
func TestFirstRefreshErrorIsNotMistakenForEmpty(t *testing.T) {
	var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{err: errBoom{}})

	out := m.View()
	if strings.Contains(out, "no worktrees in this repository") {
		t.Errorf("a first-refresh failure must not read as an empty repo\n---\n%s", out)
	}
	if !strings.Contains(out, "could not load") {
		t.Errorf("body should say the load failed\n---\n%s", out)
	}
	if !strings.Contains(out, "boom") {
		t.Errorf("error should still appear in the footer\n---\n%s", out)
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("2")})
	out = m.View()
	if strings.Contains(out, "no cars match") {
		t.Errorf("a first-refresh failure must not read as an empty repo on the Cars tab\n---\n%s", out)
	}
	if !strings.Contains(out, "could not load") {
		t.Errorf("Cars tab body should say the load failed\n---\n%s", out)
	}
}

// A first refresh that fails before any snapshot ever existed must still
// render an explicit error state once the user opens full-width detail on a
// narrow terminal — not "nothing selected". This is the gap
// TestFirstRefreshErrorIsNotMistakenForEmpty missed: it runs at width 120,
// which is always split-pane mode (splitWidth is 100), so detailView's
// full-width path — reached via showFullDetail(), true only when m.detail is
// set and the terminal is below splitWidth — was never exercised. Width 60
// forces split mode off; the "enter" key then sets m.detail and drives
// View() into detailView() on both tabs.
func TestFirstRefreshErrorInFullDetailIsNotMistakenForNothingSelected(t *testing.T) {
	var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 60, Height: 40})
	m, _ = m.Update(refreshedMsg{err: errBoom{}})

	// Trains tab: enter toggles m.detail, which routes View() through
	// detailView() -> lanePane() with no snapshot ever having existed.
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	out := m.View()
	if strings.Contains(out, "nothing selected") {
		t.Errorf("a first-refresh failure must not read as nothing selected in full detail\n---\n%s", out)
	}
	if !strings.Contains(out, "could not load") {
		t.Errorf("full-width Trains detail should say the load failed\n---\n%s", out)
	}

	// Cars tab: same toggle, routed through detailView()'s beads branch.
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("2")})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	out = m.View()
	if strings.Contains(out, "nothing selected") {
		t.Errorf("a first-refresh failure must not read as nothing selected in full Cars detail\n---\n%s", out)
	}
	if !strings.Contains(out, "could not load") {
		t.Errorf("full-width Cars detail should say the load failed\n---\n%s", out)
	}
}

// Filtering can be engaged on the Cars tab before the first refresh ever
// completes — the "/" handler has no gate on m.repos. The load-error state
// must not swallow that box: it is drawn ahead of beadsView's own empty
// check, so the fix has to preserve it rather than pre-empting beadsView
// altogether.
func TestFirstRefreshErrorKeepsActiveFilterBox(t *testing.T) {
	var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("2")})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/")})
	m, _ = m.Update(refreshedMsg{err: errBoom{}})

	out := m.View()
	if !strings.Contains(out, "filter cars") {
		t.Errorf("an active filter box must survive a first-refresh failure\n---\n%s", out)
	}
	if !strings.Contains(out, "could not load") {
		t.Errorf("Cars tab body should still say the load failed\n---\n%s", out)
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
	if out := m.View(); !strings.Contains(out, "no cars match") {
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

// The Trains tab does its own column arithmetic — the list sizes a branch
// column from whatever width it was handed, and the card sizes a title column
// the same way — so it needs its own sweep across the degenerate widths. Zero
// and one are in the list because a terminal reports them during a resize, and
// enter is pressed because it swaps which of the two renderers is doing the
// arithmetic.
func TestTrainsTabSurvivesDegenerateWidths(t *testing.T) {
	for _, w := range []int{0, 1, 2, 20, 53, 99, 100, 120} {
		for _, h := range []int{0, 1, 5, 40} {
			_ = renderAt(t, w, h)
			_ = renderAt(t, w, h, enterKey)
			_ = renderAt(t, w, h, runeKey("j"), enterKey)
		}
	}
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
// The header is found by BRANCH, not SESSION: SESSION is dropped from the
// list whenever a status card sits beside it, which is every terminal
// splitWidth columns and over. BRANCH is in the header in both modes.
func laneTableBlock(t *testing.T, out string) (string, []string) {
	t.Helper()
	lines := strings.Split(out, "\n")
	headerIdx := -1
	for i, line := range lines {
		if strings.Contains(line, "BRANCH") {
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

func TestTreeRowsNestsChildrenUnderParents(t *testing.T) {
	rows := []beadRow{
		{Bead: yard.Bead{ID: "a"}},
		{Bead: yard.Bead{ID: "b"}},
		{Bead: yard.Bead{ID: "a.1", Parent: "a"}},
		{Bead: yard.Bead{ID: "a.2", Parent: "a"}},
		{Bead: yard.Bead{ID: "stray", Parent: "filtered-away"}},
	}
	want := []beadRow{
		{Bead: yard.Bead{ID: "a"}, Depth: 0},
		{Bead: yard.Bead{ID: "a.1"}, Depth: 1},
		{Bead: yard.Bead{ID: "a.2"}, Depth: 1},
		{Bead: yard.Bead{ID: "b"}, Depth: 0},
		{Bead: yard.Bead{ID: "stray"}, Depth: 0},
	}

	got := treeRows(rows)
	if len(got) != len(want) {
		t.Fatalf("treeRows returned %d rows, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i].ID != want[i].ID || got[i].Depth != want[i].Depth {
			t.Errorf("row %d = %s@%d, want %s@%d",
				i, got[i].ID, got[i].Depth, want[i].ID, want[i].Depth)
		}
	}
}

// Bead ids are only unique within one tracker, so two railyards can each hold
// a bead named "a" — and a bead in one naming "a" as its Parent means its own
// railyard's "a", never the other's. No parent/child edge may cross a
// railyard boundary.
//
// Written against that contract rather than against visibleBeads' shape, so it
// still fails if the per-railyard loop is ever folded back into one global
// pass over every row.
func TestTreeNeverNestsAcrossRailyards(t *testing.T) {
	first := &yard.Yard{
		Root: "/first",
		Untagged: []yard.Bead{
			{ID: "shared-id", Title: "in the first railyard", Status: "open"},
			// A real child, in the same railyard as its parent — the control.
			// Without it the test could pass on an implementation that had
			// simply stopped nesting anything at all.
			{ID: "true-child", Title: "same railyard", Status: "open", Parent: "shared-id"},
		},
	}
	second := &yard.Yard{
		Root: "/second",
		Untagged: []yard.Bead{
			{ID: "orphaned-child", Title: "names the other railyard's bead", Status: "open",
				Parent: "shared-id"},
		},
	}

	m, _ := renderMulti(t, []string{"2"}, first, second)
	rows := m.visibleBeads()

	byID := map[string]beadRow{}
	for _, r := range rows {
		byID[r.ID] = r
	}
	child, ok := byID["orphaned-child"]
	if !ok {
		t.Fatalf("the second railyard's bead is missing entirely: %+v", rows)
	}
	if child.Depth != 0 {
		t.Errorf("a bead whose Parent lives in another railyard must render at the root, got depth %d", child.Depth)
	}
	if parent, ok := byID["shared-id"]; !ok || parent.Repo != "first" {
		t.Fatalf("the first railyard's bead should still be present and its own: %+v", parent)
	}
	// The control: nesting still happens, just never across the boundary.
	if kid, ok := byID["true-child"]; !ok || kid.Depth != 1 {
		t.Errorf("a child in its parent's own railyard must still nest, got %+v", kid)
	}
}

// A malformed tracker must cost the dashboard neither a row nor a hang.
func TestTreeRowsSurvivesAParentCycle(t *testing.T) {
	got := treeRows([]beadRow{
		{Bead: yard.Bead{ID: "a", Parent: "b"}},
		{Bead: yard.Bead{ID: "b", Parent: "a"}},
	})
	if len(got) != 2 {
		t.Fatalf("a two-node cycle should still emit both rows, got %d", len(got))
	}
	seen := map[string]int{}
	for _, r := range got {
		seen[r.ID]++
	}
	if seen["a"] != 1 || seen["b"] != 1 {
		t.Errorf("each row should appear exactly once, got %v", seen)
	}
}

// The real shape yard-tst.9 has today: a dotted id, no Parent at all (it was
// deliberately detached at yard-tst's close-out under the deferred-children
// protocol), and no row for yard-tst in the pool because it is closed and
// LoadBeads excludes closed beads by default. The tree must still say where
// it came from instead of letting it read as an unrelated top-level row.
func TestTreeRowsInfersAncestryFromDottedID(t *testing.T) {
	got := treeRows([]beadRow{
		{Bead: yard.Bead{ID: "yard-tst.9", Title: "detached, deliberately"}},
		{Bead: yard.Bead{ID: "unrelated"}},
	})

	byID := map[string]beadRow{}
	for _, r := range got {
		byID[r.ID] = r
	}
	child, ok := byID["yard-tst.9"]
	if !ok {
		t.Fatalf("row went missing entirely: %+v", got)
	}
	if child.Depth != 0 {
		t.Errorf("no row exists for yard-tst here, so the child must sit at root, got depth %d", child.Depth)
	}
	if child.InferredAncestor != "yard-tst" {
		t.Errorf("InferredAncestor = %q, want %q", child.InferredAncestor, "yard-tst")
	}
	if u := byID["unrelated"]; u.InferredAncestor != "" {
		t.Errorf("a bare id must never infer an ancestor, got %q", u.InferredAncestor)
	}
}

// When the dotted id's implied ancestor DOES have a row in the pool, the
// child nests under it exactly as a real parent-child edge would — one
// occurrence of each row, one root, a connector rather than a marker. This is
// what stops inference from producing a duplicate or a second root once the
// bead pool happens to contain both halves of a dotted family.
func TestTreeRowsDottedAncestryComposesWithRealRow(t *testing.T) {
	got := treeRows([]beadRow{
		{Bead: yard.Bead{ID: "yard-flv", Title: "the lane parent"}},
		{Bead: yard.Bead{ID: "yard-flv.1", Title: "a detached child, ancestor present"}},
	})
	if len(got) != 2 {
		t.Fatalf("expected exactly 2 rows, no duplicate, got %d: %+v", len(got), got)
	}

	byID := map[string]beadRow{}
	roots := 0
	for _, r := range got {
		byID[r.ID] = r
		if r.Depth == 0 {
			roots++
		}
	}
	if roots != 1 {
		t.Errorf("composing with a present ancestor must yield exactly one root, got %d", roots)
	}
	child, ok := byID["yard-flv.1"]
	if !ok {
		t.Fatalf("child row missing: %+v", got)
	}
	if child.Depth != 1 {
		t.Errorf("child should nest one level under the present ancestor, got depth %d", child.Depth)
	}
	if child.InferredAncestor != "" {
		t.Errorf("a nested row needs no marker, its connector already says it — got InferredAncestor %q", child.InferredAncestor)
	}
}

// A real Parent edge always wins over what the id string would otherwise
// imply — inference only ever fires when Parent is empty.
func TestTreeRowsRealParentEdgeBeatsDottedInference(t *testing.T) {
	got := treeRows([]beadRow{
		{Bead: yard.Bead{ID: "a"}},
		{Bead: yard.Bead{ID: "other"}},
		{Bead: yard.Bead{ID: "a.1", Parent: "other"}},
	})
	byID := map[string]beadRow{}
	for _, r := range got {
		byID[r.ID] = r
	}
	child := byID["a.1"]
	if child.Depth != 1 {
		t.Errorf("a.1 should nest under its real Parent, got depth %d", child.Depth)
	}
	if child.InferredAncestor != "" {
		t.Errorf("a real edge must not also carry an inferred marker, got %q", child.InferredAncestor)
	}
	// Prove it landed under "other", not the id-implied "a": "a" must have
	// no children of its own.
	if a := byID["a"]; a.Depth != 0 {
		t.Errorf("'a' should be an unrelated root, got depth %d", a.Depth)
	}
}

func TestCarsListIndentsChildrenUnderParents(t *testing.T) {
	out := renderAt(t, 99, 40, runeKey("2"))
	parent := strings.Index(out, "conduit-tms-cbl ")
	child := strings.Index(out, "|-conduit-tms-cbl.13")
	if parent < 0 || child < 0 || parent > child {
		t.Errorf("child should be indented directly under its parent\n---\n%s", out)
	}
}

// The connector is the point of this bead: a flat PRI/ID/TITLE list reads as
// hierarchy-free, so the child row must carry an ASCII "|-" glyph, not just
// blank indentation a reader has to infer meaning from.
func TestCarsListShowsAsciiConnectorOnChildRow(t *testing.T) {
	out := renderAt(t, 99, 40, runeKey("2"))
	if !strings.Contains(out, "|-conduit-tms-cbl.13") {
		t.Errorf("child row should carry an ASCII '|-' connector\n---\n%s", out)
	}
	for _, boxDrawing := range []string{"├", "└", "│"} {
		if strings.Contains(out, boxDrawing) {
			t.Errorf("connectors must be ASCII only, found box-drawing glyph %q\n---\n%s", boxDrawing, out)
		}
	}
}

// The render-level counterpart to TestTreeRowsInfersAncestryFromDottedID: a
// detached dotted-id child with no ancestor row anywhere in the pool must
// show an inline marker naming where it came from, not float unexplained at
// the top level with nothing to say it belongs anywhere. Built as its own
// fixture rather than folded into fixture() — every test that counts
// fixture()'s rows would otherwise shift.
func TestCarsListShowsInferredAncestryMarker(t *testing.T) {
	y := &yard.Yard{
		Root: "/repo",
		Untagged: []yard.Bead{
			{ID: "yard-tst.9", Title: "Per-lane git sweep spawns two subprocesses", Priority: 3, Status: "open"},
		},
	}
	_, out := renderMulti(t, []string{"2"}, y)
	if !strings.Contains(out, "(under yard-tst) ") {
		t.Errorf("a detached dotted-id child should carry an inline ancestry marker\n---\n%s", out)
	}
	if strings.Contains(out, "|-yard-tst.9") {
		t.Errorf("with no ancestor row present there is nothing to nest under, so no connector should be drawn\n---\n%s", out)
	}
}

// The marker shares the title's own truncation budget rather than a budget of
// its own, so on a narrow enough pane there may not be room for both. A
// marker that ate the whole budget would hide the real title behind it —
// worse than the pre-existing guarantee that the title column always shows a
// prefix of the actual title. It must degrade away instead, the same way the
// header drops its own optional segments under width pressure.
func TestCarsListDropsAncestryMarkerRatherThanHideTheTitle(t *testing.T) {
	y := &yard.Yard{
		Root: "/repo",
		Untagged: []yard.Bead{
			{ID: "yard-tst.9", Title: "Per-lane git sweep spawns two subprocesses", Priority: 3, Status: "open"},
		},
	}
	// Narrow enough that titleW floors at 10 — well below what "(under
	// yard-tst) " (17 columns) would need to leave room for any title text.
	_, out := renderMultiAt(t, 40, []string{"2"}, y)
	if !strings.Contains(out, "Per-lane") {
		t.Errorf("the title must still render even when the marker cannot fit alongside it\n---\n%s", out)
	}
	if strings.Contains(out, "(under ya") {
		t.Errorf("a marker with no room for the title it explains must be dropped whole, not truncated mid-token\n---\n%s", out)
	}
}

// Depth-2 nesting spends 4 columns of the id cell's own 22-column budget on
// "  |-" — exactly what plain two-space-per-level indentation always spent —
// so a deep dotted family must not be able to push a narrow terminal's line
// past its width. The package's existing budget tests never exercised more
// than one level of real nesting; this pins depth 2 explicitly.
func TestCarsTreeWidthBudgetAtDepthWithConnectors(t *testing.T) {
	y := &yard.Yard{
		Root: "/repo",
		Untagged: []yard.Bead{
			{ID: "root-bead", Title: "a root bead with real descendants", Priority: 1, Status: "open"},
			{ID: "root-bead.mid-child-with-a-rather-long-slug", Title: "a middle child",
				Priority: 1, Status: "open", Parent: "root-bead"},
			{ID: "root-bead.mid-child-with-a-rather-long-slug.grandchild-deep-enough",
				Title:    "a grandchild deep enough to exercise depth 2",
				Priority: 1, Status: "open", Parent: "root-bead.mid-child-with-a-rather-long-slug"},
		},
	}
	for _, width := range []int{60, 70, 80, 100, 120} {
		var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second})
		m, _ = m.Update(tea.WindowSizeMsg{Width: width, Height: 40})
		m, _ = m.Update(refreshedMsg{multi: multiOf(y)})
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("2")})
		out := m.View()
		for _, line := range strings.Split(out, "\n") {
			if w := ansi.StringWidth(line); w > width {
				t.Errorf("width %d: beads line %q is %d columns wide", width, line, w)
			}
		}
	}
}

// 100 columns is the threshold for every tab. At or above it the detail sits
// beside the list with no keypress; below it the tab is list-only and enter
// restores the full-width detail.
// detailField is the "priority" field row rendered by beadDetail. It, not the
// bare word "priority", is what these tests look for: the header now shows
// "sort: priority" on the Cars tab too (decision 3), and a plain substring
// match on "priority" can no longer tell the two apart.
const detailField = "priority   P"

func TestCarsTabSplitsAtHundredColumns(t *testing.T) {
	if out := renderAt(t, 100, 40, runeKey("2")); !strings.Contains(out, detailField) {
		t.Errorf("at 100 columns the detail pane should sit beside the list\n---\n%s", out)
	}
	if out := renderAt(t, 99, 40, runeKey("2")); strings.Contains(out, detailField) {
		t.Errorf("below 100 columns the Cars tab is list-only\n---\n%s", out)
	}
	if out := renderAt(t, 99, 40, runeKey("2"), enterKey); !strings.Contains(out, detailField) {
		t.Errorf("enter should restore the full-width detail when collapsed\n---\n%s", out)
	}

	// Split, enter is inert: the list must not be swapped for a modal.
	out := renderAt(t, 100, 40, runeKey("2"), enterKey)
	if !strings.Contains(out, "TITLE") || !strings.Contains(out, detailField) {
		t.Errorf("enter must leave the split layout alone\n---\n%s", out)
	}
}

// Widening past the threshold with a stale detail flag must not leave the Cars
// tab showing a full-width detail the split has made redundant.
func TestResizeIntoSplitDropsTheStaleDetail(t *testing.T) {
	var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(fixture())})
	m, _ = m.Update(runeKey("2"))
	m, _ = m.Update(enterKey)
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	if out := m.View(); !strings.Contains(out, "TITLE") {
		t.Errorf("widening should return to the split list\n---\n%s", out)
	}
}

// Pressing enter while split must clear m.detail rather than just being
// ignored, or a later narrowing resurrects a full-width detail the user
// already dismissed with that same key.
func TestEnterWhileSplitClearsDetailForALaterNarrowing(t *testing.T) {
	var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(fixture())})
	m, _ = m.Update(runeKey("2"))
	m, _ = m.Update(enterKey)
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(enterKey)
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 40})
	out := m.View()
	if !strings.Contains(out, "TITLE") {
		t.Errorf("narrowing after enter cleared the flag should show the list\n---\n%s", out)
	}
	if strings.Contains(out, detailField) {
		t.Errorf("enter while split should have cleared the stale detail flag\n---\n%s", out)
	}
}

// A plain widen-then-narrow resize, with no enter pressed in between, must
// not resurrect a full-width detail opened at the earlier narrow width.
// showFullDetail's old doc comment claimed the enter handler was the only
// place m.detail is cleared, which is false: widening into split never goes
// through that handler, so the flag survived the widen and resurfaced once
// the terminal narrowed back below the split threshold with no keypress at
// all. Covers both tabs, since the Cars tab (regression-tested by
// TestResizeIntoSplitDropsTheStaleDetail and
// TestEnterWhileSplitClearsDetailForALaterNarrowing) is not the tab that
// carried the defect — the Trains tab is, and had no test of its own.
func TestResizeWidenThenNarrowWithNoEnterDropsStaleDetail(t *testing.T) {
	t.Run("cars tab", func(t *testing.T) {
		var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second})
		m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 40})
		m, _ = m.Update(refreshedMsg{multi: multiOf(fixture())})
		m, _ = m.Update(runeKey("2"))
		m, _ = m.Update(enterKey)
		m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
		m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 40})
		out := m.View()
		if !strings.Contains(out, "TITLE") {
			t.Errorf("narrowing back with no enter should show the list\n---\n%s", out)
		}
		if strings.Contains(out, detailField) {
			t.Errorf("a stale full-width detail resurfaced\n---\n%s", out)
		}
	})

	t.Run("trains tab", func(t *testing.T) {
		var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second})
		m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 40})
		m, _ = m.Update(refreshedMsg{multi: multiOf(fixture())})
		m, _ = m.Update(enterKey)
		m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
		m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 40})
		out := m.View()
		if !strings.Contains(out, "BRANCH") {
			t.Errorf("narrowing back with no enter should show the list\n---\n%s", out)
		}
		if strings.Contains(out, trainCardField) {
			t.Errorf("a stale full-width card resurfaced\n---\n%s", out)
		}
	})
}

// frameRows is how many rows a rendered frame occupies on screen.
func frameRows(view string) int { return len(splitBlock(view)) }

// A frame must stay at least one row short of the window. Bubble Tea redraws
// the whole thing every tick, so one row too many scrolls the tab strip off
// the top and it does not come back — the failure termSize()'s own comment
// describes, and the reason every tab renders short by one.
//
// The boxed panes are what put this at risk. A box pads to a fixed interior
// where the layout it replaced was content-driven and normally rendered well
// under its ceiling, so anything drawn OUTSIDE the box — the untagged hint
// below it, the filter line above it — used to be absorbed by slack that is
// no longer there. Each case below is a frame that overflowed once the panes
// were boxed, at sizes an ordinary terminal actually is.
func TestSplitFramesFitTheWindow(t *testing.T) {
	sizes := [][2]int{{100, 40}, {120, 30}, {100, 24}, {160, 50}}
	cases := []struct {
		name string
		keys []tea.KeyMsg
	}{
		// The fixture carries an untagged car, so the hint renders under the
		// boxes and costs the two rows paneRows has to reserve.
		{"trains, untagged hint below the panes", nil},
		{"cars", []tea.KeyMsg{runeKey("2")}},
		// "/" opens the filter, which prepends a line ABOVE the boxes.
		{"cars, filter line above the panes", []tea.KeyMsg{runeKey("2"), runeKey("/")}},
		{"cars, filter carrying a value", []tea.KeyMsg{runeKey("2"), runeKey("/"), runeKey("fan")}},
	}
	for _, c := range cases {
		for _, wh := range sizes {
			t.Run(fmt.Sprintf("%s at %dx%d", c.name, wh[0], wh[1]), func(t *testing.T) {
				out := renderAt(t, wh[0], wh[1], c.keys...)
				if got := frameRows(out); got >= wh[1] {
					t.Errorf("frame is %d rows in a %d-row window; it must stay a row short or the tab strip scrolls away\n---\n%s",
						got, wh[1], out)
				}
			})
		}
	}
}

// The detail pane has no column-header row of its own, so its box interior is
// one row taller than the list's budget — and its truncation marker has to
// fire on the row the box actually ends at. Firing early leaves the bottom of
// the pane visibly blank; firing late puts the marker on a row the box clips,
// which hides cars while losing the only line that says so.
func TestDetailPaneFillsItsBox(t *testing.T) {
	y := fixture()
	for i := range 40 {
		y.Lanes[0].Beads = append(y.Lanes[0].Beads, yard.Bead{
			ID: fmt.Sprintf("conduit-tms-%03d", i), Title: fmt.Sprintf("Car number %d", i), Priority: 2,
		})
	}

	var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(y)})
	out := m.View()

	lines := splitBlock(ansi.Strip(out))
	// The pane's last interior row is the one directly above the box's bottom
	// edge, found by the corner glyph rather than by counting rows here.
	bottom := -1
	for i, l := range lines {
		if strings.Contains(l, string(paneRule.BottomRight)) {
			bottom = i
		}
	}
	if bottom < 1 {
		t.Fatalf("no bottom edge in the frame\n---\n%s", out)
	}
	if last := lines[bottom-1]; !strings.Contains(last, "… ") {
		t.Errorf("the pane's last interior row is %q, want the \"… N more\" marker: "+
			"the card must fill its box, not stop a row short of it\n---\n%s", last, out)
	}
}

func TestPaneWidthsFitTheirTotal(t *testing.T) {
	for _, total := range []int{splitWidth, 120, 200} {
		left, right := paneWidths(total)
		if left < 40 || right < 30 {
			t.Errorf("paneWidths(%d) = %d/%d, below the floors", total, left, right)
		}
		if left+right+paneChrome > total {
			t.Errorf("paneWidths(%d) = %d/%d, wider than the terminal", total, left, right)
		}
	}
}

// Below splitWidth, paneWidths is unreached by the Cars tab today, but a
// second caller (the Trains tab) is coming, so it must stay total and
// non-negative for the whole sub-threshold range rather than just the widths
// splitPanes() currently gates on. The 40/30 floors do not apply down here —
// the right floor wins and the left pane gets whatever remains — so only
// non-negativity and fitting the total are asserted.
func TestPaneWidthsNonNegativeBelowSplit(t *testing.T) {
	for _, total := range []int{0, 1, 30, 60, 72, 99} {
		left, right := paneWidths(total)
		if left < 0 || right < 0 {
			t.Errorf("paneWidths(%d) = %d/%d, negative", total, left, right)
		}
		if total >= paneChrome && left+right+paneChrome > total {
			t.Errorf("paneWidths(%d) = %d/%d, wider than the terminal", total, left, right)
		}
	}
}

// padANSI must count display columns, not bytes: pad() counts every escape in a
// styled string as visible width, which is why the panes cannot use it. The
// escape is written out rather than taken from lipgloss, which strips colour
// when the tests run without a terminal.
func TestPadANSIDiscountsEscapes(t *testing.T) {
	const styled = "\x1b[38;5;147mab\x1b[0m"
	got := padANSI(styled, 5)
	if n := ansi.StringWidth(got); n != 5 {
		t.Errorf("padANSI width = %d, want 5 (got %q)", n, got)
	}
	if pad(styled, 5) == got {
		t.Error("pad() should have under-padded the styled string; the test proves nothing")
	}
}

// truncANSIMark must never hand back a result wider than n, however narrow n
// is — including narrower than the marker itself and n <= 0 — and it must
// count a styled input's display width rather than its byte length.
func TestTruncANSIMarkNeverExceedsWidth(t *testing.T) {
	const styled = "\x1b[38;5;147mchanges requested · checks failing\x1b[0m"
	for _, n := range []int{-3, 0, 1, 2, 5, 10, 20, 40, 100} {
		got := truncANSIMark(styled, n)
		if w := ansi.StringWidth(got); w > n && n > 0 {
			t.Errorf("truncANSIMark(styled, %d) width = %d, exceeds n\n---\n%q", n, w, got)
		}
		if n <= 0 && got != "" {
			t.Errorf("truncANSIMark(styled, %d) = %q, want empty", n, got)
		}
	}
}

// A value that already fits must come back untouched — no marker appended to
// a string that was never cut.
func TestTruncANSIMarkLeavesShortValuesAlone(t *testing.T) {
	const short = "busy"
	if got := truncANSIMark(short, 20); got != short {
		t.Errorf("truncANSIMark(%q, 20) = %q, want unchanged", short, got)
	}
}

// cardField's callers may hand in a value that has already been through
// lipgloss — prStyle(...).Render(lanePRLine(l)), statusStyle(...).Render(...)
// — and lipgloss emits its escape codes even around an empty string:
// Render("") comes back as several bytes of SGR, not "". A guard that tests
// the raw bytes sees those escapes as content and never shows the em-dash.
//
// The styled-empty value below is a literal escape string rather than an
// actual styFaint.Render("") call on purpose: under `go test`, stdout is not
// a TTY, so lipgloss's global renderer resolves to the ascii profile and
// every Render() is the identity function — a test that called Render("")
// would get back "" and assert nothing about the bug at all.
func TestCardFieldTreatsAStyledEmptyValueAsUnavailable(t *testing.T) {
	const styledEmpty = "\x1b[38;5;240m\x1b[0m" // what lipgloss returns for Render("")
	if got := cardField("pr", styledEmpty, 60); !strings.Contains(got, "—") {
		t.Errorf("cardField with styled-empty value = %q, want an em-dash", got)
	}

	// Negative half, so the positive one is not vacuous: a styled value that
	// carries real text must render that text, not get swept into the same
	// "empty" bucket just because it is wrapped in escapes.
	const styledText = "\x1b[38;5;240mopen\x1b[0m"
	got := cardField("status", styledText, 60)
	if strings.Contains(got, "—") {
		t.Errorf("cardField with styled non-empty value = %q, should not show the em-dash", got)
	}
	if !strings.Contains(got, "open") {
		t.Errorf("cardField with styled non-empty value = %q, want it to keep its text", got)
	}
}

// Each pane is a closed box with its name set into the top edge, not a pair of
// blocks with a rule between them — and, like the divider it replaced, the box
// appears only once the pane splits and is gone below the threshold. Both Cars
// and Trains go through boxPanes, so both are checked.
func TestPaneBoxesAppearOnlyWhenSplit(t *testing.T) {
	for _, tc := range []struct {
		name  string
		keys  []tea.KeyMsg
		title string
	}{
		{"lanes", nil, "Trains"},
		{"beads", []tea.KeyMsg{runeKey("2")}, "Cars"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wide := renderAt(t, 120, 40, tc.keys...)
			// The list box is named for its tab, the detail box for what it
			// holds. A left-flush title one rule character in from the corner
			// is the shape this asserts, not merely that the name appears.
			for _, want := range []string{"╭─ " + tc.title + " ─", "╭─ Detail ─", "╰", "│"} {
				if !strings.Contains(wide, want) {
					t.Errorf("split %s view is missing %q\n---\n%s", tc.name, want, wide)
				}
			}

			narrow := renderAt(t, 90, 40, tc.keys...)
			for _, glyph := range []string{"╭", "╮", "╰", "╯", "│"} {
				if strings.Contains(narrow, glyph) {
					t.Errorf("%s view below split width must not draw a box, found %q\n---\n%s",
						tc.name, glyph, narrow)
				}
			}
		})
	}
}

// box's own geometry, away from a whole rendered frame: exact glyphs, exact
// dimensions, and the two cases where content and frame disagree about size.
func TestBoxGeometry(t *testing.T) {
	t.Run("title set into the top edge", func(t *testing.T) {
		// The shape the preview pinned: one rule character, then the name
		// with a space each side, then rule out to the corner.
		got := box("ab\n", 8, 1, "Cars")
		want := "╭─ Cars ─╮\n│ab      │\n╰────────╯\n"
		if got != want {
			t.Errorf("box = %q, want %q", got, want)
		}
	})

	t.Run("a title that does not fit is dropped, not cut", func(t *testing.T) {
		// One column short of the name plus its rule and spaces. A cut title
		// would read as a different pane's name, so the edge goes plain.
		got := box("", 6, 1, "Cars")
		if want := "╭──────╮\n│      │\n╰──────╯\n"; got != want {
			t.Errorf("box = %q, want %q", got, want)
		}
		// One column more and it fits, so the boundary is where it is because
		// of the geometry and not because titles were disabled at this size.
		if got := box("", 7, 1, "Cars"); !strings.Contains(got, "╭─ Cars ╮") {
			t.Errorf("box at the exact fitting width = %q, want the title set in", got)
		}
	})

	t.Run("content taller than the box is clipped", func(t *testing.T) {
		got := box("1\n2\n3\n4\n", 3, 2, "")
		if want := "╭───╮\n│1  │\n│2  │\n╰───╯\n"; got != want {
			t.Errorf("box = %q, want %q", got, want)
		}
	})

	t.Run("content shorter than the box is padded", func(t *testing.T) {
		// Blank rows are rendered out to the full width rather than left
		// ragged: the right-hand border has to land in the same column on
		// every row, including the rows with nothing in them.
		got := box("x\n", 3, 3, "")
		if want := "╭───╮\n│x  │\n│   │\n│   │\n╰───╯\n"; got != want {
			t.Errorf("box = %q, want %q", got, want)
		}
	})

	t.Run("an over-wide line is cut with a marker", func(t *testing.T) {
		if got := box("aaaaaa\n", 4, 1, ""); !strings.Contains(got, "│aaa>│") {
			t.Errorf("box = %q, want the over-wide line cut with a visible marker", got)
		}
	})

	t.Run("degenerate dimensions do not panic", func(t *testing.T) {
		for _, d := range [][2]int{{0, 3}, {3, 0}, {-1, -1}} {
			if got := box("x\n", d[0], d[1], "T"); got != "" {
				t.Errorf("box(innerW=%d, innerH=%d) = %q, want nothing", d[0], d[1], got)
			}
		}
	})
}

// The two panes are boxed independently with a gap between them, not joined on
// a shared edge: one border doing duty as two panes' walls reads as a single
// table with a column rule, which is the shape the split is explicitly not.
func TestBoxPanesGapsRatherThanSharesAnEdge(t *testing.T) {
	got := boxPanes("aaaaaaaa\nbb\n", "R1\n", 4, 2, 2, "L", "R")
	want := "╭─ L ╮ ╭──╮\n" +
		"│aaa>│ │R1│\n" +
		"│bb  │ │  │\n" +
		"╰────╯ ╰──╯\n"
	if got != want {
		t.Errorf("boxPanes = %q, want %q", got, want)
	}
}

// hRule draws the border between the header and the body at exactly the
// widths TestHeaderFitsWidthBudget already exercises, so the two share
// evidence that the header's own width policy and the new rule agree on
// what "fits" means.
func TestHRuleFitsWidthBudget(t *testing.T) {
	for _, width := range []int{60, 70, 80, 100, 120} {
		var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second, AllRepos: true})
		m, _ = m.Update(tea.WindowSizeMsg{Width: width, Height: 40})
		m, _ = m.Update(refreshedMsg{multi: multiOf(fixture(), otherRepoFixture())})

		view := m.View()
		lines := strings.Split(view, "\n")
		if len(lines) < 2 {
			t.Fatalf("width %d: view has no second line: %q", width, view)
		}
		rule := lines[1]
		if w := ansi.StringWidth(rule); w != width {
			t.Errorf("width %d: rule line %q is %d columns wide, want %d", width, rule, w, width)
		}
		if strings.ReplaceAll(rule, paneRule.Top, "") != "" {
			t.Errorf("width %d: rule line %q contains something other than the rule glyph", width, rule)
		}
	}
}

// hRule must still emit the header/body separator row at width<=0 rather
// than dropping it — reachable in practice when a refresh error arrives
// before the first WindowSizeMsg, so m.width is still its zero value. Before
// the pane-border work, both call sites emitted an unconditional blank line
// regardless of width; a bare "" here silently loses that row and runs the
// header and body together.
func TestHRuleAtZeroWidthStillEmitsASeparator(t *testing.T) {
	var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second})
	m, _ = m.Update(refreshedMsg{err: errBoom{}})

	out := m.View()
	lines := strings.Split(out, "\n")
	if len(lines) < 3 {
		t.Fatalf("view has too few lines to carry a separator\n---\n%s", out)
	}
	if lines[1] != "" {
		t.Errorf("line after the header should be a blank separator, got %q\n---\n%s", lines[1], out)
	}
}

// hRule itself, directly: width<=0 (both zero and negative) must return a
// bare newline, not an empty string, so callers that used to unconditionally
// emit a blank-line separator keep doing so.
func TestHRuleReturnsBlankLineAtNonPositiveWidth(t *testing.T) {
	for _, width := range []int{0, -1, -20} {
		m := Model{width: width}
		if got := m.hRule(); got != "\n" {
			t.Errorf("hRule() at width %d = %q, want %q", width, got, "\n")
		}
	}
}

// sortRows must order siblings within their own level and never let that
// sort spill across levels: a low-priority (or otherwise "first") child must
// stay bound directly under its parent rather than floating to the front of
// the whole list. Each order key below yields a different root permutation,
// which is the point — a bug that ignores the order key entirely would still
// pass a single-key test.
func TestSortRowsOrdersWithinLevelOnly(t *testing.T) {
	fixtureRows := func() []beadRow {
		return []beadRow{
			{Bead: yard.Bead{ID: "a-row", Priority: 2, Status: "bbb", UpdatedAt: "2023-06-01T00:00:00Z"}},
			{Bead: yard.Bead{ID: "b-row", Priority: 0, Status: "ccc", UpdatedAt: "2024-06-01T00:00:00Z"}},
			{Bead: yard.Bead{ID: "c-row", Priority: 1, Status: "aaa", UpdatedAt: "2022-06-01T00:00:00Z"}},
			// The most urgent, most recent, alphabetically-first row of all —
			// and it is a child. If sorting ever flattens the hierarchy, this
			// is the row that will float to position 0.
			{Bead: yard.Bead{ID: "a-row.child", Priority: 0, Status: "zzz", UpdatedAt: "2025-06-01T00:00:00Z", Parent: "a-row"}},
		}
	}

	cases := []struct {
		order sortOrder
		want  []string
	}{
		{orderPriority, []string{"b-row", "c-row", "a-row", "a-row.child"}},
		{orderStatus, []string{"c-row", "a-row", "a-row.child", "b-row"}},
		{orderUpdated, []string{"b-row", "a-row", "a-row.child", "c-row"}},
		{orderID, []string{"a-row", "a-row.child", "b-row", "c-row"}},
	}

	for _, tc := range cases {
		rows := fixtureRows()
		sortRows(rows, tc.order)
		got := treeRows(rows)

		if len(got) != len(tc.want) {
			t.Fatalf("order %s: got %d rows, want %d", tc.order, len(got), len(tc.want))
		}
		for i, id := range tc.want {
			if got[i].ID != id {
				t.Errorf("order %s: row %d = %s, want %s", tc.order, i, got[i].ID, id)
			}
		}
		for i, r := range got {
			if r.ID == "a-row.child" && (i == 0 || got[i-1].ID != "a-row") {
				t.Errorf("order %s: child floated away from directly under its parent: %v", tc.order, got)
			}
		}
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
	return renderMultiAt(t, 120, keys, ys...)
}

// renderMultiAt is renderMulti at a chosen width, for the tests that care
// which side of the split threshold they are on.
func renderMultiAt(t *testing.T, width int, keys []string, ys ...*yard.Yard) (Model, string) {
	t.Helper()
	var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second, AllRepos: true})
	m, _ = m.Update(tea.WindowSizeMsg{Width: width, Height: 40})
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
		"4 trains",          // three trains plus an orphan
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
	// List-only: beside a status card the card's own worktree path would
	// answer the "/repo" scan below without a group header existing.
	out := renderAt(t, 99, 40)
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

// The header names the key ('o') alongside the order, per decision 3's "the
// current order is shown in the header so the key is discoverable".
func TestHeaderShowsCurrentOrderAndKey(t *testing.T) {
	out := render(t, "2")
	if !strings.Contains(out, "sort: priority (o)") {
		t.Errorf("header should show the default order and the key that cycles it\n---\n%s", out)
	}
	out = render(t, "2", "o")
	if !strings.Contains(out, "sort: status (o)") {
		t.Errorf("'o' should cycle to the next order\n---\n%s", out)
	}
}

// Without this, 'o' would leave the cursor on the same numeric row index
// after the reshuffle, silently landing on a different bead than the one the
// user had selected — and swapping the split pane's detail out from under
// them.
func TestReorderKeepsCursorOnTheSameBead(t *testing.T) {
	before := cursorLine(t, render(t, "2"))
	if !strings.Contains(before, "conduit-tms-ohxu") {
		t.Fatalf("expected the default priority order to select ohxu first, got %q", before)
	}

	after := cursorLine(t, render(t, "2", "o"))
	if !strings.Contains(after, "conduit-tms-ohxu") {
		t.Errorf("reordering should keep the cursor on the same bead, got %q", after)
	}
}

// The "Cars (N)" badge must count matches, not the ancestor chain a filter
// keeps visible for context — otherwise a filter that hits exactly one bead
// nested two levels deep would claim to have matched three.
func TestHeaderCountReflectsMatchesNotAncestors(t *testing.T) {
	out := render(t, "2", "/", "audience")
	if !strings.Contains(out, "Cars (1)") {
		t.Errorf("header should count only the match, not the dimmed ancestor kept for context\n---\n%s", out)
	}
}

// filterRows is the '/' behaviour at the data layer: a match survives, and so
// does every ancestor on its way to the root — dimmed, not dropped, since
// that is the context the old flat-drop behaviour lost.
func TestFilterRowsKeepsAncestorChainDimmed(t *testing.T) {
	rows := []beadRow{
		{Bead: yard.Bead{ID: "p", Title: "parent"}},
		{Bead: yard.Bead{ID: "p.c", Title: "child needle", Parent: "p"}},
		{Bead: yard.Bead{ID: "other", Title: "unrelated"}},
	}
	out := filterRows(rows, "needle")

	byID := map[string]beadRow{}
	for _, r := range out {
		byID[r.ID] = r
	}

	if r, ok := byID["p.c"]; !ok || r.Dimmed {
		t.Errorf("the match itself must be present and not dimmed: %+v", out)
	}
	if r, ok := byID["p"]; !ok || !r.Dimmed {
		t.Errorf("the match's ancestor must be present and dimmed: %+v", out)
	}
	if _, ok := byID["other"]; ok {
		t.Errorf("a row that is neither a match nor an ancestor of one must be dropped: %+v", out)
	}
}

// End-to-end through the model: filtering on a child's title must keep its
// parent's title on screen too, even though the parent's own text never
// matched the query.
func TestFilterKeepsAncestorChainVisible(t *testing.T) {
	out := render(t, "2", "/", "audience")
	if !strings.Contains(out, "conduit-tms-cbl.13") {
		t.Errorf("filter should keep the match\n---\n%s", out)
	}
	if !strings.Contains(out, "Broadcast fan-out") {
		t.Errorf("filter should keep the match's ancestor visible for context\n---\n%s", out)
	}
	if strings.Contains(out, "conduit-tms-ohxu") {
		t.Errorf("a row that is neither a match nor an ancestor should still be dropped\n---\n%s", out)
	}
}

// The filter reset used to always park the cursor at row 0 — correct when
// filterRows dropped non-matching rows outright, but wrong now that it keeps
// a match's ancestor chain visible-but-dimmed: row 0 is often that dimmed
// ancestor, and the split detail pane would then describe a bead the user
// never searched for. The cursor must land on the actual match instead.
func TestFilterResetsCursorToFirstMatchNotAncestor(t *testing.T) {
	out := render(t, "2", "/", "audience")
	line := cursorLine(t, out)
	if !strings.Contains(line, "conduit-tms-cbl.13") {
		t.Errorf("cursor should land on the real match, not its dimmed ancestor, got %q\n---\n%s", line, out)
	}
	if strings.Contains(line, "Broadcast fan-out") {
		t.Errorf("cursor should not be parked on the dimmed ancestor row, got %q", line)
	}
}

// esc clears the filter entirely, so the cursor must snap back to the
// unfiltered list's own first row rather than staying at whatever numeric
// index it held while a match was selected inside the (shorter, differently
// ordered) filtered list. The two cursor resets happen to agree on 0 here —
// esc's is a literal 0, since clearing the query leaves nothing dimmed — but
// this pins the observable behaviour regardless of which of them produced it.
func TestFilterEscRestoresCursorToDefaultFirstRow(t *testing.T) {
	var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(fixture())})
	m, _ = m.Update(runeKey("2"))
	m, _ = m.Update(runeKey("/"))
	m, _ = m.Update(runeKey("audience"))
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})

	line := cursorLine(t, m.View())
	if !strings.Contains(line, "conduit-tms-ohxu") {
		t.Errorf("esc should clear the filter and restore the default (priority-order) first row, got %q\n---\n%s", line, m.View())
	}
}

// A filter matching nothing empties the row slice entirely. The reset must
// not panic reaching into it, and the header must report zero matches.
func TestFilterMatchingNothingIsSafe(t *testing.T) {
	out := render(t, "2", "/", "nosuchbeadanywhere")
	if !strings.Contains(out, "Cars (0)") {
		t.Errorf("header should report zero matches\n---\n%s", out)
	}
	if line := cursorLine(t, out); line != "" {
		t.Errorf("no row should carry the cursor mark when nothing matches, got %q", line)
	}
}

// cursorLine returns the row carrying the cursor mark ("> "), or "" if none
// does. HasPrefix, not Contains: the cursor mark is ASCII now, so a row
// whose title happened to contain "> " would otherwise answer for the
// selected one. The pane's own left border is stripped first — split rows
// begin at the border, and the mark is still the first thing INSIDE the box.
func cursorLine(t *testing.T, out string) string {
	t.Helper()
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(strings.TrimPrefix(ansi.Strip(l), paneRule.Left), cursorMark) {
			return l
		}
	}
	return ""
}

func TestWrapLineBreaksOnWordBoundaries(t *testing.T) {
	got := wrapLine("aaaa bbbb cccc", 9)
	want := []string{"aaaa bbbb", "cccc"}
	if len(got) != len(want) {
		t.Fatalf("wrapLine = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("wrapLine[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

// A single token wider than the limit cannot be broken on a word boundary, so
// wrapLine must hard-break it across rows instead — every row within the
// limit, and no character lost, which is what tells this apart from a
// truncating fallback.
func TestWrapLineHardBreaksAnUnbreakableWord(t *testing.T) {
	const word = "supercalifragilisticexpialidocious"
	got := wrapLine(word, 10)
	if len(got) < 2 {
		t.Fatalf("a word wider than the limit should wrap across rows, got %v", got)
	}
	for i, l := range got {
		if w := ansi.StringWidth(l); w > 10 {
			t.Errorf("wrapLine[%d] = %q exceeds the limit (width %d)", i, l, w)
		}
	}
	if joined := strings.Join(got, ""); joined != word {
		t.Errorf("wrapping an unbreakable word must not lose characters: got %q, want %q", joined, word)
	}
}

// The regression this guards: in split mode a long description line used to
// truncate to ~41 columns with no way to read the rest, because 'enter' is
// deliberately inert above the split threshold (decision 2). The fix is to
// soft-wrap instead of truncate, so the tail of a long line must survive
// intact, on a later row of the same pane.
func TestLongDescriptionLinesSoftWrapInsteadOfTruncating(t *testing.T) {
	long := "This description line is intentionally far longer than the detail " +
		"pane's narrow column budget so it would previously have been cut off " +
		"before ever reaching THEMARKER at its tail end."
	y := &yard.Yard{
		Root: "/repo",
		Untagged: []yard.Bead{
			{ID: "wrap-me", Title: "Needs wrapping", Priority: 1, Status: "open", Descriptio: long},
		},
	}
	var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 40}) // at the split threshold
	m, _ = m.Update(refreshedMsg{multi: multiOf(y)})
	m, _ = m.Update(runeKey("2"))
	out := m.View()

	if !strings.Contains(out, "THEMARKER") {
		t.Fatalf("a long description line should wrap, not truncate away its tail\n---\n%s", out)
	}

	lines := strings.Split(out, "\n")
	startLine, endLine := -1, -1
	for i, l := range lines {
		if strings.Contains(l, "intentionally") {
			startLine = i
		}
		if strings.Contains(l, "THEMARKER") {
			endLine = i
		}
	}
	if startLine == -1 || endLine == -1 {
		t.Fatalf("expected both the start and the tail of the description present\n---\n%s", out)
	}
	if startLine == endLine {
		t.Errorf("a long description line should wrap onto multiple rows, not stay on one\n---\n%s", out)
	}
}

// The regression this guards (yard-53l): beadDetail budgeted its description
// with limit := m.bodyHeight()-10 and only truncated `if limit > 0`. On a
// terminal 16 rows or shorter that budget goes non-positive, the guard never
// fires, and the whole description renders — scrolling the tab bar and
// header off the top of the frame. 80x14 on the Cars tab with enter pressed
// is the measured reproduction: below the 100-column split threshold no pane
// box is drawn at all, so there is no outer row clip to fall back on and only
// beadDetail's own clamp can save it. The fix clamps the budget to
// max(1, m.bodyHeight()-10).
func TestBeadDetailFitsHeightBudgetOnShortTerminals(t *testing.T) {
	var lines []string
	for i := 1; i <= 40; i++ {
		lines = append(lines, fmt.Sprintf("line %d of a description long enough to overflow a short terminal", i))
	}
	desc := strings.Join(lines, "\n")
	y := &yard.Yard{
		Root: "/repo",
		Untagged: []yard.Bead{
			{ID: "long-desc", Title: "Has a long description", Priority: 1, Status: "open", Descriptio: desc},
		},
	}
	for _, height := range []int{14, 16, 20, 40} {
		var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second})
		m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: height})
		m, _ = m.Update(refreshedMsg{multi: multiOf(y)})
		m, _ = m.Update(runeKey("2"))
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		out := m.View()

		got := strings.Split(strings.TrimRight(out, "\n"), "\n")
		if len(got) > height {
			t.Errorf("height %d: detail frame is %d lines, want <= %d\n---\n%s", height, len(got), height, out)
		}
	}
}

// trainCardField is the "worktree" field row rendered by trainCard. It, not
// the branch name or the status word, is what these tests look for: those two
// also appear in the train list, so a substring match on either cannot tell a
// card-beside-the-list apart from a list on its own. This label appears only
// in the card.
const trainCardField = "worktree  "

func TestTrainsTabSplitsAtHundredColumns(t *testing.T) {
	if out := renderAt(t, 100, 40); !strings.Contains(out, trainCardField) {
		t.Errorf("at 100 columns the status card should sit beside the list\n---\n%s", out)
	}
	if out := renderAt(t, 99, 40); strings.Contains(out, trainCardField) {
		t.Errorf("below 100 columns the Trains tab is list-only\n---\n%s", out)
	}
	if out := renderAt(t, 99, 40, enterKey); !strings.Contains(out, trainCardField) {
		t.Errorf("enter should restore the full-width card when collapsed\n---\n%s", out)
	}

	// Split, enter is inert: the list must not be swapped for a modal.
	out := renderAt(t, 100, 40, enterKey)
	if !strings.Contains(out, "BRANCH") || !strings.Contains(out, trainCardField) {
		t.Errorf("enter must leave the split layout alone\n---\n%s", out)
	}
}

// Selection follows the cursor with no keypress to confirm it, so moving down
// must swap the card as well as the highlight. The markers are card-only in
// split mode: the attention message and the "+N more" session marker both live
// in the card once the list has dropped its SESSION column.
func TestTrainCardFollowsTheCursor(t *testing.T) {
	first := renderAt(t, 120, 40)
	if !strings.Contains(first, "needs permission to use Bash") {
		t.Errorf("the first train's card should be showing\n---\n%s", first)
	}
	if strings.Contains(first, "+1 more") {
		t.Errorf("the first train has one session; nothing to count\n---\n%s", first)
	}

	second := renderAt(t, 120, 40, runeKey("j"))
	if !strings.Contains(second, "+1 more") {
		t.Errorf("moving down should show the second train's two sessions\n---\n%s", second)
	}
	if strings.Contains(second, "needs permission to use Bash") {
		t.Errorf("the first train's attention message should be gone\n---\n%s", second)
	}
}

// cardFixture is local on purpose: it pins the two extremes the shared
// fixture() cannot carry at once — a train with no session, no PR and no
// context reading, and a train with every source populated.
func cardFixture() *yard.Yard {
	tokens := 329723
	fiveMinutesAgo := time.Now().Add(-5 * time.Minute).UnixMilli()
	return &yard.Yard{
		Root: "/repo",
		Lanes: []yard.Lane{
			{
				Branch:   "feat/every-source",
				Worktree: yard.Worktree{Path: "/repo.feat-every-source", Head: "abcdef0123456789"},
				Sessions: []yard.Session{{
					Name: "driver", Status: "busy",
					StatusUpdatedAt: fiveMinutesAgo,
					ContextTokens:   &tokens,
				}},
				PR: &yard.PR{
					Number: 42, State: "OPEN", IsDraft: true,
					ReviewDecision: "CHANGES_REQUESTED", ChecksState: "failure",
				},
				Beads: []yard.Bead{
					{ID: "yard-abc.1", Title: "Loaded car", Priority: 1, Status: "open"},
				},
			},
			{
				Branch:   "feat/nothing-known",
				Worktree: yard.Worktree{Path: "/repo.feat-nothing-known", Head: "0123456789abcdef"},
				Beads: []yard.Bead{
					{ID: "yard-abc.2", Title: "Unattended car", Priority: 2, Status: "open"},
				},
			},
		},
	}
}

// Every source degrades independently: one that cannot be read blanks its own
// line's value and leaves the rest of the card standing. An omitted row would
// read as a field that does not exist and a zero as a measurement of zero, so
// the unavailable value is an em-dash and the row stays.
func TestTrainCardDegradesFieldByField(t *testing.T) {
	y := cardFixture()
	var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second})
	// Wide enough that the right pane fits the longest field value intact:
	// the pane's own box trims a card line to its width, which is right, but
	// it would make these assertions about pane width rather than about the
	// card.
	m, _ = m.Update(tea.WindowSizeMsg{Width: 200, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(y)})

	// unavailable renders the row cardField produces for a source it could not
	// read, built from the same label padding the card uses.
	unavailable := func(label string) string { return "  " + pad(label, 10) + " —" }

	// The train with no session, no PR and no context reading. sortLanes puts
	// the one with a live session first, so this is the second row.
	m, _ = m.Update(runeKey("j"))
	bare := m.View()
	for _, want := range []string{
		"feat/nothing-known",       // the branch still names the card
		"unattended",               // Lane.Status() answers even with no session
		"CARS",                     // the cars section survives
		"Unattended car",           // and still lists them
		unavailable("agent"),       // no session
		unavailable("git"),         // no collector yet — a later lane fills it
		unavailable("pr"),          // no PR joined onto the branch
		unavailable("context"),     // no session, so no transcript to read
		"/repo.feat-nothing-known", // the sources that DO answer still do
	} {
		if !strings.Contains(bare, want) {
			t.Errorf("degraded card missing %q\n---\n%s", want, bare)
		}
	}

	// The train with every source present. Only the git slot is blank, because
	// nothing collects it yet.
	m, _ = m.Update(runeKey("k"))
	full := m.View()
	for _, want := range []string{
		"feat/every-source",
		"driver",
		"5m in status",
		"#42 · open · draft · changes requested · checks failing",
		"329,723 tokens",
		"/repo.feat-every-source",
		"abcdef01", // head, shortened
		"Loaded car",
	} {
		if !strings.Contains(full, want) {
			t.Errorf("populated card missing %q\n---\n%s", want, full)
		}
	}
	for _, unwanted := range []string{
		unavailable("agent"), unavailable("pr"), unavailable("context"),
	} {
		if strings.Contains(full, unwanted) {
			t.Errorf("populated card should not blank %q\n---\n%s", unwanted, full)
		}
	}
	if !strings.Contains(full, unavailable("git")) {
		t.Errorf("the git slot renders blank until a later lane fills it\n---\n%s", full)
	}
}

// The builders are total: each returns "" for a source it cannot read, and
// none of them may dereference a nil pointer to find that out.
func TestCardLineBuildersDegradeWithoutPanicking(t *testing.T) {
	tokens := 1200
	withSession := func(s yard.Session) yard.Lane { return yard.Lane{Sessions: []yard.Session{s}} }

	agent := []struct {
		name string
		lane yard.Lane
		want string
	}{
		{"no session", yard.Lane{}, ""},
		{"named and busy", withSession(yard.Session{Name: "driver", Status: "busy"}),
			"driver · busy · just now in status"},
		{"status unknown", withSession(yard.Session{Name: "driver"}),
			"driver · just now in status"},
		{"two sessions", yard.Lane{Sessions: []yard.Session{
			{Name: "a", Status: "busy"}, {Name: "b", Status: "idle"},
		}}, "a · busy · just now in status  +1 more"},
	}
	for _, tc := range agent {
		if got := laneAgentLine(tc.lane); got != tc.want {
			t.Errorf("laneAgentLine(%s) = %q, want %q", tc.name, got, tc.want)
		}
	}

	pr := []struct {
		name string
		lane yard.Lane
		want string
	}{
		{"no pr", yard.Lane{}, ""},
		{"bare", yard.Lane{PR: &yard.PR{Number: 7}}, "#7"},
		{"open and passing", yard.Lane{PR: &yard.PR{
			Number: 7, State: "OPEN", ChecksState: "success",
		}}, "#7 · open · checks passing"},
		{"everything", yard.Lane{PR: &yard.PR{
			Number: 7, State: "MERGED", IsDraft: true,
			ReviewDecision: "REVIEW_REQUIRED", ChecksState: "pending",
		}}, "#7 · merged · draft · review required · checks pending"},
		{"approved", yard.Lane{PR: &yard.PR{
			Number: 7, State: "CLOSED", ReviewDecision: "APPROVED", ChecksState: "failure",
		}}, "#7 · closed · approved · checks failing"},
	}
	for _, tc := range pr {
		if got := lanePRLine(tc.lane); got != tc.want {
			t.Errorf("lanePRLine(%s) = %q, want %q", tc.name, got, tc.want)
		}
	}

	ctx := []struct {
		name string
		lane yard.Lane
		want string
	}{
		{"no session", yard.Lane{}, ""},
		{"session without a reading", withSession(yard.Session{Name: "driver"}), ""},
		{"session with a reading", withSession(yard.Session{Name: "driver", ContextTokens: &tokens}),
			"1,200 tokens"},
	}
	for _, tc := range ctx {
		if got := laneContextLine(tc.lane); got != tc.want {
			t.Errorf("laneContextLine(%s) = %q, want %q", tc.name, got, tc.want)
		}
	}

	// The git slot now has a source. A lane with no state read still blanks
	// that one line — the degradation the card is built around — while a
	// lane that has one reads in the same words the full-width detail used
	// before the card subsumed it.
	git := []struct {
		name string
		lane yard.Lane
		want string
	}{
		{"no state read", yard.Lane{}, ""},
		{"the base branch's own lane", yard.Lane{Git: &yard.GitState{IsBase: true}}, "default branch"},
		{"ahead and behind", yard.Lane{Git: &yard.GitState{Ahead: 3, Behind: 1, Base: "main"}},
			"3 ahead, 1 behind main"},
		{"dirty", yard.Lane{Git: &yard.GitState{Ahead: 0, Behind: 0, Base: "main", Dirty: true}},
			"0 ahead, 0 behind main · uncommitted changes"},
	}
	for _, tc := range git {
		if got := laneGitLine(tc.lane); got != tc.want {
			t.Errorf("laneGitLine(%s) = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// A field value too wide for the card must be truncated with a visible
// marker rather than left for the pane's own box to cut silently, and a
// value that already fits must be left completely alone.
func TestTrainCardMarksTruncatedFieldValues(t *testing.T) {
	y := cardFixture()
	lane := y.Lanes[0] // feat/every-source: a fully populated agent and PR line

	var m Model
	// Narrow enough (value width = 30-fieldIndent = 17) that both the agent
	// line ("driver · busy · 5m in status", 28 columns) and the PR line
	// ("#42 · open · draft · changes requested · checks failing", far wider)
	// overrun the field and must be cut — but wide enough that "head"'s
	// 8-column shortened SHA fits untouched.
	// Rows to spare: this test is about the field lines, not the car budget.
	out := m.trainCard(lane, y, 30, 40)

	lines := strings.Split(out, "\n")
	find := func(label string) string {
		for _, l := range lines {
			if strings.Contains(l, strings.TrimSpace(pad(label, 10))) {
				return l
			}
		}
		return ""
	}

	agentLine := find("agent")
	if !strings.Contains(agentLine, ">") {
		t.Errorf("a long agent line at a narrow width should end in the marker\n%q", agentLine)
	}
	prLine := find("pr")
	if !strings.Contains(prLine, ">") {
		t.Errorf("a long PR line at a narrow width should end in the marker\n%q", prLine)
	}
	headLine := find("head")
	if strings.Contains(headLine, ">") {
		t.Errorf("a short value that already fits must be left alone\n%q", headLine)
	}
	if !strings.Contains(headLine, "abcdef01") {
		t.Errorf("head line should still carry the full shortened sha\n%q", headLine)
	}
}

func TestFormatThousands(t *testing.T) {
	cases := []struct {
		in   int
		want string
	}{
		{0, "0"},
		{1, "1"},
		{999, "999"},
		{1000, "1,000"},
		{1234567, "1,234,567"},
		// A negative must not pick up a separator straight after its minus.
		{-1234, "-1,234"},
		{-100, "-100"},
	}
	for _, tc := range cases {
		if got := formatThousands(tc.in); got != tc.want {
			t.Errorf("formatThousands(%d) = %q, want %q", tc.in, got, tc.want)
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
	if !strings.Contains(out, "0 trains") {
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
	if !strings.Contains(out, "Trains (6)") {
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

// The Cars tab gains a REPO column when more than one railyard is present,
// between ID and TRAIN, carrying the railyard's short name.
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

	// Column order is pinned in both layout modes. Above the split threshold
	// the TRAIN column is dropped (decision 2 hands its columns to the detail
	// pane), so there REPO's place is pinned against TITLE instead — the
	// ordering is the same fact, checked against whichever column follows.
	beadsHeader := func(out string) string {
		t.Helper()
		for _, line := range strings.Split(out, "\n") {
			if strings.Contains(line, "TITLE") {
				return line
			}
		}
		t.Fatalf("no cars header found\n---\n%s", out)
		return ""
	}

	_, narrow := renderMultiAt(t, 99, []string{"2"}, fixture(), otherRepoFixture())
	h := beadsHeader(narrow)
	idIdx, repoIdx, laneIdx := strings.Index(h, "ID"), strings.Index(h, "REPO"), strings.Index(h, "TRAIN")
	if !(idIdx < repoIdx && repoIdx < laneIdx) {
		t.Errorf("REPO must sit between ID and TRAIN, header: %q", h)
	}

	h = beadsHeader(out)
	idIdx, repoIdx = strings.Index(h, "ID"), strings.Index(h, "REPO")
	titleIdx := strings.Index(h, "TITLE")
	if strings.Contains(h, "TRAIN") {
		t.Errorf("the split layout drops the TRAIN column, header: %q", h)
	}
	if !(idIdx < repoIdx && repoIdx < titleIdx) {
		t.Errorf("REPO must sit between ID and TITLE when split, header: %q", h)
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

// Nothing in the frame may be wider than the terminal, the header included.
// The tab strip, the railyard count and the sort indicator each landed
// separately and each fits on its own; together, on a narrow terminal, they
// did not. The header drops its optional segments instead of wrapping.
func TestHeaderFitsWidthBudget(t *testing.T) {
	for _, width := range []int{60, 70, 80, 100, 120} {
		var m tea.Model = New(Config{Dir: "/repo", Interval: time.Second, AllRepos: true})
		m, _ = m.Update(tea.WindowSizeMsg{Width: width, Height: 40})
		m, _ = m.Update(refreshedMsg{multi: multiOf(fixture(), otherRepoFixture())})
		// The Cars tab, where the sort indicator is the widest optional
		// segment, and 'o' to prove a non-default order does not grow it.
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("2")})
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("o")})

		header := strings.Split(m.View(), "\n")[0]
		if w := ansi.StringWidth(header); w > width {
			t.Errorf("width %d: header %q is %d columns wide", width, header, w)
		}
		// The tab strip is what the header exists for and must never be the
		// thing that yields.
		for _, want := range []string{"Trains", "Cars", "Conductor"} {
			if !strings.Contains(header, want) {
				t.Errorf("width %d: header dropped the tab strip: %q", width, header)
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

// rowFor returns the first rendered line containing want, which is how these
// theme tests address a row without depending on its index in the window.
func rowFor(t *testing.T, out, want string) string {
	t.Helper()
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, want) {
			return l
		}
	}
	t.Fatalf("no row found containing %q\n---\n%s", want, out)
	return ""
}

// The Trains list's two-column gutter carries the cursor on the selected row
// and the row's own signal lamp on every other one. A lamp that measured more
// than one column — an emoji, a block element, an ambiguous-width arrow —
// would push STATUS and every column after it one place right on the
// unselected rows only, which reads as a rendering glitch rather than as the
// width bug it is. This pins the gutter's width and STATUS's start column,
// not the lamp's identity.
func TestSignalLampKeepsTheGutterTwoColumns(t *testing.T) {
	check := func(t *testing.T, out string, cases map[string][2]string) {
		t.Helper()
		for key, want := range cases {
			gutter, status := want[0], want[1]
			row := rowFor(t, out, key)
			if got := ansi.Strip(ansi.Cut(row, 0, laneCursorW)); got != gutter {
				t.Errorf("row %q: gutter = %q, want %q (row: %q)", key, got, gutter, row)
			}
			if w := ansi.StringWidth(ansi.Cut(row, 0, laneCursorW)); w != laneCursorW {
				t.Errorf("row %q: gutter width = %d, want %d (row: %q)", key, w, laneCursorW, row)
			}
			got := ansi.Strip(ansi.Cut(row, laneCursorW, laneCursorW+len(status)))
			if got != status {
				t.Errorf("row %q: STATUS at column %d = %q, want %q (row: %q)",
					key, laneCursorW, got, status, row)
			}
		}
	}

	// 99 columns is below the split, so the list is the whole tab.
	out := renderAt(t, 99, 40)
	check(t, out, map[string][2]string{
		"feat/manifest-run-sheet": {"> ", "attention"},  // selected
		"main":                    {"~ ", "busy"},       // busy: lamp lit
		"chore/cleanup-orphans":   {"  ", "unattended"}, // no lamp on a calm row
		"loose-context":           {"  ", "idle"},       // orphan pseudo-lane
	})

	// Move the cursor off the attention row so its own lamp is what shows.
	out = renderAt(t, 99, 40, runeKey("j"))
	check(t, out, map[string][2]string{
		"feat/manifest-run-sheet": {"! ", "attention"},
		"main":                    {"> ", "busy"},
	})
}

// Decision 8's ASCII rule, enforced at the source. A multi-byte rune here
// would be measured differently by different Unicode width tables, and the
// gutter has exactly one column to spend.
func TestStatusIconsAreAsciiAndOneColumn(t *testing.T) {
	for _, s := range []string{"attention", "busy", "shell", "idle", "unattended", "", "wedged"} {
		icon := statusIcon(s)
		if len(icon) > 1 {
			t.Errorf("statusIcon(%q) = %q, %d bytes — want at most 1", s, icon, len(icon))
		}
		for i := 0; i < len(icon); i++ {
			if icon[i] >= 0x80 {
				t.Errorf("statusIcon(%q) = %q, byte %d is not ASCII", s, icon, i)
			}
		}
		if w := runewidth.StringWidth(icon); w > 1 {
			t.Errorf("statusIcon(%q) = %q, display width %d — want at most 1", s, icon, w)
		}
	}
}

// Meaning must survive with colour off. lipgloss renders plain under go test
// — stdout is not a TTY, so the global renderer's profile is ascii — which is
// exactly why this asserts on the stripped output: it is the same guarantee
// --plain and a pipe rely on. It would catch a future change that replaced a
// status word with its lamp.
func TestStatusWordSurvivesWithoutColour(t *testing.T) {
	plain := ansi.Strip(renderAt(t, 99, 40))
	for _, word := range []string{"attention", "busy", "unattended", "idle"} {
		if !strings.Contains(plain, word) {
			t.Errorf("status %q does not appear as a word with styling stripped\n---\n%s", word, plain)
		}
	}
}

// A style colours text; it never injects a glyph. Anything a style adds to
// the rendered string beyond escape sequences would be counted as a visible
// column by every width budget in the package, since they all measure the
// raw text before styling it.
func TestStylesAddNoVisibleCharacters(t *testing.T) {
	same := func(name, in, out string) {
		t.Helper()
		if got := ansi.Strip(out); got != in {
			t.Errorf("%s(%q) rendered to %q with styling stripped, want %q", name, in, got, in)
		}
	}
	for _, s := range []string{"attention", "busy", "shell", "idle", "unattended", ""} {
		same("statusStyle", s, statusStyle(s).Render(s))
	}
	for _, s := range []string{"open", "in_progress", "blocked", "closed"} {
		same("beadStatusStyle", s, beadStatusStyle(s).Render(s))
	}
	for _, s := range []string{"epic", "feature", "bug", "task"} {
		same("issueTypeStyle", s, issueTypeStyle(s).Render(s))
	}
	for p := range 4 {
		in := fmt.Sprintf("P%d", p)
		same("priorityStyle", in, priorityStyle(p).Render(in))
	}
	const gitCell = "up3 down1 *"
	same("gitStyle(nil)", gitCell, gitStyle(nil).Render(gitCell))
	same("gitStyle", gitCell, gitStyle(&yard.GitState{Ahead: 3, Behind: 1, Dirty: true}).Render(gitCell))
	const prLine = "#7 · open · checks failing"
	same("prStyle(nil)", prLine, prStyle(nil).Render(prLine))
	same("prStyle", prLine, prStyle(&yard.PR{Number: 7, State: "OPEN", ChecksState: "failure"}).Render(prLine))
}

// The cut a pane makes at its own edge announces itself. Without the marker a
// detail-pane title clipped at the pane edge reads as the whole title, and a
// reader has no way to tell there was more. This lived on clipBlock until the
// panes grew borders and box took over fitting content to the pane.
func TestPaneCutMarksItself(t *testing.T) {
	const line = "conduit-tms-cbl.13  Fan-out has no audience filter"
	const n = 20
	row := func(content string) string {
		// The single content row of a one-row box, with its two borders
		// stripped back off.
		inner := strings.Split(box(content+"\n", n, 1, ""), "\n")[1]
		return strings.TrimSuffix(strings.TrimPrefix(inner, "│"), "│")
	}

	out := row(line)
	if !strings.HasSuffix(out, ">") {
		t.Errorf("a cut pane row = %q, want it to end in the cut marker", out)
	}
	if w := ansi.StringWidth(out); w != n {
		t.Errorf("a cut pane row = %q, width %d, want exactly %d", out, w, n)
	}
	// A line that already fits keeps its text — padded out to the border, but
	// with no marker on an uncut line.
	if got := row("short"); strings.TrimRight(got, " ") != "short" {
		t.Errorf("a fitting pane row = %q, want its text unchanged", got)
	}
}
