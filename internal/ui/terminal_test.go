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
	"github.com/charmbracelet/x/ansi"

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
		name       string
		y          *yard.Yard
		wantReason string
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
			wantReason: "no session id to resume on feat/x",
		},
		{
			name: "session not live",
			y: &yard.Yard{Root: "/repo", Lanes: []yard.Lane{
				{Branch: "feat/x", Worktree: yard.Worktree{Path: wt},
					Sessions: []yard.Session{{SessionID: "sess-x", PID: 0}}},
			}},
			wantReason: "the session on feat/x is no longer running",
		},
		{
			// Liveness is checked before the missing-id check, so a dead
			// session with no session id reports that it is dead rather than
			// that it has no id to resume — the reason a reader wants first.
			name: "empty session id and not live",
			y: &yard.Yard{Root: "/repo", Lanes: []yard.Lane{
				{Branch: "feat/x", Worktree: yard.Worktree{Path: wt},
					Sessions: []yard.Session{{SessionID: "", PID: 0}}},
			}},
			wantReason: "the session on feat/x is no longer running",
		},
		{
			// A bg session with no job id has no handle claude attach can use —
			// its SessionID is a red herring, --resume refuses a bg session.
			name: "bg session with empty job id",
			y: &yard.Yard{Root: "/repo", Lanes: []yard.Lane{
				{Branch: "feat/x", Worktree: yard.Worktree{Path: wt},
					Sessions: []yard.Session{{SessionID: "sess-x", Kind: "bg", JobID: "", PID: os.Getpid()}}},
			}},
			wantReason: "no job id to attach to on feat/x",
		},
		{
			// A dead bg session must degrade the same way a dead interactive
			// one does, before the fork even looks at the job id.
			name: "bg session not live",
			y: &yard.Yard{Root: "/repo", Lanes: []yard.Lane{
				{Branch: "feat/x", Worktree: yard.Worktree{Path: wt},
					Sessions: []yard.Session{{SessionID: "sess-x", Kind: "bg", JobID: "job-1", PID: 0}}},
			}},
			wantReason: "the session on feat/x is no longer running",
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
			if c.wantReason != "" && why != c.wantReason {
				t.Errorf("%s: reason = %q, want %q", c.name, why, c.wantReason)
			}
		})
	}
}

// A bg session must be opened with `claude attach <jobId>`, never
// `--resume <sessionId>` — a bg agent refuses --resume outright. The job id
// here is deliberately not a prefix of the session id, so an implementation
// that derives the job id from SessionID (rather than reading the published
// JobID field) cannot pass this test by accident.
func TestSessionSpecAttachesABackgroundSession(t *testing.T) {
	wt := t.TempDir()
	y := &yard.Yard{Root: "/repo", Lanes: []yard.Lane{
		{Branch: "feat/x", Worktree: yard.Worktree{Path: wt},
			Sessions: []yard.Session{{SessionID: "sess-alpha-full", Kind: "bg", JobID: "job-77", PID: os.Getpid()}}},
	}}
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(y)})

	spec, why := m.(Model).sessionSpec()
	if why != "" {
		t.Fatalf("bg session with a job id should resolve, got reason %q", why)
	}
	if got, want := strings.Join(spec.argv, " "), "claude attach job-77"; got != want {
		t.Errorf("argv = %q, want %q", got, want)
	}
	if spec.dir != wt {
		t.Errorf("dir = %q, want %q", spec.dir, wt)
	}
	// attached is what tells R there is no fresh variant to start — the bg
	// arm is the one and only place that sets it.
	if !spec.attached {
		t.Error("a bg session's spec must be marked attached")
	}
}

// The bg arm never reads SessionID, so a bg session missing one must still
// attach on its job id. This pins the ordering: checking SessionID before
// the kind fork would wrongly degrade this to "no session id to resume".
func TestSessionSpecAttachesABackgroundSessionWithNoSessionID(t *testing.T) {
	wt := t.TempDir()
	y := &yard.Yard{Root: "/repo", Lanes: []yard.Lane{
		{Branch: "feat/x", Worktree: yard.Worktree{Path: wt},
			Sessions: []yard.Session{{SessionID: "", Kind: "bg", JobID: "job-77", PID: os.Getpid()}}},
	}}
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{multi: multiOf(y)})

	spec, why := m.(Model).sessionSpec()
	if why != "" {
		t.Fatalf("bg session with no session id should resolve, got reason %q", why)
	}
	if got, want := strings.Join(spec.argv, " "), "claude attach job-77"; got != want {
		t.Errorf("argv = %q, want %q", got, want)
	}
	if spec.dir != wt {
		t.Errorf("dir = %q, want %q", spec.dir, wt)
	}
}

// An interactive session, and a session whose Kind is empty (an older
// registry entry, before this field existed), must both take the --resume
// path unchanged. This pins that the attach fork is opt-in: only an explicit
// Kind == "bg" diverts, everything else keeps behaving exactly as before.
func TestSessionSpecNonBackgroundKindsStillResume(t *testing.T) {
	wt := t.TempDir()
	cases := []struct {
		name string
		kind string
	}{
		{name: "kind interactive", kind: "interactive"},
		{name: "kind absent", kind: ""},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			y := &yard.Yard{Root: "/repo", Lanes: []yard.Lane{
				{Branch: "feat/x", Worktree: yard.Worktree{Path: wt},
					Sessions: []yard.Session{{SessionID: "sess-x", Kind: c.kind, PID: os.Getpid()}}},
			}}
			var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour})
			m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
			m, _ = m.Update(refreshedMsg{multi: multiOf(y)})

			spec, why := m.(Model).sessionSpec()
			if why != "" {
				t.Fatalf("%s: should resolve, got reason %q", c.name, why)
			}
			if got, want := strings.Join(spec.argv, " "), "claude --resume sess-x"; got != want {
				t.Errorf("%s: argv = %q, want %q", c.name, got, want)
			}
			// The --resume arm never marks its spec attached — only the bg
			// arm does, and this case (interactive, and Kind absent) is
			// exactly the two ways to reach the --resume arm.
			if spec.attached {
				t.Errorf("%s: spec must not be marked attached", c.name)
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

// hostAttachedPane is hostPane's sibling for the R-decline tests: it hosts
// key with a spec marked attached, and leaves the Conductor tab open on that
// pane so a key press reaches the r/R handlers. It never goes through
// sessionSpecFor — no test may let a real `claude attach` reach exec — so
// argv is always the caller's harmless stand-in; attached is the only thing
// under test. Unlike hostPane it does not require p.term != nil: startChild
// sets p.cur before the pty is created, so this stays usable in a sandbox
// with no pty, where the field is exactly what these tests read.
func hostAttachedPane(t *testing.T, m tea.Model, key string, argv ...string) tea.Model {
	t.Helper()
	mm := m.(Model)
	mm.startChild(key, termSpec{argv: argv, attached: true})
	if mm.paneFor(key) == nil {
		t.Fatalf("could not host %v in pane %q", argv, key)
	}
	mm.tab = tabTerm
	mm.paneCur = key
	return mm
}

// R on an attached pane must decline rather than silently repeat what r
// does: the job IS the session, and a "fresh" variant would mean yard
// spawning a crew, which the no-mutation invariant forbids. The child
// pointer assertion is the one that would pin the guard's ordering on a
// machine where term.New succeeds — in this sandbox there is no pty, so
// term.New fails, p.term is nil before and after, and that comparison can
// never fail even against a guard wrongly placed after stopPane. The
// scroll/sbLen/err assertions below are what actually hold here: they are
// seeded with values stopPane unconditionally clobbers (see stopPane in
// terminal.go), values that do not depend on a live child, so a guard
// placed after stopPane would still be caught by them even with no pty.
func TestRDeclinesOnAnAttachedPane(t *testing.T) {
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	key := "feat/attached"
	m = hostAttachedPane(t, m, key, "sh", "-c", "sleep 5")
	defer func() { cleanup(m) }()

	before := childOf(m, key)

	mm := m.(Model)
	p := mm.paneFor(key)
	if p == nil {
		t.Fatal("could not find the hosted pane")
	}
	p.scroll = 7
	p.sbLen = 42
	p.err = errors.New("seeded to prove stopPane did not run")
	wantScroll, wantSbLen, wantErr := p.scroll, p.sbLen, p.err
	m = mm

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("R")})

	mm = m.(Model)
	if want := "no fresh session to start on " + key; mm.notice != want {
		t.Errorf("notice = %q, want %q", mm.notice, want)
	}
	if specOf(m, key).fresh {
		t.Error("R must not mark an attached spec fresh")
	}
	if childOf(m, key) != before {
		t.Error("R must not have touched the child — the guard must run before stopPane")
	}
	p = mm.paneFor(key)
	if p == nil {
		t.Fatal("pane vanished after R")
	}
	if p.scroll != wantScroll {
		t.Errorf("p.scroll = %d, want %d unchanged — stopPane must not have run", p.scroll, wantScroll)
	}
	if p.sbLen != wantSbLen {
		t.Errorf("p.sbLen = %d, want %d unchanged — stopPane must not have run", p.sbLen, wantSbLen)
	}
	if p.err != wantErr {
		t.Errorf("p.err = %v, want %v unchanged — stopPane must not have run", p.err, wantErr)
	}
}

// r on an attached pane keeps reattaching, unchanged by the R guard, and
// clears any notice R left behind — every keypress clears m.notice before
// the switch runs, r included.
func TestRReattachesAnAttachedPane(t *testing.T) {
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	key := "feat/attached-r"
	m = hostAttachedPane(t, m, key, "sh", "-c", "sleep 5")

	mm := m.(Model)
	mm.notice = "no fresh session to start on " + key // simulate a stale R decline
	m = mm
	defer func() { cleanup(m) }()

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")})

	mm = m.(Model)
	if mm.notice != "" {
		t.Errorf("r should have cleared the stale notice, got %q", mm.notice)
	}
	if specOf(m, key).fresh {
		t.Error("r must never mark the spec fresh")
	}
}

// startTerm itself must refuse to mark an attached spec fresh, independent
// of the R key: the key handler is not startTerm's only caller, and the
// property has to hold for every one of them. stopPane runs first so the
// pane starts this call with no live child, the same state R leaves it in
// after declining — the way startTerm would actually be reached again.
func TestStartTermCannotMakeAttachedSpecFresh(t *testing.T) {
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	key := "feat/attached-fresh"
	m = hostAttachedPane(t, m, key, "sh", "-c", "sleep 5")
	defer func() { cleanup(m) }()

	mm := m.(Model)
	mm.stopPane(key)
	mm.startTerm(true)

	if specOf(mm, key).fresh {
		t.Error("startTerm(true) must not mark an attached spec fresh")
	}
}

// termFooter must not advertise "R fresh" on an attached pane — there is no
// fresh variant to offer — and must swap in "r reattach" instead. An
// ordinary pane keeps advertising both exactly as before.
func TestTermFooterReflectsAttachedVsOrdinaryPane(t *testing.T) {
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	key := "feat/attached-footer"
	m = hostAttachedPane(t, m, key, "sh", "-c", "sleep 5")
	defer func() { cleanup(m) }()

	mm := m.(Model)
	footer := mm.termFooter()
	if !strings.Contains(footer, "r reattach") {
		t.Errorf("attached pane footer should offer r reattach, got:\n%s", footer)
	}
	if strings.Contains(footer, "R fresh") {
		t.Errorf("attached pane footer must not advertise R fresh, got:\n%s", footer)
	}

	// An ordinary (never-hosted) pane, by contrast, keeps offering both.
	mm.paneCur = orchestratorPane
	ordinary := mm.termFooter()
	if !strings.Contains(ordinary, "r restart") || !strings.Contains(ordinary, "R fresh") {
		t.Errorf("an ordinary pane footer should still offer r restart and R fresh, got:\n%s", ordinary)
	}
}

// m.notice would otherwise be invisible on the Conductor tab: footer() is
// what normally renders it, but View() calls termFooter() instead while the
// Terminal tab is open (see termFooter's own doc comment). The default,
// unfocused, unscrolled branch has to prepend it.
func TestTermFooterRendersNotice(t *testing.T) {
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	mm := m.(Model)
	mm.notice = "no fresh session to start on feat/x"

	footer := mm.termFooter()
	if !strings.Contains(footer, mm.notice) {
		t.Errorf("termFooter should render the notice, got:\n%s", footer)
	}
}

// The scrolled-back branch is a separate return path from the default one,
// and needs its own coverage: a notice set while scrolled must still show.
func TestTermFooterRendersNoticeWhileScrolled(t *testing.T) {
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	mm := m.(Model)
	// No child needs to be spawned to reach the scrolled branch — it only
	// requires p.scroll > 0, and p.term == nil already skips the focused
	// branch above it. ensurePane keeps this test from leaking a real pty
	// child, unlike startChild.
	p := mm.ensurePane(orchestratorPane)
	p.scroll = 3
	mm.notice = "no fresh session to start on feat/x"

	footer := mm.termFooter()
	if !strings.Contains(footer, mm.notice) {
		t.Errorf("termFooter should render the notice while scrolled, got:\n%s", footer)
	}
}

// This is the test that pins the whole defect. Truncate cuts from the
// right, and both notice branches put the notice on the LEFT and the remedy
// on the RIGHT, so a right-truncate to the terminal width drops exactly the
// remedy the comments above each branch promise to protect. "feat/drive-
// attached-crews-and-scrollback-fix" (44 columns) is long enough that the
// composed hint — 73 columns of notice + 3 of separator + 19 of tail — runs
// to 95 columns, well past an 80-column terminal, so this actually exercises
// the cut, unlike the short-branch tests below it which never reach 80
// columns at all. termFooter has to fit the composed line itself and choose
// to spend the missing width on the notice, not the remedy.
func TestTermFooterKeepsTheRemedyWhenTheNoticeOverflowsAttached(t *testing.T) {
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	key := "feat/drive-attached-crews-and-scrollback-fix"
	m = hostAttachedPane(t, m, key, "sh", "-c", "sleep 5")
	defer func() { cleanup(m) }()

	mm := m.(Model)
	mm.notice = "no fresh session to start on " + key

	footer := mm.termFooter()
	if w := ansi.StringWidth(footer); w > 80 {
		t.Errorf("termFooter width = %d, want <= 80; got:\n%s", w, footer)
	}
	if !strings.Contains(footer, "r reattach") {
		t.Errorf("termFooter must keep the remedy (r reattach) on screen, got:\n%s", footer)
	}
	if !strings.Contains(footer, "q quit") {
		t.Errorf("termFooter must keep q quit on screen, got:\n%s", footer)
	}
	// The notice is what gave way: only a recognizable head of it should
	// survive, not the whole thing (which would mean the remedy was cut
	// instead, or that nothing was fit to the width at all).
	if !strings.Contains(footer, "no fresh session to start on") {
		t.Errorf("termFooter should keep the head of the notice, got:\n%s", footer)
	}
}

// The scrolled branch has the same failure mode as the default one: the
// notice can push "G live" — the only way back to the live screen — off the
// edge of the frame, and "q quit" with it. Same overflowing branch as the
// attached test above (95 -> 91 columns composed, since the scrolled tail is
// shorter), still well past 80.
func TestTermFooterKeepsTheRemedyWhenTheNoticeOverflowsScrolled(t *testing.T) {
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	mm := m.(Model)
	p := mm.ensurePane(orchestratorPane)
	p.scroll = 3
	key := "feat/drive-attached-crews-and-scrollback-fix"
	mm.notice = "no fresh session to start on " + key

	footer := mm.termFooter()
	if w := ansi.StringWidth(footer); w > 80 {
		t.Errorf("termFooter width = %d, want <= 80; got:\n%s", w, footer)
	}
	if !strings.Contains(footer, "G live") {
		t.Errorf("termFooter must keep the remedy (G live) on screen, got:\n%s", footer)
	}
	if !strings.Contains(footer, "q quit") {
		t.Errorf("termFooter must keep q quit on screen, got:\n%s", footer)
	}
	if !strings.Contains(footer, "no fresh session to start on") {
		t.Errorf("termFooter should keep the head of the notice, got:\n%s", footer)
	}
}

// At an 80-column terminal, a 25-column branch composes a hint that never
// reaches 80 columns in either notice branch, so nothing here truncates —
// this only pins that the untruncated case still shows both the notice and
// the remedy in full. It does NOT exercise the truncation path; see
// TestTermFooterKeepsTheRemedyWhenTheNoticeOverflowsAttached above for that.
func TestTermFooterNoticeAndRemedyBothFitAtEightyColumnsAttached(t *testing.T) {
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	key := "feat/drive-attached-crews"
	m = hostAttachedPane(t, m, key, "sh", "-c", "sleep 5")
	defer func() { cleanup(m) }()

	mm := m.(Model)
	mm.notice = "no fresh session to start on " + key

	footer := mm.termFooter()
	if w := ansi.StringWidth(footer); w > 80 {
		t.Errorf("termFooter width = %d, want <= 80; got:\n%s", w, footer)
	}
	if !strings.Contains(footer, mm.notice) {
		t.Errorf("termFooter should still contain the notice, got:\n%s", footer)
	}
	if !strings.Contains(footer, "r reattach") {
		t.Errorf("termFooter must keep the remedy (r reattach) on screen, got:\n%s", footer)
	}
}

// Same non-truncating case for the scrolled branch: nothing here overflows
// 80 columns, so this only pins that both the notice and the remedy show in
// full when there was room for both. See
// TestTermFooterKeepsTheRemedyWhenTheNoticeOverflowsScrolled for the case
// that actually exercises the cut.
func TestTermFooterNoticeAndRemedyBothFitAtEightyColumnsScrolled(t *testing.T) {
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	mm := m.(Model)
	p := mm.ensurePane(orchestratorPane)
	p.scroll = 3
	mm.notice = "no fresh session to start on feat/drive-attached-crews"

	footer := mm.termFooter()
	if w := ansi.StringWidth(footer); w > 80 {
		t.Errorf("termFooter width = %d, want <= 80; got:\n%s", w, footer)
	}
	if !strings.Contains(footer, mm.notice) {
		t.Errorf("termFooter should still contain the notice, got:\n%s", footer)
	}
	if !strings.Contains(footer, "G live") {
		t.Errorf("termFooter must keep the remedy (G live) on screen, got:\n%s", footer)
	}
}

// A terminal narrower than even the fixed tail ("r reattach · q quit" is 19
// columns) leaves nothing for the notice at all. termFooter must still stay
// inside the width and must not panic; the code's choice at this extreme is
// to keep as much of the tail — the way back — as fits, and drop the notice
// entirely, since the tail is what noticeHint falls back to truncating once
// its budget for the notice goes negative.
func TestTermFooterNoticeHintDegenerateWidth(t *testing.T) {
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	key := "feat/drive-attached-crews-and-scrollback-fix"
	m = hostAttachedPane(t, m, key, "sh", "-c", "sleep 5")
	defer func() { cleanup(m) }()

	mm := m.(Model)
	mm.notice = "no fresh session to start on " + key
	mm.width = 10

	footer := mm.termFooter()
	if w := ansi.StringWidth(footer); w > 10 {
		t.Errorf("termFooter width = %d, want <= 10; got:\n%s", w, footer)
	}
	// Truncate("r reattach · q quit", 10) yields "r reattac…" — check a
	// prefix of the tail, not the whole thing, since the tail itself is cut.
	if !strings.Contains(footer, "r reatta") {
		t.Errorf("termFooter should keep a head of the tail at this width, got:\n%s", footer)
	}
	if strings.Contains(footer, "no fresh") {
		t.Errorf("termFooter should drop the notice entirely at this width, got:\n%s", footer)
	}
}

// With no notice set, both the ordinary and attached default hints must be
// byte-for-byte what they were before this fix — the notice-fitting logic
// must not touch the common, no-notice path.
func TestTermFooterNoNoticeHintsUnchanged(t *testing.T) {
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	key := "feat/drive-attached-crews"
	m = hostAttachedPane(t, m, key, "sh", "-c", "sleep 5")
	defer func() { cleanup(m) }()

	mm := m.(Model)
	attached := ansi.Strip(mm.termFooter())
	wantAttached := "\nj/k select · enter focus · pgup/pgdn scroll · r reattach · 1 trains · 2 cars · q quit\n"
	if attached != wantAttached {
		t.Errorf("attached hint = %q, want %q", attached, wantAttached)
	}

	mm.paneCur = orchestratorPane
	ordinary := ansi.Strip(mm.termFooter())
	wantOrdinary := "\nj/k select · enter focus · pgup/pgdn scroll · r restart · R fresh · 1 trains · 2 cars · q quit\n"
	if ordinary != wantOrdinary {
		t.Errorf("ordinary hint = %q, want %q", ordinary, wantOrdinary)
	}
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

// follow must anchor a scrolled-back viewport on the lines it is already
// showing as new output grows the history, and must leave a live pane
// (scroll 0) alone — that pane is supposed to track the child, not history.
func TestFollowKeepsScrolledContentInPlace(t *testing.T) {
	p := &pane{sbLen: 100, scroll: 20}
	p.follow(110)
	if p.scroll != 30 {
		t.Errorf("scroll after follow = %d, want 30 (grew by the same 10 lines sbLen grew by)", p.scroll)
	}
	if p.sbLen != 110 {
		t.Errorf("sbLen after follow = %d, want 110", p.sbLen)
	}

	live := &pane{sbLen: 100, scroll: 0}
	live.follow(110)
	if live.scroll != 0 {
		t.Errorf("a live pane must stay live after follow, got scroll %d", live.scroll)
	}
}

// scrollTo and scrollBy must clamp at both ends: never below 0 (there is no
// history before the start), never past sbLen (there is nothing further back
// than the oldest line the pane has actually seen).
func TestScrollClampsAtBothEnds(t *testing.T) {
	p := &pane{sbLen: 50}

	p.scrollTo(-10)
	if p.scroll != 0 {
		t.Errorf("scrollTo(-10) = %d, want 0", p.scroll)
	}
	p.scrollTo(1000)
	if p.scroll != 50 {
		t.Errorf("scrollTo(1000) = %d, want 50 (clamped to sbLen)", p.scroll)
	}

	p.scroll = 10
	p.scrollBy(-1000)
	if p.scroll != 0 {
		t.Errorf("scrollBy(-1000) = %d, want 0", p.scroll)
	}
	p.scrollBy(1000)
	if p.scroll != 50 {
		t.Errorf("scrollBy(1000) = %d, want 50 (clamped to sbLen)", p.scroll)
	}
}

// scrollModel builds a Conductor-tab model with a synthetic orchestrator pane
// that carries history but no child. The scroll gestures are pure model
// state — pageLines, scrollPane and scrollPaneTo never touch p.term — which
// is exactly what lets them be exercised here, in a sandbox that cannot
// create a pty for a real child to test against.
func scrollModel(t *testing.T, sbLen int) tea.Model {
	t.Helper()
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	mm := m.(Model)
	mm.tab = tabTerm
	mm.panes = map[string]*pane{orchestratorPane: {sbLen: sbLen}}
	return mm
}

func TestScrollKeysMoveThePaneWhenUnfocused(t *testing.T) {
	m := scrollModel(t, 500)

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyPgUp})
	page := m.(Model).pageLines()
	if got := m.(Model).curPane().scroll; got != page {
		t.Errorf("scroll after pgup = %d, want %d (one page)", got, page)
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyPgDown})
	if got := m.(Model).curPane().scroll; got != 0 {
		t.Errorf("scroll after pgdown back = %d, want 0", got)
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("g")})
	if got := m.(Model).curPane().scroll; got != 500 {
		t.Errorf("scroll after g = %d, want 500 (the oldest line)", got)
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("G")})
	if got := m.(Model).curPane().scroll; got != 0 {
		t.Errorf("scroll after G = %d, want 0 (live)", got)
	}
}

// While the child has focus every key belongs to it, including its own
// scrollback if it runs one — yard's scroll gestures must not fire.
func TestScrollKeysDoNothingWhileFocused(t *testing.T) {
	// handleKey's focused branch only claims a key when the pane has a live
	// child, and a real child needs a pty this sandbox cannot create. So
	// this does not exercise that branch at all — it pins the guard one
	// level up: "m.tab == tabTerm && !m.termFocus" on each scroll key. With
	// focus set, that guard is false, the keys fall through to the
	// list-navigation defaults, and the pane's scroll is never touched.
	mm := scrollModel(t, 500).(Model)
	mm.termFocus = true
	m := tea.Model(mm)

	for _, k := range []tea.KeyMsg{
		{Type: tea.KeyPgUp}, {Type: tea.KeyPgDown},
		{Type: tea.KeyRunes, Runes: []rune("g")},
		{Type: tea.KeyRunes, Runes: []rune("G")},
	} {
		m, _ = m.Update(k)
	}

	if got := m.(Model).curPane().scroll; got != 0 {
		t.Errorf("scroll changed to %d while focused, want untouched at 0", got)
	}
}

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

// An exited child appends a notice below a screen that already fills the
// pane, so the notice has to be paid for out of that screen rather than added
// to it — a taller box would push the frame past the window and scroll the tab
// strip off the top. The notice must still be there: a pane that goes quiet
// about a dead child leaves the reader no way to know r restarts it.
func TestConductorFrameFitsWindowWhenChildExits(t *testing.T) {
	for _, wh := range [][2]int{{80, 24}, {100, 40}, {120, 30}} {
		t.Run(fmt.Sprintf("%dx%d", wh[0], wh[1]), func(t *testing.T) {
			argv := []string{"true"}
			var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour, TermCommand: argv})
			m, _ = m.Update(tea.WindowSizeMsg{Width: wh[0], Height: wh[1]})
			m, _ = m.Update(refreshedMsg{multi: multiOf(fixture())})
			m, _ = m.Update(runeKey("3"))
			m = hostPane(t, m, orchestratorPane, argv...)
			defer func() { cleanup(m) }()

			child := childOf(m, orchestratorPane)
			if child == nil {
				t.Fatal("no child hosted in the orchestrator pane")
			}
			if !waitFor(func() bool { exited, _ := child.Exited(); return exited }) {
				t.Fatal("the child never exited")
			}

			out := m.View()
			if got := len(splitBlock(out)); got >= wh[1] {
				t.Errorf("frame is %d rows in a %d-row window; the exited notice must come out of the pane's own rows\n---\n%s",
					got, wh[1], out)
			}
			if !strings.Contains(ansi.Strip(out), "[exited — press r to restart]") {
				t.Errorf("the exited notice was clipped away\n---\n%s", out)
			}
		})
	}
}

// noticeAfter spends a blank row before it scrolls: a child that exited
// part-way down its screen has rows below the cursor that say nothing, and
// giving one of those up costs the reader no output at all. Only a screen
// whose every row carries something has to lose its oldest one.
func TestNoticeAfterSpendsBlankRowsBeforeScrolling(t *testing.T) {
	cases := []struct {
		name   string
		screen string
		want   string
	}{
		{"a trailing blank row pays for the notice", "one\ntwo\n\n", "one\ntwo\nNOTE"},
		{"a full screen scrolls off its oldest row", "one\ntwo\nthree", "two\nthree\nNOTE"},
		{"a screen with room to spare is left alone", "one", "one\nNOTE"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := noticeAfter(c.screen, "NOTE", 3); got != c.want {
				t.Errorf("noticeAfter(%q) = %q, want %q", c.screen, got, c.want)
			}
			if got := len(splitBlock(noticeAfter(c.screen, "NOTE", 3))); got > 3 {
				t.Errorf("noticeAfter produced %d rows, over the pane's 3", got)
			}
		})
	}
}

// A resize has to reach every pane, not just the visible one: an unselected
// pane keeps running and would come back reflowed to a window that is gone.
// `tput cols` asks the pty, so the answer proves the resize reached the
// child — narrowed by the rail's fixed width and by the borders both boxes
// are framed in, since termSize() leaves room for all of it beside the pane.
//
// The width is stated here from the layout's own constants rather than read
// back from termSize(). Asking termSize() what it expects would only pin the
// pty against whatever that function currently returns — correct or not —
// and an arithmetic slip inside it would move the child and the expectation
// together, silently. Spelling the subtraction out means a regression there
// has to disagree with this line to get through.
func TestResizeReachesEveryPane(t *testing.T) {
	argv := []string{"sh", "-c", "sleep 0.3; tput cols"}
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour, TermCommand: argv})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m, _ = m.Update(refreshedMsg{multi: multiOf(fixture())})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	m = hostPane(t, m, "feat/alpha", argv...)
	defer func() { cleanup(m) }()

	m, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	wantCols := fmt.Sprint(100 - paneChrome - railWidth)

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

// Bubble Tea does not de-dupe SIGWINCH: it resends a WindowSizeMsg carrying
// whatever the tty currently reports on every signal, whether or not the
// size actually moved. A terminal tab/focus change, an unrelated redraw, or
// a suspend/resume can all fire a same-size message, and a same-size resize
// must leave every pane's scroll position alone — including a pane the user
// is not currently looking at. There is no pty in this sandbox, so p.term is
// always nil here; that is exactly why snapLive runs unconditionally in the
// fix, and it is what lets this test observe the decision without one.
func TestNoOpResizeKeepsEveryPaneScrollPosition(t *testing.T) {
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	mm := m.(Model)

	orch := mm.ensurePane(orchestratorPane)
	orch.scroll, orch.sbLen = 5, 10
	train := mm.ensurePane("feat/alpha")
	train.scroll, train.sbLen = 7, 12

	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	if orch.scroll != 5 {
		t.Errorf("same-size resize moved the orchestrator pane's scroll: got %d, want 5", orch.scroll)
	}
	if train.scroll != 7 {
		t.Errorf("same-size resize moved the unselected train pane's scroll: got %d, want 7", train.scroll)
	}

	m, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	if orch.scroll != 0 {
		t.Errorf("genuine resize left the orchestrator pane's scroll at %d, want 0", orch.scroll)
	}
	if train.scroll != 0 {
		t.Errorf("genuine resize left the unselected train pane's scroll at %d, want 0", train.scroll)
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
