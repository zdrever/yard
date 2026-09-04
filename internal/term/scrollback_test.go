package term

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/vt"
)

// writeLines feeds n numbered lines through the emulator with a CRLF after
// each one, forcing the earliest of them off the top of the screen and into
// scrollback once there are more than the screen is tall. Plain text queues
// no replies on the emulator's reply pipe, so nothing needs draining here —
// only escape sequences that ask the terminal a question do that, and none of
// these do.
func writeLines(emu *vt.Emulator, n int) {
	for i := 0; i < n; i++ {
		emu.WriteString(fmt.Sprintf("line %d\r\n", i))
	}
}

func TestRenderFromZeroOffsetMatchesRender(t *testing.T) {
	emu := vt.NewEmulator(20, 5)
	writeLines(emu, 3)

	if got, want := renderFrom(emu, 0), emu.Render(); got != want {
		t.Errorf("renderFrom(emu, 0) = %q, want %q (== emu.Render())", got, want)
	}
}

func TestRenderFromShowsScrolledOffLines(t *testing.T) {
	emu := vt.NewEmulator(20, 5)
	// 5 rows tall; write well past that so history builds up. With 20 lines
	// (0..19) written, the live screen holds "line 16".."line 19" plus a
	// trailing blank prompt row, and the 16 lines before that sit in
	// scrollback, oldest first.
	writeLines(emu, 20)

	got := renderFrom(emu, 3)
	lines := strings.Split(got, "\n")
	if len(lines) != 5 {
		t.Fatalf("renderFrom(emu, 3) has %d lines, want 5", len(lines))
	}

	// The top three rows are history that scrolled off, oldest first; the
	// bottom two are the live screen's own remaining rows, pushed down by
	// exactly the offset.
	want := []string{"line 13", "line 14", "line 15", "line 16", "line 17"}
	for i, w := range want {
		if !strings.Contains(lines[i], w) {
			t.Errorf("renderFrom(emu, 3) line %d = %q, want to contain %q", i, lines[i], w)
		}
	}
}

func TestRenderFromClamps(t *testing.T) {
	emu := vt.NewEmulator(20, 5)
	writeLines(emu, 20)

	sbLen := scrollbackLen(emu)

	// An absurdly large offset clamps to the oldest history available rather
	// than panicking.
	got := renderFrom(emu, 1<<30)
	want := renderFrom(emu, sbLen)
	if got != want {
		t.Errorf("renderFrom at an absurd offset should clamp to the oldest history:\ngot  %q\nwant %q", got, want)
	}

	// A negative offset renders live.
	if got, want := renderFrom(emu, -5), emu.Render(); got != want {
		t.Errorf("renderFrom(emu, -5) = %q, want live render %q", got, want)
	}
}

func TestRenderFromKeepsLineCountConstant(t *testing.T) {
	emu := vt.NewEmulator(20, 5)
	writeLines(emu, 20)

	want := len(strings.Split(emu.Render(), "\n"))
	for _, offset := range []int{0, 1, 5, 10, 1000, -1} {
		got := len(strings.Split(renderFrom(emu, offset), "\n"))
		if got != want {
			t.Errorf("renderFrom(emu, %d) has %d lines, want %d (same as emu.Render())", offset, got, want)
		}
	}
}

// TestAlternateScreenContentNeverEntersHistory is the library guarantee this
// bead leans on: x/vt keeps scrollback for the main screen only, so a
// full-screen program's own output never displaces the history that was on
// screen before it started, and our own scrollbackLen/renderFrom must agree
// that there is nothing to scroll while the alt screen is up.
func TestAlternateScreenContentNeverEntersHistory(t *testing.T) {
	emu := vt.NewEmulator(20, 5)
	writeLines(emu, 20)

	before := emu.ScrollbackLen()
	if before == 0 {
		t.Fatal("test setup: expected history to have built up before entering the alt screen")
	}

	emu.WriteString("\x1b[?1049h") // enter alternate screen
	writeLines(emu, 10)

	if got := emu.ScrollbackLen(); got != before {
		t.Errorf("emu.ScrollbackLen() changed from %d to %d after writing on the alt screen; alt-screen content must never enter history", before, got)
	}
	if got := scrollbackLen(emu); got != 0 {
		t.Errorf("scrollbackLen(emu) = %d while the alt screen is up, want 0", got)
	}
	if got, want := renderFrom(emu, 5), emu.Render(); got != want {
		t.Errorf("renderFrom(emu, 5) on the alt screen = %q, want live render %q", got, want)
	}
}

// TestRenderFromClipsHistoryToCurrentWidth pins the scrollback-narrowing bug:
// Scrollback.Push clones each line at the width it had when it was pushed,
// and Resize reflows only the live buffer, so history written at 40 columns
// still holds 40-column lines after the pane narrows to 20. Nothing
// downstream clips them, so renderFrom must.
func TestRenderFromClipsHistoryToCurrentWidth(t *testing.T) {
	emu := vt.NewEmulator(40, 5)
	// Lines long enough to fill the original 40-column width, and enough of
	// them to push well past the screen into scrollback.
	for i := 0; i < 20; i++ {
		emu.WriteString(fmt.Sprintf("line %02d %s\r\n", i, strings.Repeat("x", 32)))
	}

	emu.Resize(20, 5)

	got := renderFrom(emu, scrollbackLen(emu))
	for i, line := range strings.Split(got, "\n") {
		if w := ansi.StringWidth(line); w > 20 {
			t.Errorf("renderFrom line %d has display width %d, want <= 20 (the pane's current width): %q", i, w, line)
		}
	}
}

// TestRenderFromClipPreservesStyling proves the width clip does not mangle
// the escape sequences it has to cut around: a scrollback line written with
// its own SGR styling must still carry that styling after being clipped to
// the pane's current (narrower) width, not have it stripped or corrupted.
func TestRenderFromClipPreservesStyling(t *testing.T) {
	emu := vt.NewEmulator(40, 5)
	for i := 0; i < 20; i++ {
		if i == 3 {
			// A styled line among plain ones, wide enough to need clipping.
			emu.WriteString(fmt.Sprintf("\x1b[31mred %s\x1b[0m\r\n", strings.Repeat("y", 32)))
			continue
		}
		emu.WriteString(fmt.Sprintf("line %02d\r\n", i))
	}

	emu.Resize(20, 5)

	got := renderFrom(emu, scrollbackLen(emu))
	if !strings.Contains(got, "\x1b[31m") {
		t.Errorf("renderFrom lost the SGR sequence on the styled scrollback line after clipping:\n%q", got)
	}
	for i, line := range strings.Split(got, "\n") {
		if w := ansi.StringWidth(line); w > 20 {
			t.Errorf("renderFrom line %d has display width %d, want <= 20: %q", i, w, line)
		}
	}
}
