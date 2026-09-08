package term

import (
	"errors"
	"os"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/vt"
)

func TestEncodeMouse(t *testing.T) {
	cases := []struct {
		name string
		msg  tea.MouseMsg
		want vt.Mouse
	}{
		{
			name: "left press",
			msg:  tea.MouseMsg{X: 5, Y: 3, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft},
			want: vt.MouseClick{X: 5, Y: 3, Button: vt.MouseLeft},
		},
		{
			name: "release",
			msg:  tea.MouseMsg{X: 1, Y: 2, Action: tea.MouseActionRelease, Button: tea.MouseButtonNone},
			want: vt.MouseRelease{X: 1, Y: 2, Button: vt.MouseNone},
		},
		{
			name: "motion while dragging",
			msg:  tea.MouseMsg{X: 4, Y: 4, Action: tea.MouseActionMotion, Button: tea.MouseButtonLeft},
			want: vt.MouseMotion{X: 4, Y: 4, Button: vt.MouseLeft},
		},
		{
			name: "bare motion carries no button",
			msg:  tea.MouseMsg{X: 4, Y: 4, Action: tea.MouseActionMotion, Button: tea.MouseButtonNone},
			want: vt.MouseMotion{X: 4, Y: 4, Button: vt.MouseNone},
		},
		{
			// A wheel tick arrives from Bubble Tea as a press; EncodeMouse
			// still routes it to vt.MouseWheel rather than vt.MouseClick, so
			// it reads the way a real terminal's own wheel event would.
			name: "wheel up",
			msg:  tea.MouseMsg{X: 0, Y: 0, Action: tea.MouseActionPress, Button: tea.MouseButtonWheelUp},
			want: vt.MouseWheel{X: 0, Y: 0, Button: vt.MouseWheelUp},
		},
		{
			name: "modifiers carry through",
			msg: tea.MouseMsg{
				X: 2, Y: 2, Action: tea.MouseActionPress, Button: tea.MouseButtonRight,
				Shift: true, Ctrl: true,
			},
			want: vt.MouseClick{X: 2, Y: 2, Button: vt.MouseRight, Mod: vt.ModShift | vt.ModCtrl},
		},
		{
			name: "alt modifier",
			msg:  tea.MouseMsg{X: 0, Y: 0, Action: tea.MouseActionPress, Button: tea.MouseButtonMiddle, Alt: true},
			want: vt.MouseClick{X: 0, Y: 0, Button: vt.MouseMiddle, Mod: vt.ModAlt},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := EncodeMouse(c.msg)
			if got != c.want {
				t.Errorf("EncodeMouse(%+v) = %#v, want %#v", c.msg, got, c.want)
			}
		})
	}
}

// newTestTerminal builds a Terminal around a bare emulator, with its reply
// pipe drained into a pipe the test can read from directly — the same
// arrangement New wires up around a real pty, minus the pty and the child.
// Building the Terminal directly (same package, unexported fields and all) is
// what lets a mode-gating test drive the emulator from "the child side"
// without needing a real process to cooperate.
func newTestTerminal(t *testing.T) (tm *Terminal, replies *os.File) {
	t.Helper()
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	tm = &Terminal{emu: vt.NewEmulator(80, 24)}
	go tm.drainReplies(pw)
	t.Cleanup(func() {
		_ = tm.emu.Close() // unblocks drainReplies' Read, same as a real Close
		_ = pw.Close()
		_ = pr.Close()
	})
	return tm, pr
}

// readReply reads whatever has reached the reply pipe within d, or reports
// the timeout as an error if nothing did.
func readReply(t *testing.T, f *os.File, d time.Duration) ([]byte, error) {
	t.Helper()
	if err := f.SetReadDeadline(time.Now().Add(d)); err != nil {
		t.Fatalf("set deadline: %v", err)
	}
	buf := make([]byte, 256)
	n, err := f.Read(buf)
	return buf[:n], err
}

// requestMouseMode drives the emulator with the DECSET sequences a real child
// sends to ask for mouse reporting — button-event tracking (1000) plus SGR
// extended coordinates (1006) — through the emulator's own parser, the same
// path pump feeds a live child's output through.
func requestMouseMode(tm *Terminal) {
	_, _ = tm.emu.Write([]byte(ansi.SetModeMouseNormal + ansi.SetModeMouseExtSgr))
}

func TestSendMouseDropsEventsWhenNoModeRequested(t *testing.T) {
	tm, replies := newTestTerminal(t)

	tm.SendMouse(EncodeMouse(tea.MouseMsg{X: 5, Y: 3, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft}))

	if _, err := readReply(t, replies, 200*time.Millisecond); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("a child that never asked for mouse reporting should get nothing; err=%v", err)
	}
}

func TestSendMouseEncodesSgrWhenChildRequestsIt(t *testing.T) {
	tm, replies := newTestTerminal(t)
	requestMouseMode(tm)

	tm.SendMouse(EncodeMouse(tea.MouseMsg{X: 5, Y: 3, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft}))

	got, err := readReply(t, replies, 2*time.Second)
	if err != nil {
		t.Fatalf("expected SGR mouse bytes, got err=%v", err)
	}
	// CSI < Cb ; Cx ; Cy M — Cb 0 is a left-button press; coordinates are
	// 1-based, so (5,3) becomes (6,4).
	if want := "\x1b[<0;6;4M"; string(got) != want {
		t.Errorf("SendMouse wrote %q, want %q", got, want)
	}
}

func TestSendMouseEncodesReleaseAndWheel(t *testing.T) {
	tm, replies := newTestTerminal(t)
	requestMouseMode(tm)

	tm.SendMouse(EncodeMouse(tea.MouseMsg{X: 0, Y: 0, Action: tea.MouseActionRelease, Button: tea.MouseButtonNone}))
	if got, err := readReply(t, replies, 2*time.Second); err != nil || string(got) != "\x1b[<3;1;1m" {
		t.Errorf("release: got %q, err %v", got, err)
	}

	tm.SendMouse(EncodeMouse(tea.MouseMsg{X: 1, Y: 1, Action: tea.MouseActionPress, Button: tea.MouseButtonWheelUp}))
	if got, err := readReply(t, replies, 2*time.Second); err != nil || string(got) != "\x1b[<64;2;2M" {
		t.Errorf("wheel: got %q, err %v", got, err)
	}
}

// TestSendMouseRespectsModeToggle proves the gate reads live emulator state on
// every call rather than something latched the first time a mode was seen: a
// child that turns mouse reporting back off (DECSET 1000 low) stops getting
// events again, in the same Terminal, with no new one constructed.
func TestSendMouseRespectsModeToggle(t *testing.T) {
	tm, replies := newTestTerminal(t)
	requestMouseMode(tm)

	tm.SendMouse(EncodeMouse(tea.MouseMsg{X: 0, Y: 0, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft}))
	if _, err := readReply(t, replies, 2*time.Second); err != nil {
		t.Fatalf("expected a reply while mouse mode was on, got err=%v", err)
	}

	_, _ = tm.emu.Write([]byte(ansi.ResetModeMouseNormal))
	tm.SendMouse(EncodeMouse(tea.MouseMsg{X: 0, Y: 0, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft}))
	if _, err := readReply(t, replies, 200*time.Millisecond); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("expected nothing once the child turned mouse mode back off, err=%v", err)
	}
}
