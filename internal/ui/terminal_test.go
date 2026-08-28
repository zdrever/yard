package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/zachdrever/yard/internal/term"
	"github.com/zachdrever/yard/internal/yard"
)

// termModel builds a model sized and populated, then opens the Terminal tab
// running cmd. `cat` is the usual choice: it echoes input, which proves the
// whole key path from Bubble Tea through the pty and back to the screen.
func termModel(t *testing.T, cmd ...string) tea.Model {
	t.Helper()
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour, TermCommand: cmd})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m, _ = m.Update(refreshedMsg{multi: multiOf(fixture())})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	return m
}

// cleanup kills every child the model started. Model is a value type, so the
// assertion result has to be bound to a variable before a pointer method can
// be called on it.
func cleanup(m tea.Model) {
	mm, ok := m.(Model)
	if ok {
		mm.stopPanes()
	}
}

// childOf is the live child hosted in pane key, or nil if that pane holds
// none — including when the pane has never been opened at all.
func childOf(m tea.Model, key string) *term.Terminal {
	p := m.(Model).paneFor(key)
	if p == nil {
		return nil
	}
	return p.term
}

// specOf is the spec pane key was last started from, in its resumable form.
func specOf(m tea.Model, key string) termSpec {
	p := m.(Model).paneFor(key)
	if p == nil {
		return termSpec{}
	}
	return p.cur
}

// errOf is whatever went wrong starting pane key's child, the per-pane
// replacement for the single termErr field.
func errOf(m tea.Model, key string) error {
	p := m.(Model).paneFor(key)
	if p == nil {
		return nil
	}
	return p.err
}

func waitForView(t *testing.T, m tea.Model, want string) bool {
	t.Helper()
	return waitFor(func() bool { return strings.Contains(m.View(), want) })
}

// waitForScreen watches one pane's child directly, rather than the rendered
// view, which only ever shows the selected pane.
func waitForScreen(child *term.Terminal, want string) bool {
	return waitFor(func() bool { return strings.Contains(child.Render(), want) })
}

func waitFor(cond func() bool) bool {
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return false
}

func TestTerminalTabRunsAndEchoesInput(t *testing.T) {
	m := termModel(t, "cat")
	defer func() { cleanup(m) }()

	for _, r := range "hello-from-yard" {
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	if !waitForView(t, m, "hello-from-yard") {
		t.Fatalf("child never echoed the typed input; view was:\n%s", m.View())
	}
}

// Without a release chord the child would swallow every key forever, since
// yard forwards q, tab and the digits straight through.
func TestReleaseKeyReturnsFocusToYard(t *testing.T) {
	m := termModel(t, "cat")
	defer func() { cleanup(m) }()

	if !m.(Model).termFocus {
		t.Fatal("terminal should take focus when the tab opens")
	}

	// A digit while focused must reach the child, not switch tabs.
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("1")})
	if m.(Model).tab != tabTerm {
		t.Error("digit should have gone to the child, not changed tab")
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlX})
	if m.(Model).termFocus {
		t.Fatal("the release chord should release focus")
	}

	// Now the same digit navigates again.
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("1")})
	if m.(Model).tab != tabLanes {
		t.Errorf("after release, 1 should switch to Lanes, got %v", m.(Model).tab)
	}
}

func TestTerminalTabReportsExit(t *testing.T) {
	m := termModel(t, "true")
	defer func() { cleanup(m) }()

	if !waitForView(t, m, "exited") {
		t.Fatalf("a finished child should say so; view was:\n%s", m.View())
	}
}

func TestBadTerminalCommandShowsError(t *testing.T) {
	m := termModel(t, "definitely-not-a-real-binary-xyz")
	defer func() { cleanup(m) }()

	view := m.View()
	if !strings.Contains(view, "could not start") {
		t.Errorf("a bad command should report an error, got:\n%s", view)
	}
}

// The dashboard tabs must keep working while a terminal is alive.
func TestOtherTabsStillWorkWithTerminalOpen(t *testing.T) {
	m := termModel(t, "cat")
	defer func() { cleanup(m) }()

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlX})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("1")})
	// A prefix, not the full name: at this model's Width: 80 the GIT column
	// narrows BRANCH enough that "feat/manifest-run-sheet" is legitimately
	// truncated to "feat/manifest-run…". This assertion only needs to prove
	// the lanes view still renders while the terminal child is open — the
	// full branch name was only ever a convenient proxy for that.
	if !strings.Contains(m.View(), "feat/manifest-run") {
		t.Errorf("lanes view should still render, got:\n%s", m.View())
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("2")})
	if !strings.Contains(m.View(), "conduit-tms-ohxu") {
		t.Errorf("beads view should still render, got:\n%s", m.View())
	}
}

// A terminal tab opened with no command configured must not spawn anything.
func TestNoTerminalCommandIsInert(t *testing.T) {
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m, _ = m.Update(refreshedMsg{multi: multiOf(&yard.Yard{Root: "/repo"})})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	if childOf(m, orchestratorPane) != nil {
		t.Error("no command configured should mean no child process")
	}
	_ = m.View()
}

func TestDrawCursorHighlightsTheRightCell(t *testing.T) {
	// Reverse video on, the target character, reverse off.
	got := drawCursor("abcdef", 2, 0)
	if want := "ab\x1b[7mc\x1b[27mdef"; got != want {
		t.Errorf("drawCursor = %q, want %q", got, want)
	}
}

// The cursor normally sits one cell past the end of an input line, which is
// exactly where it must still be visible.
func TestDrawCursorPastEndOfLine(t *testing.T) {
	got := drawCursor("ab", 4, 0)
	if want := "ab  \x1b[7m \x1b[27m"; got != want {
		t.Errorf("drawCursor past EOL = %q, want %q", got, want)
	}
}

func TestDrawCursorPicksTheRightRow(t *testing.T) {
	got := drawCursor("one\ntwo\nthree", 1, 1)
	if want := "one\nt\x1b[7mw\x1b[27mo\nthree"; got != want {
		t.Errorf("drawCursor row 1 = %q, want %q", got, want)
	}
}

func TestDrawCursorSurvivesOutOfRange(t *testing.T) {
	for _, c := range []struct{ x, y int }{{-1, 0}, {0, -1}, {0, 99}} {
		if got := drawCursor("abc", c.x, c.y); got != "abc" {
			t.Errorf("drawCursor(%d,%d) should be a no-op, got %q", c.x, c.y, got)
		}
	}
}

// A styled cell must keep its styling and still gain the cursor.
func TestDrawCursorPreservesStyling(t *testing.T) {
	got := drawCursor("\x1b[31mred\x1b[0m", 1, 0)
	if !strings.Contains(got, "\x1b[7m") {
		t.Errorf("cursor marker missing from %q", got)
	}
	if !strings.Contains(got, "31") {
		t.Errorf("original colour lost from %q", got)
	}
}

func TestReleaseKeyIsConfigurable(t *testing.T) {
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour, TermCommand: []string{"cat"}, ReleaseKey: "ctrl+q"})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m, _ = m.Update(refreshedMsg{multi: multiOf(fixture())})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	defer func() { cleanup(m) }()

	// The default chord must no longer release when overridden.
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlX})
	if !m.(Model).termFocus {
		t.Error("the default chord should be forwarded once overridden")
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlQ})
	if m.(Model).termFocus {
		t.Error("the configured chord should release focus")
	}
}

func TestFreshCommandStripsResumeFlags(t *testing.T) {
	cases := []struct {
		name string
		in   []string
		want []string
	}{
		{"default", []string{"claude", "--agent", "yard", "--continue"}, []string{"claude", "--agent", "yard"}},
		{"short continue", []string{"claude", "-c"}, []string{"claude"}},
		{"resume with id", []string{"claude", "--resume", "abc123", "--agent", "yard"}, []string{"claude", "--agent", "yard"}},
		{"short resume with id", []string{"claude", "-r", "abc123"}, []string{"claude"}},
		{"resume equals form", []string{"claude", "--resume=abc123"}, []string{"claude"}},
		{"fork session", []string{"claude", "--fork-session", "--continue"}, []string{"claude"}},
		// A bare --resume means "open the picker"; the following flag must survive.
		{"bare resume before a flag", []string{"claude", "--resume", "--agent", "yard"}, []string{"claude", "--agent", "yard"}},
		{"nothing to strip", []string{"zsh"}, []string{"zsh"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := freshCommand(c.in)
			if strings.Join(got, " ") != strings.Join(c.want, " ") {
				t.Errorf("freshCommand(%v) = %v, want %v", c.in, got, c.want)
			}
		})
	}
}

// R must start the child without the resume flags; r must keep them.
//
// A pane's cur always keeps the resumable form — only startedCommand()'s
// report of what actually ran (and the exec'd argv itself) get freshCommand
// applied. That is what lets r put the resume flags back after an R; a version
// that stored the stripped argv into the pane would make every later r replay
// the already-stripped command, which is the regression the cur.argv assertion
// after R below is here to catch.
func TestFreshRestartDropsResumeFlags(t *testing.T) {
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour,
		TermCommand: []string{"sh", "-c", "sleep 5"}})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m, _ = m.Update(refreshedMsg{multi: multiOf(fixture())})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	defer func() { cleanup(m) }()

	if specOf(m, orchestratorPane).fresh {
		t.Error("opening the tab should resume, not start fresh")
	}
	if got, want := strings.Join(m.(Model).startedCommand(), " "), "sh -c sleep 5"; got != want {
		t.Errorf("startedCommand() = %q, want %q", got, want)
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlX}) // release focus
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("R")})
	if !specOf(m, orchestratorPane).fresh {
		t.Error("R should have started a fresh session")
	}
	if got, want := strings.Join(m.(Model).startedCommand(), " "), "sh sleep 5"; got != want {
		t.Errorf("startedCommand() after R = %q, want %q", got, want)
	}
	// cur.argv itself must stay the unstripped, resumable form — this is the
	// assertion that would have caught the regression where R's stripped argv
	// got written into the pane and stuck there for every later r.
	if got, want := strings.Join(specOf(m, orchestratorPane).argv, " "), "sh -c sleep 5"; got != want {
		t.Errorf("pane argv after R = %q, want %q (must stay resumable so r can restore it)", got, want)
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlX})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")})
	if specOf(m, orchestratorPane).fresh {
		t.Error("r should go back to resuming")
	}
	if got, want := strings.Join(m.(Model).startedCommand(), " "), "sh -c sleep 5"; got != want {
		t.Errorf("startedCommand() after r = %q, want %q", got, want)
	}
}

// R on a dashboard tab must not disturb the terminal.
func TestFreshRestartOnlyAppliesToTerminalTab(t *testing.T) {
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour, TermCommand: []string{"sh", "-c", "sleep 5"}})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m, _ = m.Update(refreshedMsg{multi: multiOf(fixture())})
	defer func() { cleanup(m) }()

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("R")})
	if childOf(m, orchestratorPane) != nil {
		t.Error("R on the Lanes tab should not spawn a terminal")
	}
}

// sessionFixture is a local two-lane fixture for the s (open session) tests.
// Unlike the shared fixture() in render_test.go, whose sessions carry no
// SessionID, these carry real ids and worktree paths so sessionSpec has
// something to resolve. PID is the test process's own — always live for the
// duration of the test, without probing anything real.
func sessionFixture(wt0, wt1 string) *yard.Yard {
	return &yard.Yard{
		Root: "/repo",
		Lanes: []yard.Lane{
			{
				Branch:   "feat/alpha",
				Worktree: yard.Worktree{Path: wt0},
				Sessions: []yard.Session{{SessionID: "sess-alpha", PID: os.Getpid(), Status: "idle"}},
			},
			{
				Branch:   "feat/beta",
				Worktree: yard.Worktree{Path: wt1},
				Sessions: []yard.Session{{SessionID: "sess-beta", PID: os.Getpid(), Status: "idle"}},
			},
		},
	}
}

// sessionSpec must resolve the train under the cursor, not just lane 0 — the
// cursor is moved with a real KeyMsg through Update so the key path is
// exercised, not just the field.
func TestSessionSpecResolvesTheSelectedTrain(t *testing.T) {
	wt0, wt1 := t.TempDir(), t.TempDir()
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(sessionFixture(wt0, wt1))})

	spec, why := m.(Model).sessionSpec()
	if why != "" {
		t.Fatalf("lane 0 should resolve, got reason %q", why)
	}
	if got, want := strings.Join(spec.argv, " "), "claude --resume sess-alpha"; got != want {
		t.Errorf("lane 0 argv = %q, want %q", got, want)
	}
	if spec.dir != wt0 {
		t.Errorf("lane 0 dir = %q, want %q", spec.dir, wt0)
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})

	spec, why = m.(Model).sessionSpec()
	if why != "" {
		t.Fatalf("lane 1 should resolve, got reason %q", why)
	}
	if got, want := strings.Join(spec.argv, " "), "claude --resume sess-beta"; got != want {
		t.Errorf("lane 1 argv = %q, want %q — sessionSpec picked the wrong train", got, want)
	}
	if spec.dir != wt1 {
		t.Errorf("lane 1 dir = %q, want %q", spec.dir, wt1)
	}
}

// Every degrading case must return an empty argv and a non-empty reason, and
// must never panic.
func TestSessionSpecDegrades(t *testing.T) {
	wt := t.TempDir()
	cases := []struct {
		name string
		y    *yard.Yard
	}{
		{
			name: "no lanes at all",
			y:    &yard.Yard{Root: "/repo"},
		},
		{
			name: "empty sessions slice",
			y: &yard.Yard{Root: "/repo", Lanes: []yard.Lane{
				{Branch: "feat/x", Worktree: yard.Worktree{Path: wt}},
			}},
		},
		{
			name: "empty session id",
			y: &yard.Yard{Root: "/repo", Lanes: []yard.Lane{
				{Branch: "feat/x", Worktree: yard.Worktree{Path: wt},
					Sessions: []yard.Session{{SessionID: "", PID: os.Getpid()}}},
			}},
		},
		{
			name: "session not live",
			y: &yard.Yard{Root: "/repo", Lanes: []yard.Lane{
				{Branch: "feat/x", Worktree: yard.Worktree{Path: wt},
					Sessions: []yard.Session{{SessionID: "sess-x", PID: 0}}},
			}},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour})
			m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
			m, _ = m.Update(refreshedMsg{multi: multiOf(c.y)})

			spec, why := m.(Model).sessionSpec()
			if len(spec.argv) != 0 {
				t.Errorf("%s: expected an empty argv, got %v", c.name, spec.argv)
			}
			if why == "" {
				t.Errorf("%s: expected a non-empty reason", c.name)
			}
		})
	}
}

// Pressing s on a train with no session must not spawn anything, must leave
// the tab alone, and must surface the reason in the view.
func TestSKeyWithNoSessionShowsTheReason(t *testing.T) {
	wt := t.TempDir()
	y := &yard.Yard{Root: "/repo", Lanes: []yard.Lane{
		{Branch: "feat/x", Worktree: yard.Worktree{Path: wt}},
	}}
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(y)})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})
	defer func() { cleanup(m) }()

	mm := m.(Model)
	if len(mm.panes) != 0 {
		t.Error("no session on the train should mean no pane and no spawn")
	}
	if mm.tab != tabLanes {
		t.Errorf("tab should stay on Trains, got %v", mm.tab)
	}
	if !strings.Contains(m.View(), "no session on feat/x") {
		t.Errorf("the reason should show up in the view, got:\n%s", m.View())
	}
}

// Pressing s against a worktree that no longer exists on disk must not spawn
// claude — startChild's directory guard has to stop it before exec ever runs.
func TestSKeyMissingWorktreeFailsBeforeSpawning(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "gone")
	y := sessionFixture(missing, missing)

	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(y)})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})
	defer func() { cleanup(m) }()

	mm := m.(Model)
	if childOf(m, "feat/alpha") != nil {
		t.Fatal("a missing worktree must not spawn a real claude process")
	}
	p := mm.paneFor("feat/alpha")
	if p == nil {
		t.Fatal("the failed train should still have a pane, so the reason has somewhere to live")
	}
	if p.err == nil {
		t.Fatal("a missing worktree should set the pane's error")
	}
	if got, want := strings.Join(p.cur.argv, " "), "claude --resume sess-alpha"; got != want {
		t.Errorf("pane argv = %q, want %q", got, want)
	}
	if p.cur.dir != missing {
		t.Errorf("pane dir = %q, want %q", p.cur.dir, missing)
	}
	if !strings.Contains(m.View(), "could not start") {
		t.Errorf("the failure should show up in the view, got:\n%s", m.View())
	}
}

// s only opens a session from the Trains tab; on Cars it must be inert.
func TestSKeyOnCarsTabDoesNothing(t *testing.T) {
	wt0, wt1 := t.TempDir(), t.TempDir()
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(sessionFixture(wt0, wt1))})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("2")})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})
	defer func() { cleanup(m) }()

	mm := m.(Model)
	if len(mm.panes) != 0 {
		t.Error("s on the Cars tab should not spawn anything")
	}
	if mm.tab != tabBeads {
		t.Errorf("s on the Cars tab should not change the tab, got %v", mm.tab)
	}
	if mm.notice != "" {
		t.Errorf("s on the Cars tab should not set a notice, got %q", mm.notice)
	}
}

// A pane is a pty sized from the window, so a spawn before yard has been told
// the window size has no size to use. termSize()'s floors turn that into a
// 1x1 pane rather than an impossible one, which is why the deferral has to
// check the window itself.
func TestSpawnWaitsForTheWindowSize(t *testing.T) {
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour, TermCommand: []string{"cat"}})
	m, _ = m.Update(refreshedMsg{multi: multiOf(fixture())})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	defer func() { cleanup(m) }()

	if childOf(m, orchestratorPane) != nil {
		t.Fatal("a child must not be spawned into a pty sized from a window yard does not know")
	}

	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	if childOf(m, orchestratorPane) == nil {
		t.Fatal("the deferred spawn should happen once the size is known")
	}
}

// r and R re-resolve a train's own session. The configured orchestrator
// command is the orchestrator pane's fallback and nobody else's — launching it
// under a train's branch would host something that has nothing to do with that
// train, keyed as though it did.
func TestRestartOnADegradedTrainDoesNotLaunchTheOrchestrator(t *testing.T) {
	y := &yard.Yard{Root: "/repo", Lanes: []yard.Lane{
		{Branch: "feat/x", Worktree: yard.Worktree{Path: t.TempDir()}},
	}}
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour, TermCommand: []string{"cat"}})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(y)})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	defer func() { cleanup(m) }()

	orch := childOf(m, orchestratorPane)
	if orch == nil {
		t.Fatal("the Conductor tab should have started the orchestrator")
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlX})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")}) // onto feat/x: degraded, nothing spawned

	for _, key := range []string{"r", "R"} {
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
		if p := m.(Model).paneFor("feat/x"); p != nil {
			t.Fatalf("%s on a train with no session spawned %v under its key", key, p.cur.argv)
		}
		if !strings.Contains(m.View(), "no session on feat/x") {
			t.Errorf("%s should leave the reason showing, got:\n%s", key, m.View())
		}
	}
	if childOf(m, orchestratorPane) != orch {
		t.Error("restarting a train's pane must not disturb the orchestrator's own child")
	}
}

// A pane outlives the user looking away, so nothing else reaps it: a lane that
// leaves the rail — merged, or its worktree removed — would strand its viewer
// child and pty with no way left to reach them.
func TestVanishedLaneReapsItsPane(t *testing.T) {
	wt := t.TempDir()
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour, TermCommand: []string{"cat"}})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(sessionFixture(wt, wt))})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	m = hostPane(t, m, "feat/beta", "sh", "-c", "sleep 30")

	// The vanishing lane is also the selected one, so the reap and the
	// selection resync have to compose.
	mm := m.(Model)
	mm.railCur, mm.paneCur = 2, "feat/beta"
	m = mm
	defer func() { cleanup(m) }()

	viewer := childOf(m, "feat/beta")

	only := &yard.Yard{Root: "/repo", Lanes: sessionFixture(wt, wt).Lanes[:1]}
	m, _ = m.Update(refreshedMsg{multi: multiOf(only)})

	mm = m.(Model)
	if p := mm.paneFor("feat/beta"); p != nil {
		t.Error("a pane whose lane left the rail should be stopped and dropped")
	}
	if !waitFor(func() bool { exited, _ := viewer.Exited(); return exited }) {
		t.Error("the vanished lane's viewer child is still running")
	}
	if childOf(m, orchestratorPane) == nil {
		t.Error("the orchestrator's pane is not a train and must never be reaped")
	}
	if mm.paneCur != mm.railKeyAt(mm.railCur) {
		t.Errorf("paneCur %q and railCur %d (%q) disagree after the reap",
			mm.paneCur, mm.railCur, mm.railKeyAt(mm.railCur))
	}
}

// A regression check on the refactor itself: the Conductor tab must still host
// the configured command, now in the orchestrator's own pane.
func TestConductorStillHostsTheConfiguredCommand(t *testing.T) {
	m := termModel(t, "cat")
	defer func() { cleanup(m) }()

	if m.(Model).paneCur != orchestratorPane {
		t.Errorf("the tab should open on the orchestrator pane, got %q", m.(Model).paneCur)
	}
	if got, want := strings.Join(specOf(m, orchestratorPane).argv, " "), "cat"; got != want {
		t.Errorf("orchestrator pane argv = %q, want %q", got, want)
	}
}

// hostPane starts a child in an extra pane the way openSession would, without
// going through s — s resolves a real `claude` argv, which no test may spawn.
// The model is a value, so the pointer method has to run on a bound copy; the
// panes map itself is shared, so the new pane lands in the returned model.
func hostPane(t *testing.T, m tea.Model, key string, argv ...string) tea.Model {
	t.Helper()
	mm := m.(Model)
	mm.startChild(key, termSpec{argv: argv})
	if mm.paneFor(key) == nil || mm.paneFor(key).term == nil {
		t.Fatalf("could not host %v in pane %q", argv, key)
	}
	return mm
}

// Two panes must run at once, and a keystroke must reach only the one the
// Conductor is showing — the whole point of keying them.
func TestPanesCoexistAndInputGoesToTheSelectedOne(t *testing.T) {
	m := termModel(t, "cat")
	m = hostPane(t, m, "feat/alpha", "cat")
	defer func() { cleanup(m) }()

	orch, viewer := childOf(m, orchestratorPane), childOf(m, "feat/alpha")
	if orch == nil {
		t.Fatal("the orchestrator pane should still be hosting its own child")
	}
	if orch == viewer {
		t.Fatal("the two panes are sharing one child")
	}

	for _, r := range "for-the-orchestrator" {
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	if !waitForScreen(orch, "for-the-orchestrator") {
		t.Fatalf("the selected pane's child never echoed the input; screen was:\n%s", orch.Render())
	}
	if strings.Contains(viewer.Render(), "for-the-orchestrator") {
		t.Errorf("input leaked into the unselected pane; screen was:\n%s", viewer.Render())
	}
}

// Output messages carry the pane they came from, so one from a child a pane
// has already let go of must not re-arm a watcher on its replacement.
func TestTermOutputRoutesByPane(t *testing.T) {
	m := termModel(t, "cat")
	m = hostPane(t, m, "feat/alpha", "cat")
	defer func() { cleanup(m) }()

	orch, viewer := childOf(m, orchestratorPane), childOf(m, "feat/alpha")

	if _, cmd := m.Update(termOutputMsg{key: "feat/alpha", t: viewer}); cmd == nil {
		t.Error("a live pane's output should re-arm its own watcher")
	}
	if _, cmd := m.Update(termOutputMsg{key: "feat/alpha", t: orch}); cmd != nil {
		t.Error("output from another pane's child must not re-arm this one")
	}
	if _, cmd := m.Update(termOutputMsg{key: "feat/gone", t: viewer}); cmd != nil {
		t.Error("output for a pane that does not exist must be dropped")
	}

	// Likewise an exit: a child the pane no longer holds cannot mark it dead.
	m2, _ := m.Update(termExitedMsg{key: "feat/alpha", t: orch, err: errStale})
	if p := m2.(Model).paneFor("feat/alpha"); p.err != nil {
		t.Errorf("a stale exit should not land on the pane, got %v", p.err)
	}
}

var errStale = errors.New("stale")

// s must select the train's own pane and leave the orchestrator's child
// running. The worktree is missing so the failure path runs instead of a real
// claude — the orchestrator has to survive that too.
func TestOpenSessionKeepsTheOrchestratorPane(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "gone")
	m := termModel(t, "cat")
	m, _ = m.Update(refreshedMsg{multi: multiOf(sessionFixture(missing, missing))})
	defer func() { cleanup(m) }()

	orch := childOf(m, orchestratorPane)
	if orch == nil {
		t.Fatal("the Conductor tab should have started the orchestrator")
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlX})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("1")})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})

	if childOf(m, orchestratorPane) != orch {
		t.Error("s must not kill the orchestrator's child any more")
	}
	if exited, _ := orch.Exited(); exited {
		t.Error("the orchestrator's child should still be running")
	}
	if got := m.(Model).paneCur; got != "feat/alpha" {
		t.Errorf("paneCur = %q, want the selected train's branch", got)
	}
	if !strings.Contains(m.View(), "could not start") {
		t.Errorf("the train's pane should show its own failure, got:\n%s", m.View())
	}
}

// Looking away from a pane and coming back must not restart it: the child is
// a client on a real session, and restarting it would throw the transcript
// away. Pressing s on a train already hosting a live child reuses it.
func TestOpenSessionReusesALivePane(t *testing.T) {
	wt0, wt1 := t.TempDir(), t.TempDir()
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour, TermCommand: []string{"cat"}})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(sessionFixture(wt0, wt1))})
	m = hostPane(t, m, "feat/alpha", "cat")
	defer func() { cleanup(m) }()

	viewer := childOf(m, "feat/alpha")

	// Away to the dashboard and back — the pane must be untouched throughout.
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlX})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("1")})
	if childOf(m, "feat/alpha") != viewer {
		t.Fatal("looking away killed the pane")
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})

	if childOf(m, "feat/alpha") != viewer {
		t.Error("s should reuse the live pane, not restart it")
	}
	if mm := m.(Model); mm.tab != tabTerm || mm.paneCur != "feat/alpha" || !mm.termFocus {
		t.Errorf("s should select and focus the pane, got tab %v paneCur %q focus %v",
			mm.tab, mm.paneCur, mm.termFocus)
	}
}

// A resize has to reach every pane, not just the visible one: an unselected
// pane keeps running and would come back reflowed to a window that is gone.
// `tput cols` asks the pty, so the answer proves the resize reached the
// child — narrowed by the rail's fixed width, since termSize() always leaves
// room for it beside the pane.
func TestResizeReachesEveryPane(t *testing.T) {
	argv := []string{"sh", "-c", "sleep 0.3; tput cols"}
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour, TermCommand: argv})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m, _ = m.Update(refreshedMsg{multi: multiOf(fixture())})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	m = hostPane(t, m, "feat/alpha", argv...)
	defer func() { cleanup(m) }()

	m, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	wantCols := fmt.Sprint(100 - railWidth)

	for _, key := range []string{orchestratorPane, "feat/alpha"} {
		child := childOf(m, key)
		if child == nil {
			t.Fatalf("pane %q lost its child", key)
		}
		if !waitForScreen(child, wantCols) {
			t.Errorf("pane %q never saw the new width; screen was:\n%s", key, child.Render())
		}
	}
}

// r and R act on the pane the Conductor is showing, and each pane keeps its
// own resumable spec — the fresh flag must not leak between them.
func TestRestartActsOnTheSelectedPaneOnly(t *testing.T) {
	m := termModel(t, "sh", "-c", "sleep 5")
	m = hostPane(t, m, "feat/alpha", "sh", "-c", "sleep 6")
	mm := m.(Model)
	mm.paneCur = "feat/alpha"
	m = mm
	defer func() { cleanup(m) }()

	orch, viewer := childOf(m, orchestratorPane), childOf(m, "feat/alpha")

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlX}) // release focus
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("R")})

	if childOf(m, orchestratorPane) != orch {
		t.Error("R restarted a pane the user was not looking at")
	}
	if childOf(m, "feat/alpha") == viewer {
		t.Error("R should have restarted the selected pane")
	}
	if !specOf(m, "feat/alpha").fresh {
		t.Error("R should have started the selected pane fresh")
	}
	if specOf(m, orchestratorPane).fresh {
		t.Error("R must not mark another pane fresh")
	}
	// The pane keeps the resumable argv; only the exec'd form is stripped.
	if got, want := strings.Join(specOf(m, "feat/alpha").argv, " "), "sh -c sleep 6"; got != want {
		t.Errorf("pane argv after R = %q, want %q", got, want)
	}
	if got, want := strings.Join(m.(Model).startedCommand(), " "), "sh sleep 6"; got != want {
		t.Errorf("startedCommand() after R = %q, want %q", got, want)
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlX})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")})
	if specOf(m, "feat/alpha").fresh {
		t.Error("r should go back to resuming the selected pane")
	}
	if got, want := strings.Join(m.(Model).startedCommand(), " "), "sh -c sleep 6"; got != want {
		t.Errorf("startedCommand() after r = %q, want %q", got, want)
	}
}

// A message from a terminal stopTerm already retired must not overwrite the
// state of the terminal that replaced it. This is the shape that reproduced
// the defect: stopTerm closes the old terminal while its waitForTerm
// goroutine is still armed on it, and that goroutine's eventual
// termExitedMsg used to land unconditionally on whatever startTerm had just
// focused.
func TestStaleExitMessageDoesNotDisturbLiveTerminal(t *testing.T) {
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour, TermCommand: []string{"cat"}})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m, _ = m.Update(refreshedMsg{multi: multiOf(fixture())})
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	defer func() { cleanup(m) }()

	if cmd == nil {
		t.Fatal("opening the tab should arm a waiter")
	}

	// Run the waiter for terminal #1 on its own goroutine so it is genuinely
	// armed and blocking, the way Bubble Tea actually runs commands. cat's own
	// startup can dirty the screen once before anything else happens, so the
	// goroutine re-arms on its own termOutputMsg (bypassing Update, which
	// would otherwise apply the very fix under test) until it sees the exit.
	msgCh := make(chan tea.Msg, 4)
	go func() {
		armed := cmd
		for {
			msg := armed()
			msgCh <- msg
			out, ok := msg.(termOutputMsg)
			if !ok {
				return
			}
			armed = waitForTerm(out.key, out.t)
		}
	}()

	// stopTerm closes terminal #1 while the goroutine above is still parked
	// in its select on Dirty/Done.
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlX})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")})

	var exited termExitedMsg
	found := false
	deadline := time.After(5 * time.Second)
	for !found {
		select {
		case msg := <-msgCh:
			if e, ok := msg.(termExitedMsg); ok {
				exited, found = e, true
			}
		case <-deadline:
			t.Fatal("the retired terminal's waiter never returned a termExitedMsg")
		}
	}

	m, _ = m.Update(exited)

	if !m.(Model).termFocus {
		t.Error("a stale exit message should not have cleared focus from the live terminal")
	}
	if err := errOf(m, orchestratorPane); err != nil {
		t.Errorf("a stale exit message should not have set the pane's error, got %v", err)
	}
	if childOf(m, orchestratorPane) == nil {
		t.Error("the live terminal should still be set")
	}

	// The matching half: a stale termOutputMsg must not re-arm a waiter for
	// the retired terminal either, or duplicate waiters accumulate across
	// restarts.
	if _, staleCmd := m.Update(termOutputMsg{key: exited.key, t: exited.t}); staleCmd != nil {
		t.Error("a stale termOutputMsg must not re-arm a waiter")
	}
}

// Driven through several restarts, no message from a retired terminal should
// ever be mistaken for one about the terminal currently on screen. Before the
// identity fix, applying those stale messages actually corrupted the model 4
// times across 5 restarts, clearing termFocus from a live, unexited child.
func TestNoSpuriousExitsAcrossRepeatedRestarts(t *testing.T) {
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour, TermCommand: []string{"cat"}})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m, _ = m.Update(refreshedMsg{multi: multiOf(fixture())})
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	defer func() { cleanup(m) }()

	// A small event loop mirroring how Bubble Tea actually runs commands:
	// every returned cmd runs on its own goroutine, and whatever it returns
	// is fed back into Update.
	msgCh := make(chan tea.Msg, 32)
	run := func(c tea.Cmd) {
		if c == nil {
			return
		}
		go func() {
			if msg := c(); msg != nil {
				msgCh <- msg
			}
		}()
	}
	run(cmd)

	spurious := 0
	// drain feeds every message that arrives within window back into Update,
	// re-arming whatever cmd comes back. It is bounded rather than counted,
	// since a restart can leave more than one waiter racing to report.
	//
	// spurious counts effect, not delivery: a termExitedMsg can legitimately
	// be delivered for a terminal that is still alive and unexited (Dirty and
	// Done are both ready on a freshly re-armed waiter, so select can pick
	// either), and Update is supposed to shrug that off. What must never
	// happen is that message actually changing the model for the worse, so
	// this snapshots termFocus and the pane's error for exactly that case
	// before Update runs and only counts it if the stale message got through
	// anyway.
	drain := func(window time.Duration) {
		deadline := time.After(window)
		for {
			select {
			case msg := <-msgCh:
				var checkEffect, focusBefore, errNilBefore bool
				if _, ok := msg.(termExitedMsg); ok {
					if child := childOf(m, orchestratorPane); child != nil {
						if exited, _ := child.Exited(); !exited {
							checkEffect = true
							focusBefore = m.(Model).termFocus
							errNilBefore = errOf(m, orchestratorPane) == nil
						}
					}
				}
				m, cmd = m.Update(msg)
				if checkEffect {
					if (focusBefore && !m.(Model).termFocus) || (errNilBefore && errOf(m, orchestratorPane) != nil) {
						spurious++
					}
				}
				run(cmd)
			case <-deadline:
				return
			}
		}
	}

	for i := 0; i < 5; i++ {
		drain(50 * time.Millisecond)
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlX})
		m, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")})
		run(cmd)
	}
	// A longer final drain to catch any retired waiter still in flight.
	drain(1 * time.Second)

	if spurious != 0 {
		t.Errorf("got %d spurious termExitedMsg deliveries across 5 restarts, want 0", spurious)
	}
	if !m.(Model).termFocus {
		t.Error("termFocus should be true after the last restart")
	}
	if err := errOf(m, orchestratorPane); err != nil {
		t.Errorf("the pane's error should be nil after the last restart, got %v", err)
	}
}
