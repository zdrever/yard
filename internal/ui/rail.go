package ui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/zachdrever/yard/internal/yard"
)

// railWidth is the fixed number of display columns the Conductor's rail puts
// INSIDE its box. It is content only: the two boxes' own left and right edges,
// and the gap between them, are paneChrome's business, and termSize() spends
// that once for both panes. Keeping the split's overhead in one constant is
// what stops the Conductor's arithmetic drifting from the Cars/Trains one the
// first time a border gains or loses a column.
//
// Fixed rather than proportional, unlike paneWidths: the rail is a column of
// short branch names, and a rail that grew with the window would take columns
// from the hosted child — the one pane whose content is not yard's to reflow.
// termSize() subtracts it from every pane resize, so the pty width a hosted
// child sees always matches the width it is actually rendered into.
const railWidth = 24

// railLanes is every train the rail holds, flattened across railyards in the
// Trains tab's own row order. It walks laneRows rather than the repos slice
// directly so the rail and the table can never disagree about what a train is
// or what order they come in; group headers and orphan pseudo-lanes are
// skipped, since neither is a train with a session to view.
func (m Model) railLanes() []*yard.Lane {
	var out []*yard.Lane
	for _, r := range m.laneRows() {
		if r.header || r.lane < 0 {
			continue
		}
		out = append(out, &m.repos[r.repo].Lanes[r.lane])
	}
	return out
}

// railCount is how many entries the rail holds: the orchestrator plus every
// train, in railLanes order.
func (m Model) railCount() int {
	return 1 + len(m.railLanes())
}

// railKeyAt is the pane key for rail index i: the orchestrator sentinel at 0,
// a train's own Lane.Branch after that.
func (m Model) railKeyAt(i int) string {
	if l := m.railLaneAt(i); l != nil {
		return l.Branch
	}
	return orchestratorPane
}

// railIndexOf is the rail index holding key, or -1 if the rail no longer holds
// it. The orchestrator's sentinel is always index 0; a train is found by
// branch, since that — not a position — is what a pane is keyed by.
func (m Model) railIndexOf(key string) int {
	if key == orchestratorPane {
		return 0
	}
	for i, l := range m.railLanes() {
		if l.Branch == key {
			return i + 1
		}
	}
	return -1
}

// syncRailSelection re-derives the rail's cursor from the pane it is showing.
// Selection identity is the key, not the index: a refresh that reorders the
// lanes would otherwise leave the rail highlighting one train while the pane
// shows — and enter, r and R act on — another. When the selected key has left
// the rail entirely there is no identity left to follow, so the clamped cursor
// wins and the pane follows it instead.
func (m *Model) syncRailSelection() {
	if i := m.railIndexOf(m.paneCur); i >= 0 {
		m.railCur = i
		return
	}
	m.railCur = clampIndex(m.railCur, m.railCount())
	m.paneCur = m.railKeyAt(m.railCur)
}

// refreshRailState resolves every train's degraded reason once, for the render
// path to read. See Model.railWhy for why the rail's glyphs and notices must
// not resolve this themselves.
func (m *Model) refreshRailState() {
	st := map[string]string{}
	for _, l := range m.railLanes() {
		_, why := m.sessionSpecFor(l)
		st[l.Branch] = why
	}
	m.railWhy = st
}

// railLaneAt is the lane at rail index i, or nil for the orchestrator (index
// 0) or an out-of-range index. Resolved against the lanes fresh on every
// call, never cached, so a lane reordered or removed since the cursor last
// moved is always answered from current data.
func (m Model) railLaneAt(i int) *yard.Lane {
	lanes := m.railLanes()
	if i <= 0 || i > len(lanes) {
		return nil
	}
	return lanes[i-1]
}

// railIndexAtLaneCur is the rail index of the train under the Trains tab's
// own cursor. The two cursors run over different index spaces — laneCur also
// counts group headers and orphan rows, which the rail has no entry for — so
// translating means counting the trains that precede it in row order, plus
// one for the orchestrator sitting at index 0.
func (m Model) railIndexAtLaneCur() int {
	n := 0
	for i, r := range m.laneRows() {
		if i >= m.laneCur {
			break
		}
		if !r.header && r.lane >= 0 {
			n++
		}
	}
	return n + 1
}

// moveRail moves the rail's own cursor by delta, clamped to the orchestrator
// plus every train, and switches the Conductor to show the newly selected
// entry.
//
// A train with a resolvable session is lazily spawned if nothing hosts it
// yet; one already hosting a live child is left alone — the whole point of
// keyed panes is that looking away and back never restarts anything. A
// degraded train is never spawned: its reason is left for termView to render
// from sessionSpecFor at draw time, which is also what lets re-selecting it
// later retry cleanly instead of remembering the old failure.
func (m Model) moveRail(delta int) (tea.Model, tea.Cmd) {
	m.railCur = clampIndex(m.railCur+delta, m.railCount())

	key := m.railKeyAt(m.railCur)
	m.paneCur = key

	l := m.railLaneAt(m.railCur)
	if l == nil {
		return m, nil // the orchestrator: nothing to lazily spawn
	}
	if p := m.paneFor(key); p != nil && p.term != nil {
		return m, nil // already live; keep-alive, never restarted by selection
	}
	spec, why := m.sessionSpecFor(l)
	if why != "" {
		// A pane that failed to spawn earlier still holds that error, and
		// termView renders it ahead of the live reason — so the retry this
		// doc promises would show the stale "could not start …" instead of
		// why the train is degraded now. Drop it; the pane keeps its spec.
		if p := m.paneFor(key); p != nil {
			p.err = nil
		}
		return m, nil // degraded; termView renders the reason itself
	}
	return m, m.startChild(key, spec)
}

// railGlyph is the status glyph shown before a rail entry. Attention always
// wins, since it means a human is blocked; then whether this entry's own pane
// has a live viewer or one that exited; then whether the train even has a
// session to view. Colors mirror statusStyle's palette so the glyph reads the
// same as the Trains tab's STATUS column.
//
// The session question is answered from the per-refresh rail state, never
// resolved here: this runs for every rail entry on every draw, and a draw
// happens on every byte a hosted child emits. Pane-derived state is read
// live — it is a field read, and it changes between refreshes.
func (m Model) railGlyph(l *yard.Lane, key string) (string, lipgloss.Style) {
	if l != nil && l.NeedsAttention() {
		return "●", statusStyle("attention")
	}
	if p := m.paneFor(key); p != nil {
		if p.term != nil {
			if exited, _ := p.term.Exited(); exited {
				return "○", styFaint // viewer exited
			}
			return "●", statusStyle("idle") // live viewer
		}
		if p.err != nil {
			return "·", styFaint // failed to start; nothing to view
		}
	}
	if l != nil {
		if why, ok := m.railWhy[l.Branch]; ok && why == "" {
			return "●", statusStyle("idle") // live session, not yet viewed
		}
	}
	return "·", styFaint // no session
}

// railView renders the Conductor's rail: the orchestrator first, then every
// train in railLanes order, each with a status glyph. width is the raw column
// budget for the row text — pad() and truncate() run on it before any
// lipgloss styling, which is what keeps ANSI escapes from being counted as
// visible columns.
func (m Model) railView(width int) string {
	_, h := m.termSize()
	n := m.railCount()
	start, end := window(m.railCur, n, h)

	var b strings.Builder
	for i := start; i < end; i++ {
		b.WriteString(m.railRow(m.railKeyAt(i), m.railLaneAt(i), i == m.railCur, width))
	}
	return b.String()
}

// paneLabel is the name a pane goes by: in its rail row, and in the top edge
// of its own box. Panes are keyed by branch, so a train's key already IS its
// label — only the orchestrator's sentinel, the empty string, needs a name of
// its own. Derived from the key in one place rather than resolved separately
// at each site, so the rail row and the box title cannot disagree about what
// the Conductor is showing.
//
// A crew's key is not its label: crewPaneKey namespaces it behind "crew:" so
// it cannot collide with orchestratorPane or a Lane.Branch, and a raw pane
// key of "crew:yard-crew" is not a name anyone chose to show — it would
// title the box literally that. crewForKey undoes the namespacing back to the
// crew's own label before this falls through to returning the key unchanged.
func paneLabel(key string) string {
	if key == orchestratorPane {
		return "orchestrator"
	}
	if c, ok := crewForKey(key); ok {
		return c.label
	}
	return key
}

// railRow renders one rail entry.
func (m Model) railRow(key string, l *yard.Lane, selected bool, width int) string {
	glyph, style := m.railGlyph(l, key)
	label := paneLabel(key)

	cursor := "  "
	if selected {
		cursor = styAccent.Render("▍ ")
	}

	textW := max(0, width-4) // cursor(2) + glyph(1) + space(1)
	text := pad(Truncate(label, textW), textW)
	if selected {
		text = stySelected.Render(text)
	}

	return cursor + style.Render(glyph) + " " + text + "\n"
}

// conductorView lays the terminal pane beside the rail, rail on the right —
// the side the user asked for. It is the only place the rail renders — the
// Conductor tab is the only place a pane is ever shown — while termSize()'s
// own subtractions keep every pane's pty matching this layout even for a
// resize that lands while the user is looking at another tab.
//
// Each side is a closed box with its name in the top edge, the same grammar
// the Trains and Cars tabs use. The hosted pane's name is the pane's own —
// which train's session you are looking at is the one thing the frame could
// not otherwise tell you, since the child paints the interior itself.
func (m Model) conductorView() string {
	termW, h := m.termSize() // already the box interiors: see termSize
	term := m.termView()
	// The interior is the pty's own height, so the box closes on the row the
	// body budget ends at and the bottom edge stays on screen.
	//
	// An exited pane's notice does NOT stretch it. That notice arrives after a
	// full screen of content, so honouring it here would make every such frame
	// one row taller than the window and scroll the tab strip off the top;
	// termView fits it into h instead, spending a row of the frozen screen it
	// annotates. The row is taken from content that has stopped changing,
	// which is real headroom — where growing the box would have spent a row
	// the window never had.
	//
	// The stretch that remains is for the branches that render INSTEAD of a
	// pty: a failed start's error block and its "press r to retry", a few
	// fixed lines tall regardless of h. Those only exceed h on a window too
	// short to hold them at all — under about eleven rows — and there the
	// frame deliberately overruns, because a reader who cannot see how to
	// recover is worse off than one whose tab strip has scrolled away.
	innerH := max(h, len(splitBlock(term)))
	return boxPanes(term, m.railView(railWidth), termW, railWidth, innerH, paneLabel(m.paneCur), "Rail")
}
