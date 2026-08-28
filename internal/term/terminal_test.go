package term

import (
	"os/exec"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// waitFor polls until cond holds or the deadline passes. The child writes to
// the pty asynchronously, so tests cannot assert immediately after starting it.
func waitFor(t *testing.T, d time.Duration, cond func() bool) bool {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

func TestTerminalRendersChildOutput(t *testing.T) {
	term, err := New(exec.Command("sh", "-c", "echo hello-yard"), 40, 10)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer term.Close()

	if !waitFor(t, 5*time.Second, func() bool {
		return strings.Contains(term.Render(), "hello-yard")
	}) {
		t.Fatalf("child output never appeared; screen was:\n%s", term.Render())
	}
}

func TestTerminalAcceptsInput(t *testing.T) {
	// `cat` echoes whatever it is sent, which proves the input path end to end.
	term, err := New(exec.Command("cat"), 40, 10)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer term.Close()

	if err := term.Send([]byte("typed-into-pty\r")); err != nil {
		t.Fatalf("send: %v", err)
	}
	if !waitFor(t, 5*time.Second, func() bool {
		return strings.Contains(term.Render(), "typed-into-pty")
	}) {
		t.Fatalf("input never echoed; screen was:\n%s", term.Render())
	}
}

func TestTerminalReportsExit(t *testing.T) {
	term, err := New(exec.Command("true"), 40, 10)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer term.Close()

	select {
	case <-term.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("child exit was never reported")
	}
	exited, err := term.Exited()
	if !exited {
		t.Error("Exited() should be true after the child finished")
	}
	if err != nil {
		t.Errorf("a clean exit should not report an error, got %v", err)
	}
}

func TestTerminalResizeReflowsChild(t *testing.T) {
	// `tput cols` asks the pty for its width, so the answer proves the resize
	// reached the child and not just the emulator.
	term, err := New(exec.Command("sh", "-c", "sleep 0.3; tput cols"), 40, 10)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer term.Close()

	term.Resize(100, 20)
	if !waitFor(t, 5*time.Second, func() bool {
		return strings.Contains(term.Render(), "100")
	}) {
		t.Fatalf("child did not see the new width; screen was:\n%s", term.Render())
	}
}

func TestCloseIsIdempotent(t *testing.T) {
	term, err := New(exec.Command("sleep", "30"), 40, 10)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if err := term.Close(); err != nil {
		t.Errorf("first close: %v", err)
	}
	if err := term.Close(); err != nil {
		t.Errorf("second close should be a no-op, got %v", err)
	}
}

func TestCloseDoesNotReportAnError(t *testing.T) {
	// A child that only writes intermittently doesn't reproduce the bug this
	// guards against: pump sits blocked inside Read on the real fd and gets
	// EOF/EIO from the pty itself, never touching the field Close just nilled.
	// Only a child producing output continuously makes pump loop back into
	// Read right as (or after) Close runs, which is what used to turn an
	// ordinary shutdown into a reported error. Looping the close/assert cycle
	// makes this a reliable sentinel rather than a coin flip.
	for i := 0; i < 20; i++ {
		term, err := New(exec.Command("sh", "-c", "while :; do echo tick; done"), 40, 10)
		if err != nil {
			t.Fatalf("iteration %d: start: %v", i, err)
		}

		if !waitFor(t, 5*time.Second, func() bool {
			return strings.Contains(term.Render(), "tick")
		}) {
			t.Fatalf("iteration %d: child output never appeared; screen was:\n%s", i, term.Render())
		}

		term.Close()

		select {
		case <-term.Done():
		case <-time.After(5 * time.Second):
			t.Fatalf("iteration %d: pump never finished after Close", i)
		}

		if _, err := term.Exited(); err != nil {
			t.Errorf("iteration %d: a normal close should not report an error, got %v", i, err)
		}
	}
}

func TestEncodeKeys(t *testing.T) {
	cases := []struct {
		name string
		msg  tea.KeyMsg
		want []byte
	}{
		{"rune", tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a")}, []byte("a")},
		{"multibyte rune", tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("é")}, []byte("é")},
		{"enter", tea.KeyMsg{Type: tea.KeyEnter}, []byte{13}},
		{"tab", tea.KeyMsg{Type: tea.KeyTab}, []byte{9}},
		{"esc", tea.KeyMsg{Type: tea.KeyEsc}, []byte{27}},
		{"ctrl+c", tea.KeyMsg{Type: tea.KeyCtrlC}, []byte{3}},
		{"ctrl+a", tea.KeyMsg{Type: tea.KeyCtrlA}, []byte{1}},
		{"backspace", tea.KeyMsg{Type: tea.KeyBackspace}, []byte{0x7f}},
		{"space", tea.KeyMsg{Type: tea.KeySpace}, []byte{' '}},
		{"up", tea.KeyMsg{Type: tea.KeyUp}, []byte("\x1b[A")},
		{"delete", tea.KeyMsg{Type: tea.KeyDelete}, []byte("\x1b[3~")},
		{"ctrl+left", tea.KeyMsg{Type: tea.KeyCtrlLeft}, []byte("\x1b[1;5D")},
		{"alt+rune", tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("b"), Alt: true}, []byte("\x1bb")},
		{"empty runes", tea.KeyMsg{Type: tea.KeyRunes}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Encode(c.msg)
			if string(got) != string(c.want) {
				t.Errorf("Encode(%v) = %q, want %q", c.msg, got, c.want)
			}
		})
	}
}
