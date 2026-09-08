package term

import (
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/vt"
)

// EncodeMouse translates a Bubble Tea mouse event into the vt mouse event
// Terminal.SendMouse expects.
//
// Unlike Encode, this builds no escape sequence of its own. The result is
// handed to SendMouse, which asks the emulator to encode it — the emulator
// alone knows which mouse-reporting mode, if any, the child has actually
// requested via DECSET, and in which wire format to answer it. Hand-rolling
// an SGR sequence here would forward mouse bytes into children that never
// asked for them.
func EncodeMouse(msg tea.MouseMsg) vt.Mouse {
	btn := encodeMouseButton(msg.Button)
	mod := encodeMouseMod(msg)

	switch {
	case msg.Action == tea.MouseActionMotion:
		return vt.MouseMotion{X: msg.X, Y: msg.Y, Button: btn, Mod: mod}
	case tea.MouseEvent(msg).IsWheel():
		return vt.MouseWheel{X: msg.X, Y: msg.Y, Button: btn, Mod: mod}
	case msg.Action == tea.MouseActionRelease:
		return vt.MouseRelease{X: msg.X, Y: msg.Y, Button: btn, Mod: mod}
	default:
		return vt.MouseClick{X: msg.X, Y: msg.Y, Button: btn, Mod: mod}
	}
}

// mouseButtons maps Bubble Tea's mouse button constants onto vt's. Both are
// X11-based and happen to share the same numeric order, but they are named
// and versioned independently, so the mapping is spelled out explicitly
// rather than leaned on a coincidence that a later release of either module
// could quietly break.
var mouseButtons = map[tea.MouseButton]vt.MouseButton{
	tea.MouseButtonNone:       vt.MouseNone,
	tea.MouseButtonLeft:       vt.MouseLeft,
	tea.MouseButtonMiddle:     vt.MouseMiddle,
	tea.MouseButtonRight:      vt.MouseRight,
	tea.MouseButtonWheelUp:    vt.MouseWheelUp,
	tea.MouseButtonWheelDown:  vt.MouseWheelDown,
	tea.MouseButtonWheelLeft:  vt.MouseWheelLeft,
	tea.MouseButtonWheelRight: vt.MouseWheelRight,
	tea.MouseButtonBackward:   vt.MouseBackward,
	tea.MouseButtonForward:    vt.MouseForward,
	tea.MouseButton10:         vt.MouseButton10,
	tea.MouseButton11:         vt.MouseButton11,
}

// encodeMouseButton looks up b in mouseButtons. An unrecognized button (there
// is none today, but a future Bubble Tea release could add one) falls back to
// the map's zero value, vt.MouseNone — the same "no button" vt itself uses
// for a bare motion event.
func encodeMouseButton(b tea.MouseButton) vt.MouseButton {
	return mouseButtons[b]
}

// encodeMouseMod carries the modifier keys held during the event. vt's own
// SendMouse only ever consults these three.
func encodeMouseMod(msg tea.MouseMsg) vt.KeyMod {
	var mod vt.KeyMod
	if msg.Shift {
		mod |= vt.ModShift
	}
	if msg.Alt {
		mod |= vt.ModAlt
	}
	if msg.Ctrl {
		mod |= vt.ModCtrl
	}
	return mod
}
