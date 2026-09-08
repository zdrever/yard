package ui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// TestPaneCoords pins the pane's geometry against termSize() and the fixed
// chrome View() draws above conductorView, rather than against numbers
// restated here — a regression in either would otherwise have to break this
// test and the render tests differently to go unnoticed.
//
// The pane is boxed, so its content is inset one cell on every side: the
// border rows and columns are part of the frame, not of the child, and a
// click on one must be dropped rather than folded onto the nearest cell.
// That inset is the whole reason this test moved when the Conductor gained
// its box, and the border cases below are what pin it.
func TestPaneCoords(t *testing.T) {
	m := Model{width: 80, height: 24}
	// The box interior at this size: 80 columns less paneChrome and the rail's
	// own, 24 rows less View()'s chrome, the box's top and bottom edge, and the
	// row termSize keeps so the frame does not scroll the header off.
	w, h := m.termSize()
	if w != 51 || h != 17 {
		t.Fatalf("termSize() = (%d, %d), want (51, 17); the bounds below assume this", w, h)
	}

	// The first row and column of the child's own content, one cell in from
	// the box's top-left corner.
	const originX = 1
	originY := termTopChrome + 1

	cases := []struct {
		name   string
		x, y   int
		wantPX int
		wantPY int
		wantOK bool
	}{
		{"top-left cell of the pane's content", originX, originY, 0, 0, true},
		{"bottom-right cell of the pane's content", originX + w - 1, originY + h - 1, w - 1, h - 1, true},
		{"interior point", originX + 10, originY + 3, 10, 3, true},
		{"the box's own left edge", 0, originY, 0, 0, false},
		{"the box's own right edge", originX + w, originY, 0, 0, false},
		{"the box's own top edge", originX, termTopChrome, 0, 0, false},
		{"the box's own bottom edge", originX, originY + h, 0, 0, false},
		{"on the rail, past the gap between the boxes", originX + w + 2, originY, 0, 0, false},
		{"in the header, above the pane", 0, 0, 0, 0, false},
		{"on the rule between header and body", 0, 1, 0, 0, false},
		{"in the footer, below the pane", 0, originY + h + 1, 0, 0, false},
		{"negative x", -1, originY, 0, 0, false},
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

// termModel opens the Terminal tab at 80x24, so w=51 and h=17 (asserted in
// TestPaneCoords). (10, 5) is comfortably inside the pane's content at that
// size — past the box's left and top edge, and well short of the far ones.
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

	// The content spans columns 1..w, so w+1 is the box's own right edge: the
	// first column past the child, and the nearest one that must still be
	// dropped rather than clamped onto the last cell of every row.
	w, _ := m.(Model).termSize()
	m, _ = m.Update(press(w+1, inPaneY))

	if got := m.(Model).curPane().scroll; got != 5 {
		t.Errorf("a click on the pane's own border must not reach the hosted child, scroll changed to %d", got)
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
