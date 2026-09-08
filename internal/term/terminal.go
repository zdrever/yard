// Package term embeds a real terminal inside yard: a child process on a pty,
// its output fed through a VT emulator, and the emulated screen rendered as a
// string the TUI can draw.
//
// This is the one place yard hosts something that writes. yard's own code
// still mutates nothing — a Terminal is a container for a child process, and
// the dashboard hosts as many of them as it chooses: the configured
// orchestrator, plus a viewer for every train the Conductor's rail has been
// pointed at. Hosting one is not itself a write, whether the child is one the
// user configured or one the dashboard picked on its own, such as a train's
// Claude session opened from the rail or from its row: no tagging, no
// dispatch, no git, either way. What would breach the invariant is yard
// growing a write path of its own, not yard choosing which children to host.
package term

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/vt"
	"github.com/creack/pty"
)

// Terminal is a child process attached to a pty, with its output interpreted
// by a VT emulator. It is safe for concurrent use: the pty reader runs on its
// own goroutine while the UI renders from the main loop.
type Terminal struct {
	mu   sync.Mutex
	emu  *vt.Emulator
	ptmx *os.File
	cmd  *exec.Cmd

	// dirty carries a single coalesced "something changed" signal. It has a
	// capacity of one and is written non-blockingly, so a chatty child (Claude
	// Code redraws constantly) cannot outrun the UI or grow a backlog.
	dirty chan struct{}

	done    chan struct{}
	closeMu sync.Once

	exited bool
	err    error
}

// New starts cmd on a pty sized w×h and begins pumping its output into an
// emulator. The caller must call Close when finished.
func New(cmd *exec.Cmd, w, h int) (*Terminal, error) {
	if w <= 0 || h <= 0 {
		return nil, errors.New("terminal: size must be positive")
	}

	// Tell the child what it is talking to. Without TERM the child assumes a
	// dumb terminal and stops emitting the escape sequences we emulate.
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")

	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: uint16(w), Rows: uint16(h)})
	if err != nil {
		return nil, err
	}

	t := &Terminal{
		// x/vt gives every screen a 10 000-line scrollback from construction
		// (vt.DefaultScrollbackSize), which is the bound the Conductor wants, so
		// nothing is configured here.
		emu:   vt.NewEmulator(w, h),
		ptmx:  ptmx,
		cmd:   cmd,
		dirty: make(chan struct{}, 1),
		done:  make(chan struct{}),
	}

	go t.pump(ptmx)
	go t.drainReplies(ptmx)
	return t, nil
}

// drainReplies forwards the emulator's answers back to the child.
//
// A terminal is not write-only: programs ask it questions — cursor position,
// background colour, capabilities — and block until answered. The emulator
// queues those replies on an unbuffered internal pipe, so if nothing drains
// it the pipe blocks, which stalls the parser inside emu.Write while pump
// holds the mutex, and the whole UI deadlocks on the next render.
//
// Deliberately takes no lock: Emulator.Read touches only the pipe, never the
// screen state the mutex guards.
func (t *Terminal) drainReplies(ptmx *os.File) {
	buf := make([]byte, 4096)
	for {
		n, err := t.emu.Read(buf)
		if n > 0 {
			if _, werr := ptmx.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// pump copies pty output into the emulator until the child exits.
//
// ptmx is captured once, rather than read from t.ptmx on each iteration, for
// the same reason drainReplies takes its own copy: Close sets t.ptmx to nil
// while this loop may still be inside Read, and a nil *os.File deref there
// would surface as a phantom error on a perfectly normal close.
func (t *Terminal) pump(ptmx *os.File) {
	defer close(t.done)

	buf := make([]byte, 32*1024)
	for {
		n, err := ptmx.Read(buf)
		if n > 0 {
			t.mu.Lock()
			_, _ = t.emu.Write(buf[:n])
			t.mu.Unlock()
			t.notify()
		}
		if err != nil {
			t.mu.Lock()
			t.exited = true
			// A closed pty reports EIO on Linux and EOF on macOS once the
			// child is gone; neither is a real failure worth surfacing. A
			// read that was in flight when Close ran can also return
			// os.ErrClosed straight from the fd layer — that is our own
			// Close, not the child's departure, so it is equally clean.
			if !errors.Is(err, io.EOF) && !errors.Is(err, os.ErrClosed) && !isPtyClosed(err) {
				t.err = err
			}
			t.mu.Unlock()
			t.notify()
			return
		}
	}
}

// notify signals the UI that the screen changed, dropping the signal if one is
// already pending.
func (t *Terminal) notify() {
	select {
	case t.dirty <- struct{}{}:
	default:
	}
}

// Dirty returns the change-notification channel. A receive means the emulated
// screen may have changed and should be re-rendered.
func (t *Terminal) Dirty() <-chan struct{} { return t.dirty }

// Render returns the emulated screen, ANSI styling included.
func (t *Terminal) Render() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.emu.Render()
}

// scrollbackLen is how far back the child's history can be scrolled.
//
// Zero while the child is on the alternate screen. x/vt keeps history for the
// main screen only, so what Scrollback() holds during a full-screen program is
// the content from before it started; compositing that above a live
// full-screen frame would corrupt it, and real terminals do not offer
// scrollback over the alternate screen either.
func scrollbackLen(emu *vt.Emulator) int {
	if emu.IsAltScreen() {
		return 0
	}
	return emu.ScrollbackLen()
}

// renderFrom renders the screen as seen from offset lines back in history.
// offset 0 is live; offset n draws n lines of scrollback above the top of the
// live screen and pushes the same number of live rows off the bottom, so the
// pane keeps exactly the height it renders at live position.
func renderFrom(emu *vt.Emulator, offset int) string {
	bound := scrollbackLen(emu)
	if offset < 0 {
		offset = 0
	}
	if offset > bound {
		offset = bound
	}
	if offset == 0 {
		return emu.Render()
	}

	screen := strings.Split(emu.Render(), "\n")
	h := len(screen)

	sb := emu.Scrollback()
	if sb == nil {
		return emu.Render()
	}
	n := sb.Len()
	w := emu.Width()

	lines := make([]string, h)
	for i := 0; i < h; i++ {
		idx := n - offset + i
		if idx < n {
			// A scrollback line keeps the width it had when Push cloned it;
			// Resize only ever reflows the live buffer, never
			// s.scrollback.lines, so a history row survives a window
			// narrowing at its old, wider width. The live rows below come
			// straight from emu.Render() at the current width and need no
			// such clip — only history can be out of step with the pane.
			lines[i] = ansi.Truncate(sb.Line(idx).Render(), w, "")
		} else {
			lines[i] = screen[idx-n]
		}
	}
	return strings.Join(lines, "\n")
}

// ScrollbackLen is how far back the child's history can be scrolled.
func (t *Terminal) ScrollbackLen() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return scrollbackLen(t.emu)
}

// RenderFrom renders the screen as seen from offset lines back in history.
//
// Locks t.mu for a pure in-memory read, the same way Render does, and never
// touches the reply pipe drainReplies drains — so unlike emu.Write, it cannot
// block on the child.
func (t *Terminal) RenderFrom(offset int) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return renderFrom(t.emu, offset)
}

// CursorPosition returns the child's cursor position within the screen.
func (t *Terminal) CursorPosition() (x, y int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	p := t.emu.CursorPosition()
	return p.X, p.Y
}

// Resize propagates a new size to both the emulator and the pty, so the child
// reflows rather than rendering to stale dimensions.
func (t *Terminal) Resize(w, h int) {
	if w <= 0 || h <= 0 {
		return
	}
	t.mu.Lock()
	t.emu.Resize(w, h)
	ptmx := t.ptmx
	t.mu.Unlock()

	if ptmx != nil {
		_ = pty.Setsize(ptmx, &pty.Winsize{Cols: uint16(w), Rows: uint16(h)})
	}
	t.notify()
}

// Send writes raw bytes to the child as if typed.
func (t *Terminal) Send(p []byte) error {
	if len(p) == 0 {
		return nil
	}
	t.mu.Lock()
	ptmx := t.ptmx
	t.mu.Unlock()
	if ptmx == nil {
		return errors.New("terminal: closed")
	}
	_, err := ptmx.Write(p)
	return err
}

// SendMouse delivers a mouse event to the child, the mouse counterpart to
// Send. Unlike Send, the wire bytes are not fixed ahead of time: emu.SendMouse
// checks which mouse-reporting mode, if any, the child has requested via
// DECSET and encodes accordingly, writing nothing at all if the child never
// asked. Those bytes land on the emulator's own reply pipe — the same one
// drainReplies drains to answer cursor and colour queries — so taking t.mu
// here is safe for the reason drainReplies' own doc comment gives: it takes
// no lock, so it can drain that pipe while this call still holds one.
func (t *Terminal) SendMouse(m vt.Mouse) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.emu.SendMouse(m)
}

// Exited reports whether the child has finished, and why if it failed.
func (t *Terminal) Exited() (bool, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.exited, t.err
}

// Done is closed once the child has exited and its output is fully drained.
func (t *Terminal) Done() <-chan struct{} { return t.done }

// Close terminates the child and releases the pty. It is safe to call twice.
func (t *Terminal) Close() error {
	var err error
	t.closeMu.Do(func() {
		t.mu.Lock()
		ptmx, cmd := t.ptmx, t.cmd
		t.ptmx = nil
		// Closing the emulator breaks its reply pipe, which is what lets the
		// drain goroutine exit instead of blocking forever on Read.
		_ = t.emu.Close()
		t.mu.Unlock()

		if cmd != nil && cmd.Process != nil {
			_ = cmd.Process.Kill()
			// Reap the child so it does not linger as a zombie. The pty read
			// loop ends on its own once the fd closes below.
			go func() { _ = cmd.Wait() }()
		}
		if ptmx != nil {
			err = ptmx.Close()
		}
	})
	return err
}
