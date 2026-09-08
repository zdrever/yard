package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/zachdrever/yard/internal/yard"
)

// bodyHeight is how many rows a list may use, leaving room for the header,
// footer and a little slack. It never returns less than one row.
func (m Model) bodyHeight() int {
	h := m.height - 6
	if h < 1 {
		return 1
	}
	return h
}

// window returns the slice bounds that keep cur visible in a list of n rows,
// scrolling only once the cursor would leave the viewport.
func window(cur, n, height int) (int, int) {
	if n <= height {
		return 0, n
	}
	start := cur - height/2
	if start < 0 {
		start = 0
	}
	if start+height > n {
		start = n - height
	}
	return start, start + height
}

// Lane-table geometry. The TUI and --plain render the same table, so the
// column widths and the separator live here once: a caller adding a column
// changes this block, not four format strings scattered across two packages.
const (
	LaneStatusW  = 10
	LaneGitW     = 12
	LaneSessionW = 24
	// LanePlainBranchW is --plain's BRANCH width. The TUI sizes BRANCH to the
	// terminal; a pipe has no width to size against.
	LanePlainBranchW = 38
	// LaneGap separates every pair of columns.
	LaneGap = "  "

	laneCursorW    = 2  // the selection marker, glued to STATUS
	laneBranchMinW = 12 // BRANCH truncates rather than shrinking past this
	// laneBeadsMinW is enough for "3 P1:2". It is a preference BRANCH yields
	// width to, not a guaranteed floor — see the branchW/beadsW derivation
	// in lanesList for when it does and doesn't hold.
	laneBeadsMinW = 6
)

// beadRepoW is the Cars tab's REPO column, which only appears when more than
// one railyard is present. It lives here beside the lane-table widths for the
// same reason they do: a column's width belongs in one place, not buried in a
// format string. Wide enough for an ordinary repo directory name, and the
// cell truncates rather than shearing when one is longer.
const beadRepoW = 16

// laneFixedW is every lane-table column except BRANCH and CARS, plus the four
// separators between the five columns. Derived from the constants above rather
// than restated as a literal, so it cannot go stale: a new column adds its
// width and one more separator here and nowhere else.
const laneFixedW = laneCursorW + LaneStatusW + LaneGitW + LaneSessionW + 4*len(LaneGap)

// lanesView is the Trains tab: the list of lanes, with the selected train's
// status card in a right-hand pane whenever the terminal is wide enough.
// Selection follows the cursor, so there is nothing to open and nothing to
// dismiss — the same layout grammar the Cars tab uses.
func (m Model) lanesView() string {
	if m.repos == nil && m.err != nil {
		// The very first refresh failed before any snapshot ever existed.
		// laneRowCount() reads a nil m.repos exactly like a genuinely empty
		// repo, which would say "no worktrees" here while the footer says
		// "error: ..." — both signals in one frame, and the eye lands on the
		// body. Once a snapshot exists this is never reached again: the
		// refreshedMsg handler keeps m.repos on a later failure specifically
		// so a transient error only touches the footer.
		return styErr.Render("  could not load — see error below\n")
	}
	if m.laneRowCount() == 0 {
		return styMuted.Render("  no worktrees in this repository\n")
	}

	if !m.splitPanes() {
		return m.lanesList(m.width, false, m.bodyHeight()) + m.untaggedHint()
	}

	// The hint is rendered before the panes are sized so its rows can be
	// measured off the block itself rather than restated as a literal here:
	// it is two rows today and zero when there is no backlog to point at, and
	// a reservation counted by hand would be one edit away from disagreeing
	// with what actually gets drawn.
	hint := m.untaggedHint()
	leftW, rightW := paneWidths(m.width)
	listRows, innerH := m.paneRows(len(splitBlock(hint)))
	return boxPanes(
		m.lanesList(leftW, true, listRows),
		// The detail pane gets innerH, not the list's budget: the budget is
		// short by the column-header row the LIST writes inside the box, and
		// the card has no such header of its own. Handed the smaller number it
		// would fire "… N more" one row before the box was full, leaving the
		// bottom row of the pane visibly empty.
		m.lanePane(rightW, innerH),
		leftW, rightW, innerH,
		m.tab.String(), "Detail") + hint
}

// paneRows splits bodyHeight() into what a boxed pane may put inside its
// border. The two returns are the row budget the pane's own content windows
// against, and the interior height the box is drawn to.
//
// The budget has to shrink by the rows the box spends on its own edges.
// Letting box() absorb the overflow instead would clip silently, and worse
// than cosmetically: window() would go on scrolling the cursor to a row that
// box then cut off the bottom, so the selection would vanish while still being
// the selection.
//
// The interior keeps one row MORE than that budget, for the column header the
// lists write above their rows. It rides inside the box with the rows it
// labels, so it is interior content that the row budget does not count.
//
// extra is the rows the CALLER will spend around the box — a hint line under
// it, a filter line above it. Before the panes were boxed they needed no such
// declaration: the old layout was content-driven and normally rendered well
// short of its ceiling, so a line tacked on afterwards was absorbed by slack
// that happened to be there. A box pads to a fixed interior and has no slack
// left to give, so anything drawn outside it now has to be subtracted from
// its budget or the frame grows taller than the window — which scrolls the tab
// strip off the top, the failure termTopChrome's own comment describes.
//
// It is a parameter rather than each caller adjusting the result itself so
// that the box's row arithmetic stays in this one function; a caller only has
// to say how much room it needs, not re-derive how the budget is built.
func (m Model) paneRows(extra int) (budget, innerH int) {
	budget = max(1, m.bodyHeight()-paneRowChrome-extra)
	return budget, budget + 1
}

// lanePane resolves the selected train row and renders its detail. Both the
// split's right-hand pane and the full-width detail go through this one
// helper, so the two renderings cannot drift apart the moment either gains a
// field — which is the whole point of the card being one block.
func (m Model) lanePane(width, maxRows int) string {
	if m.repos == nil && m.err != nil {
		// Mirrors lanesView's own guard above. lanesView's split-pane call
		// never reaches this — it already returned "could not load" before
		// ever calling here — but detailView's full-width call goes straight
		// to lanePane with no guard of its own, and without this check a
		// failed first refresh reads as "nothing selected" instead.
		return styErr.Render("  could not load — see error below\n")
	}
	rows := m.laneRows()
	if m.laneCur < 0 || m.laneCur >= len(rows) {
		return styMuted.Render("  nothing selected\n")
	}
	r := rows[m.laneCur]
	// The cursor cannot land on a group header — move, set and clampCursors
	// all skip them — except when every row is a header, which is what a set
	// of empty railyards renders as.
	if r.header {
		return styMuted.Render("  nothing selected\n")
	}
	y := m.repos[r.repo]
	if r.orphan >= 0 {
		return orphanDetailView(y.Orphans[r.orphan])
	}
	return m.trainCard(y.Lanes[r.lane], y, width, maxRows)
}

// untaggedHint points at the backlog the Cars tab browses, totalled across
// every railyard. It sits outside lanesList so it stays below the whole
// layout rather than inside the left pane, and it is rendered in both modes:
// the split is about where the detail goes, not about hiding what the
// dashboard already told you.
func (m Model) untaggedHint() string {
	n := 0
	for _, y := range m.repos {
		n += len(y.Untagged)
	}
	if n > 0 {
		return "\n  " + styFaint.Render(fmt.Sprintf("%d untagged cars — press 2 to browse", n)) + "\n"
	}
	return ""
}

// lanesList renders the train rows into a given width, so it can serve as
// either the left pane or the entire tab. wide reports whether a status card
// sits beside this list — it is not a second width threshold, just the one
// splitPanes() decision, made once by the caller and passed in, so the layout
// depends on the pane it was handed rather than on the terminal it happens to
// be running in.
// maxRows is the number of train rows the list may show. It is passed in
// rather than read off bodyHeight() here because a boxed pane has fewer rows
// to give than the body does — the border takes two — and window() must
// scroll against the budget that will actually be rendered.
func (m Model) lanesList(width int, wide bool, maxRows int) string {
	// When a card sits beside this list the SESSION column is dropped — the
	// same call beadsList makes for its TRAIN column. The card names the
	// session in full and carries the "+N more" marker, so spending scarce
	// pane columns on it twice squeezes out the branch, which is the row's
	// identity. The per-priority car counts stay: those are what you scan
	// down the list, where a session name is a per-row detail the card
	// already answers for the selected train. The budget comes off
	// laneFixedW rather than a second literal, so the column's width is
	// still stated in exactly one place.
	fixed := laneFixedW
	if wide {
		fixed -= LaneSessionW + len(LaneGap)
	}

	// BRANCH grows to fit its longest branch name, capped so CARS keeps its
	// preferred laneBeadsMinW — but that cap itself yields to laneBranchMinW,
	// so laneBeadsMinW is a preference, not a guaranteed floor. It is only
	// honoured once the pane is at least fixed+laneBranchMinW+laneBeadsMinW
	// columns wide; below that, BRANCH stays pinned at laneBranchMinW and
	// CARS gets squeezed into whatever remains, down to nothing. Below
	// fixed+laneBranchMinW — the width of the table with BRANCH already at
	// its floor and CARS already at zero — the row overflows outright,
	// because shrinking further means dropping a column, not narrowing one.
	//
	// BRANCH is sized across every railyard's lanes, not each railyard's own:
	// the group headers split one table into sections, they do not make
	// several tables, and a column that changed width partway down would read
	// as one.
	branchW := laneBranchMinW
	for _, y := range m.repos {
		for _, l := range y.Lanes {
			if n := len(l.Branch); n > branchW {
				branchW = n
			}
		}
	}
	branchW = min(branchW, max(laneBranchMinW, width-fixed-laneBeadsMinW))
	beadsW := max(0, width-fixed-branchW)

	var b strings.Builder
	head := []string{
		Cell("STATUS", LaneStatusW),
		Cell("BRANCH", branchW),
		Cell("GIT", LaneGitW),
	}
	if !wide {
		head = append(head, Cell("SESSION", LaneSessionW))
	}
	head = append(head, Truncate("CARS", beadsW))
	b.WriteString("  " + styHeader.Render(strings.Join(head, LaneGap)) + "\n")

	rows := m.laneRows()
	start, end := window(m.laneCur, len(rows), maxRows)
	for i := start; i < end; i++ {
		r := rows[i]
		y := m.repos[r.repo]

		if r.header {
			b.WriteString(m.repoGroupRow(y, width))
			continue
		}

		// The two-column gutter is the signal beside the track: the cursor
		// when this row is selected, otherwise the row's own signal lamp.
		// Both are one ASCII column plus a space, so the gutter's width —
		// and every column after it — is exactly what it was.
		gutter := func(status string) string {
			if i == m.laneCur {
				return styAccent.Render(cursorMark)
			}
			return statusStyle(status).Render(statusIcon(status) + " ")
		}

		if r.orphan >= 0 {
			s := y.Orphans[r.orphan]

			status := OrphanStatus(s)
			statusCell := statusStyle(status).Render(Cell(status, LaneStatusW))

			branch := styFaint.Render(Cell("—", branchW))

			git := gitStyle(nil).Render(Cell(GitCell(nil), LaneGitW))

			beads := styFaint.Render(Truncate("–", beadsW))

			cells := []string{statusCell, branch, git}
			if !wide {
				session := Cell(Truncate(s.Name, LaneSessionW), LaneSessionW)
				if i == m.laneCur {
					session = stySelected.Render(session)
				} else {
					session = styMuted.Render(session)
				}
				cells = append(cells, session)
			}
			cells = append(cells, beads)

			b.WriteString(gutter(status) + strings.Join(cells, LaneGap) + "\n")
			continue
		}

		l := y.Lanes[r.lane]

		status := statusStyle(l.Status()).Render(Cell(l.Status(), LaneStatusW))

		// A branch name is type/slug; dimming the type/ prefix leaves the
		// slug — the part that identifies the train — carrying the eye. The
		// selected row is left alone: selection is the stronger signal and
		// splitting it in two would dilute it.
		raw := Cell(l.Branch, branchW)
		var branch string
		switch k := strings.IndexByte(raw, '/'); {
		case i == m.laneCur:
			branch = stySelected.Render(raw)
		case k >= 0:
			// Styling two halves of an already-fitted raw cell cannot change
			// its display width; styling before Cell would have counted the
			// escapes as columns. raw carries no escapes and '/' is ASCII,
			// so the byte slice cannot split a rune.
			branch = styMuted.Render(raw[:k+1]) + raw[k+1:]
		default:
			branch = raw
		}

		// The cell must be padded as raw text and styled afterwards — pad()
		// counts display width, and a style's ANSI escapes would count as
		// visible columns; the styFaint wrap below happens after Cell, not
		// before. GitCell is unbounded (a long-lived branch reaches
		// three-digit ahead/behind counts in the ordinary course of things),
		// which is why the cell needs fitting to a width at all.
		git := gitStyle(l.Git).Render(Cell(GitCell(l.Git), LaneGitW))

		counts := l.CountByPriority()
		beads := styFaint.Render(Truncate("–", beadsW))
		if n := len(l.Beads); n > 0 {
			raw := []string{fmt.Sprintf("%d", n)}
			styled := []string{raw[0]}
			for p, c := range counts {
				if c > 0 && p <= 2 {
					part := fmt.Sprintf("P%d:%d", p, c)
					raw = append(raw, part)
					styled = append(styled, priorityStyle(p).Render(part))
				}
			}
			// CARS is the last column and unbounded, so it is what overflows
			// a narrow pane. Truncate the raw text — cutting the styled
			// join would slice an ANSI escape in half — and accept losing the
			// priority colours in the band where nothing else fits.
			if joined := strings.Join(raw, " "); Truncate(joined, beadsW) != joined {
				beads = styMuted.Render(Truncate(joined, beadsW))
			} else {
				beads = strings.Join(styled, " ")
			}
		}

		cells := []string{status, branch, git}
		if !wide {
			session := "-"
			if p := l.Primary(); p != nil {
				suffix := ""
				if n := len(l.Sessions); n > 1 {
					suffix = fmt.Sprintf(" +%d", n-1)
				}
				session = Truncate(p.Name, LaneSessionW-len(suffix)) + suffix
			}
			cells = append(cells, styMuted.Render(Cell(session, LaneSessionW)))
		}
		cells = append(cells, beads)

		b.WriteString(gutter(l.Status()) + strings.Join(cells, LaneGap) + "\n")
	}
	return b.String()
}

// cursorMark is the selected row's gutter, on both list tabs. ASCII, and
// exactly laneCursorW columns wide: a block element or an arrow would measure
// differently depending on the font and shear every column after it.
const cursorMark = "> "

// repoGroupRow labels a railyard's block of trains. It is a group label rather
// than a table row, so it does not align to the columns — but it obeys the
// same width budget as they do, and it earns its line by carrying the counts
// the rows beneath it would otherwise have to be totted up by eye.
//
// Fitted as raw text and styled afterwards: pad() and Truncate count display
// width, and lipgloss' escapes would be counted as visible columns. The
// two-space prefix is the same gutter the cursor marker occupies on every
// other row, which is why the budget is width-2. The width is passed in
// rather than read off the terminal, because inside the split this row is
// measured against the left pane, not against m.width.
func (m Model) repoGroupRow(y *yard.Yard, width int) string {
	n := len(y.Lanes) + len(y.Orphans)
	label := fmt.Sprintf("%s  %d %s", shortenPath(y.Root), n, plural(n, "train", "trains"))
	if a := attentionCountFor(y); a > 0 {
		label += fmt.Sprintf(" · %d need you", a)
	}
	return "  " + styRailyard.Render(Truncate(label, max(1, width-2))) + "\n"
}

// GitCell renders the raw, unstyled, untruncated compact GIT-column text for
// a lane's git state. Three renderings, kept distinct on purpose: a blank cell
// when the state could not be read, an em dash for the default branch's own
// lane, and the ahead/behind counts — rendered even when both are zero, since
// blank and em dash are already spoken for and a synced lane still needs a
// rendering of its own. up/down rather than ↑/↓: this table is width-sensitive
// and those arrows are East-Asian-Ambiguous, so runewidth.StringWidth can
// report 2 for them depending on the build's Unicode width table, which would
// shear the column.
//
// Exported so main.go's --plain table can share this exact vocabulary rather
// than keeping its own copy in sync by hand. Width-fitting is deliberately
// left to the two call sites: the TUI and --plain have their own budgets and
// their own truncation helpers.
func GitCell(g *yard.GitState) string {
	if g == nil {
		return ""
	}
	if g.IsBase {
		return "—"
	}
	s := fmt.Sprintf("up%d down%d", g.Ahead, g.Behind)
	if g.Dirty {
		s += " *"
	}
	return s
}

// OrphanStatus mirrors Lane.Status()'s attention-first collapse for a single
// orphan session, so its pseudo-lane row can carry a status and an attention
// marker exactly as a real train's does.
//
// Exported so main.go's --plain table can derive the same STATUS cell rather
// than restating the attention-first collapse — the same reasoning as
// GitCell's own export comment above.
func OrphanStatus(s yard.Session) string {
	if s.Attention != nil {
		return "attention"
	}
	return s.Status
}

// trainCard renders one train's status into a given width. Like beadDetail it
// is the same block whether it fills the terminal or sits in the right-hand
// pane — width is the only difference.
//
// Every slot degrades independently: a source that cannot be read blanks that
// one line's value and leaves the rest of the card intact. A train with no
// session, a worktree gone from disk, gh unavailable, an unreadable transcript
// — none of them may collapse the card or error the dashboard.
func (m Model) trainCard(l yard.Lane, y *yard.Yard, width, maxRows int) string {
	var b strings.Builder

	b.WriteString("  " + styTitle.Render(Truncate(l.Branch, max(10, width-4))) + "\n\n")

	// Which railyard the train belongs to only earns a line when there is
	// more than one: with a single railyard it would repeat the yard the
	// header already names.
	railyard := len(m.repos) > 1
	if railyard {
		b.WriteString(cardField("railyard", shortenPath(y.Root), width))
	}

	// Status degrades like every other slot: Lane.Status() answers
	// "unattended" when there is no session at all, but returns a session's
	// Status verbatim when one exists — including "", which cardField then
	// substitutes the em-dash for, same as an unread source would get.
	b.WriteString(cardField("status", statusStyle(l.Status()).Render(l.Status()), width))
	b.WriteString(cardField("agent", laneAgentLine(l), width))
	// The attention message belongs to the agent slot rather than owning one
	// of its own — it is part of what the agent's state is, not a separate
	// source. firstLine keeps a multi-line hook message from blowing the
	// card's row budget.
	if p := l.Primary(); p != nil && p.Attention != nil {
		b.WriteString(strings.Repeat(" ", fieldIndent) + statusStyle("attention").
			Render(Truncate("-> "+firstLine(p.Attention.Message), max(10, width-fieldIndent))) + "\n")
	}
	b.WriteString(cardField("git", laneGitLine(l), width))
	b.WriteString(cardField("pr", prStyle(l.PR).Render(lanePRLine(l)), width))
	b.WriteString(cardField("context", laneContextLine(l), width))
	b.WriteString(cardField("worktree", shortenPath(l.Worktree.Path), width))
	b.WriteString(cardField("head", shortSHA(l.Worktree.Head), width))

	b.WriteString("\n  " + styHeader.Render("CARS") + "\n")
	if len(l.Beads) == 0 {
		b.WriteString("  " + styFaint.Render("no cars") + "\n")
		return b.String()
	}

	// The budget is the rows actually left below the fields, not the number of
	// beads: a train pulling forty cars must not push its own header out of
	// the pane's row clip. Computed rather than a const because the railyard
	// field above adds a row when it is present, and a card that forgot it
	// would clip one car too many. maxRows comes from the caller for the same
	// reason the lists' does — in a boxed pane it is smaller than bodyHeight(),
	// and the "… N more" marker has to fire on the rows this card will really
	// get rather than on the rows the body would have had.
	chrome := 12 // title, blank, seven fields, attention, blank, CARS
	if railyard {
		chrome++
	}
	limit := max(1, maxRows-chrome)
	// The "… N more" marker is a row of the card like any other, so it is paid
	// for out of the car list's own budget rather than added on top of it.
	// Without this maxRows is not a ceiling at all — a truncating card renders
	// maxRows+1 rows — and in a boxed pane that extra row is the marker
	// itself, clipped off by the box: the card would hide cars while losing
	// the one line that says it had.
	if len(l.Beads) > limit {
		limit = max(1, limit-1)
	}
	titleW := max(10, width-29)
	for i, bd := range l.Beads {
		if i >= limit {
			b.WriteString("  " + styFaint.Render(fmt.Sprintf("… %d more", len(l.Beads)-i)) + "\n")
			break
		}
		b.WriteString(fmt.Sprintf("  %s %s  %s\n",
			priorityStyle(bd.Priority).Render(fmt.Sprintf("P%d", bd.Priority)),
			styAccent.Render(pad(Truncate(bd.ID, 22), 22)),
			Truncate(bd.Title, titleW)))
	}
	return b.String()
}

// fieldIndent is the column the VALUE half of a card/detail field line starts
// at: field()'s "  %s %s\n" format string pads the label to 10 columns
// behind a 2-column margin, then one more space before the value. Named so
// the one arithmetic fact lives in one place rather than being re-derived —
// the attention line beneath the agent field lines its own indent up with
// this too, since it sits in the same column as every field's value.
const fieldIndent = 2 + 10 + 1

// cardField renders a labelled card line into a given total width, showing a
// faint em-dash when the source is unavailable. A missing source blanks one
// line's VALUE rather than removing the line: an omitted row reads as a
// field that does not exist, and a zero would read as a measurement of zero.
// Neither is what "unknown" means.
//
// A value that does not fit is truncated with a visible marker rather than
// left for the pane's own box to cut silently — truncANSI's empty tail is
// invisible, and a reader who sees "changes req" with no marker has no way
// to know it used to say more.
//
// The emptiness check strips ANSI escapes before testing. Callers may hand in
// a value that has already been through lipgloss (e.g. a styled empty PR or
// status line), and lipgloss emits its escape sequences even when the string
// it wraps is empty — Render("") comes back as several bytes of SGR codes
// around nothing. Testing the raw bytes would see those escapes as content
// and skip the em-dash for a source that is, visibly, unavailable.
func cardField(label, value string, width int) string {
	if strings.TrimSpace(ansi.Strip(value)) == "" {
		value = styFaint.Render("—")
		return field(label, value)
	}
	value = truncANSIMark(value, width-fieldIndent)
	return field(label, value)
}

// laneAgentLine describes the train's primary session: who it is, what it is
// doing, and how long it has been doing that. Empty when the train carries no
// session, which is a train nobody is driving rather than a train whose driver
// is unknown — but the card says "unavailable" either way, since the status
// line above it already carries "unattended".
func laneAgentLine(l yard.Lane) string {
	p := l.Primary()
	if p == nil {
		return ""
	}

	parts := []string{}
	if p.Name != "" {
		parts = append(parts, p.Name)
	}
	if p.Status != "" {
		parts = append(parts, statusStyle(p.Status).Render(p.Status))
	}
	parts = append(parts, shortDuration(p.StatusAge())+" in status")

	line := strings.Join(parts, " · ")
	if n := len(l.Sessions); n > 1 {
		line += styFaint.Render(fmt.Sprintf("  +%d more", n-1))
	}
	return line
}

// laneGitLine is the train's git state: how far the branch has run ahead of or
// behind its base, and whether the working tree is dirty. It reads the state
// the slow tick's git sweep attaches to the lane, in the same words the
// full-width detail used before the card subsumed it. Empty only when no state
// could be read — that is this one slot degrading and the card standing, not
// the ordinary case.
func laneGitLine(l yard.Lane) string {
	if l.Git == nil {
		return ""
	}
	if l.Git.IsBase {
		return "default branch"
	}
	s := fmt.Sprintf("%d ahead, %d behind %s", l.Git.Ahead, l.Git.Behind, l.Git.Base)
	if l.Git.Dirty {
		s += " · uncommitted changes"
	}
	return s
}

// lanePRLine summarises the pull request open on this train's branch. Words,
// not icons or colour: the meaning has to survive --plain and piped output,
// where an icon carrying it alone would not. Empty when no PR was found — gh
// missing, unauthenticated, or failing all arrive here as the same absence.
func lanePRLine(l yard.Lane) string {
	if l.PR == nil {
		return ""
	}

	parts := []string{fmt.Sprintf("#%d", l.PR.Number)}
	if s := l.PR.State; s != "" {
		parts = append(parts, strings.ToLower(s))
	}
	if l.PR.IsDraft {
		parts = append(parts, "draft")
	}
	if d := l.PR.ReviewDecision; d != "" {
		parts = append(parts, strings.ToLower(strings.ReplaceAll(d, "_", " ")))
	}
	switch l.PR.ChecksState {
	case "failure":
		parts = append(parts, "checks failing")
	case "pending":
		parts = append(parts, "checks pending")
	case "success":
		parts = append(parts, "checks passing")
	}
	return strings.Join(parts, " · ")
}

// laneContextLine reports the primary session's context occupancy as an
// absolute token count. No percentage: the transcript records the model but
// nothing that says whether the session runs on the 1M window, so the
// denominator is not honestly derivable and a made-up one would be worse than
// none. Empty when there is no session, or no figure could be read from its
// transcript.
func laneContextLine(l yard.Lane) string {
	p := l.Primary()
	if p == nil || p.ContextTokens == nil {
		return ""
	}
	return formatThousands(*p.ContextTokens) + " tokens"
}

// beadsView is the Cars tab: the tree of open beads, with the selected bead's
// detail in a right-hand pane whenever the terminal is wide enough. Selection
// follows the cursor, so there is nothing to open and nothing to dismiss.
func (m Model) beadsView() string {
	rows := m.visibleBeads()
	var b strings.Builder

	// Built before the panes are sized, for the same reason lanesView builds
	// its hint first: the split branch below has to subtract however many rows
	// this line really occupies from the box's budget, and measuring the block
	// is what keeps the two from drifting.
	filter := ""
	if m.filtering || m.filter.Value() != "" {
		filter = "  " + m.filter.View() + "\n"
	}
	b.WriteString(filter)
	if len(rows) == 0 {
		if m.repos == nil && m.err != nil {
			// Same first-refresh-failure case as lanesView: an empty tree
			// here reads identically whether nothing has loaded yet or the
			// repo genuinely has no beads, so say which one it is.
			b.WriteString(styErr.Render("\n  could not load — see error below\n"))
		} else {
			b.WriteString(styMuted.Render("\n  no cars match\n"))
		}
		return b.String()
	}

	if !m.splitPanes() {
		b.WriteString(m.beadsList(m.width, false, m.bodyHeight()))
		return b.String()
	}

	cur := m.beadCur
	if cur < 0 || cur >= len(rows) {
		cur = 0
	}
	leftW, rightW := paneWidths(m.width)
	listRows, innerH := m.paneRows(len(splitBlock(filter)))
	b.WriteString(boxPanes(
		m.beadsList(leftW, true, listRows),
		// innerH rather than the list's budget — see lanesView's own call for
		// why the detail pane is the taller of the two.
		m.beadDetail(rows[cur], rightW, innerH),
		leftW, rightW, innerH,
		m.tab.String(), "Detail"))
	return b.String()
}

// treeIndent builds a row's indent, ASCII only — no box-drawing, whose width
// varies by font. It spends exactly what plain indentation always spent, two
// columns per level: every level but the last renders as passthrough spacing,
// and the last becomes the "|-" connector, so a child's edge to its parent is
// visible without the id cell's 22-column budget growing to fit it.
func treeIndent(depth int) string {
	if depth == 0 {
		return ""
	}
	return strings.Repeat("  ", depth-1) + "|-"
}

// minTitleAfterMarker is how much of the title budget ancestorMarker must
// leave behind. Below it the marker is dropped whole rather than truncated
// mid-token: a narrow pane showing "(under ya…" and none of the actual title
// is worse than showing the title alone with no marker at all.
const minTitleAfterMarker = 8

// ancestorMarker prefixes a row's title with where it came from when the row
// has no connector to say so — an inferred-from-dotted-id ancestor (see
// treeRows / effectiveParent) that has no row of its own in the current view
// to nest under. Usually that is because the ancestor is closed and excluded
// from the pool; it can also be a real, open ancestor the active filter
// simply did not match — either way, "no row exists here to nest under" is
// exactly what the marker is telling the reader, so both cases are correct.
//
// titleW is the truncation budget the caller is about to spend on the marker
// and the title together. Empty unless InferredAncestor is set and titleW
// leaves the title itself at least minTitleAfterMarker columns, so an
// ordinary row's title is untouched and a narrow pane degrades by dropping
// the marker rather than hiding the title behind it.
func ancestorMarker(ancestor string, titleW int) string {
	if ancestor == "" {
		return ""
	}
	marker := "(under " + ancestor + ") "
	if titleW-len(marker) < minTitleAfterMarker {
		return ""
	}
	return marker
}

// beadsList renders the bead tree into a given width, so it can serve as
// either the left pane or the entire tab. wide reports whether a detail pane
// sits beside this list — it is not a second width threshold, just the one
// splitPanes() decision, made once by the caller and passed in, so the layout
// depends on the pane it was handed rather than on the terminal it happens to
// be running in.
// maxRows is the number of car rows the list may show, passed in for the same
// reason lanesList's is: a boxed pane has two fewer rows than the body.
func (m Model) beadsList(width int, wide bool, maxRows int) string {
	rows := m.visibleBeads()
	var b strings.Builder

	// REPO only earns a column when more than one railyard is present: with
	// one it would be a column of a single repeated value. Same rule as the
	// Trains tab's group headers, and it is what keeps single-railyard mode
	// rendering exactly as it did before --all-repos existed.
	repoW := 0
	if len(m.repos) > 1 {
		repoW = beadRepoW
	}

	// When a detail pane sits beside this list, the TRAIN column is dropped:
	// the detail already names the train, and spending columns on it twice
	// would squeeze the title out of the narrower pane. TRAIN and TITLE both
	// yield the width REPO takes, so the table does not grow past the pane
	// when the column appears.
	laneW := 0
	if !wide {
		laneW = min(28, max(12, width-64-repoW))
	}

	repoHead := ""
	if repoW > 0 {
		repoHead = Cell("REPO", repoW) + "  "
	}

	titleW := max(10, width-30-repoW)
	if laneW > 0 {
		titleW = max(10, width-laneW-repoW-36)
		b.WriteString("  " + styHeader.Render(fmt.Sprintf("%-3s %-22s  %s%-*s  %s",
			"PRI", "ID", repoHead, laneW, "TRAIN", "TITLE")) + "\n")
	} else {
		b.WriteString("  " + styHeader.Render(fmt.Sprintf("%-3s %-22s  %s%s",
			"PRI", "ID", repoHead, "TITLE")) + "\n")
	}

	start, end := window(m.beadCur, len(rows), maxRows)
	for i := start; i < end; i++ {
		r := rows[i]

		// Cursor only, and deliberately no signal lamp: the Cars list spells
		// no status in any column, so a lamp here would be the sole carrier
		// of a status — which does not survive --plain, a pipe, or a
		// monochrome terminal. Do not "complete" the symmetry with the
		// Trains list, whose STATUS column is what earns the lamp there.
		cursor := "  "
		if i == m.beadCur {
			cursor = styAccent.Render(cursorMark)
		}

		// A row kept only as a filter match's ancestor renders muted across
		// every column, so the match it leads to is what draws the eye.
		idStyle, laneMutedStyle, priStyle := styAccent, styMuted, priorityStyle(r.Priority)
		if r.Dimmed {
			idStyle, laneMutedStyle, priStyle = styFaint, styFaint, styFaint
		}
		pri := priStyle.Render(fmt.Sprintf("P%d ", r.Priority))

		// Pad first, style second — a styled string carries ANSI escapes that
		// pad() would count as visible width. The indent goes in before the
		// truncation so a deep id loses its tail, not its depth.
		id := pad(Truncate(treeIndent(r.Depth)+r.ID, 22), 22)

		title := Truncate(ancestorMarker(r.InferredAncestor, titleW)+r.Title, titleW)
		switch {
		case i == m.beadCur:
			title = stySelected.Render(title)
		case r.Dimmed:
			title = styFaint.Render(title)
		}

		// Cell, not %-Ns: %-Ns counts runes, and a repo name is not
		// guaranteed to be one column per rune.
		repoCell := ""
		if repoW > 0 {
			repoCell = laneMutedStyle.Render(Cell(r.Repo, repoW)) + "  "
		}

		if laneW == 0 {
			b.WriteString(fmt.Sprintf("%s%s %s  %s%s\n",
				cursor, pri, idStyle.Render(id), repoCell, title))
			continue
		}

		lane, laneStyle := Truncate(r.Lane, laneW), laneMutedStyle
		if r.Lane == "" {
			lane, laneStyle = "—", styFaint
		}
		b.WriteString(fmt.Sprintf("%s%s %s  %s%s  %s\n",
			cursor, pri, idStyle.Render(id), repoCell,
			laneStyle.Render(pad(lane, laneW)), title))
	}
	return b.String()
}

func (m Model) detailView() string {
	if m.tab == tabLanes {
		// The same block the side pane renders, just handed the whole
		// terminal. Two divergent renderings of one train's detail would drift
		// apart the moment either gained a field.
		return m.lanePane(m.width, m.bodyHeight())
	}

	rows := m.visibleBeads()
	if m.beadCur >= len(rows) {
		if m.repos == nil && m.err != nil {
			// Same first-refresh-failure case as beadsView: an empty tree
			// here reads identically whether nothing has loaded yet or the
			// repo genuinely has no beads, so say which one it is.
			return styErr.Render("  could not load — see error below\n")
		}
		return styMuted.Render("  nothing selected\n")
	}
	return m.beadDetail(rows[m.beadCur], m.width, m.bodyHeight())
}

// beadDetail renders one bead into a given width. It is the same block whether
// it fills the terminal or sits in the right-hand pane — maxRows is what tells
// the two apart, since a boxed pane spends two rows on its border that the
// full-width rendering keeps for content.
func (m Model) beadDetail(r beadRow, width, maxRows int) string {
	var b strings.Builder

	b.WriteString("  " + styAccent.Render(r.ID) + "  " + styTitle.Render(r.Title) + "\n\n")
	b.WriteString(field("status", beadStatusStyle(r.Status).Render(r.Status)))
	b.WriteString(field("priority", priorityStyle(r.Priority).Render(fmt.Sprintf("P%d", r.Priority))))
	b.WriteString(field("type", issueTypeStyle(r.IssueType).Render(r.IssueType)))
	if r.Assignee != "" {
		b.WriteString(field("assignee", r.Assignee))
	}
	switch {
	case r.Parent != "":
		b.WriteString(field("parent", r.Parent))
	case r.InferredAncestor != "":
		// No real edge exists — the list row's "(under X)" marker is the
		// same fact, and the detail pane must not go quiet about it just
		// because there is no Parent field to read.
		b.WriteString(field("parent", r.InferredAncestor+" (inferred from id)"))
	}
	if r.Lane != "" {
		b.WriteString(field("train", r.Lane))
	} else {
		b.WriteString(field("train", styFaint.Render("untagged")))
	}
	if blockedBy := r.BlockedBy(); len(blockedBy) > 0 || r.DependentCount > 0 {
		var parts []string
		if len(blockedBy) > 0 {
			parts = append(parts, "blocked by: "+Truncate(strings.Join(blockedBy, ", "), max(20, width-24)))
		}
		if r.DependentCount > 0 {
			parts = append(parts, fmt.Sprintf("%d dependent", r.DependentCount))
		}
		b.WriteString(field("deps", strings.Join(parts, " · ")))
	}

	if desc := strings.TrimSpace(r.Descriptio); desc != "" {
		b.WriteString("\n")
		// The budget is rendered rows, not source lines: soft-wrapping a
		// long line spends more than one row of it, and the truncation hint
		// must fire once the rows run out, not once the source lines do.
		// Clamped to at least one row: on short terminals maxRows-10 goes
		// non-positive, which must still truncate rather than disable the
		// guard and render the whole description.
		limit := max(1, maxRows-10)
		innerW := max(20, width-4)
		var rows []string
		truncated := false
	outer:
		for _, line := range strings.Split(desc, "\n") {
			for _, wrapped := range wrapLine(line, innerW) {
				if len(rows) >= limit {
					truncated = true
					break outer
				}
				rows = append(rows, wrapped)
			}
		}
		// The hint is a rendered row too, so it comes out of the description's
		// budget rather than being appended past it — otherwise maxRows is not
		// a ceiling, and in a boxed pane the row that overruns is the hint,
		// which the box then clips. Rows are collected rather than written as
		// they are wrapped only so this decision can be made once the count is
		// known; the wrapping still stops at the limit rather than working
		// through a long description it will not show.
		if truncated && len(rows) > 0 {
			rows = rows[:len(rows)-1]
		}
		for _, wrapped := range rows {
			// wrapLine breaks on spaces, so an unbreakable token can still
			// come back longer than the pane; fit it too rather than letting
			// it overflow the column.
			b.WriteString("  " + styMuted.Render(Truncate(wrapped, innerW)) + "\n")
		}
		if truncated {
			b.WriteString(styFaint.Render("  … truncated — bd show "+r.ID) + "\n")
		}
	}
	return b.String()
}

// orphanDetailView renders the detail pane for an orphan pseudo-lane row: a
// live session with no worktree, branch, or git state to show. Decision 8
// requires the session's cwd here.
func orphanDetailView(s yard.Session) string {
	var b strings.Builder
	status := OrphanStatus(s)
	b.WriteString("  " + styTitle.Render(s.Name) + "\n\n")
	b.WriteString(field("status", statusStyle(status).Render(status)))
	b.WriteString(field("cwd", shortenPath(s.CWD)))
	if s.Attention != nil {
		b.WriteString("\n    " + statusStyle("attention").Render("-> "+firstLine(s.Attention.Message)) + "\n")
	}
	return b.String()
}

func field(label, value string) string {
	return fmt.Sprintf("  %s %s\n", styFaint.Render(pad(label, 10)), value)
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func shortSHA(sha string) string {
	if len(sha) > 8 {
		return sha[:8]
	}
	return sha
}
