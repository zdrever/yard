package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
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

func (t tab) String() string {
	switch t {
	case tabBeads:
		return "Beads"
	case tabTerm:
		return "Terminal"
	default:
		return "Lanes"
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

	tab      tab
	laneCur  int
	beadCur  int
	showHelp bool
	detail   bool

	filter    textinput.Model
	filtering bool

	// The embedded terminal is created lazily on first entry to its tab.
	// termFocus decides whether keys go to the child or to yard.
	term       *term.Terminal
	termCmd    []string
	termFocus  bool
	termErr    error
	termFresh  bool
	releaseKey string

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
}

func New(cfg Config) Model {
	ti := textinput.New()
	ti.Prompt = "/"
	ti.Placeholder = "filter beads"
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
		termCmd:      cfg.TermCommand,
		releaseKey:   releaseKey,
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
		m.width, m.height = msg.Width, msg.Height
		if m.term != nil {
			w, h := m.termSize()
			m.term.Resize(w, h)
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
		return m, nil

	case termOutputMsg:
		// A retired terminal's waiter delivering its last output must not
		// re-arm — that is how duplicate waiters accumulate across restarts.
		// msg.t is never nil (waitForTerm never builds one that way), so once
		// it matches m.term, m.term is provably non-nil too.
		if msg.t != m.term {
			return m, nil
		}
		// Re-arm so the pane keeps following the child.
		return m, waitForTerm(m.term)

	case termExitedMsg:
		// A retired terminal's own exit must not land on whatever replaced
		// it. msg.t is never nil here, so this also correctly rejects a
		// stale message once m.term has been cleared to nil.
		if msg.t != m.term {
			return m, nil
		}
		m.termErr = msg.err
		m.termFocus = false
		return m, nil

	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	// A focused terminal takes every key except the release chord, otherwise
	// the child could never receive q, tab, or a digit.
	if m.tab == tabTerm && m.termFocus && m.term != nil {
		if msg.String() == m.releaseKey {
			m.termFocus = false
			return m, nil
		}
		if b := term.Encode(msg); b != nil {
			_ = m.term.Send(b)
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
			m.beadCur = 0
			return m, nil
		case "enter":
			m.filtering = false
			m.filter.Blur()
			return m, nil
		}
		var cmd tea.Cmd
		m.filter, cmd = m.filter.Update(msg)
		m.beadCur = 0
		return m, cmd
	}

	switch msg.String() {
	case "q", "ctrl+c":
		return m, tea.Quit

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

	case "r":
		// On the Terminal tab r restarts the child, resuming whatever the
		// configured command resumes; elsewhere it refreshes the dashboard.
		if m.tab == tabTerm {
			m.stopTerm()
			m.termErr = nil
			return m, m.startTerm(false)
		}
		return m, tea.Batch(m.refresh(), m.reload())

	case "R":
		// A clean slate: the same command with its resume flags stripped. The
		// previous conversation is not destroyed, only left behind — it is
		// still reachable with claude --resume.
		if m.tab == tabTerm {
			m.stopTerm()
			m.termErr = nil
			return m, m.startTerm(true)
		}

	case "enter":
		if m.tab == tabTerm {
			if m.term != nil {
				m.termFocus = true
			}
			return m, nil
		}
		m.detail = !m.detail

	case "esc":
		m.detail = false

	case "up", "k":
		m.move(-1)
	case "down", "j":
		m.move(1)
	case "pgup":
		m.move(-10)
	case "pgdown":
		m.move(10)
	case "g", "home":
		m.set(0)
	case "G", "end":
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

func (m *Model) clampCursors() {
	clamp := func(v, n int) int {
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
	if len(m.repos) == 0 {
		m.laneCur, m.beadCur = 0, 0
		return
	}
	// A refresh can shrink the table under the cursor, or slide a header row
	// beneath it, so clamping has to go through the same skip logic as a key.
	m.selectLane(m.laneCur, 1)
	m.beadCur = clamp(m.beadCur, len(m.visibleBeads()))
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
	var rows []beadRow
	for _, y := range m.repos {
		repo := filepath.Base(y.Root)
		for _, l := range y.Lanes {
			for _, b := range l.Beads {
				rows = append(rows, beadRow{Bead: b, Lane: l.Branch, Repo: repo})
			}
		}
		for _, b := range y.Untagged {
			rows = append(rows, beadRow{Bead: b, Repo: repo})
		}
	}

	q := strings.ToLower(strings.TrimSpace(m.filter.Value()))
	if q == "" {
		return rows
	}
	var out []beadRow
	for _, r := range rows {
		// The repo name is in the haystack because "everything in
		// conduit-tms" is the obvious query once the tab spans repos.
		hay := strings.ToLower(strings.Join([]string{
			r.ID, r.Title, r.Status, r.IssueType, r.Assignee, r.Lane, r.Repo,
		}, " "))
		if strings.Contains(hay, q) {
			out = append(out, r)
		}
	}
	return out
}

type beadRow struct {
	yard.Bead
	Lane string
	// Repo is the owning repository's short name — the full path is already
	// on the Lanes tab's group header, and a table column has no room for it.
	Repo string
}

// --- view ---

func (m Model) View() string {
	if m.repos == nil && m.err == nil {
		return "\n  loading…\n"
	}

	var b strings.Builder
	b.WriteString(m.header())
	b.WriteString("\n")

	if m.showHelp {
		b.WriteString(m.helpView())
		return b.String()
	}

	switch {
	case m.tab == tabTerm:
		b.WriteString(m.termView())
		b.WriteString(m.termFooter())
		return b.String()
	case m.detail:
		b.WriteString(m.detailView())
	case m.tab == tabLanes:
		b.WriteString(m.lanesView())
	default:
		b.WriteString(m.beadsView())
	}

	b.WriteString(m.footer())
	return b.String()
}

func (m Model) header() string {
	tabs := []string{}
	for _, t := range []tab{tabLanes, tabBeads, tabTerm} {
		label := t.String()
		if t == tabBeads && len(m.repos) > 0 {
			label = fmt.Sprintf("%s (%d)", label, len(m.visibleBeads()))
		}
		if t == tabLanes && len(m.repos) > 0 {
			label = fmt.Sprintf("%s (%d)", label, m.laneCount())
		}
		if t == m.tab {
			tabs = append(tabs, styTabActive.Render(label))
		} else {
			tabs = append(tabs, styTab.Render(label))
		}
	}

	// The startup repo names the yard; the rest are a count. Spelling every
	// root out would push the tab strip off a normal terminal, and the Lanes
	// tab's group headers already name them all.
	root := ""
	if len(m.repos) > 0 {
		root = shortenPath(m.repos[0].Root)
		if n := len(m.repos) - 1; n > 0 {
			root += fmt.Sprintf("  +%d %s", n, plural(n, "repo", "repos"))
		}
	}

	line := strings.Join(tabs, "") + "  " + styFaint.Render(root)
	if n := m.attentionCount(); n > 0 {
		line += "  " + statusStyle("attention").Render(fmt.Sprintf("● %d need you", n))
	}
	return line + "\n"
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
	return "\n" + strings.Join(parts, styFaint.Render(footerSep)) + "\n"
}

// flattenLines collapses a multi-line message onto one line. Used where a
// value has to occupy exactly one row of the frame.
func flattenLines(s string) string {
	return strings.ReplaceAll(strings.TrimSpace(s), "\n", "; ")
}

func (m Model) helpView() string {
	rows := [][2]string{
		{"1 / 2 / 3 / tab", "switch between Lanes, Beads and Terminal"},
		{"j k ↑ ↓", "move"},
		{"g G", "jump to top / bottom"},
		{"enter", "toggle detail for the selected row"},
		{"/", "filter beads (esc clears)"},
		{"r", "refresh now"},
		{"?", "toggle this help"},
		{"q", "quit"},
		{"", ""},
		{"3", "open the Terminal tab (runs the orchestrator)"},
		{"enter", "give the terminal focus"},
		{m.releaseKey, "take focus back from the terminal"},
		{"r", "restart the terminal, resuming its session"},
		{"R", "restart the terminal with a fresh session"},
	}
	var b strings.Builder
	b.WriteString(styTitle.Render("  keys") + "\n\n")
	for _, r := range rows {
		b.WriteString(fmt.Sprintf("  %s  %s\n", styAccent.Render(pad(r[0], 14)), styMuted.Render(r[1])))
	}
	b.WriteString("\n" + styFaint.Render("  yard only reads. Tagging and dispatch go through the orchestrator agent.") + "\n")
	return b.String()
}
