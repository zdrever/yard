package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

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

// cleanup kills any child the model started. Model is a value type, so the
// assertion result has to be bound to a variable before a pointer method can
// be called on it.
func cleanup(m tea.Model) {
	mm, ok := m.(Model)
	if ok {
		mm.stopTerm()
	}
}

func waitForView(t *testing.T, m tea.Model, want string) bool {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(m.View(), want) {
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
	if m.(Model).term != nil {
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
// termCur always keeps the resumable form — only startedCommand()'s report of
// what actually ran (and the exec'd argv itself) get freshCommand applied.
// That is what lets r put the resume flags back after an R; a version that
// stored the stripped argv into termCur would make every later r replay the
// already-stripped command, which is the regression the termCur.argv
// assertion after R below is here to catch.
func TestFreshRestartDropsResumeFlags(t *testing.T) {
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour,
		TermCommand: []string{"sh", "-c", "sleep 5"}})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m, _ = m.Update(refreshedMsg{multi: multiOf(fixture())})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	defer func() { cleanup(m) }()

	if m.(Model).termCur.fresh {
		t.Error("opening the tab should resume, not start fresh")
	}
	if got, want := strings.Join(m.(Model).startedCommand(), " "), "sh -c sleep 5"; got != want {
		t.Errorf("startedCommand() = %q, want %q", got, want)
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlX}) // release focus
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("R")})
	if !m.(Model).termCur.fresh {
		t.Error("R should have started a fresh session")
	}
	if got, want := strings.Join(m.(Model).startedCommand(), " "), "sh sleep 5"; got != want {
		t.Errorf("startedCommand() after R = %q, want %q", got, want)
	}
	// termCur.argv itself must stay the unstripped, resumable form — this is
	// the assertion that would have caught the regression where R's stripped
	// argv got written into termCur and stuck there for every later r.
	if got, want := strings.Join(m.(Model).termCur.argv, " "), "sh -c sleep 5"; got != want {
		t.Errorf("termCur.argv after R = %q, want %q (must stay resumable so r can restore it)", got, want)
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlX})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")})
	if m.(Model).termCur.fresh {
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
	if m.(Model).term != nil {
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
	if mm.term != nil {
		t.Error("no session on the train should mean no spawn")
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
	if mm.term != nil {
		t.Fatal("a missing worktree must not spawn a real claude process")
	}
	if mm.termErr == nil {
		t.Fatal("a missing worktree should set termErr")
	}
	if got, want := strings.Join(mm.termCur.argv, " "), "claude --resume sess-alpha"; got != want {
		t.Errorf("termCur.argv = %q, want %q", got, want)
	}
	if mm.termCur.dir != missing {
		t.Errorf("termCur.dir = %q, want %q", mm.termCur.dir, missing)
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
	if mm.term != nil {
		t.Error("s on the Cars tab should not spawn anything")
	}
	if mm.tab != tabBeads {
		t.Errorf("s on the Cars tab should not change the tab, got %v", mm.tab)
	}
	if mm.notice != "" {
		t.Errorf("s on the Cars tab should not set a notice, got %q", mm.notice)
	}
}

// A regression check on the refactor itself: the Conductor tab must still
// host the configured command, now via termCur rather than a bespoke field.
func TestConductorStillHostsTheConfiguredCommand(t *testing.T) {
	m := termModel(t, "cat")
	defer func() { cleanup(m) }()

	if got, want := strings.Join(m.(Model).termCur.argv, " "), "cat"; got != want {
		t.Errorf("termCur.argv = %q, want %q", got, want)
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
			armed = waitForTerm(out.t)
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
	if m.(Model).termErr != nil {
		t.Errorf("a stale exit message should not have set termErr, got %v", m.(Model).termErr)
	}
	if m.(Model).term == nil {
		t.Error("the live terminal should still be set")
	}

	// The matching half: a stale termOutputMsg must not re-arm a waiter for
	// the retired terminal either, or duplicate waiters accumulate across
	// restarts.
	if _, staleCmd := m.Update(termOutputMsg{t: exited.t}); staleCmd != nil {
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
	// this snapshots termFocus/termErr for exactly that case before Update
	// runs and only counts it if the stale message got through anyway.
	drain := func(window time.Duration) {
		deadline := time.After(window)
		for {
			select {
			case msg := <-msgCh:
				var checkEffect, focusBefore, errNilBefore bool
				if _, ok := msg.(termExitedMsg); ok {
					if mm := m.(Model); mm.term != nil {
						if exited, _ := mm.term.Exited(); !exited {
							checkEffect = true
							focusBefore = mm.termFocus
							errNilBefore = mm.termErr == nil
						}
					}
				}
				m, cmd = m.Update(msg)
				if checkEffect {
					after := m.(Model)
					if (focusBefore && !after.termFocus) || (errNilBefore && after.termErr != nil) {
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
	if m.(Model).termErr != nil {
		t.Errorf("termErr should be nil after the last restart, got %v", m.(Model).termErr)
	}
}
