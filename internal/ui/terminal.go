package ui

import (
	"fmt"
	"os/exec"
	"strings"

	"github.com/charmbracelet/x/ansi"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/zachdrever/yard/internal/term"
)

// DefaultReleaseKey takes focus back from the embedded child. While the
// Terminal tab has focus every other key goes to the child — including 1/2/3
// and tab — so there has to be one chord yard keeps for itself.
//
// ctrl+x is the only left-hand chord that neither Claude Code nor zsh binds
// directly, so nothing in the default child is shadowed. The one cost is that
// zsh uses ctrl+x as an emacs prefix, so a shell in the pane loses chords like
// ^X^E; --release-key changes it.
const DefaultReleaseKey = "ctrl+x"

// Both messages carry the *term.Terminal they came from, so a stale message
// from a terminal stopTerm already retired can be told apart from one about
// the live child. A retired terminal cannot be garbage-collected and have its
// address reused while a message naming it is still in flight, because the
// waitForTerm closure below holds its own reference to it — so comparing
// pointers is sound.
type termOutputMsg struct{ t *term.Terminal }

type termExitedMsg struct {
	t   *term.Terminal
	err error
}

// waitForTerm blocks until the child redraws or exits. Re-armed after each
// output message so the pane keeps following the child.
func waitForTerm(t *term.Terminal) tea.Cmd {
	return func() tea.Msg {
		select {
		case <-t.Dirty():
			return termOutputMsg{t: t}
		case <-t.Done():
			_, err := t.Exited()
			return termExitedMsg{t: t, err: err}
		}
	}
}

// startTerm launches the terminal child sized to the current body area. It is
// called lazily on first entry to the tab, so yard never spawns a process for
// a tab the user does not open.
//
// fresh drops the conversation-resuming flags, so the child starts with a
// clean slate rather than picking the previous session back up.
func (m *Model) startTerm(fresh bool) tea.Cmd {
	if m.term != nil || len(m.termCmd) == 0 {
		return nil
	}
	w, h := m.termSize()
	if w <= 0 || h <= 0 {
		return nil // window size not known yet; retry on the next entry
	}

	argv := m.termCmd
	if fresh {
		argv = freshCommand(argv)
	}
	m.termFresh = fresh

	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = m.dir

	t, err := term.New(cmd, w, h)
	if err != nil {
		m.termErr = err
		return nil
	}
	m.term = t
	m.termErr = nil
	m.termFocus = true
	return waitForTerm(t)
}

// freshCommand strips the flags that make a child resume a previous
// conversation, turning the configured command into a clean-slate one.
//
// The value-taking forms are handled by dropping a following token that does
// not itself look like a flag, which is the usual shape (`--resume <id>`). A
// bare `--resume` with no id is left with nothing extra removed, which is
// correct: it means "open the picker", and there is nothing to strip.
func freshCommand(argv []string) []string {
	out := make([]string, 0, len(argv))
	skipNext := false

	for i, a := range argv {
		if skipNext {
			skipNext = false
			continue
		}
		switch {
		case a == "-c" || a == "--continue" || a == "--fork-session":
			continue
		case strings.HasPrefix(a, "--continue="):
			continue
		case strings.HasPrefix(a, "--resume="):
			continue
		case a == "-r" || a == "--resume":
			// Drop an accompanying session id, but never the next flag.
			if i+1 < len(argv) && !strings.HasPrefix(argv[i+1], "-") {
				skipNext = true
			}
			continue
		}
		out = append(out, a)
	}
	return out
}

// termSize is the area the child renders into: the full width, and the height
// left over once the header and footer are drawn.
func (m Model) termSize() (int, int) {
	h := m.height - 4
	if h < 1 {
		h = 1
	}
	return m.width, h
}

// stopTerm kills the child and clears the pane.
func (m *Model) stopTerm() {
	if m.term != nil {
		_ = m.term.Close()
		m.term = nil
	}
	m.termFocus = false
}

func (m Model) termView() string {
	if m.termErr != nil {
		return "\n" + styErr.Render("  could not start "+strings.Join(m.startedCommand(), " ")+": "+m.termErr.Error()) +
			"\n\n" + styFaint.Render("  press r to retry") + "\n"
	}
	if m.term == nil {
		return "\n" + styMuted.Render("  starting "+strings.Join(m.startedCommand(), " ")+"…") + "\n"
	}

	// The emulator renders a full screen of its own; hand it through
	// untouched so the child's styling survives.
	screen := m.term.Render()
	if exited, _ := m.term.Exited(); exited {
		return screen + "\n" + styFaint.Render("  [exited — press r to restart]")
	}
	if m.termFocus {
		x, y := m.term.CursorPosition()
		screen = drawCursor(screen, x, y)
	}
	return screen
}

// drawCursor paints a block cursor into the rendered frame.
//
// Bubble Tea v1 exposes only ShowCursor/HideCursor — there is no way to place
// the real cursor at an arbitrary cell — so the child's cursor would otherwise
// be invisible and its input line impossible to navigate. Reverse-video on the
// cell under the cursor is the standard substitute.
func drawCursor(screen string, cx, cy int) string {
	if cx < 0 || cy < 0 {
		return screen
	}
	lines := strings.Split(screen, "\n")
	if cy >= len(lines) {
		return screen
	}

	line := lines[cy]
	width := ansi.StringWidth(line)

	var left, cell, right string
	if cx >= width {
		// The cursor sits past the last written cell, which is the normal case
		// at the end of an input line. Pad out to it.
		left = line + strings.Repeat(" ", cx-width)
		cell = " "
	} else {
		left = ansi.Cut(line, 0, cx)
		cell = ansi.Cut(line, cx, cx+1)
		right = ansi.Cut(line, cx+1, width)
		if ansi.StringWidth(cell) == 0 {
			cell = " "
		}
	}

	lines[cy] = left + "\x1b[7m" + cell + "\x1b[27m" + right
	return strings.Join(lines, "\n")
}

// startedCommand is the argv actually used for the running child, which
// differs from the configured one after a fresh restart.
func (m Model) startedCommand() []string {
	if m.termFresh {
		return freshCommand(m.termCmd)
	}
	return m.termCmd
}

// termFooter replaces the normal footer while the Terminal tab is open, since
// the usual "? help · q quit" keys are being forwarded to the child.
func (m Model) termFooter() string {
	if m.termFocus && m.term != nil {
		return "\n" + styFaint.Render(fmt.Sprintf("keys go to the child · %s to release", m.releaseKey)) + "\n"
	}
	return "\n" + styFaint.Render("enter focus · r restart · R fresh · 1 lanes · 2 beads · q quit") + "\n"
}
