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

// railHeaderLabel is the crews section's own row label — uppercase, matching
// the grammar the lane table's column-header row and repoGroupRow already use
// for chrome that is rendered but never selected.
const railHeaderLabel = "CREWS"

// railEntry is one row of the rail's cursor index space. Three kinds share
// it, mirroring laneRow's own three-kind design in model.go: the orchestrator
// and every train (selectable, keyed, no label of their own — paneLabel names
// them from the key), the crews section header (rendered, never selectable,
// carries its own label and no key), and a crew (selectable, keyed, again
// named by paneLabel via crewForKey).
//
// key is deliberately left unset — the zero string — on a header row. That
// string also happens to equal orchestratorPane, which is safe only because a
// header can never be the cursor's target (see railEntryAt): nothing ever asks
// a header row for its key expecting a real answer.
type railEntry struct {
	key    string     // the pane key this row selects; unset on a header
	lane   *yard.Lane // the train this row views; nil for every other kind
	label  string     // a header's own text; every other row is named by paneLabel
	header bool       // a section header: rendered, never selectable
}

// railEntries is the rail's full row list: the orchestrator, then every
// train, then — only when there is at least one resident to show — the CREWS
// header and one row per resident.
//
// The len(residentCrews) > 0 guard is load-bearing, not defensive styling: it
// guarantees a header is always immediately followed by at least one
// selectable row, which is what lets nextSelectableRail's forward scan from a
// header never run off the end of the slice without a fallback catching it.
// residentCrews is fixed at two entries today, but the guard is what keeps
// this correct even if that ever shrinks to zero.
func (m Model) railEntries() []railEntry {
	out := []railEntry{{key: orchestratorPane}}
	for _, l := range m.railLanes() {
		out = append(out, railEntry{key: l.Branch, lane: l})
	}
	if len(residentCrews) > 0 {
		out = append(out, railEntry{label: railHeaderLabel, header: true})
		for _, c := range residentCrews {
			out = append(out, railEntry{key: crewPaneKey(c.name)})
		}
	}
	return out
}

// railEntryAt is the entry at rail index i, or the zero railEntry when i is
// out of range.
//
// The zero value's key is "" — orchestratorPane — and its lane is nil: the
// exact answers the pre-crews out-of-range code gave, and a header entry
// answers the same way by construction (its own key field is left unset). No
// special case is added for a header here on purpose: the cursor can never
// rest on one (selectRail always skips forward or back off it), so the only
// callers that ever see a header's zero-ish key are the same out-of-range
// style callers this always served. Special-casing it would be dead code
// standing in for a state that cannot reach here.
func (m Model) railEntryAt(i int) railEntry {
	entries := m.railEntries()
	if i < 0 || i >= len(entries) {
		return railEntry{}
	}
	return entries[i]
}

// railKeyAt is the pane key for rail index i.
func (m Model) railKeyAt(i int) string { return m.railEntryAt(i).key }

// railLaneAt is the train rail index i views, or nil for every row that is
// not a train — the orchestrator, the crews header, and every crew row alike.
func (m Model) railLaneAt(i int) *yard.Lane { return m.railEntryAt(i).lane }

// railCount is the size of the rail's FULL cursor index space: the
// orchestrator, every train, the crews section header, and every crew — every
// row selectRail can land the cursor on plus the one header row it must skip.
// Before the crews section existed this was 1+len(railLanes()); railTrainCount
// keeps that narrower meaning for the one caller — syncRailSelection — that
// still needs it.
func (m Model) railCount() int { return len(m.railEntries()) }

// railTrainCount is the rail's upper region only: the orchestrator plus every
// train, excluding the crews header and the crews themselves — what railCount
// meant before the crews section existed. syncRailSelection's fallback clamp
// is the one place that distinction still matters; see its own comment for
// why.
func (m Model) railTrainCount() int { return 1 + len(m.railLanes()) }

// railIndexOf is the rail index holding key, or -1 if the rail no longer holds
// it. The orchestrator's sentinel is always index 0, checked first as a
// short-circuit; every other key — a train's branch or a crew's namespaced
// key — is found by scanning railEntries, skipping the header row (belt and
// braces: the orchestrator short-circuit already means the loop never sees
// the header's own unset key, but the guard keeps this loop correct read on
// its own rather than correct only in combination with the line above it).
func (m Model) railIndexOf(key string) int {
	if key == orchestratorPane {
		return 0
	}
	for i, e := range m.railEntries() {
		if !e.header && e.key == key {
			return i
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
//
// The fallback clamps against railTrainCount, not railCount, and that choice
// is exact rather than a heuristic: every crew's key is always present in the
// rail (residentCrews is fixed, not derived from state that can vanish), so
// the only way m.paneCur's key can fail to resolve above is that it named a
// train that left the rail. Clamping against the trains alone is therefore
// the correct fallback range, and it is what stops a vanishing train from
// silently sliding the cursor onto a resident's row — which enter, r and R
// would then act on as though the user had chosen it. railTrainCount's range
// holds no header row, so no skip logic is needed here the way selectRail
// needs one.
func (m *Model) syncRailSelection() {
	if i := m.railIndexOf(m.paneCur); i >= 0 {
		m.railCur = i
		return
	}
	m.railCur = clampIndex(m.railCur, m.railTrainCount())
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

// railIndexAtLaneCur is the rail index of the train under the Trains tab's
// own cursor. The two cursors run over different index spaces — laneCur also
// counts group headers and orphan rows, which the rail has no entry for — so
// translating means counting the trains that precede it in row order, plus
// one for the orchestrator sitting at index 0. The crews section sits below
// every train (the user's own ruling: train indices stay stable directly
// under the orchestrator), so it never enters this arithmetic — a train's
// rail index is unaffected by how many residents follow it.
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

// selectRail puts the rail cursor on target, snapping off the crews section
// header the same way selectLane snaps off a repo group header: a header is
// rendered but never selectable, so a j or k that would land on one has to
// keep going in the direction the cursor was already travelling. dir is that
// direction; the ends of the rail fall back to the other one, and that
// fallback always terminates because the orchestrator sits at index 0 and is
// always selectable — there is no rail state where both scans can fail.
func (m *Model) selectRail(target, dir int) {
	entries := m.railEntries()
	target = clampIndex(target, len(entries))
	if dir == 0 {
		dir = 1
	}
	i := nextSelectableRail(entries, target, dir)
	if i < 0 {
		i = nextSelectableRail(entries, target, -dir)
	}
	if i < 0 {
		i = 0
	}
	m.railCur = i
}

// nextSelectableRail scans from i in direction dir for the first entry that
// is not the crews section header, or -1 if the scan runs off the end.
func nextSelectableRail(entries []railEntry, i, dir int) int {
	for ; i >= 0 && i < len(entries); i += dir {
		if !entries[i].header {
			return i
		}
	}
	return -1
}

// moveRail moves the rail's own cursor by delta, skipping the crews header
// the same way j/k skip a repo group header on the Lanes tab, and switches
// the Conductor to show the newly selected entry.
//
// A train with a resolvable session is lazily spawned if nothing hosts it
// yet; one already hosting a live child is left alone — the whole point of
// keyed panes is that looking away and back never restarts anything. A
// degraded train is never spawned: its reason is left for termView to render
// from sessionSpecFor at draw time, which is also what lets re-selecting it
// later retry cleanly instead of remembering the old failure. A crew row is
// never spawned either, and deliberately so — selecting a crew is not the
// same act as starting one (a later bead's explicit keypress), and the early
// return below covers both cases for the same reason: neither has a lane.
func (m Model) moveRail(delta int) (tea.Model, tea.Cmd) {
	dir := 1
	if delta < 0 {
		dir = -1
	}
	m.selectRail(m.railCur+delta, dir)

	key := m.railKeyAt(m.railCur)
	m.paneCur = key

	l := m.railLaneAt(m.railCur)
	if l == nil {
		return m, nil // the orchestrator or a crew: nothing to lazily spawn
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

// railGlyph is the status glyph shown before a rail entry — a train's or a
// crew's alike. Attention always wins, since it means a human is blocked;
// then whether this entry's own pane has a live viewer or one that exited;
// then whether the train even has a session to view. Colors mirror
// statusStyle's palette so the glyph reads the same as the Trains tab's
// STATUS column.
//
// A crew key reaches this with l == nil, since a crew is not a train and has
// no Lane. That already produces the right answer without any crew-specific
// branch: l.NeedsAttention() and the railWhy lookup both short-circuit past
// nil, leaving only the pane-state branch — a live child means running (●,
// same as a train's live viewer), an exited or never-started child means
// stopped (○ or ·, both read as "not running" per Design point 6: liveness
// comes from the pane's own child process state, never session-file
// inference, which a crew has none of anyway).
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
// train in railLanes order, then — when residents exist — the CREWS header
// and a row per resident, each with a status glyph.
//
// Entries are built once and iterated by index rather than calling
// railKeyAt/railLaneAt per row: each of those rebuilds the full entry list
// (which itself walks laneRows), so doing that once per visible row instead
// of once per index is an O(rows) rebuild avoided, not just a style choice.
//
// Windowing runs over the FULL entry list, header included, the same way the
// Trains tab's railyard group headers can already scroll off the top of a
// long table — a window scrolled deep into the crews section can leave the
// CREWS header itself off-screen, and that is accepted here for the same
// reason it already is there.
//
// width is the raw column budget for the row text — pad() and truncate() run
// on it before any lipgloss styling, which is what keeps ANSI escapes from
// being counted as visible columns.
func (m Model) railView(width int) string {
	_, h := m.termSize()
	entries := m.railEntries()
	start, end := window(m.railCur, len(entries), h)

	var b strings.Builder
	for i := start; i < end; i++ {
		e := entries[i]
		if e.header {
			b.WriteString(railHeaderRow(e.label, width))
			continue
		}
		b.WriteString(m.railRow(e.key, e.lane, i == m.railCur, width))
	}
	return b.String()
}

// railHeaderRow renders the rail's one non-selectable row: the crews
// section's own label. It follows repoGroupRow's grammar (views.go) — a
// group label rather than a table row, so it does not align to railRow's own
// columns, but it obeys the same width budget and the same two-space gutter
// the cursor marker occupies on a selectable row, so the label lines up
// underneath the trains above it rather than reading as an unrelated line.
//
// styHeader, not styRailyard: repoGroupRow's own style carries live counts a
// reader might mistake for a status; this row carries nothing but a section
// name, so it uses the same bold-and-muted chrome style the lane table's
// column-header row already uses — the signal that a row is structure, not
// an entry to act on.
//
// Fitted as raw text and styled afterwards: pad() and Truncate count display
// width, and lipgloss' own escapes would be counted as visible columns if the
// style were applied first.
func railHeaderRow(label string, width int) string {
	textW := max(0, width-2) // the two-space gutter a selectable row's cursor occupies
	return "  " + styHeader.Render(pad(Truncate(label, textW), textW)) + "\n"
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
