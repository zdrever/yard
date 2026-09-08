package ui

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"

	"github.com/zachdrever/yard/internal/term"
	"github.com/zachdrever/yard/internal/yard"
)

type tab int

const (
	tabLanes tab = iota
	tabBeads
	tabTerm
)

// sortOrder is the key the Cars tree is currently sorted by within each
// level. 'o' cycles it; priority is the default so a fresh dashboard reads
// the same as it always has.
type sortOrder int

const (
	orderPriority sortOrder = iota
	orderStatus
	orderUpdated
	orderID
)

func (o sortOrder) String() string {
	switch o {
	case orderStatus:
		return "status"
	case orderUpdated:
		return "updated"
	case orderID:
		return "id"
	default:
		return "priority"
	}
}

func (o sortOrder) next() sortOrder {
	return (o + 1) % 4
}

func (t tab) String() string {
	switch t {
	case tabBeads:
		return "Cars"
	case tabTerm:
		return "Conductor"
	default:
		return "Trains"
	}
}

// Model is the root Bubble Tea model. yard is strictly a reader: nothing in
// the UI mutates a bead, a worktree, or a session. Anything that writes goes
// through the orchestrator agent, which keeps the dangerous surface in one
// reviewable place and leaves the dashboard safe to leave running.
type Model struct {
	dir          string
	interval     time.Duration
	slowInterval time.Duration
	closed       bool
	allRepos     bool

	// repos is the joined view, one entry per repository. Single-repo mode is
	// the same code path with one element, not a separate one.
	repos   []*yard.Yard
	err     error
	snap    *yard.MultiSnapshot
	snapErr error

	// notice is a transient line in the footer for a keypress that had
	// nothing to do — not an error, just nothing to open. Cleared by the
	// next key.
	notice string

	tab      tab
	laneCur  int
	beadCur  int
	showHelp bool
	detail   bool

	filter    textinput.Model
	filtering bool
	order     sortOrder

	// panes are the children the Conductor hosts, each created lazily on first
	// entry: the orchestrator under orchestratorPane, a train's session under
	// its Lane.Branch. paneCur selects which one the tab shows and which one
	// r, R and focus act on; termFocus decides whether keys go to that child
	// or to yard. Panes are keyed rather than singular so opening a train's
	// session does not evict the orchestrator's own child, and are kept alive
	// while the user looks at another one.
	panes      map[string]*pane
	paneCur    string
	termCmd    []string
	termFocus  bool
	releaseKey string

	// crewCmd overrides a resident's defaultCommand, keyed by crew name.
	// A name absent here, or mapped to a zero-length argv, runs that crew's
	// default rather than falling back to $SHELL the way termCmd's own empty
	// case does — a crew is a specific identity, not an arbitrary hosted
	// terminal, so there is no bare-shell state for it to mean. See
	// crewSpecFor, the one place this is read.
	crewCmd map[string][]string

	// railCur is the cursor over the Conductor's rail: 0 is the orchestrator,
	// then every train across every railyard in the Trains tab's own row
	// order, then — below every train, per the user's own placement ruling —
	// a non-selectable CREWS section header and one row per resident crew.
	// It is a separate cursor from laneCur — laneCur's index space also
	// carries group headers and orphan rows, which the rail has no entry for
	// — and is resolved against railEntries() fresh on every read, never
	// against rendered rows. The header row is skipped by selectRail the same
	// way selectLane skips a repo group header; it can never be the value
	// this field holds.
	railCur int

	// railWhy is each train's degraded reason — empty for a train with a
	// session to view — keyed by branch and recomputed once per refresh.
	// Resolving it ends in a liveness syscall per lane, and View() runs again
	// on every byte a hosted child emits, so the render path reads this map
	// instead of resolving anything. A key absent from the map is a branch the
	// rail does not hold, which is not the same as a train with no reason.
	railWhy map[string]string

	width, height int
	lastRefresh   time.Time
}

// DefaultInterval is the fast tick: cheap file and git reads.
const DefaultInterval = 5 * time.Second

// DefaultSlowInterval is the slow tick: the tracker read, which costs a
// subprocess over the whole database and changes far less often.
const DefaultSlowInterval = 30 * time.Second

// Config is everything the Model needs at startup.
type Config struct {
	Dir           string
	Interval      time.Duration // fast tick: sessions, attention, worktrees. Non-positive means use the default.
	SlowInterval  time.Duration // slow tick: the tracker. Non-positive means use the default.
	IncludeClosed bool
	AllRepos      bool // show every repo a live session sits in, not just the startup one
	TermCommand   []string
	ReleaseKey    string

	// CrewCommand overrides a resident crew's default command, keyed by the
	// crew's name (residentCrews holds the fixed set of valid keys). main.go
	// populates it from one flag per resident — --yard-crew,
	// --maintenance-crew — never a generic --crew name=cmd: the residents are
	// an explicit, fixed set (see residentCrews), so the flags that name them
	// are too. A key missing or mapped to an empty slice falls through to
	// that crew's own defaultCommand.
	CrewCommand map[string][]string
}

func New(cfg Config) Model {
	ti := textinput.New()
	ti.Prompt = "/"
	ti.Placeholder = "filter cars"
	ti.CharLimit = 80

	// A non-positive duration reaches tea.Tick and fires immediately and
	// forever, so both guards fall back to the default rather than only
	// catching the zero value.
	interval := cfg.Interval
	if interval <= 0 {
		interval = DefaultInterval
	}
	slowInterval := cfg.SlowInterval
	if slowInterval <= 0 {
		slowInterval = DefaultSlowInterval
	}
	releaseKey := cfg.ReleaseKey
	if releaseKey == "" {
		releaseKey = DefaultReleaseKey
	}

	return Model{
		dir:          cfg.Dir,
		interval:     interval,
		slowInterval: slowInterval,
		closed:       cfg.IncludeClosed,
		allRepos:     cfg.AllRepos,
		filter:       ti,
		panes:        make(map[string]*pane),
		paneCur:      orchestratorPane,
		termCmd:      cfg.TermCommand,
		releaseKey:   releaseKey,
		crewCmd:      cfg.CrewCommand,
	}
}

// --- messages ---

type refreshedMsg struct {
	multi *yard.Multi
	// snap is the snapshot this join was built from, used to drop a result
	// that a newer snapshot has already superseded.
	snap *yard.MultiSnapshot
	err  error
}

type snapshotMsg struct {
	snap *yard.MultiSnapshot
	err  error
}

type tickMsg time.Time

type slowTickMsg time.Time

func (m Model) refresh() tea.Cmd {
	dir, snap := m.dir, m.snap
	return func() tea.Msg {
		multi, err := yard.BuildAllFrom(dir, snap)
		return refreshedMsg{multi: multi, snap: snap, err: err}
	}
}

func (m Model) reload() tea.Cmd {
	dir, closed, allRepos := m.dir, m.closed, m.allRepos
	return func() tea.Msg {
		snap, err := yard.LoadMultiSnapshot(dir, closed, allRepos)
		return snapshotMsg{snap: snap, err: err}
	}
}

func (m Model) tick() tea.Cmd {
	return tea.Tick(m.interval, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func (m Model) slowTick() tea.Cmd {
	return tea.Tick(m.slowInterval, func(t time.Time) tea.Msg { return slowTickMsg(t) })
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(m.refresh(), m.reload(), m.tick(), m.slowTick())
}

// --- update ---

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		prevW, prevH := m.width, m.height
		m.width, m.height = msg.Width, msg.Height
		// A detail opened at a narrow width has no meaning once the detail
		// sits beside the list — leaving m.detail set here means a later
		// narrowing resurfaces a full-width view the user never asked for a
		// second time. This is the other place the flag has to die; see
		// showFullDetail's doc comment.
		if m.splitPanes() {
			m.detail = false
		}
		// Bubble Tea does not de-dupe SIGWINCH — it resends a WindowSizeMsg
		// with whatever the tty currently reports on every signal, changed
		// or not, so a tab switch, an unrelated redraw, or a suspend/resume
		// can all deliver a same-size message. Only a real size change
		// reflows a child, so only a real size change may pay for what the
		// loop below costs: a Resize() per pane, each taking a lock and
		// issuing a pty ioctl.
		if msg.Width == prevW && msg.Height == prevH {
			return m, nil
		}
		// Every live pane, not just the visible one: a pane the user is not
		// looking at keeps running, and would otherwise come back reflowed to
		// a window size that no longer exists.
		w, h := m.termSize()
		for _, p := range m.panes {
			if p.term != nil {
				p.term.Resize(w, h)
			}
			// The child reflows on a real resize, so an offset taken before it
			// no longer names the same lines — snap back to live. The cap is
			// not refreshed here any more; scrollPane/scrollPaneTo pick it up
			// fresh the moment a key asks for it. This runs whether or not the
			// pane currently hosts a child, because it is viewport state on
			// the pane, not state on the child — that changes nothing today,
			// since stopPane already zeroes scroll the moment a child goes
			// away and a pane ensurePane just created starts at zero, but it
			// makes the branch above provably the only place scroll gets reset
			// on a resize, checkable even without a child to reflow.
			p.snapLive()
		}
		return m, nil

	case tickMsg:
		return m, tea.Batch(m.refresh(), m.tick())

	case slowTickMsg:
		return m, tea.Batch(m.reload(), m.slowTick())

	case snapshotMsg:
		// An error no longer suppresses the result: both loaders report
		// partial success, so one repo whose `bd` read failed must not freeze
		// the other two.
		m.snapErr = msg.err
		// The guard is on Roots, not Repos. Repos is empty only when every
		// repo failed, and discarding the snapshot for that would discard the
		// discovered roots with it — leaving the fast tick to fall back to the
		// startup repo alone, with no group headers, for the rest of the run.
		// Roots is what that tick actually needs.
		if msg.snap == nil || len(msg.snap.Roots) == 0 {
			return m, nil
		}
		// A transient `bd` failure has always left the beads already on screen
		// alone. A failing repo now arrives carrying git state and no beads,
		// which would otherwise be adopted and blank them, so the same rule is
		// applied one repo at a time: take the new git state, keep the beads.
		// The restore is scoped to msg.snap.Failed, not to every repo whose
		// fresh read is empty — a repo that succeeded and legitimately
		// returned zero beads must keep its zero, not have its own previous
		// list restored just because a different repo failed.
		if msg.err != nil {
			for root, fresh := range msg.snap.Repos {
				if !msg.snap.Failed[root] {
					continue // this repo answered; its result stands, empty or not
				}
				prev := m.snap.For(root)
				if fresh != nil && len(fresh.Beads) == 0 && prev != nil && len(prev.Beads) > 0 {
					fresh.Beads = prev.Beads
				}
			}
		}
		m.snap = msg.snap
		return m, m.refresh()

	case refreshedMsg:
		// A join built from a snapshot the snapshot handler has since
		// replaced is stale; that handler already issued its own refresh.
		if msg.snap != m.snap {
			return m, nil
		}
		m.err = msg.err
		if msg.multi == nil || len(msg.multi.Repos) == 0 {
			// Keep the previous view so a transient failure blanks the error
			// line rather than the whole dashboard.
			return m, nil
		}
		m.repos = msg.multi.Repos
		m.lastRefresh = time.Now()
		m.clampCursors()
		// Order matters: the selection follows its key onto the new lane
		// order first, so that reaping a vanished lane's pane cannot reap the
		// one the rail has just settled on.
		m.syncRailSelection()
		m.reapPanes()
		m.refreshRailState()
		return m, nil

	case termOutputMsg:
		// Re-arm so the pane keeps following the child — but only while the
		// pane still holds that child. A retired terminal's waiter delivering
		// its last output must not re-arm: that is how duplicate watchers
		// accumulate across restarts.
		if p := m.paneFor(msg.key); p != nil && p.term == msg.t {
			// New output must not yank a scrolled-back reader to the bottom
			// — but a pane at the live screen has nothing to anchor, so only
			// ask for the lock follow needs when there is a scroll position
			// to hold. Every pane's output arrives here, including panes
			// nobody is looking at, so skipping the lock for the common case
			// keeps a stuck background child from freezing the Update loop.
			if p.scroll > 0 {
				p.follow(p.term.ScrollbackLen())
			}
			return m, waitForTerm(msg.key, p.term)
		}
		return m, nil

	case termExitedMsg:
		// A retired terminal's own exit must not land on whatever replaced
		// it, so the child is identified as well as the pane.
		p := m.paneFor(msg.key)
		if p == nil || p.term != msg.t {
			return m, nil // a child this pane has already let go of
		}
		p.err = msg.err
		if msg.key == m.paneCur {
			m.termFocus = false
		}
		return m, nil

	case tea.KeyMsg:
		return m.handleKey(msg)

	case tea.MouseMsg:
		return m.handleMouse(msg)
	}
	return m, nil
}

// handleMouse forwards a mouse event to the focused pane's live child, and
// drops it everywhere else. yard grows no mouse behavior of its own here — no
// click-to-select on the rail, no wheel-scrolling a list — so every other
// mouse event in the dashboard is simply discarded.
func (m Model) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	if m.tab != tabTerm || !m.termFocus {
		return m, nil
	}
	p := m.curPane()
	if p == nil || p.term == nil {
		return m, nil
	}
	px, py, ok := m.paneCoords(msg.X, msg.Y)
	if !ok {
		return m, nil
	}
	// A mouse event that reaches the child snaps the pane to live, mirroring
	// what a forwarded keypress does in handleKey.
	p.snapLive()
	msg.X, msg.Y = px, py
	p.term.SendMouse(term.EncodeMouse(msg))
	return m, nil
}

func (m Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	// A focused terminal takes every key except the release chord, otherwise
	// the child could never receive q, tab, or a digit.
	if p := m.curPane(); m.tab == tabTerm && m.termFocus && p != nil && p.term != nil {
		if msg.String() == m.releaseKey {
			m.termFocus = false
			return m, nil
		}
		if b := term.Encode(msg); b != nil {
			// A keypress that goes to the child snaps to live — the reader is
			// back to watching it as it happens.
			p.snapLive()
			_ = p.term.Send(b)
		}
		return m, nil
	}

	// While the filter box has focus it owns almost every key.
	if m.filtering {
		switch msg.String() {
		case "esc":
			m.filtering = false
			m.filter.Blur()
			m.filter.SetValue("")
			// The value is cleared above, so visibleBeads() never dims a row
			// and firstVisibleCursor would always land on 0 anyway — say so
			// directly instead of paying for a sort+filter+tree pass whose
			// answer is already known.
			m.beadCur = 0
			return m, nil
		case "enter":
			m.filtering = false
			m.filter.Blur()
			return m, nil
		}
		var cmd tea.Cmd
		m.filter, cmd = m.filter.Update(msg)
		m.beadCur = firstVisibleCursor(m.visibleBeads())
		return m, cmd
	}

	m.notice = ""

	switch msg.String() {
	case "q", "ctrl+c":
		m.stopPanes()
		return m, tea.Quit

	case "s":
		if m.tab == tabLanes {
			return m.openSession()
		}
		if m.tab == tabTerm {
			return m.startCrew()
		}

	case "x":
		if m.tab == tabTerm {
			return m.stopCrew()
		}

	case "?":
		m.showHelp = !m.showHelp

	case "tab":
		m.tab = (m.tab + 1) % 3
		m.detail = false
		if m.tab == tabTerm {
			return m, m.startTerm(false)
		}

	case "1":
		m.tab, m.detail = tabLanes, false
	case "2":
		m.tab, m.detail = tabBeads, false
	case "3":
		m.tab, m.detail = tabTerm, false
		return m, m.startTerm(false)

	case "/":
		if m.tab == tabBeads {
			m.filtering = true
			m.filter.Focus()
		}

	case "o":
		if m.tab == tabBeads {
			m.reorder()
		}

	case "r":
		// On the Terminal tab r restarts the selected pane's child, resuming
		// whatever its own command resumes; elsewhere it refreshes the
		// dashboard.
		if m.tab == tabTerm {
			m.stopPane(m.paneCur)
			return m, m.startTerm(false)
		}
		return m, tea.Batch(m.refresh(), m.reload())

	case "R":
		// A clean slate: the same command with its resume flags stripped. The
		// previous conversation is not destroyed, only left behind — it is
		// still reachable with claude --resume.
		if m.tab == tabTerm {
			// An attached crew has no fresh variant, and the guard has to come
			// before stopPane: declining after it would kill the child R just
			// refused to restart.
			if spec, why := m.currentSpec(); why == "" && spec.attached {
				m.notice = "no fresh session to start on " + m.paneCur
				return m, nil
			}
			m.stopPane(m.paneCur)
			return m, m.startTerm(true)
		}

	case "enter":
		if m.tab == tabTerm {
			if p := m.curPane(); p != nil && p.term != nil {
				m.termFocus = true
				p.snapLive()
			}
			return m, nil
		}
		// While a tab is split, its detail already sits beside the list, so
		// there is nothing for enter to open — but clear the flag rather than
		// merely leaving it alone. Otherwise a detail set at a narrower size
		// resurfaces full-width the next time the terminal narrows back, even
		// though the user's last press of this key was meant to dismiss it.
		// The Conductor returned above, so both remaining tabs carry a side
		// pane and the tab no longer needs testing here.
		if m.splitPanes() {
			m.detail = false
			return m, nil
		}
		m.detail = !m.detail

	case "esc":
		m.detail = false

	case "up", "k":
		if m.tab == tabTerm && !m.termFocus {
			return m.moveRail(-1)
		}
		m.move(-1)
	case "down", "j":
		if m.tab == tabTerm && !m.termFocus {
			return m.moveRail(1)
		}
		m.move(1)
	case "pgup":
		if m.tab == tabTerm && !m.termFocus {
			m.scrollPane(m.pageLines())
			return m, nil
		}
		m.move(-10)
	case "pgdown":
		if m.tab == tabTerm && !m.termFocus {
			m.scrollPane(-m.pageLines())
			return m, nil
		}
		m.move(10)
	case "g", "home":
		if m.tab == tabTerm && !m.termFocus {
			// On a list g is the top; on a terminal the top is the oldest
			// history, which is the same direction reversed — the terminal's
			// "top" is further back in time, not closer to index 0.
			m.scrollPaneTo(1 << 30)
			return m, nil
		}
		m.set(0)
	case "G", "end":
		if m.tab == tabTerm && !m.termFocus {
			// And G's bottom is the live screen, the terminal's equivalent of
			// a list's last row.
			m.scrollPaneTo(0)
			return m, nil
		}
		m.set(1 << 30)
	}
	return m, nil
}

func (m *Model) move(delta int) {
	switch m.tab {
	case tabLanes:
		dir := 1
		if delta < 0 {
			dir = -1
		}
		m.selectLane(m.laneCur+delta, dir)
	case tabBeads:
		m.beadCur += delta
	}
	m.clampCursors()
}

func (m *Model) set(v int) {
	switch m.tab {
	case tabLanes:
		// g/home ask for the first selectable row and so search forward; G/end
		// ask for the last and so search backward from the clamped end.
		dir := 1
		if v > m.laneCur {
			dir = -1
		}
		m.selectLane(v, dir)
	case tabBeads:
		m.beadCur = v
	}
	m.clampCursors()
}

// reorder cycles the Cars sort order and keeps the cursor on the same bead
// across the reshuffle that causes, rather than leaving it on whatever the
// same numeric index now happens to be. Without this, 'o' silently swaps the
// split pane's detail to an unrelated bead the user never selected.
func (m *Model) reorder() {
	var id string
	if rows := m.visibleBeads(); m.beadCur >= 0 && m.beadCur < len(rows) {
		id = rows[m.beadCur].ID
	}
	m.order = m.order.next()
	if id == "" {
		return
	}
	for i, r := range m.visibleBeads() {
		if r.ID == id {
			m.beadCur = i
			return
		}
	}
}

// selectLane puts the lane cursor on target, snapping off a repo group header:
// headers are rendered but never selectable, so a j that lands on one has to
// keep going rather than stop. dir is the direction of travel, so a header is
// stepped over in the direction the user was already moving; the ends of the
// table fall back to the other direction, and a table of nothing but headers
// (every repo empty) leaves the cursor at zero with nothing selected.
func (m *Model) selectLane(target, dir int) {
	rows := m.laneRows()
	if len(rows) == 0 {
		m.laneCur = 0
		return
	}
	if target < 0 {
		target = 0
	}
	if target >= len(rows) {
		target = len(rows) - 1
	}
	if dir == 0 {
		dir = 1
	}
	i := nextSelectableLane(rows, target, dir)
	if i < 0 {
		i = nextSelectableLane(rows, target, -dir)
	}
	if i < 0 {
		i = 0
	}
	m.laneCur = i
}

// nextSelectableLane scans from i in direction dir for the first row that is
// not a repo group header, or -1 if the scan runs off the end.
func nextSelectableLane(rows []laneRow, i, dir int) int {
	for ; i >= 0 && i < len(rows); i += dir {
		if !rows[i].header {
			return i
		}
	}
	return -1
}

// clampIndex keeps v a valid index into a list of n items — 0 if the list is
// empty, otherwise clamped into [0, n). Shared by every cursor in the model
// (beadCur, railCur) so a reorder or a shrinking list never leaves one
// pointing past the end. laneCur has its own clamp, in selectLane, because
// its index space carries unselectable header rows.
func clampIndex(v, n int) int {
	if n <= 0 {
		return 0
	}
	if v < 0 {
		return 0
	}
	if v >= n {
		return n - 1
	}
	return v
}

func (m *Model) clampCursors() {
	if len(m.repos) == 0 {
		m.laneCur, m.beadCur, m.railCur = 0, 0, 0
		return
	}
	// A refresh can shrink the table under the cursor, or slide a header row
	// beneath it, so clamping has to go through the same skip logic as a key.
	m.selectLane(m.laneCur, 1)
	m.beadCur = clampIndex(m.beadCur, len(m.visibleBeads()))
	// dir -1: a shrinking train list must fall back UP into the trains, never
	// forward into the crews section below them — the rail's own header-skip
	// logic (selectRail) would otherwise be free to resolve a clamp that
	// landed past the last train onto the first resident instead, which is
	// not what "the table got shorter" should ever mean.
	m.selectRail(m.railCur, -1)
}

// laneRow is one row of the Lanes table. Three kinds share one cursor index
// space: a repo group header, a lane, and an orphan session's pseudo-lane row.
type laneRow struct {
	repo   int  // index into m.repos
	lane   int  // index into that repo's Lanes, or -1
	orphan int  // index into that repo's Orphans, or -1
	header bool // a repo group header: rendered, never selectable
}

// laneRows flattens every repo into the Lanes table's row order: a group
// header, then that repo's lanes, then its orphan pseudo-lane rows (decision
// 8). Arithmetic over this order was previously spread across the cursor, the
// renderer and the detail view; one list means adding a fourth row kind does
// not mean finding all three again.
//
// Group headers appear only when there is more than one repo, so the
// single-repo table renders byte-for-byte what it rendered before --all-repos
// existed — which is what keeps the existing render tests meaningful evidence
// that single-repo mode is untouched.
func (m Model) laneRows() []laneRow {
	group := len(m.repos) > 1
	var rows []laneRow
	for ri, y := range m.repos {
		if group {
			rows = append(rows, laneRow{repo: ri, lane: -1, orphan: -1, header: true})
		}
		for li := range y.Lanes {
			rows = append(rows, laneRow{repo: ri, lane: li, orphan: -1})
		}
		for oi := range y.Orphans {
			rows = append(rows, laneRow{repo: ri, lane: -1, orphan: oi})
		}
	}
	return rows
}

// laneRowCount is the size of the lane cursor's index space, group header rows
// included. It is not what the tab label counts — see laneCount.
func (m Model) laneRowCount() int {
	return len(m.laneRows())
}

// laneCount is what the Lanes tab label reports: the rows that stand for
// something the user can select — real lanes plus orphan pseudo-lane rows.
// Group headers are chrome and must not inflate it.
func (m Model) laneCount() int {
	n := 0
	for _, y := range m.repos {
		n += len(y.Lanes) + len(y.Orphans)
	}
	return n
}

// visibleBeads is every open bead across every repo — lane-tagged and untagged
// alike — narrowed by the filter box. The beads tab is a browser over the
// whole tracker, not just over what happens to be on a lane.
func (m Model) visibleBeads() []beadRow {
	q := strings.ToLower(strings.TrimSpace(m.filter.Value()))
	var out []beadRow
	// Sort, filter and tree run inside one railyard at a time, and the
	// results are concatenated in repo order. A parent/child edge must never
	// cross a railyard: bead ids are only unique within one tracker, so a
	// single global pass would happily nest one repo's bead under another's
	// that happens to share an id.
	for _, y := range m.repos {
		repo := filepath.Base(y.Root)
		var rows []beadRow
		for _, l := range y.Lanes {
			for _, b := range l.Beads {
				rows = append(rows, beadRow{Bead: b, Lane: l.Branch, Repo: repo})
			}
		}
		for _, b := range y.Untagged {
			rows = append(rows, beadRow{Bead: b, Repo: repo})
		}

		// Sorted before the tree is built, not after: treeRows preserves
		// input order and groups by shared Parent, so a stable sort of the
		// flat slice orders each level independently without treeRows
		// knowing sort exists.
		sortRows(rows, m.order)
		if q != "" {
			rows = filterRows(rows, q)
		}
		out = append(out, treeRows(rows)...)
	}
	return out
}

// sortRows orders rows by the given key. Stable, so rows that tie keep the
// relative order they already had (lane grouping, then priority/updated-at
// from the data layer's own sortBeads).
func sortRows(rows []beadRow, order sortOrder) {
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		switch order {
		case orderStatus:
			return a.Status < b.Status
		case orderUpdated:
			return a.UpdatedAt > b.UpdatedAt // most recently touched first
		case orderID:
			return a.ID < b.ID
		default:
			return a.Priority < b.Priority
		}
	})
}

// rowMatches reports whether a row's searchable fields contain the (already
// lower-cased) query. The repo name is in the haystack because "everything in
// conduit-tms" is the obvious query once the tab spans repos.
func rowMatches(r beadRow, q string) bool {
	hay := strings.ToLower(strings.Join([]string{
		r.ID, r.Title, r.Status, r.IssueType, r.Assignee, r.Lane, r.Repo,
	}, " "))
	return strings.Contains(hay, q)
}

// filterRows narrows rows to the matches plus each match's ancestor chain,
// dimmed. Dropping non-matching rows entirely — the old behaviour — loses a
// hit's context; keeping the chain visible (just muted) is what replaces it.
func filterRows(rows []beadRow, q string) []beadRow {
	byID := make(map[string]beadRow, len(rows))
	for _, r := range rows {
		byID[r.ID] = r
	}

	match := make(map[string]bool, len(rows))
	for _, r := range rows {
		if rowMatches(r, q) {
			match[r.ID] = true
		}
	}

	keep := make(map[string]bool, len(rows))
	for id := range match {
		// Walk toward the root, stopping the moment we reach a row already
		// kept — that covers both a shared ancestor and a parent cycle,
		// which would otherwise loop forever.
		for id != "" && !keep[id] {
			keep[id] = true
			r, ok := byID[id]
			if !ok {
				break
			}
			id = r.Parent
		}
	}

	var out []beadRow
	for _, r := range rows {
		if !keep[r.ID] {
			continue
		}
		r.Dimmed = !match[r.ID]
		out = append(out, r)
	}
	return out
}

// matchCount is how many rows actually matched, excluding ancestors kept only
// for context. Outside a filter no row is dimmed, so this is just len(rows) —
// the header badge must not inflate a filtered count with the chain it kept
// visible around each hit.
func matchCount(rows []beadRow) int {
	n := 0
	for _, r := range rows {
		if !r.Dimmed {
			n++
		}
	}
	return n
}

// firstVisibleCursor is where the bead cursor belongs whenever the filter
// changes: the first row that is an actual match, not an ancestor kept only
// for context. Outside a filter no row is dimmed, so this is just 0 — the
// same index a bare reset used before this existed. Safe on an empty slice
// (a filter matching nothing): the loop never finds a non-dimmed row and
// falls through to 0, same as an unclamped cursor into an empty list.
func firstVisibleCursor(rows []beadRow) int {
	for i, r := range rows {
		if !r.Dimmed {
			return i
		}
	}
	return 0
}

type beadRow struct {
	yard.Bead
	Lane string

	// Repo is the owning repository's short name — the full path is already
	// on the Trains tab's group header, and a table column has no room for it.
	Repo string

	// Depth is how far this row is indented in the hierarchy, filled in by
	// treeRows. The cursor indexes the same slice the tree produces, so tree
	// order and cursor order stay identical without any extra state.
	Depth int

	// InferredAncestor is the id treeRows read out of this row's own dotted
	// id (yard-tst.9 -> yard-tst) when the row has no real Parent and that
	// ancestor has no row of its own in the CURRENT row set — closed and
	// excluded by LoadBeads, or simply not matching an active filter; both
	// come down to the same fact, "nothing to nest under here". Left empty
	// whenever a connector already shows the relationship (a real edge, or an
	// inferred one whose ancestor row does exist): it exists only for the
	// render layer to say where an otherwise-floating row came from.
	InferredAncestor string

	// Dimmed marks a row kept only because it is a filter match's ancestor,
	// not a match itself. Rendered muted so the hit still stands out.
	Dimmed bool
}

// --- view ---

func (m Model) View() string {
	if m.repos == nil && m.err == nil {
		return "\n  loading…\n"
	}

	var b strings.Builder
	b.WriteString(m.header())
	b.WriteString(m.hRule())

	if m.showHelp {
		b.WriteString(m.helpView())
		return b.String()
	}

	switch {
	case m.tab == tabTerm:
		b.WriteString(m.conductorView())
		b.WriteString(m.termFooter())
		return b.String()
	case m.showFullDetail():
		b.WriteString(m.detailView())
	case m.tab == tabLanes:
		b.WriteString(m.lanesView())
	default:
		b.WriteString(m.beadsView())
	}

	b.WriteString(m.footer())
	return b.String()
}

// showFullDetail reports whether the full-width detail should replace the list.
// Both the Trains and the Cars tab carry their detail in a side pane whenever
// the terminal is wide enough, and View() returns early for the Conductor
// before ever consulting this — so the split alone decides, with no tab to
// test. It also MASKS a stale m.detail rather than clearing it, which matters
// because clearing is not exhaustive: the flag is cleared both by the enter
// handler while split and by a resize into split (see the WindowSizeMsg
// case), but that mask is still the floor underneath both — the last line of
// defence for any path that sets m.detail without going through either of
// them.
func (m Model) showFullDetail() bool {
	return m.detail && !m.splitPanes()
}

// tabPadW is the horizontal padding styTab and styTabActive add to a tab
// label — two columns each side. The header measures its own RAW text before
// styling, so this has to be added back by hand; measuring the styled strip
// would count lipgloss' escapes as visible columns.
const tabPadW = 4

// headerSep separates the header's segments. Measured as well as rendered, so
// it is spelled once.
const headerSep = "  "

// header is the tab strip plus whatever context fits beside it.
//
// It degrades rather than overflowing. The strip and the attention badge are
// the header's reason to exist, so the optional segments go first when the
// line will not fit: the sort indicator, then the count of railyards beyond
// the startup one. Truncating the assembled line is the floor beneath both.
//
// Dropping the sort indicator is decision 3's "the current order is shown in
// the header so the key is discoverable" degrading, not being violated: a
// header that overflows and wraps onto a second row is less discoverable than
// one that fits.
func (m Model) header() string {
	tabs := []tab{tabLanes, tabBeads, tabTerm}
	labels := make([]string, len(tabs))
	for i, t := range tabs {
		labels[i] = t.String()
		if t == tabBeads && len(m.repos) > 0 {
			labels[i] = fmt.Sprintf("%s (%d)", labels[i], matchCount(m.visibleBeads()))
		}
		if t == tabLanes && len(m.repos) > 0 {
			labels[i] = fmt.Sprintf("%s (%d)", labels[i], m.laneCount())
		}
	}

	// The startup railyard names the yard; the rest are a count. Spelling
	// every root out would push the tab strip off a normal terminal, and the
	// Trains tab's group headers already name them all.
	root, more := "", ""
	if len(m.repos) > 0 {
		root = shortenPath(m.repos[0].Root)
		if n := len(m.repos) - 1; n > 0 {
			more = fmt.Sprintf("+%d %s", n, plural(n, "repo", "repos"))
		}
	}

	order := ""
	if m.tab == tabBeads {
		order = fmt.Sprintf("sort: %s (o)", m.order)
	}

	badge := ""
	if n := m.attentionCount(); n > 0 {
		// ASCII, and the same "!" the Trains list lights beside a row that
		// needs a human. "●" is East-Asian-Ambiguous, so its measured width
		// depends on the build's Unicode tables — not a thing to put in a
		// header that sheds segments to fit.
		badge = fmt.Sprintf("! %d need you", n)
	}

	rawWidth := func() int {
		n := len(labels) * tabPadW
		for _, l := range labels {
			n += runewidth.StringWidth(l)
		}
		for _, seg := range []string{root, more, order, badge} {
			if seg != "" {
				n += runewidth.StringWidth(headerSep) + runewidth.StringWidth(seg)
			}
		}
		return n
	}
	for _, seg := range []*string{&order, &more} {
		if m.width <= 0 || rawWidth() <= m.width {
			break
		}
		*seg = ""
	}

	var b strings.Builder
	for i, t := range tabs {
		if t == m.tab {
			b.WriteString(styTabActive.Render(labels[i]))
		} else {
			b.WriteString(styTab.Render(labels[i]))
		}
	}
	for _, seg := range []struct {
		text  string
		style lipgloss.Style
	}{
		{root, styFaint},
		{more, styFaint},
		{order, styFaint},
		{badge, statusStyle("attention")},
	} {
		if seg.text != "" {
			b.WriteString(headerSep + seg.style.Render(seg.text))
		}
	}

	line := b.String()
	if m.width > 0 {
		line = truncANSIMark(line, m.width)
	}
	return line + "\n"
}

// hRule is the horizontal divider drawn between the header and the body, and
// again between the body and the footer, so those three regions read as
// separate bordered sections rather than one undifferentiated field of text.
// It reuses rows View() and footer() already leave blank for exactly this
// purpose, so it costs no extra vertical space beyond what those functions
// already budget. It shares its glyph source with the pane-split grammar's
// vertical divider (pane.go's paneRule) so both borders agree on style.
//
// At width<=0 a full-width rule is meaningless, but the row itself must
// still be emitted: both call sites replaced a separator that was
// unconditionally a blank line before borders existed, and dropping the row
// entirely regresses behind that baseline (e.g. an error that arrives before
// the first WindowSizeMsg, while m.width is still its zero value).
func (m Model) hRule() string {
	if m.width <= 0 {
		return "\n"
	}
	return strings.Repeat(paneRule.Top, m.width) + "\n"
}

func (m Model) attentionCount() int {
	n := 0
	for _, y := range m.repos {
		n += attentionCountFor(y)
	}
	return n
}

// attentionCountFor is one repo's share of the attention badge, split out so
// the Lanes tab's group header can report it per repo without re-deriving it.
func attentionCountFor(y *yard.Yard) int {
	n := 0
	for _, l := range y.Lanes {
		if l.NeedsAttention() {
			n++
		}
	}
	for _, s := range y.Orphans {
		if s.Attention != nil {
			n++
		}
	}
	return n
}

// plural picks a noun form for a count. Small, but the alternative is a header
// line that reads "+1 repos".
func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// footerSep joins the footer's fields. It is measured as well as rendered, so
// it lives here rather than being spelled twice.
const footerSep = " · "

// footerErrMinW is the narrowest an error may be squeezed to. Below this the
// message says nothing at all, and a footer running a few columns long beats a
// footer that only ever reads "err…".
const footerErrMinW = 24

func (m Model) footer() string {
	var tail []string
	if m.notice != "" {
		tail = append(tail, m.notice)
	}
	if !m.lastRefresh.IsZero() {
		tail = append(tail, "updated "+agoPhrase(time.Since(m.lastRefresh)))
	}
	tail = append(tail, "? help · q quit")

	// errors.Join separates its messages with newlines and a multi-repo tick
	// contributes one per failing repo, so an error reaches here multi-line.
	// Left as-is it breaks the footer across rows and strands the tail on the
	// last of them, so flatten first, then fit what the tail leaves.
	var errs []string
	for _, e := range []error{m.err, m.snapErr} {
		if e != nil {
			errs = append(errs, "error: "+flattenLines(e.Error()))
		}
	}
	if n := len(errs); n > 0 && m.width > 0 {
		budget := m.width - runewidth.StringWidth(strings.Join(tail, footerSep)) - n*runewidth.StringWidth(footerSep)
		for i, e := range errs {
			errs[i] = Truncate(e, max(footerErrMinW, budget/n))
		}
	}

	// Styled only now: pad() and Truncate count display width, so the fitting
	// above had to run on raw text.
	parts := make([]string, 0, len(errs)+len(tail))
	for _, e := range errs {
		parts = append(parts, styErr.Render(e))
	}
	for _, t := range tail {
		parts = append(parts, styFaint.Render(t))
	}
	return m.hRule() + strings.Join(parts, styFaint.Render(footerSep)) + "\n"
}

// flattenLines collapses a multi-line message onto one line. Used where a
// value has to occupy exactly one row of the frame.
func flattenLines(s string) string {
	return strings.ReplaceAll(strings.TrimSpace(s), "\n", "; ")
}

func (m Model) helpView() string {
	rows := [][2]string{
		{"1 / 2 / 3 / tab", "switch between Trains, Cars and Conductor"},
		{"j k ↑ ↓", "move"},
		{"g G", "jump to top / bottom"},
		{"enter", "open detail; wide terminals already show it beside the list"},
		{"s", "open the selected train's session in the Conductor"},
		{"/", "filter cars, keeping ancestors dimmed (esc clears)"},
		{"o", "cycle car sort: priority, status, updated, id"},
		{"r", "refresh now"},
		{"?", "toggle this help"},
		{"q", "quit"},
		{"", ""},
		{"3", "open the Conductor tab (orchestrator, then every train, down the rail)"},
		{"j k ↑ ↓", "move the rail selection when the pane is not focused"},
		{"enter", "give the selected pane focus"},
		{m.releaseKey, "take focus back from the selected pane"},
		{"r", "restart the selected pane, resuming its session"},
		{"R", "restart the selected pane with a fresh session (not an attached crew)"},
		{"s", "start the selected crew, or focus one already running"},
		{"x", "stop the selected crew (kills only the child yard started)"},
		{"pgup pgdn g G", "scroll the pane's history when it is not focused"},
	}
	var b strings.Builder
	b.WriteString(styTitle.Render("  keys") + "\n\n")
	for _, r := range rows {
		b.WriteString(fmt.Sprintf("  %s  %s\n", styAccent.Render(pad(r[0], 14)), styMuted.Render(r[1])))
	}
	b.WriteString("\n" + styFaint.Render("  yard only reads. Tagging and dispatch go through the orchestrator agent.") + "\n")
	return b.String()
}
