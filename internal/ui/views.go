package ui

import (
	"fmt"
	"strings"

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
	// in lanesView for when it does and doesn't hold.
	laneBeadsMinW = 6
)

// beadRepoW is the Beads tab's REPO column, which only appears in multi-repo
// mode (decision 11). It lives here beside the lane-table widths for the same
// reason they do: a column's width belongs in one place, not buried in a
// format string. Wide enough for an ordinary repo directory name, and the
// cell truncates rather than shearing when one is longer.
const beadRepoW = 16

// laneFixedW is every lane-table column except BRANCH and BEADS, plus the four
// separators between the five columns. Derived from the constants above rather
// than restated as a literal, so it cannot go stale: a new column adds its
// width and one more separator here and nowhere else.
const laneFixedW = laneCursorW + LaneStatusW + LaneGitW + LaneSessionW + 4*len(LaneGap)

func (m Model) lanesView() string {
	if m.laneRowCount() == 0 {
		return styMuted.Render("  no worktrees in this repository\n")
	}

	// BRANCH grows to fit its longest branch name, capped so BEADS keeps its
	// preferred laneBeadsMinW — but that cap itself yields to laneBranchMinW,
	// so laneBeadsMinW is a preference, not a guaranteed floor. It is only
	// honoured once the terminal is at least
	// laneFixedW+laneBranchMinW+laneBeadsMinW columns wide; below that,
	// BRANCH stays pinned at laneBranchMinW and BEADS gets squeezed into
	// whatever remains, down to nothing. Below laneFixedW+laneBranchMinW —
	// the width of a five-column table with BRANCH already at its floor and
	// BEADS already at zero — the row overflows outright, because shrinking
	// further means dropping a column, not narrowing one.
	//
	// BRANCH is sized across every repo's lanes, not each repo's own: the
	// group headers split one table into sections, they do not make several
	// tables, and a column that changed width partway down would read as one.
	branchW := laneBranchMinW
	for _, y := range m.repos {
		for _, l := range y.Lanes {
			if n := len(l.Branch); n > branchW {
				branchW = n
			}
		}
	}
	branchW = min(branchW, max(laneBranchMinW, m.width-laneFixedW-laneBeadsMinW))
	beadsW := max(0, m.width-laneFixedW-branchW)

	var b strings.Builder
	b.WriteString("  " + styHeader.Render(strings.Join([]string{
		Cell("STATUS", LaneStatusW),
		Cell("BRANCH", branchW),
		Cell("GIT", LaneGitW),
		Cell("SESSION", LaneSessionW),
		Truncate("BEADS", beadsW),
	}, LaneGap)) + "\n")

	rows := m.laneRows()
	start, end := window(m.laneCur, len(rows), m.bodyHeight())
	for i := start; i < end; i++ {
		r := rows[i]
		y := m.repos[r.repo]

		if r.header {
			b.WriteString(m.repoGroupRow(y))
			continue
		}

		cursor := "  "
		if i == m.laneCur {
			cursor = styAccent.Render("▍ ")
		}

		if r.orphan >= 0 {
			s := y.Orphans[r.orphan]

			status := orphanStatus(s)
			statusCell := statusStyle(status).Render(Cell(status, LaneStatusW))

			branch := styFaint.Render(Cell("—", branchW))

			git := styFaint.Render(Cell(GitCell(nil), LaneGitW))

			session := Cell(Truncate(s.Name, LaneSessionW), LaneSessionW)
			if i == m.laneCur {
				session = stySelected.Render(session)
			} else {
				session = styMuted.Render(session)
			}

			beads := styFaint.Render(Truncate("–", beadsW))

			b.WriteString(cursor + strings.Join([]string{statusCell, branch, git, session, beads}, LaneGap) + "\n")
			continue
		}

		l := y.Lanes[r.lane]

		status := statusStyle(l.Status()).Render(Cell(l.Status(), LaneStatusW))

		branch := Cell(l.Branch, branchW)
		if i == m.laneCur {
			branch = stySelected.Render(branch)
		}

		// The cell must be padded as raw text and styled afterwards — pad()
		// counts display width, and a style's ANSI escapes would count as
		// visible columns; the styFaint wrap below happens after Cell, not
		// before. GitCell is unbounded (a long-lived branch reaches
		// three-digit ahead/behind counts in the ordinary course of things),
		// which is why the cell needs fitting to a width at all — the same
		// trap beadsView's lane column hits below, applied by hand there
		// instead of through Cell. The truncate-then-pad ordering that
		// fitting requires now lives inside Cell itself.
		git := Cell(GitCell(l.Git), LaneGitW)
		if l.Git == nil || l.Git.IsBase || (l.Git.Ahead == 0 && l.Git.Behind == 0 && !l.Git.Dirty) {
			git = styFaint.Render(git)
		}

		session := "-"
		if p := l.Primary(); p != nil {
			suffix := ""
			if n := len(l.Sessions); n > 1 {
				suffix = fmt.Sprintf(" +%d", n-1)
			}
			session = Truncate(p.Name, LaneSessionW-len(suffix)) + suffix
		}
		session = styMuted.Render(Cell(session, LaneSessionW))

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
			// BEADS is the last column and unbounded, so it is what overflows
			// a narrow terminal. Truncate the raw text — cutting the styled
			// join would slice an ANSI escape in half — and accept losing the
			// priority colours in the band where nothing else fits.
			if joined := strings.Join(raw, " "); Truncate(joined, beadsW) != joined {
				beads = styMuted.Render(Truncate(joined, beadsW))
			} else {
				beads = strings.Join(styled, " ")
			}
		}

		b.WriteString(cursor + strings.Join([]string{status, branch, git, session, beads}, LaneGap) + "\n")
	}

	untagged := 0
	for _, y := range m.repos {
		untagged += len(y.Untagged)
	}
	if untagged > 0 {
		b.WriteString("\n  " + styFaint.Render(fmt.Sprintf("%d untagged beads — press 2 to browse", untagged)) + "\n")
	}
	return b.String()
}

// repoGroupRow labels a repo's block of lanes (decision 11). It is a group
// label rather than a table row, so it does not align to the columns — but it
// obeys the same width budget as they do, and it earns its line by carrying
// the counts the rows beneath it would otherwise have to be totted up by eye.
//
// Fitted as raw text and styled afterwards: pad() and Truncate count display
// width, and lipgloss' escapes would be counted as visible columns. The
// two-space prefix is the same gutter the cursor marker occupies on every
// other row, which is why the budget is m.width-2.
func (m Model) repoGroupRow(y *yard.Yard) string {
	n := len(y.Lanes) + len(y.Orphans)
	label := fmt.Sprintf("%s  %d %s", shortenPath(y.Root), n, plural(n, "lane", "lanes"))
	if a := attentionCountFor(y); a > 0 {
		label += fmt.Sprintf(" · %d need you", a)
	}
	return "  " + styHeader.Render(Truncate(label, max(1, m.width-2))) + "\n"
}

// GitCell renders the raw, unstyled, untruncated compact GIT-column text for
// a lane's git state. Three renderings, kept distinct on purpose (decisions 5
// and 6): a blank cell when the state could not be read, an em dash for the
// default branch's own lane, and the ahead/behind counts — rendered even when
// both are zero, since blank and em dash are already spoken for and a synced
// lane still needs a rendering of its own. up/down rather than ↑/↓: this
// table is width-sensitive and those arrows are East-Asian-Ambiguous, so
// runewidth.StringWidth can report 2 for them depending on the build's
// Unicode width table, which would shear the column.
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

// orphanStatus mirrors Lane.Status()'s attention-first collapse for a single
// orphan session, so its pseudo-lane row can carry a status and an attention
// marker exactly as decision 8 requires.
func orphanStatus(s yard.Session) string {
	if s.Attention != nil {
		return "attention"
	}
	return s.Status
}

func (m Model) beadsView() string {
	rows := m.visibleBeads()
	var b strings.Builder

	if m.filtering || m.filter.Value() != "" {
		b.WriteString("  " + m.filter.View() + "\n")
	}
	if len(rows) == 0 {
		b.WriteString(styMuted.Render("\n  no beads match\n"))
		return b.String()
	}

	// REPO only earns a column when there is more than one repo: with one it
	// would be a column of a single repeated value. Same rule as the Lanes
	// tab's group headers, and it is what keeps single-repo mode rendering
	// exactly as it did before --all-repos existed.
	repoW := 0
	if len(m.repos) > 1 {
		repoW = beadRepoW
	}
	// LANE and TITLE both yield the width REPO takes, so the table does not
	// grow past the terminal when the column appears.
	laneW := min(28, max(12, m.width-64-repoW))
	repoHead := ""
	if repoW > 0 {
		repoHead = Cell("REPO", repoW) + "  "
	}
	b.WriteString("  " + styHeader.Render(fmt.Sprintf("%-3s %-22s  %s%-*s  %s",
		"PRI", "ID", repoHead, laneW, "LANE", "TITLE")) + "\n")

	start, end := window(m.beadCur, len(rows), m.bodyHeight())
	for i := start; i < end; i++ {
		r := rows[i]

		cursor := "  "
		if i == m.beadCur {
			cursor = styAccent.Render("▍ ")
		}

		pri := priorityStyle(r.Priority).Render(fmt.Sprintf("P%d ", r.Priority))

		// Pad first, style second — a styled string carries ANSI escapes that
		// pad() would count as visible width.
		lane, laneStyle := Truncate(r.Lane, laneW), styMuted
		if r.Lane == "" {
			lane, laneStyle = "—", styFaint
		}

		title := Truncate(r.Title, max(10, m.width-laneW-repoW-36))
		if i == m.beadCur {
			title = stySelected.Render(title)
		}

		// Cell, not %-Ns: %-Ns counts runes, and a repo name is not
		// guaranteed to be one column per rune.
		repoCell := ""
		if repoW > 0 {
			repoCell = styMuted.Render(Cell(r.Repo, repoW)) + "  "
		}

		b.WriteString(fmt.Sprintf("%s%s %s  %s%s  %s\n",
			cursor, pri, styAccent.Render(pad(r.ID, 22)), repoCell,
			laneStyle.Render(pad(lane, laneW)), title))
	}
	return b.String()
}

func (m Model) detailView() string {
	var b strings.Builder

	if m.tab == tabLanes {
		rows := m.laneRows()
		if m.laneCur >= len(rows) {
			return styMuted.Render("  nothing selected\n")
		}
		r := rows[m.laneCur]
		// The cursor cannot land on a group header — move, set and
		// clampCursors all skip them — except when every row is a header,
		// which is what a set of empty repos renders as.
		if r.header {
			return styMuted.Render("  nothing selected\n")
		}
		y := m.repos[r.repo]
		if r.orphan >= 0 {
			return orphanDetailView(y.Orphans[r.orphan])
		}
		l := y.Lanes[r.lane]
		b.WriteString("  " + styTitle.Render(l.Branch) + "\n\n")
		b.WriteString(field("status", statusStyle(l.Status()).Render(l.Status())))
		b.WriteString(field("worktree", shortenPath(l.Worktree.Path)))
		b.WriteString(field("head", shortSHA(l.Worktree.Head)))
		if l.Git != nil {
			if l.Git.IsBase {
				b.WriteString(field("git", styFaint.Render("default branch")))
			} else {
				detail := fmt.Sprintf("%d ahead, %d behind %s", l.Git.Ahead, l.Git.Behind, l.Git.Base)
				if l.Git.Dirty {
					detail += " · uncommitted changes"
				}
				b.WriteString(field("git", detail))
			}
		}

		if len(l.Sessions) == 0 {
			b.WriteString(field("sessions", styFaint.Render("none")))
		} else {
			b.WriteString("\n  " + styHeader.Render("SESSIONS") + "\n")
			for _, s := range l.Sessions {
				line := fmt.Sprintf("  %s  %s  %s",
					pad(s.Name, 30),
					statusStyle(s.Status).Render(pad(s.Status, 10)),
					styFaint.Render(shortDuration(s.StatusAge())+" in status"))
				b.WriteString(line + "\n")
				if s.Attention != nil {
					b.WriteString("    " + statusStyle("attention").
						Render("↳ "+firstLine(s.Attention.Message)) + "\n")
				}
			}
		}

		if len(l.Beads) > 0 {
			b.WriteString("\n  " + styHeader.Render("BEADS") + "\n")
			for _, bd := range l.Beads {
				b.WriteString(fmt.Sprintf("  %s %s  %s\n",
					priorityStyle(bd.Priority).Render(fmt.Sprintf("P%d", bd.Priority)),
					styAccent.Render(pad(bd.ID, 22)),
					Truncate(bd.Title, max(20, m.width-32))))
			}
		}
		return b.String()
	}

	rows := m.visibleBeads()
	if m.beadCur >= len(rows) {
		return styMuted.Render("  nothing selected\n")
	}
	r := rows[m.beadCur]

	b.WriteString("  " + styAccent.Render(r.ID) + "  " + styTitle.Render(r.Title) + "\n\n")
	b.WriteString(field("status", r.Status))
	b.WriteString(field("priority", fmt.Sprintf("P%d", r.Priority)))
	b.WriteString(field("type", r.IssueType))
	if r.Assignee != "" {
		b.WriteString(field("assignee", r.Assignee))
	}
	if r.Parent != "" {
		b.WriteString(field("parent", r.Parent))
	}
	if r.Lane != "" {
		b.WriteString(field("lane", r.Lane))
	} else {
		b.WriteString(field("lane", styFaint.Render("untagged")))
	}
	if blockedBy := r.BlockedBy(); len(blockedBy) > 0 || r.DependentCount > 0 {
		var parts []string
		if len(blockedBy) > 0 {
			parts = append(parts, "blocked by: "+Truncate(strings.Join(blockedBy, ", "), max(20, m.width-24)))
		}
		if r.DependentCount > 0 {
			parts = append(parts, fmt.Sprintf("%d dependent", r.DependentCount))
		}
		b.WriteString(field("deps", strings.Join(parts, " · ")))
	}

	if desc := strings.TrimSpace(r.Descriptio); desc != "" {
		b.WriteString("\n")
		limit := m.bodyHeight() - 10
		for i, line := range strings.Split(desc, "\n") {
			if limit > 0 && i >= limit {
				b.WriteString(styFaint.Render("  … truncated — bd show "+r.ID) + "\n")
				break
			}
			b.WriteString("  " + styMuted.Render(Truncate(line, max(20, m.width-4))) + "\n")
		}
	}
	return b.String()
}

// orphanDetailView renders the detail pane for an orphan pseudo-lane row: a
// live session with no worktree, branch, or git state to show. Decision 8
// requires the session's cwd here.
func orphanDetailView(s yard.Session) string {
	var b strings.Builder
	status := orphanStatus(s)
	b.WriteString("  " + styTitle.Render(s.Name) + "\n\n")
	b.WriteString(field("status", statusStyle(status).Render(status)))
	b.WriteString(field("cwd", shortenPath(s.CWD)))
	if s.Attention != nil {
		b.WriteString("\n    " + statusStyle("attention").Render("↳ "+firstLine(s.Attention.Message)) + "\n")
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
