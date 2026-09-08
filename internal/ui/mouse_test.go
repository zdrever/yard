package ui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// TestPaneCoords pins the pane's geometry against termSize() and the fixed
// chrome View() draws above conductorView, rather than against numbers
// restated here — a regression in either would otherwise have to break this
// test and the render tests differently to go unnoticed.
func TestPaneCoords(t *testing.T) {
	m := Model{width: 80, height: 24}
	w, h := m.termSize() // 54, 20 at this size — asserted so the rest of the
	if w != 54 || h != 20 {
		t.Fatalf("termSize() = (%d, %d), want (54, 20); the bounds below assume this", w, h)
	}

	cases := []struct {
		name   string
		x, y   int
		wantPX int
		wantPY int
		wantOK bool
	}{
		{"top-left corner of the pane", 0, termTopChrome, 0, 0, true},
		{"bottom-right corner of the pane", w - 1, termTopChrome + h - 1, w - 1, h - 1, true},
		{"interior point", 10, termTopChrome + 3, 10, 3, true},
		{"on the rail, one column past the pane", w, termTopChrome, 0, 0, false},
		{"in the header, above the pane", 0, 0, 0, 0, false},
		{"in the blank line between header and pane", 0, 1, 0, 0, false},
		{"in the footer, below the pane", 0, termTopChrome + h, 0, 0, false},
		{"negative x", -1, termTopChrome, 0, 0, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			px, py, ok := m.paneCoords(c.x, c.y)
			if ok != c.wantOK {
				t.Fatalf("paneCoords(%d, %d) ok = %v, want %v", c.x, c.y, ok, c.wantOK)
			}
			if ok && (px != c.wantPX || py != c.wantPY) {
				t.Errorf("paneCoords(%d, %d) = (%d, %d), want (%d, %d)", c.x, c.y, px, py, c.wantPX, c.wantPY)
			}
		})
	}
}

// termModel opens the Terminal tab at 80x24, so w=54 and h=20 (asserted in
// TestPaneCoords). (10, 5) is comfortably inside the pane at that size.
const (
	inPaneX = 10
	inPaneY = 5
)

func press(x, y int) tea.MouseMsg {
	return tea.MouseMsg{X: x, Y: y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft}
}

func TestMouseForwardedToFocusedLiveChildSnapsToLive(t *testing.T) {
	m := termModel(t, "cat")
	defer cleanup(m)

	p := m.(Model).curPane()
	p.scroll, p.sbLen = 5, 10 // pretend the reader had scrolled back

	m, _ = m.Update(press(inPaneX, inPaneY))

	if got := m.(Model).curPane().scroll; got != 0 {
		t.Errorf("a forwarded mouse event should snap the pane to live, scroll = %d", got)
	}
}

func TestMouseDroppedWhenPaneNotFocused(t *testing.T) {
	m := termModel(t, "cat")
	defer cleanup(m)

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlX}) // release the child's focus
	if m.(Model).termFocus {
		t.Fatal("setup: release chord should have cleared focus")
	}

	p := m.(Model).curPane()
	p.scroll = 5

	m, _ = m.Update(press(inPaneX, inPaneY))

	if got := m.(Model).curPane().scroll; got != 5 {
		t.Errorf("an unfocused pane must not receive mouse input, scroll changed to %d", got)
	}
}

func TestMouseDroppedOnOtherTabs(t *testing.T) {
	m := termModel(t, "cat")
	defer cleanup(m)

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlX})                     // release focus so a digit changes tabs
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("1")}) // Trains tab
	if m.(Model).tab != tabLanes {
		t.Fatalf("setup: expected the Trains tab, got %v", m.(Model).tab)
	}

	p := m.(Model).curPane()
	p.scroll = 5

	m, _ = m.Update(press(inPaneX, inPaneY))

	if got := m.(Model).curPane().scroll; got != 5 {
		t.Errorf("a mouse event on another tab must not reach the hosted child, scroll changed to %d", got)
	}
}

func TestMouseDroppedOutsidePaneBounds(t *testing.T) {
	m := termModel(t, "cat")
	defer cleanup(m)

	p := m.(Model).curPane()
	p.scroll = 5

	w, _ := m.(Model).termSize()
	m, _ = m.Update(press(w, inPaneY)) // one column into the rail

	if got := m.(Model).curPane().scroll; got != 5 {
		t.Errorf("a click on the rail must not reach the hosted child, scroll changed to %d", got)
	}
}

// TestMouseDroppedWhenPaneHasNoLiveChild guards the nil check itself: calling
// through to a pane with no term would dereference a nil *term.Terminal.
func TestMouseDroppedWhenPaneHasNoLiveChild(t *testing.T) {
	m := termModel(t, "cat")
	defer cleanup(m)

	mm := m.(Model)
	mm.ensurePane("ghost")
	mm.paneCur = "ghost"
	mm.termFocus = true

	// Must not panic.
	mm.Update(press(inPaneX, inPaneY))
}
