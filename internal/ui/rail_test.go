package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/zachdrever/yard/internal/term"
	"github.com/zachdrever/yard/internal/yard"
)

// fakeClaude puts a stand-in for claude first on PATH for the rest of the
// test, so a rail spawn can run all the way through exec without opening a
// real session. It reads stdin like cat, so the child stays alive until its
// pane is closed.
func fakeClaude(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte("#!/bin/sh\nexec cat\n"), 0o755); err != nil {
		t.Fatalf("writing the stand-in claude: %v", err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// lanesFixture is a yard of session-less trains — enough for the cursor and
// reaping tests, which care about which lanes exist and in what order rather
// than about what any of them would open.
func lanesFixture(wt string, branches ...string) *yard.Yard {
	y := &yard.Yard{Root: "/repo"}
	for _, b := range branches {
		y.Lanes = append(y.Lanes, yard.Lane{Branch: b, Worktree: yard.Worktree{Path: wt}})
	}
	return y
}

// Moving the rail selection must switch the main pane to the newly selected
// entry, lazily attempting to spawn a train's viewer, while leaving the
// orchestrator's own child running underneath. The worktree is missing so the
// spawn attempt fails before exec'ing a real claude — see hostPane's comment
// on why no test may spawn one for real.
func TestRailSelectionSwitchesMainPane(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "gone")
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour, TermCommand: []string{"cat"}})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(sessionFixture(missing, missing))})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	defer func() { cleanup(m) }()

	orch := childOf(m, orchestratorPane)
	if orch == nil {
		t.Fatal("the Conductor tab should have started the orchestrator")
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlX}) // release focus so j/k drive the rail
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})

	mm := m.(Model)
	if mm.paneCur != "feat/alpha" {
		t.Errorf("paneCur = %q, want the first train's branch", mm.paneCur)
	}
	if mm.railCur != 1 {
		t.Errorf("railCur = %d, want 1", mm.railCur)
	}
	if mm.paneFor("feat/alpha") == nil {
		t.Fatal("moving onto a train with a live session should attempt to spawn its pane")
	}

	if childOf(m, orchestratorPane) != orch {
		t.Error("moving the rail selection killed the orchestrator's pane")
	}
	if exited, _ := orch.Exited(); exited {
		t.Error("the orchestrator's child should still be running")
	}

	// Moving back up reselects the orchestrator without touching anything.
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("k")})
	if mm := m.(Model); mm.paneCur != orchestratorPane || mm.railCur != 0 {
		t.Errorf("moving back up should reselect the orchestrator, got paneCur %q railCur %d",
			mm.paneCur, mm.railCur)
	}
	if childOf(m, orchestratorPane) != orch {
		t.Error("moving back to the orchestrator should not have restarted it")
	}
}

// Selecting a train with nothing to view must not spawn anything, and the
// reason must render where the terminal frame would be. Re-selecting it later
// must retry cleanly rather than remembering the old failure, since nothing
// about the degraded state is cached.
func TestRailSelectionOnDegradedTrainShowsReasonWithoutSpawning(t *testing.T) {
	y := &yard.Yard{Root: "/repo", Lanes: []yard.Lane{
		{Branch: "feat/x", Worktree: yard.Worktree{Path: t.TempDir()}},
	}}
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour, TermCommand: []string{"cat"}})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(y)})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	defer func() { cleanup(m) }()

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlX})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})

	mm := m.(Model)
	if mm.paneCur != "feat/x" {
		t.Fatalf("paneCur = %q, want feat/x", mm.paneCur)
	}
	if mm.paneFor("feat/x") != nil {
		t.Error("a degraded train must not spawn a pane")
	}
	if !strings.Contains(m.View(), "no session on feat/x") {
		t.Errorf("the degraded reason should render in place of the terminal frame, got:\n%s", m.View())
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("k")})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	if !strings.Contains(m.View(), "no session on feat/x") {
		t.Errorf("re-selecting the degraded train should retry cleanly, got:\n%s", m.View())
	}
}

// A lazy spawn from the rail must not take the keyboard: j and k are yard's
// own gesture whenever the child does not have focus, and a spawn that focused
// would send the very next one into the freshly started viewer instead of
// moving the selection on.
func TestRailSpawnDoesNotTakeFocus(t *testing.T) {
	fakeClaude(t)
	wt := t.TempDir()
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour, TermCommand: []string{"cat"}})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(sessionFixture(wt, wt))})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	defer func() { cleanup(m) }()

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlX}) // release focus so j/k drive the rail
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})

	if childOf(m, "feat/alpha") == nil {
		t.Fatal("moving onto a train with a live session should have spawned its viewer")
	}
	if m.(Model).termFocus {
		t.Fatal("a lazy rail spawn must leave focus with yard")
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	if mm := m.(Model); mm.railCur != 2 || mm.paneCur != "feat/beta" {
		t.Errorf("j after a lazy spawn should still move the rail, got railCur %d paneCur %q",
			mm.railCur, mm.paneCur)
	}
}

// Selection identity is the pane's key, not its index: a refresh that reorders
// the lanes must carry the rail's highlight along with the pane it is showing,
// or the row highlighted and the pane enter, r and R act on drift apart.
func TestRailSelectionFollowsItsKeyAcrossRefresh(t *testing.T) {
	wt := t.TempDir()
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(lanesFixture(wt, "feat/a", "feat/b", "feat/c"))})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	defer func() { cleanup(m) }()

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	if mm := m.(Model); mm.railCur != 2 || mm.paneCur != "feat/b" {
		t.Fatalf("expected the rail on feat/b, got railCur %d paneCur %q", mm.railCur, mm.paneCur)
	}

	// feat/b is now last, so the index that used to select it selects feat/a.
	m, _ = m.Update(refreshedMsg{multi: multiOf(lanesFixture(wt, "feat/c", "feat/a", "feat/b"))})
	mm := m.(Model)
	if mm.paneCur != "feat/b" {
		t.Errorf("paneCur = %q, want feat/b — a reorder must not change what is shown", mm.paneCur)
	}
	if mm.railCur != 3 {
		t.Errorf("railCur = %d, want 3 — the highlight must follow feat/b's new position", mm.railCur)
	}

	// With feat/b gone there is no identity left to follow, so the clamped
	// cursor wins and the pane follows it rather than the other way round.
	m, _ = m.Update(refreshedMsg{multi: multiOf(lanesFixture(wt, "feat/c", "feat/a"))})
	mm = m.(Model)
	if mm.paneCur != mm.railKeyAt(mm.railCur) {
		t.Errorf("paneCur %q and railCur %d (%q) disagree after the selected lane vanished",
			mm.paneCur, mm.railCur, mm.railKeyAt(mm.railCur))
	}
	if mm.paneCur != "feat/a" {
		t.Errorf("paneCur = %q, want feat/a — the clamped cursor's own entry", mm.paneCur)
	}
}

// Re-selecting a train has to show why it is degraded now, not the failure of
// a spawn that was attempted against an older state of the world.
func TestReselectingADegradedTrainDropsTheOldFailure(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "gone")
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(sessionFixture(missing, missing))})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	defer func() { cleanup(m) }()

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")}) // spawn fails: the worktree is gone
	if !strings.Contains(m.View(), "could not start") {
		t.Fatalf("the missing worktree should have failed the spawn, got:\n%s", m.View())
	}

	// The session goes away too, so the train is now degraded for a different
	// reason than the one the pane remembers.
	m, _ = m.Update(refreshedMsg{multi: multiOf(lanesFixture(missing, "feat/alpha", "feat/beta"))})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("k")})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})

	view := m.View()
	if !strings.Contains(view, "no session on feat/alpha") {
		t.Errorf("re-selecting should show the current reason, got:\n%s", view)
	}
	if strings.Contains(view, "could not start") {
		t.Errorf("the stale spawn failure outlived the state it described, got:\n%s", view)
	}
}

// A failed start renders four lines, one of which says how to recover. The
// Conductor's row budget is sized from the pty, so a short window would clip
// exactly that line unless the budget accounts for what is really rendered.
func TestFailedStartKeepsItsRetryHintAtMinimalHeight(t *testing.T) {
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour, TermCommand: []string{"definitely-not-a-real-binary-xyz"}})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 5})
	m, _ = m.Update(refreshedMsg{multi: multiOf(fixture())})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	defer func() { cleanup(m) }()

	view := m.View()
	if !strings.Contains(view, "could not start") {
		t.Fatalf("a bad command should report an error, got:\n%s", view)
	}
	if !strings.Contains(view, "press r to retry") {
		t.Errorf("the retry hint is clipped at height 5, got:\n%s", view)
	}
}

// The rail's cursor must clamp on a refresh that reorders or shrinks the lane
// slice, the same way laneCur already does, rather than pointing past the end
// or panicking on the next render.
func TestRailCursorClampsAcrossRefresh(t *testing.T) {
	wt := t.TempDir()
	y3 := &yard.Yard{Root: "/repo", Lanes: []yard.Lane{
		{Branch: "feat/a", Worktree: yard.Worktree{Path: wt}},
		{Branch: "feat/b", Worktree: yard.Worktree{Path: wt}},
		{Branch: "feat/c", Worktree: yard.Worktree{Path: wt}},
	}}
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(y3)})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	defer func() { cleanup(m) }()

	for range 3 {
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	}
	if mm := m.(Model); mm.railCur != 3 {
		t.Fatalf("railCur = %d, want 3 (feat/c)", mm.railCur)
	}

	y1 := &yard.Yard{Root: "/repo", Lanes: []yard.Lane{
		{Branch: "feat/a", Worktree: yard.Worktree{Path: wt}},
	}}
	m, _ = m.Update(refreshedMsg{multi: multiOf(y1)})

	mm := m.(Model)
	if mm.railCur < 0 || mm.railCur > 1 {
		t.Fatalf("railCur = %d, want clamped into [0,1]", mm.railCur)
	}
	_ = m.View() // must not panic on the now-shorter lane slice
}

// s must bring the rail's own cursor in step with the train it just opened,
// not just paneCur — the rail highlight and the shown pane must agree.
func TestSKeySelectsTheRailEntry(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "gone")
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(sessionFixture(missing, missing))})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")}) // laneCur -> feat/beta
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})
	defer func() { cleanup(m) }()

	mm := m.(Model)
	if mm.railCur != 2 {
		t.Errorf("railCur = %d, want 2 (feat/beta, laneCur+1)", mm.railCur)
	}
	if mm.paneCur != "feat/beta" {
		t.Errorf("paneCur = %q, want feat/beta", mm.paneCur)
	}
}

// Attention must win over every other glyph, since it means a human is
// blocked on that train specifically.
func TestRailGlyphAttentionWinsOverEverythingElse(t *testing.T) {
	l := yard.Lane{
		Branch:   "feat/x",
		Sessions: []yard.Session{{SessionID: "s", Attention: &yard.Attention{Message: "needs a human"}}},
	}
	var m Model
	glyph, style := m.railGlyph(&l, "feat/x")
	if glyph != "●" {
		t.Errorf("glyph = %q, want the attention dot", glyph)
	}
	if style.GetForeground() != statusStyle("attention").GetForeground() {
		t.Error("an attention glyph should be styled like the Trains tab's attention status")
	}
}

// A live train's glyph must come from the state resolved at refresh time. The
// alternative — resolving a session per lane per draw — costs a liveness
// syscall per lane on every frame, and a frame is drawn for every byte a
// hosted child emits. A model that never refreshed has nothing to read, which
// is what makes that dependency visible here.
func TestRailGlyphReadsTheRefreshedState(t *testing.T) {
	wt := t.TempDir()
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(sessionFixture(wt, wt))})

	mm := m.(Model)
	l := &mm.repos[0].Lanes[0]
	if glyph, _ := mm.railGlyph(l, "feat/alpha"); glyph != "●" {
		t.Errorf("glyph = %q, want the live-session dot from the refreshed state", glyph)
	}

	var unrefreshed Model
	if glyph, _ := unrefreshed.railGlyph(l, "feat/alpha"); glyph == "●" {
		t.Error("a glyph must not claim a live session no refresh ever resolved")
	}
}

// The user asked for the rail "down the right side" of the hosted terminal —
// this pins that placement in the composed frame rather than trusting it to
// whichever slot conductorView happens to pass the rail into. No pty is
// needed: composition is pure string work, and a degraded train's notice
// stands in for a hosted child's screen.
func TestConductorRailRendersOnTheRight(t *testing.T) {
	y := &yard.Yard{Root: "/repo", Lanes: []yard.Lane{
		{Branch: "feat/x", Worktree: yard.Worktree{Path: t.TempDir()}},
	}}
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour, TermCommand: []string{"cat"}})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(y)})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlX})                     // release focus so j drives the rail
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")}) // onto feat/x, which is degraded
	defer func() { cleanup(m) }()

	mm := m.(Model)
	termW, _ := mm.termSize()

	lines := strings.Split(ansi.Strip(m.View()), "\n")

	var railLine string
	for _, l := range lines {
		if strings.Contains(l, "orchestrator") {
			railLine = l
			break
		}
	}
	if railLine == "" {
		t.Fatalf("no line carrying the rail's orchestrator label, got:\n%s", m.View())
	}
	// The hosted pane's box owns columns 0..termW+1 — its content plus an edge
	// each side — and boxPanes leaves one column of gap after it, so anything
	// belonging to the rail starts at termW+3 at the earliest.
	if off := strings.Index(railLine, "orchestrator"); off <= termW+1 {
		t.Errorf("orchestrator label at column %d, want past the hosted pane's own box (columns 0..%d) — the rail must sit to the right of the terminal, not the left",
			off, termW+1)
	}

	var noticeLine string
	for _, l := range lines {
		if strings.Contains(l, "no session on feat/x") {
			noticeLine = l
			break
		}
	}
	if noticeLine == "" {
		t.Fatalf("no line carrying the degraded notice, got:\n%s", m.View())
	}
	// Column 0 is the hosted box's own left edge, so its content — the notice
	// included — lives strictly inside columns 1..termW.
	if off := strings.Index(noticeLine, "no session on feat/x"); off < 1 || off > termW {
		t.Errorf("degraded notice at column %d, want inside the hosted pane's box (columns 1..%d) — the terminal's own content stays on the left",
			off, termW)
	}
}

// conductorView boxes both of its panes unconditionally — unlike lanesView
// and beadsView, it is not gated on splitPanes(), because the Conductor tab
// has no single-pane fallback mode the way Trains and Cars do.
// TestPaneBoxesAppearOnlyWhenSplit pins the Trains/Cars behaviour (boxes only
// at or above splitWidth); this pins the Conductor tab's deliberately
// different one — both boxes must still show well below splitWidth, where
// Trains and Cars have already dropped theirs.
//
// A corner glyph is what makes this a box check rather than a rule check:
// hRule already draws paneRule.Top across the frame on every tab, so only the
// corners distinguish a closed box from the horizontal rules around it.
func TestConductorBoxesShowRegardlessOfSplitWidth(t *testing.T) {
	for _, width := range []int{120, 80} {
		y := &yard.Yard{Root: "/repo", Lanes: []yard.Lane{
			{Branch: "feat/x", Worktree: yard.Worktree{Path: t.TempDir()}},
		}}
		var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour, TermCommand: []string{"cat"}})
		m, _ = m.Update(tea.WindowSizeMsg{Width: width, Height: 40})
		m, _ = m.Update(refreshedMsg{multi: multiOf(y)})
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
		defer func() { cleanup(m) }()

		out := ansi.Strip(m.View())
		for _, want := range []string{
			paneRule.TopLeft,     // a box is opened
			paneRule.BottomRight, // and closed again
			paneRule.Left,        // with sides down its full height
			"orchestrator",       // the hosted pane names what it is showing
			"Rail",               // and the rail names itself
		} {
			if !strings.Contains(out, want) {
				t.Errorf("width %d: Conductor tab should draw both boxes even below splitWidth (%d); %q is missing\n---\n%s",
					width, splitWidth, want, out)
			}
		}
	}
}

// The hosted pane's box is named for the pane it is showing, not for the tab:
// the child paints the box's interior itself, so which train's session you are
// looking at is the one thing the frame has to say. The rail's own row says it
// too, but the row scrolls and the highlight is easy to lose track of.
func TestConductorBoxIsTitledForTheSelectedPane(t *testing.T) {
	y := &yard.Yard{Root: "/repo", Lanes: []yard.Lane{
		{Branch: "feat/x", Worktree: yard.Worktree{Path: t.TempDir()}},
	}}
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour, TermCommand: []string{"cat"}})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(y)})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	defer func() { cleanup(m) }()

	// The top edge of the hosted pane's box is the first line of the body,
	// two rows down: the header, then the rule under it.
	topEdge := func() string { return strings.Split(ansi.Strip(m.View()), "\n")[termTopChrome] }

	if got := topEdge(); !strings.HasPrefix(got, paneRule.TopLeft+paneRule.Top+" orchestrator ") {
		t.Errorf("the orchestrator's pane should be named in its own top edge, got %q", got)
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlX})                     // release focus so j drives the rail
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")}) // onto feat/x

	if got := topEdge(); !strings.HasPrefix(got, paneRule.TopLeft+paneRule.Top+" feat/x ") {
		t.Errorf("selecting a train should retitle the hosted pane's box, got %q", got)
	}
}

// The Conductor's frame has to fit the window with a row to spare, the way
// every other tab's does. View() ends its output with a newline, so a frame
// that filled the window exactly would scroll the terminal by one and take
// the tab strip off the top with it — and once the pane is boxed, the row
// that goes is not a blank one: it is the box's own top edge, so the frame
// reads as an unclosed box under a missing header.
//
// termSize() is what holds the line, which is why the budget it hands the pty
// is checked here against the composed frame rather than against arithmetic
// restated from termSize itself.
func TestConductorFrameFitsTheWindow(t *testing.T) {
	for _, size := range []struct{ w, h int }{{100, 28}, {80, 24}, {120, 40}} {
		y := &yard.Yard{Root: "/repo", Lanes: []yard.Lane{
			{Branch: "feat/x", Worktree: yard.Worktree{Path: t.TempDir()}},
		}}
		var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour, TermCommand: []string{"cat"}})
		m, _ = m.Update(tea.WindowSizeMsg{Width: size.w, Height: size.h})
		m, _ = m.Update(refreshedMsg{multi: multiOf(y)})
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
		defer func() { cleanup(m) }()

		out := ansi.Strip(m.View())
		lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
		if len(lines) > size.h-1 {
			t.Errorf("%dx%d: Conductor frame is %d lines, want at most %d\n---\n%s",
				size.w, size.h, len(lines), size.h-1, out)
		}

		// The box has to be closed inside that budget, not merely started:
		// a bottom edge pushed off the bottom is the failure this guards.
		if !strings.Contains(out, paneRule.BottomLeft) {
			t.Errorf("%dx%d: the hosted pane's box never closes\n---\n%s", size.w, size.h, out)
		}
	}
}

// Boxing the Conductor's panes gives the tab the body/footer boundary it was
// the only tab to lack: the other tabs draw hRule() there, termFooter() opens
// with a bare newline. The boxes' bottom edges now sit on the last body row,
// immediately above it.
func TestConductorBodyEndsOnAClosedBoxAboveTheFooter(t *testing.T) {
	y := &yard.Yard{Root: "/repo", Lanes: []yard.Lane{
		{Branch: "feat/x", Worktree: yard.Worktree{Path: t.TempDir()}},
	}}
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour, TermCommand: []string{"cat"}})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 28})
	m, _ = m.Update(refreshedMsg{multi: multiOf(y)})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	defer func() { cleanup(m) }()

	lines := strings.Split(strings.TrimSuffix(ansi.Strip(m.View()), "\n"), "\n")

	// termFooter is a blank line and then its hint, so the body's last row is
	// third from the end.
	body := lines[len(lines)-3]
	if !strings.HasPrefix(body, paneRule.BottomLeft) || !strings.HasSuffix(body, paneRule.BottomRight) {
		t.Errorf("the row above the footer should be the boxes' bottom edges, got %q", body)
	}
}

// A train with no session at all gets the "nothing to view" glyph, distinct
// from a live one.
func TestRailGlyphNoSession(t *testing.T) {
	l := yard.Lane{Branch: "feat/x"}
	var m Model
	glyph, _ := m.railGlyph(&l, "feat/x")
	if glyph == "●" {
		t.Errorf("glyph = %q, a train with no session should not show the live dot", glyph)
	}
}

// The user's own placement ruling: crews go at the BOTTOM of the rail, BELOW
// the trains, under a section header — never mixed in among the trains, and
// never above them. This pins the line order the render produces rather than
// just the cursor's index arithmetic, since a mistake in railView's iteration
// (e.g. rendering the header before every train instead of after) would still
// leave railCount and railIndexOf looking correct.
//
// "orchestrator" would also match the hosted pane's OWN box title, which sits
// on the same row as the rail's first line — searching the whole line would
// find that instead of the rail's own row. Slicing to the rail's own half of
// each line (columns termW+3 on, per TestConductorRailRendersOnTheRight's own
// comment on where the rail begins) is what keeps this test honest about
// which "orchestrator" it found.
func TestCrewsSectionRendersBelowTrainsUnderAHeader(t *testing.T) {
	wt := t.TempDir()
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour, TermCommand: []string{"cat"}})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(lanesFixture(wt, "feat/a", "feat/b"))})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	defer func() { cleanup(m) }()

	mm := m.(Model)
	termW, _ := mm.termSize()
	lines := strings.Split(ansi.Strip(m.View()), "\n")

	railHalf := func(line string) string {
		if len(line) <= termW+3 {
			return ""
		}
		return line[termW+3:]
	}
	idx := func(want string) int {
		for i, l := range lines {
			if strings.Contains(railHalf(l), want) {
				return i
			}
		}
		return -1
	}

	orch := idx("orchestrator")
	a := idx("feat/a")
	b := idx("feat/b")
	header := idx(railHeaderLabel)
	yc := idx("Yard crew")
	mc := idx("Maintenance crew")

	for name, i := range map[string]int{
		"orchestrator": orch, "feat/a": a, "feat/b": b,
		"CREWS header": header, "Yard crew": yc, "Maintenance crew": mc,
	} {
		if i < 0 {
			t.Fatalf("expected a rail line carrying %q, got:\n%s", name, m.View())
		}
	}
	if !(orch < a && a < b && b < header && header < yc && yc < mc) {
		t.Errorf("rail line order wrong: orchestrator=%d feat/a=%d feat/b=%d header=%d yard-crew=%d maintenance-crew=%d, want ascending in that order",
			orch, a, b, header, yc, mc)
	}
}

// The cursor must skip the crews header the same way it already skips a repo
// group header on the Lanes tab — moving down off the last train has to land
// on the first crew rather than stalling on the header, and moving back up
// off the first crew has to land on the last train rather than the header.
func TestRailCursorSkipsTheCrewsHeader(t *testing.T) {
	wt := t.TempDir()
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour, TermCommand: []string{"cat"}})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(lanesFixture(wt, "feat/a", "feat/b", "feat/c"))})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	defer func() { cleanup(m) }()

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlX}) // release focus so j/k drive the rail
	for range 3 {
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	}
	if mm := m.(Model); mm.railCur != 3 || mm.paneCur != "feat/c" {
		t.Fatalf("setup: railCur=%d paneCur=%q, want 3/feat/c (the last train)", mm.railCur, mm.paneCur)
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	mm := m.(Model)
	wantYardCrew := crewPaneKey("yard-crew")
	if mm.railCur != 5 || mm.paneCur != wantYardCrew {
		t.Errorf("moving down off the last train should skip the header onto the first crew, got railCur=%d paneCur=%q",
			mm.railCur, mm.paneCur)
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("k")})
	mm = m.(Model)
	if mm.railCur != 3 || mm.paneCur != "feat/c" {
		t.Errorf("moving up off the first crew should skip the header back onto the last train, got railCur=%d paneCur=%q",
			mm.railCur, mm.paneCur)
	}
}

// Selecting a crew row must never start it — starting a crew is a later
// bead's explicit keypress, and moveRail's own lazy-spawn path must treat a
// crew exactly like the orchestrator: something with no lane to spawn. A
// regression here would let simply looking at a resident's row silently start
// a long-lived `claude --agent` process the user never asked for.
func TestMoveRailOntoACrewSpawnsNothing(t *testing.T) {
	wt := t.TempDir()
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour, TermCommand: []string{"cat"}})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(lanesFixture(wt, "feat/a"))})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	defer func() { cleanup(m) }()

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlX})
	for range 2 { // orchestrator -> feat/a -> (skip header) -> yard-crew
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	}

	mm := m.(Model)
	crewKey := crewPaneKey("yard-crew")
	if mm.paneCur != crewKey {
		t.Fatalf("setup: paneCur=%q, want the yard-crew key", mm.paneCur)
	}
	if childOf(m, crewKey) != nil {
		t.Error("selecting a crew row must not spawn its child")
	}
	if mm.paneFor(crewKey) != nil {
		t.Error("selecting a crew row must not even allocate its pane")
	}
}

// reapPanes deletes every pane whose key is neither the orchestrator's nor
// still in the rail. A crew pane killed here would die five seconds after it
// started, since every refresh calls reapPanes — the most likely mystery bug
// this bead could introduce, since crews were not in railIndexOf's index
// space until railEntries grew to include them. The bogus key is asserted
// reaped in the same run so this proves reaping still works, not merely that
// it stopped running.
func TestReapPanesSparesCrewsButStillReapsVanishedKeys(t *testing.T) {
	wt := t.TempDir()
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour, TermCommand: []string{"cat"}})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(lanesFixture(wt, "feat/a"))})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	defer func() { cleanup(m) }()

	mm := m.(Model)
	crewKey := crewPaneKey("yard-crew")
	if mm.railIndexOf(crewKey) < 0 {
		t.Fatal("a resident crew's key should always resolve to a rail index")
	}

	bogusKey := "feat/vanished"
	mm.ensurePane(crewKey)
	mm.ensurePane(bogusKey)
	m = mm

	m, _ = m.Update(refreshedMsg{multi: multiOf(lanesFixture(wt, "feat/a"))})
	mm = m.(Model)
	if mm.paneFor(crewKey) == nil {
		t.Error("reapPanes must not reap a crew's pane — its key is always in the rail")
	}
	if mm.paneFor(bogusKey) != nil {
		t.Error("reapPanes should still reap a pane whose key has left the rail")
	}
}

// A refresh must not lose the rail's identity when the selected pane is a
// crew's, the same guarantee syncRailSelection already gives a train: the
// rail's highlight and the pane shown must stay on the same row across a
// refresh rather than the crew's fixed key falling through to the fallback
// clamp meant for a vanished train.
func TestSyncRailSelectionRoundTripsACrewKey(t *testing.T) {
	wt := t.TempDir()
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour, TermCommand: []string{"cat"}})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(lanesFixture(wt, "feat/a", "feat/b"))})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	defer func() { cleanup(m) }()

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlX})
	for range 3 { // orchestrator -> feat/a -> feat/b -> (skip header) -> yard-crew
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	}
	mm := m.(Model)
	crewKey := crewPaneKey("yard-crew")
	if mm.paneCur != crewKey {
		t.Fatalf("setup: paneCur=%q, want the yard-crew key", mm.paneCur)
	}
	wantCur := mm.railCur

	m, _ = m.Update(refreshedMsg{multi: multiOf(lanesFixture(wt, "feat/a", "feat/b"))})
	mm = m.(Model)
	if mm.railCur != wantCur {
		t.Errorf("a refresh should leave the rail on the crew's own row, got railCur=%d want %d", mm.railCur, wantCur)
	}
	if mm.paneCur != crewKey {
		t.Errorf("paneCur drifted off the crew across the refresh, got %q", mm.paneCur)
	}
}

// railGlyph must read a crew's status from the same pane-state branch a
// train's own live/exited/absent glyph comes from — running when its pane
// hosts a live child, stopped when there is no pane at all. No real `claude`
// is spawned: `cat` stands in as the hosted child, which is enough to prove
// term.Exited() reads false while it runs.
func TestRailGlyphCrewRunningVsStopped(t *testing.T) {
	crewKey := crewPaneKey("yard-crew")

	tm, err := term.New(exec.Command("cat"), 10, 5)
	if err != nil {
		t.Fatalf("starting the stand-in child: %v", err)
	}
	defer tm.Close()

	var running Model
	running.panes = map[string]*pane{crewKey: {term: tm}}
	if glyph, _ := running.railGlyph(nil, crewKey); glyph != "●" {
		t.Errorf("a crew with a live child should show the running dot, got %q", glyph)
	}

	var stopped Model
	if glyph, _ := stopped.railGlyph(nil, crewKey); glyph == "●" {
		t.Errorf("a crew with no pane at all should not show the running dot, got %q", glyph)
	}
}

// The crews section must render, and the cursor must still skip its header
// correctly, even with no trains at all — the rail then holds nothing but the
// orchestrator, the header, and the two residents, and that is not a
// degenerate case the skip logic gets to special-case away.
func TestRailWithZeroTrainsStillShowsCrewsAndSkipsTheHeader(t *testing.T) {
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour, TermCommand: []string{"cat"}})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(&yard.Yard{Root: "/repo"})})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	defer func() { cleanup(m) }()

	mm := m.(Model)
	if got := mm.railCount(); got != 4 {
		t.Fatalf("railCount = %d, want 4 (orchestrator, header, two crews)", got)
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlX})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	mm = m.(Model)
	if wantYardCrew := crewPaneKey("yard-crew"); mm.railCur != 2 || mm.paneCur != wantYardCrew {
		t.Errorf("with no trains, j from the orchestrator should skip the header onto the first crew, got railCur=%d paneCur=%q",
			mm.railCur, mm.paneCur)
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("k")})
	mm = m.(Model)
	if mm.railCur != 0 || mm.paneCur != orchestratorPane {
		t.Errorf("moving back up should return to the orchestrator, got railCur=%d paneCur=%q", mm.railCur, mm.paneCur)
	}
}
