package term

import (
	tea "github.com/charmbracelet/bubbletea"
)

// Encode converts a Bubble Tea key event into the bytes a real terminal would
// have sent to the child process.
//
// Bubble Tea has already parsed the terminal's input escape sequences into
// structured events, so this re-encodes them. Control keys are the easy case:
// their KeyType is literally the control byte (KeyCtrlA == 1, KeyEnter == 13).
// Navigation keys are negative constants and need their CSI sequences rebuilt.
//
// Returns nil for keys with no meaningful encoding, which the caller should
// simply drop rather than sending stray bytes.
func Encode(msg tea.KeyMsg) []byte {
	// Alt-modified keys are sent as ESC followed by the unmodified encoding,
	// which is how terminals have signalled Meta since the vt100.
	if msg.Alt {
		inner := encode(tea.KeyMsg{Type: msg.Type, Runes: msg.Runes})
		if inner == nil {
			return nil
		}
		return append([]byte{0x1b}, inner...)
	}
	return encode(msg)
}

func encode(msg tea.KeyMsg) []byte {
	if seq, ok := csiKeys[msg.Type]; ok {
		return []byte(seq)
	}

	switch msg.Type {
	case tea.KeyRunes:
		if len(msg.Runes) == 0 {
			return nil
		}
		return []byte(string(msg.Runes))

	case tea.KeySpace:
		return []byte{' '}

	case tea.KeyBackspace:
		return []byte{0x7f}
	}

	// Everything remaining in the 0–31 range is a control code whose KeyType
	// is the byte itself: tab (9), enter (13), esc (27), ctrl+a…ctrl+z.
	if msg.Type >= 0 && msg.Type <= 31 {
		return []byte{byte(msg.Type)}
	}
	return nil
}

// csiKeys maps the navigation keys, whose KeyType constants are negative and
// carry no byte value of their own.
var csiKeys = map[tea.KeyType]string{
	tea.KeyUp:    "\x1b[A",
	tea.KeyDown:  "\x1b[B",
	tea.KeyRight: "\x1b[C",
	tea.KeyLeft:  "\x1b[D",

	tea.KeyShiftTab: "\x1b[Z",

	tea.KeyHome:   "\x1b[H",
	tea.KeyEnd:    "\x1b[F",
	tea.KeyPgUp:   "\x1b[5~",
	tea.KeyPgDown: "\x1b[6~",
	tea.KeyInsert: "\x1b[2~",
	tea.KeyDelete: "\x1b[3~",

	// Modified arrows use the 1;<mod> parameter form: 2 shift, 5 ctrl.
	tea.KeyCtrlUp:    "\x1b[1;5A",
	tea.KeyCtrlDown:  "\x1b[1;5B",
	tea.KeyCtrlRight: "\x1b[1;5C",
	tea.KeyCtrlLeft:  "\x1b[1;5D",
	tea.KeyCtrlHome:  "\x1b[1;5H",
	tea.KeyCtrlEnd:   "\x1b[1;5F",

	tea.KeyShiftUp:    "\x1b[1;2A",
	tea.KeyShiftDown:  "\x1b[1;2B",
	tea.KeyShiftRight: "\x1b[1;2C",
	tea.KeyShiftLeft:  "\x1b[1;2D",
	tea.KeyShiftHome:  "\x1b[1;2H",
	tea.KeyShiftEnd:   "\x1b[1;2F",

	tea.KeyCtrlPgUp:   "\x1b[5;5~",
	tea.KeyCtrlPgDown: "\x1b[6;5~",
}
