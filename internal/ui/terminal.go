package ui

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/zachdrever/yard/internal/term"
	"github.com/zachdrever/yard/internal/yard"
)

// DefaultReleaseKey takes focus back from the embedded child. While the
// Terminal tab has focus every other key goes to the child — including 1/2/3
// and tab — so there has to be one chord yard keeps for itself.
//
// ctrl+x is the only left-hand chord that neither Claude Code nor zsh binds
// directly, so nothing in the default child is shadowed. The one cost is that
// zsh uses ctrl+x as an emacs prefix, so a shell in the pane loses chords like
// ^X^E; --release-key changes it.
const DefaultReleaseKey = "ctrl+x"

// orchestratorPane keys the pane hosting the configured orchestrator command.
// Every other pane is keyed by its train's Lane.Branch, which is stable across
// session restarts and never empty — a detached worktree is given a synthetic
// branch name by the data layer — so the empty string cannot collide with a
// train.
const orchestratorPane = ""

// pane is one child the Conductor hosts, with the spec it was started from and
// whatever went wrong starting it. Panes are kept in a keyed collection rather
// than as a single set of Model fields so a train's session can be opened
// without evicting the orchestrator's own child.
type pane struct {
	term *term.Terminal
	cur  termSpec
	err  error

	// scroll is how many lines back in the child's history this pane is
	// showing; 0 is the live screen. Per-pane rather than per-Model so moving
	// along the rail does not lose where the reader was in another train's
	// output.
	scroll int
	// sbLen is the history length the last output message observed. It is
	// what scroll is clamped against, and what keeps a scrolled-back viewport
	// anchored to its lines as new ones arrive.
	sbLen int
}

// snapLive returns a pane to the live screen. A keypress that reaches the
// child, or the child regaining focus at all, means the reader is back to
// watching it live.
func (p *pane) snapLive() { p.scroll = 0 }

// scrollTo moves the pane's viewport to an absolute offset into history,
// clamped to what that history actually holds.
func (p *pane) scrollTo(off int) {
	if off < 0 {
		off = 0
	}
	if off > p.sbLen {
		off = p.sbLen
	}
	p.scroll = off
}

// scrollBy moves the pane's viewport delta lines further back into history;
// negative moves forward, toward live.
func (p *pane) scrollBy(delta int) { p.scrollTo(p.scroll + delta) }

// follow keeps a scrolled-back viewport on the lines it is showing as new
// output arrives, rather than letting the content slide up under the reader.
// A pane at the live screen stays there — following the child is what live
// means.
//
// Once the history is at its bound the oldest line is evicted for every new
// one, so sbLen stops growing and the view does drift; there is nothing left
// to anchor against.
func (p *pane) follow(sbLen int) {
	if grown := sbLen - p.sbLen; grown > 0 && p.scroll > 0 {
		p.scroll += grown
	}
	p.sbLen = sbLen
	p.scrollTo(p.scroll)
}

// The key on both messages says which pane the child belongs to; the terminal
// says which child, so a message from a pane's previous child cannot be
// mistaken for one from its current one. A retired terminal cannot be
// garbage-collected and have its address reused while a message naming it is
// still in flight, because the waitForTerm closure below holds its own
// reference to it — so comparing pointers is sound.
type termOutputMsg struct {
	key string
	t   *term.Terminal
}

type termExitedMsg struct {
	key string
	t   *term.Terminal
	err error
}

// waitForTerm blocks until the child redraws or exits. Re-armed after each
// output message so the pane keeps following the child.
func waitForTerm(key string, t *term.Terminal) tea.Cmd {
	return func() tea.Msg {
		select {
		case <-t.Dirty():
			return termOutputMsg{key: key, t: t}
		case <-t.Done():
			_, err := t.Exited()
			return termExitedMsg{key: key, t: t, err: err}
		}
	}
}

// paneFor is the pane under key, or nil if nothing has ever been hosted there.
func (m Model) paneFor(key string) *pane { return m.panes[key] }

// curPane is the pane the Conductor is currently showing.
func (m Model) curPane() *pane { return m.panes[m.paneCur] }

// ensurePane returns the pane under key, creating it on first use. The map is
// built lazily so a zero Model stays usable.
func (m *Model) ensurePane(key string) *pane {
	if m.panes == nil {
		m.panes = make(map[string]*pane)
	}
	p, ok := m.panes[key]
	if !ok {
		p = &pane{}
		m.panes[key] = p
	}
	return p
}

// termSpec is one child the Conductor pane hosts: the argv to run and the
// directory to run it in. Passing it as a value, rather than reading fixed
// Model fields, is what lets the pane host something other than the
// configured orchestrator command — a train's own Claude session, say.
type termSpec struct {
	argv []string
	dir  string

	// fresh drops the conversation-resuming flags from argv at exec time.
	// It is a flag rather than a pre-stripped argv so that termCur keeps the
	// resumable form and a later restart with r can put it back.
	fresh bool

	// attached marks a child that joins an ALREADY-RUNNING session rather than
	// starting one of its own — `claude attach <jobId>`, where the job is the
	// session. Such a spec has no fresh variant: stripping flags cannot produce
	// one, and creating one would mean yard spawning a crew, which the
	// no-mutation invariant forbids. R reads this and declines instead of
	// silently repeating what r does.
	attached bool
}

// startChild hosts one child in the pane under key. A pane hosts a single
// child at a time; callers replacing a running one call stopPane first.
//
// Focus is deliberately not a side effect here: the rail spawns viewers
// lazily as the selection moves over them, and a spawn that took focus would
// send the next j or k into the child instead of moving the rail. Callers that
// do mean to hand the keyboard over use startChildFocused.
func (m *Model) startChild(key string, spec termSpec) tea.Cmd {
	if len(spec.argv) == 0 {
		return nil
	}
	// The floors in termSize() mean an unsized window yields a 1x1 pane rather
	// than a non-positive one, so the window size has to be checked at its
	// source: spawning into 1x1 would hand the child a size that never existed.
	if m.width <= 0 || m.height <= 0 {
		return nil // window size not known yet; retry on the next entry
	}
	w, h := m.termSize()
	p := m.ensurePane(key)
	p.cur = spec

	// A child inherits cmd.Dir, and exec's failure for a missing directory
	// blames the binary rather than the directory — so check it here instead
	// of handing the user a message that sends them after the wrong thing.
	if spec.dir != "" {
		info, err := os.Stat(spec.dir)
		if err != nil {
			p.err = fmt.Errorf("worktree %s: %w", spec.dir, err)
			return nil
		}
		if !info.IsDir() {
			p.err = fmt.Errorf("worktree %s: not a directory", spec.dir)
			return nil
		}
	}

	// p.cur above keeps the resumable form; only the exec'd argv is
	// stripped, so a later restart with r can put the resume flags back.
	argv := spec.argv
	if spec.fresh {
		argv = freshCommand(argv)
	}
	if len(argv) == 0 {
		return nil // freshCommand stripped it to nothing
	}

	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = spec.dir

	t, err := term.New(cmd, w, h)
	if err != nil {
		p.err = err
		return nil
	}
	p.term = t
	p.err = nil
	return waitForTerm(key, t)
}

// startChildFocused hosts a child the way startChild does and gives its pane
// the keyboard, but only if the child actually started — a failed spawn leaves
// focus with yard so the reason stays reachable. This is the entry every
// deliberate "open this child" gesture uses: tab entry, s, r and R.
func (m *Model) startChildFocused(key string, spec termSpec) tea.Cmd {
	cmd := m.startChild(key, spec)
	if p := m.paneFor(key); p != nil && p.term != nil {
		m.termFocus = true
		p.snapLive()
	}
	return cmd
}

// startTerm launches the selected pane's child sized to the current body area.
// It is called lazily on first entry to the tab, so yard never spawns a process
// for a tab the user does not open.
//
// fresh drops the conversation-resuming flags, so the child starts with a
// clean slate rather than picking the previous session back up.
func (m *Model) startTerm(fresh bool) tea.Cmd {
	if p := m.curPane(); p != nil && p.term != nil {
		return nil
	}
	spec, why := m.currentSpec()
	if why != "" {
		return nil // degraded; termView renders the reason itself
	}
	// An attached child joins a running session; there is no fresh form of
	// it to strip flags down to. Enforced here as well as at the R key so
	// the property holds for every caller, not just the one that asks.
	spec.fresh = fresh && !spec.attached
	return m.startChildFocused(m.paneCur, spec)
}

// currentSpec is the child the selected pane is hosting, in its resumable
// form, with the reason there is nothing to host. r restarts that child
// resuming, and R restarts it with the resuming flags stripped; on a train's
// pane those two act on that train's session rather than on the configured
// command.
//
// Before anything has been hosted the spec is resolved from the pane's key,
// not from a single fallback: the configured orchestrator command belongs to
// the orchestrator's own pane, and a train re-resolves through sessionSpecFor
// so r on a degraded train degrades the way the rail does instead of launching
// the orchestrator's command under the train's branch.
func (m Model) currentSpec() (termSpec, string) {
	if p := m.curPane(); p != nil && len(p.cur.argv) > 0 {
		return p.cur, ""
	}
	if m.paneCur == orchestratorPane {
		return termSpec{argv: m.termCmd, dir: m.dir}, ""
	}
	return m.sessionSpecFor(m.laneByBranch(m.paneCur))
}

// selectedLane is the train under the cursor, or nil if there is none.
//
// The train is resolved from the cursor against the lane ROWS, which are the
// cursor's own index space, never from rendered text. Rows carry railyard
// group headers and orphan pseudo-lanes as well as trains, and neither of
// those has a session to open.
func (m Model) selectedLane() *yard.Lane {
	rows := m.laneRows()
	if m.laneCur < 0 || m.laneCur >= len(rows) {
		return nil
	}
	r := rows[m.laneCur]
	if r.header || r.lane < 0 {
		return nil
	}
	return &m.repos[r.repo].Lanes[r.lane]
}

// sessionSpecFor resolves the child that would open l's Claude session, or
// the reason there is nothing to open. It is the one path every rail entry
// degrades through — the Trains tab's cursor and the rail's own cursor both
// resolve a lane and hand it here, so a train fails the same way no matter
// which list selected it.
//
// The child differs by session kind: an interactive session is opened as a
// second client on its transcript with `claude --resume <sessionId>`, while a
// background session (Kind == "bg") refuses that outright and is opened with
// `claude attach <jobId>`, the CLI's own supported path for a bg job. An
// absent or empty Kind — an older registry entry, or one yard has not caught
// up on — takes the interactive path, which is the safe default.
func (m Model) sessionSpecFor(l *yard.Lane) (termSpec, string) {
	if l == nil {
		return termSpec{}, "no train selected"
	}

	s := l.Primary()
	if s == nil {
		return termSpec{}, "no session on " + l.Branch
	}
	if !s.Live() {
		return termSpec{}, "the session on " + l.Branch + " is no longer running"
	}
	// Liveness is universal so it stays above this fork, but each arm below
	// must guard exactly the id IT uses: "no session id to resume" names the
	// resume argv specifically, and would be a category error applied to the
	// attach path, which never touches SessionID. A session with no id at all
	// can still reach a lane, because the lane join attaches sessions by cwd
	// path segments, not by session id.
	//
	// No filesystem check is made here for whether the job the attach argv
	// names still exists. sessionSpecFor runs on every train on every
	// refresh (refreshRailState) and again on the draw path whenever the
	// selected pane has no live child — and a draw happens on every byte any
	// hosted child emits — so this has to stay pure. It would also be a
	// TOCTOU with no payoff: `claude attach` reports its own failure into the
	// pane, which the pane already surfaces.
	if s.Kind == "bg" {
		if s.JobID == "" {
			return termSpec{}, "no job id to attach to on " + l.Branch
		}
		return termSpec{argv: []string{"claude", "attach", s.JobID}, dir: l.Worktree.Path, attached: true}, ""
	}
	if s.SessionID == "" {
		return termSpec{}, "no session id to resume on " + l.Branch
	}
	return termSpec{argv: []string{"claude", "--resume", s.SessionID}, dir: l.Worktree.Path}, ""
}

// sessionSpec resolves the child that would open the train under the Trains
// tab's own cursor. See selectedLane for why that cursor is resolved from the
// lane slice rather than from rendered rows.
func (m Model) sessionSpec() (termSpec, string) {
	return m.sessionSpecFor(m.selectedLane())
}

// openSession shows the selected train's session in the Conductor. It is a
// second client on that session's transcript, not the process itself: a
// session running in another terminal owns its own pty, and yard cannot
// attach to it.
//
// The train gets its own pane, so opening one neither kills the orchestrator's
// child nor a previously opened train's. A pane already hosting a live child
// is selected rather than restarted — the transcript stays where the user left
// it.
//
// A missing worktree is not checked here — startChild's own directory guard
// catches it and surfaces the existing "could not start … : …" line, so
// there is exactly one place that failure is handled, for every child any
// pane ever hosts.
func (m Model) openSession() (tea.Model, tea.Cmd) {
	spec, why := m.sessionSpec()
	if why != "" {
		m.notice = why
		return m, nil
	}
	// A reason-free sessionSpec guarantees there is a selected train.
	key := m.selectedLane().Branch

	// Bring the rail's own cursor in sync, so the row it highlights and the
	// pane it just opened agree.
	m.railCur = m.railIndexAtLaneCur()
	m.paneCur = key
	m.tab, m.detail = tabTerm, false

	if p := m.paneFor(key); p != nil && p.term != nil {
		m.termFocus = true
		p.snapLive()
		return m, nil
	}
	return m, m.startChildFocused(key, spec)
}

// freshCommand strips the flags that make a child resume a previous
// conversation, turning the configured command into a clean-slate one.
//
// The value-taking forms are handled by dropping a following token that does
// not itself look like a flag, which is the usual shape (`--resume <id>`). A
// bare `--resume` with no id is left with nothing extra removed, which is
// correct: it means "open the picker", and there is nothing to strip.
func freshCommand(argv []string) []string {
	out := make([]string, 0, len(argv))
	skipNext := false

	for i, a := range argv {
		if skipNext {
			skipNext = false
			continue
		}
		switch {
		case a == "-c" || a == "--continue" || a == "--fork-session":
			continue
		case strings.HasPrefix(a, "--continue="):
			continue
		case strings.HasPrefix(a, "--resume="):
			continue
		case a == "-r" || a == "--resume":
			// Drop an accompanying session id, but never the next flag.
			if i+1 < len(argv) && !strings.HasPrefix(argv[i+1], "-") {
				skipNext = true
			}
			continue
		}
		out = append(out, a)
	}
	return out
}

// termSize is the area a hosted child renders into. Both returns are the
// INTERIOR of the pane's own box — the size the pty is given — so the border
// the pane is framed in is already paid for here rather than by each caller.
// The rail only ever renders on the Conductor tab, but this runs for every
// resize regardless of which tab is open — a pane can be resized while the
// user is looking at another one — so the pty size always matches the
// rendered pane the moment the Conductor is opened, rather than reflowing on
// first entry.
func (m Model) termSize() (int, int) {
	// Seven rows the pane cannot have: the 4 of chrome around the body
	// (header, the rule under it, and termFooter's two), paneRowChrome for the
	// box's own top and bottom edge, and one more because View()'s frame ends
	// in a newline — a frame that filled the window exactly would scroll the
	// header off the top, which is how the Conductor came to be the one tab
	// whose tab strip vanished the moment you opened it. Every other tab
	// already renders one row short of the window for the same reason.
	//
	// Nothing further is held back for an exited pane's notice. Reserving a
	// row here would cost every live session one, permanently, to leave room
	// for a line that only appears once its child is dead; termView spends a
	// row of the dead child's own frozen screen instead. See noticeAfter.
	//
	// Shrinking the pty rather than letting box() clip is the same call
	// paneRows makes for the lists: a clip would cut content the child still
	// believes is on screen, and a child sized to more rows than it is drawn
	// in puts its own cursor somewhere the frame cannot show.
	h := m.height - 4 - paneRowChrome - 1
	if h < 1 {
		h = 1
	}
	// paneChrome is both boxes' left and right edges plus the gap between
	// them, spent once for the pair; railWidth is the rail's own content. What
	// is left over is this pane's.
	w := m.width - paneChrome - railWidth
	if w < 1 {
		w = 1
	}
	return w, h
}

// termTopChrome is how many rows of chrome View() draws above conductorView:
// the tab strip's own header() line, then the rule hRule() draws under it. It
// is spelled out here, next to termSize, rather than re-derived from m.height,
// because unlike termSize's own arithmetic it names a boundary — where the
// Conductor's body begins — not a size. The pane's box then opens on the first
// row of that body, which is why paneCoords counts one further still.
const termTopChrome = 2

// paneCoords translates a mouse event's window-relative coordinates (as
// Bubble Tea reports them, (0,0) at the terminal's own top-left) into cell
// coordinates inside the hosted child's pane, or reports that the event
// landed outside it.
//
// The pane is boxed, so its content is inset one cell from the box on every
// side: it occupies rows termTopChrome+1..termTopChrome+1+h and columns
// 1..1+w, where w and h are termSize()'s own numbers — the box INTERIOR a
// live child was actually sized to, and the same pair conductorView hands
// boxPanes. Window column 0 is the box's own left edge, not content, which is
// where the -1 comes from; conductorView lays the pane as boxPanes' LEFT
// block and the rail as its right ("rail on the right — the side the user
// asked for", conductorView's own doc comment), so there is no rail width to
// subtract on this side — termSize has already bounded the pane's right edge
// by leaving room for it. A coordinate the pane's bounds do not cover — on
// the box's own border, on the rail, in the header, or in the footer — is
// reported as out of bounds rather than clamped, so a click there is simply
// dropped instead of landing on some cell it was never over.
func (m Model) paneCoords(x, y int) (px, py int, ok bool) {
	w, h := m.termSize()
	py = y - termTopChrome - 1 // the box's top edge
	px = x - 1                 // the box's left edge
	if px < 0 || px >= w || py < 0 || py >= h {
		return 0, 0, false
	}
	return px, py, true
}

// pageLines is how far pgup and pgdn move: a screenful less one line, so a
// page keeps one line of context rather than jumping blind.
func (m Model) pageLines() int {
	_, h := m.termSize()
	return max(1, h-1)
}

// scrollPane moves the selected pane's viewport delta lines back into history
// (negative moves forward, toward live). Scrolling is a yard gesture: the key
// handler reaches it only while the pane does not have focus, because a
// focused child owns every key, including its own scrollback if it runs one.
func (m Model) scrollPane(delta int) {
	if p := m.curPane(); p != nil {
		// The cap is read here, at the moment a key asks for it, rather than
		// kept fresh on every output message — that would mean taking
		// Terminal.mu on the Update goroutine for panes nobody is scrolling.
		// A quiet background pane that termOutputMsg never follows would
		// otherwise be stuck with a stale (often zero) cap the first time
		// the rail selects it; refreshing here closes that hole.
		if p.term != nil {
			p.sbLen = p.term.ScrollbackLen()
		}
		p.scrollBy(delta)
	}
}

// scrollPaneTo moves the selected pane's viewport to an absolute offset,
// clamped by the pane. 1<<30 is "the oldest line there is", matching set()'s
// own idiom for jumping to the end of a list.
func (m Model) scrollPaneTo(off int) {
	if p := m.curPane(); p != nil {
		// See scrollPane: refresh the cap here rather than speculatively.
		if p.term != nil {
			p.sbLen = p.term.ScrollbackLen()
		}
		p.scrollTo(off)
	}
}

// stopPane kills one pane's child and clears it. The pane itself is kept: its
// spec is what r restarts, and an exited child still has its notice to render.
func (m *Model) stopPane(key string) {
	p := m.paneFor(key)
	if p == nil {
		return
	}
	if p.term != nil {
		_ = p.term.Close()
		p.term = nil
	}
	p.err = nil
	// The child's history goes with the child; a restarted pane starts live.
	p.scroll = 0
	p.sbLen = 0
	if key == m.paneCur {
		m.termFocus = false
	}
}

// reapPanes stops and drops every pane whose train has left the rail. Panes
// are deliberately kept alive while the user looks away, so a lane that
// disappears from a refresh — merged, or its worktree removed — would
// otherwise leave a viewer child and its pty running with no rail entry left
// to reach them, until yard quits. The orchestrator's pane is not a train and
// is never reaped.
func (m *Model) reapPanes() {
	for key := range m.panes {
		if key == orchestratorPane || m.railIndexOf(key) >= 0 {
			continue
		}
		m.stopPane(key)
		delete(m.panes, key)
	}
}

// stopPanes kills every hosted child. Panes are kept alive when the user looks
// away from them, so quitting is the one moment they all have to be reaped.
func (m *Model) stopPanes() {
	for key := range m.panes {
		m.stopPane(key)
	}
	m.termFocus = false
}

func (m Model) termView() string {
	p := m.curPane()
	if p != nil && p.err != nil {
		return "\n" + styErr.Render("  could not start "+strings.Join(m.startedCommand(), " ")+": "+p.err.Error()) +
			"\n\n" + styFaint.Render("  press r to retry") + "\n"
	}
	if p == nil || p.term == nil {
		// Nothing has ever been hosted here. On a train's pane that can mean
		// the rail chose not to spawn it — degraded, per sessionSpecFor — so
		// that reason renders where the terminal frame would be, rather than
		// a "starting…" line that would never resolve. Recomputed on every
		// draw, never cached, so re-selecting the train after its session
		// comes back retries cleanly.
		if why := m.curPaneNotice(); why != "" {
			return "\n" + styMuted.Render("  "+why) + "\n"
		}
		return "\n" + styMuted.Render("  starting "+strings.Join(m.startedCommand(), " ")+"…") + "\n"
	}

	// The emulator renders a full screen of its own; hand it through
	// untouched so the child's styling survives.
	screen := p.term.RenderFrom(p.scroll)
	if exited, _ := p.term.Exited(); exited {
		_, h := m.termSize()
		return noticeAfter(screen, styFaint.Render("  [exited — press r to restart]"), h)
	}
	// The cursor overlay only means anything at live position — scrolled back,
	// the cell it would mark is no longer even on screen.
	if m.termFocus && p.scroll == 0 {
		x, y := p.term.CursorPosition()
		screen = drawCursor(screen, x, y)
	}
	return screen
}

// noticeAfter writes a one-line notice below a hosted child's screen and keeps
// the pair within h rows — the interior the pane's box will be drawn to.
//
// The screen is already exactly h rows, being what the pty was sized to, so
// the notice has to be paid for out of it rather than added to it. Growing the
// box instead would push the whole frame one row taller than the window and
// scroll the tab strip off the top; that was the state this replaced.
//
// A trailing blank row is spent first. A child that exited part-way down its
// screen has left rows below the cursor that say nothing, and giving one of
// them up costs the reader no output at all. Only when every row carries
// something does this scroll instead, dropping from the top — which is what
// the child's own terminal would have done to make room for one more line, and
// costs the oldest row rather than the most recent.
func noticeAfter(screen, notice string, h int) string {
	lines := splitBlock(screen)
	for len(lines) >= h && len(lines) > 0 && strings.TrimSpace(ansi.Strip(lines[len(lines)-1])) == "" {
		lines = lines[:len(lines)-1]
	}
	if n := len(lines) + 1 - h; n > 0 {
		lines = lines[min(n, len(lines)):]
	}
	return strings.Join(append(lines, notice), "\n")
}

// drawCursor paints a block cursor into the rendered frame.
//
// Bubble Tea v1 exposes only ShowCursor/HideCursor — there is no way to place
// the real cursor at an arbitrary cell — so the child's cursor would otherwise
// be invisible and its input line impossible to navigate. Reverse-video on the
// cell under the cursor is the standard substitute.
func drawCursor(screen string, cx, cy int) string {
	if cx < 0 || cy < 0 {
		return screen
	}
	lines := strings.Split(screen, "\n")
	if cy >= len(lines) {
		return screen
	}

	line := lines[cy]
	width := ansi.StringWidth(line)

	var left, cell, right string
	if cx >= width {
		// The cursor sits past the last written cell, which is the normal case
		// at the end of an input line. Pad out to it.
		left = line + strings.Repeat(" ", cx-width)
		cell = " "
	} else {
		left = ansi.Cut(line, 0, cx)
		cell = ansi.Cut(line, cx, cx+1)
		right = ansi.Cut(line, cx+1, width)
		if ansi.StringWidth(cell) == 0 {
			cell = " "
		}
	}

	lines[cy] = left + "\x1b[7m" + cell + "\x1b[27m" + right
	return strings.Join(lines, "\n")
}

// laneByBranch finds the train keyed by branch, or nil. Panes are keyed by
// branch but lanes are only ever reached by index elsewhere in this file —
// this is the one place a pane key is resolved back to its lane. It searches
// the rail's own train list, so the answer comes back in the same order the
// rail renders.
func (m Model) laneByBranch(branch string) *yard.Lane {
	for _, l := range m.railLanes() {
		if l.Branch == branch {
			return l
		}
	}
	return nil
}

// curPaneNotice is the reason the selected pane has nothing hosted, if it is
// a train's pane the rail declined to spawn — empty for the orchestrator's
// own pane, and empty for a train whose session resolves fine (that pane is
// simply still starting).
//
// The crew case sits ahead of the railWhy lookup, not after it: railWhy is
// keyed by Lane.Branch, and a crew's pane key is never a branch, so falling
// through to that lookup for a crew would always miss and land on "no train
// selected" — a wrong and confusing message for a pane that is not a train at
// all and was never declined by the rail. The key hint is given inline here,
// rather than as a second line the way the error branch in termView adds
// "press r to retry" below it: this branch renders as termView's single
// muted-line case, with no room budgeted for a line of its own.
//
// Read from the per-refresh rail state rather than resolved here: this runs on
// every draw, and every draw runs again on every byte a hosted child emits.
func (m Model) curPaneNotice() string {
	if m.paneCur == orchestratorPane {
		return ""
	}
	if c, ok := crewForKey(m.paneCur); ok {
		return c.label + " is not running · press s to start"
	}
	if why, ok := m.railWhy[m.paneCur]; ok {
		return why
	}
	return "no train selected"
}

// startedCommand is the argv actually used for the selected pane's running
// (or attempted) child, which differs from the configured one after a fresh
// restart, and on a train's own pane.
func (m Model) startedCommand() []string {
	spec, _ := m.currentSpec()
	if spec.fresh {
		return freshCommand(spec.argv)
	}
	return spec.argv
}

// noticeHint composes "<notice> · <tail>" for the width available, giving the
// tail's columns priority over the notice's. Truncate cuts from the right,
// and the tail — the fixed key(s) that lead back to a live, controllable
// pane — always sits on the right of the notice, so truncating the composed
// string whole (the bug this fixes) drops the tail first on overflow: the
// exact opposite of what both call sites' comments promise. Reserving the
// tail's width up front and truncating only the notice into what remains
// keeps that promise; the notice is the part that can afford an ellipsis.
// When there is not even room for the tail alone, the notice is dropped
// entirely and the tail itself is what gets truncated — the way back is
// worth more than the reason.
func (m Model) noticeHint(tail string) string {
	if m.width <= 0 {
		return m.notice + footerSep + tail
	}
	budget := m.width - runewidth.StringWidth(footerSep) - runewidth.StringWidth(tail)
	if budget <= 0 {
		return Truncate(tail, m.width)
	}
	return Truncate(m.notice, budget) + footerSep + tail
}

// termFooter replaces the normal footer while the Terminal tab is open, since
// the usual "? help · q quit" keys are being forwarded to the child.
func (m Model) termFooter() string {
	if p := m.curPane(); m.termFocus && p != nil && p.term != nil {
		return "\n" + styFaint.Render(fmt.Sprintf("keys go to the child · %s to release", m.releaseKey)) + "\n"
	}
	if p := m.curPane(); p != nil && p.scroll > 0 {
		unit := "lines"
		if p.scroll == 1 {
			unit = "line"
		}
		// The indicator must not crowd out the way back — q and enter are
		// exactly what a reader scrolled back into history reaches for.
		hint := fmt.Sprintf("scrolled back %d %s · pgup/pgdn · g oldest · G live · enter focus · q quit", p.scroll, unit)
		if m.notice != "" {
			// A notice competing with the full indicator for space can push
			// "G live" off the edge of a narrow terminal — the one way back
			// to a live pane. Drop the indicator down to that bare minimum
			// while the notice is showing; it returns on the very next
			// keypress, which clears the notice.
			hint = m.noticeHint("G live · q quit")
		}
		return "\n" + styFaint.Render(hint) + "\n"
	}
	// Read the attached flag as a plain field, never through currentSpec or
	// sessionSpecFor: this runs on every draw, and every draw runs again on
	// every byte a hosted child emits, so a liveness syscall here would be a
	// regression. See railWhy's doc comment for why the render path only
	// ever reads state resolved elsewhere.
	restart := "r restart · R fresh"
	if p := m.curPane(); p != nil && p.cur.attached {
		restart = "r reattach"
	}
	hint := "j/k select · enter focus · pgup/pgdn scroll · " + restart + " · 1 trains · 2 cars · q quit"
	if m.notice != "" {
		// As above: prepending to the full hint can push the remedy — the
		// restart/reattach key — off the edge of a narrow terminal, which is
		// exactly backwards when the notice itself is reporting that R
		// declined. Show only the notice and the minimal way forward.
		hint = m.noticeHint(restart + footerSep + "q quit")
	}
	return "\n" + styFaint.Render(hint) + "\n"
}
