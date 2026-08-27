package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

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
	dir      string
	interval time.Duration
	closed   bool

	y   *yard.Yard
	err error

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

func New(dir string, interval time.Duration, includeClosed bool, termCmd []string, releaseKey string) Model {
	ti := textinput.New()
	ti.Prompt = "/"
	ti.Placeholder = "filter beads"
	ti.CharLimit = 80

	if releaseKey == "" {
		releaseKey = DefaultReleaseKey
	}

	return Model{
		dir:        dir,
		interval:   interval,
		closed:     includeClosed,
		filter:     ti,
		termCmd:    termCmd,
		releaseKey: releaseKey,
	}
}

// --- messages ---

type refreshedMsg struct {
	y   *yard.Yard
	err error
}

type tickMsg time.Time

func (m Model) refresh() tea.Cmd {
	dir, closed := m.dir, m.closed
	return func() tea.Msg {
		y, err := yard.Build(dir, closed)
		return refreshedMsg{y: y, err: err}
	}
}

func (m Model) tick() tea.Cmd {
	return tea.Tick(m.interval, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(m.refresh(), m.tick())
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

	case refreshedMsg:
		// Keep the previous snapshot on error so a transient `bd` failure
		// blanks the error line rather than the whole dashboard.
		if msg.err != nil {
			m.err = msg.err
			return m, nil
		}
		m.err = nil
		m.y = msg.y
		m.lastRefresh = time.Now()
		m.clampCursors()
		return m, nil

	case termOutputMsg:
		// Re-arm so the pane keeps following the child.
		if m.term != nil {
			return m, waitForTerm(m.term)
		}
		return m, nil

	case termExitedMsg:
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
		return m, m.refresh()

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
		m.laneCur += delta
	case tabBeads:
		m.beadCur += delta
	}
	m.clampCursors()
}

func (m *Model) set(v int) {
	switch m.tab {
	case tabLanes:
		m.laneCur = v
	case tabBeads:
		m.beadCur = v
	}
	m.clampCursors()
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
	if m.y == nil {
		m.laneCur, m.beadCur = 0, 0
		return
	}
	m.laneCur = clamp(m.laneCur, len(m.y.Lanes))
	m.beadCur = clamp(m.beadCur, len(m.visibleBeads()))
}

// visibleBeads is every open bead in the repo — lane-tagged and untagged
// alike — narrowed by the filter box. The beads tab is a browser over the
// whole tracker, not just over what happens to be on a lane.
func (m Model) visibleBeads() []beadRow {
	if m.y == nil {
		return nil
	}
	var rows []beadRow
	for _, l := range m.y.Lanes {
		for _, b := range l.Beads {
			rows = append(rows, beadRow{Bead: b, Lane: l.Branch})
		}
	}
	for _, b := range m.y.Untagged {
		rows = append(rows, beadRow{Bead: b})
	}

	q := strings.ToLower(strings.TrimSpace(m.filter.Value()))
	if q == "" {
		return rows
	}
	var out []beadRow
	for _, r := range rows {
		hay := strings.ToLower(strings.Join([]string{
			r.ID, r.Title, r.Status, r.IssueType, r.Assignee, r.Lane,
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
}

// --- view ---

func (m Model) View() string {
	if m.y == nil && m.err == nil {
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
		if t == tabBeads && m.y != nil {
			label = fmt.Sprintf("%s (%d)", label, len(m.visibleBeads()))
		}
		if t == tabLanes && m.y != nil {
			label = fmt.Sprintf("%s (%d)", label, len(m.y.Lanes))
		}
		if t == m.tab {
			tabs = append(tabs, styTabActive.Render(label))
		} else {
			tabs = append(tabs, styTab.Render(label))
		}
	}

	root := ""
	if m.y != nil {
		root = shortenPath(m.y.Root)
	}

	line := strings.Join(tabs, "") + "  " + styFaint.Render(root)
	if n := m.attentionCount(); n > 0 {
		line += "  " + statusStyle("attention").Render(fmt.Sprintf("● %d need you", n))
	}
	return line + "\n"
}

func (m Model) attentionCount() int {
	if m.y == nil {
		return 0
	}
	n := 0
	for _, l := range m.y.Lanes {
		if l.NeedsAttention() {
			n++
		}
	}
	return n
}

func (m Model) footer() string {
	var parts []string
	if m.err != nil {
		parts = append(parts, styErr.Render("error: "+m.err.Error()))
	}
	if !m.lastRefresh.IsZero() {
		parts = append(parts, styFaint.Render("updated "+agoPhrase(time.Since(m.lastRefresh))))
	}
	parts = append(parts, styFaint.Render("? help · q quit"))
	return "\n" + strings.Join(parts, styFaint.Render(" · ")) + "\n"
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
