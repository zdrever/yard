package ui

import (
	"fmt"
	"strings"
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

func (m Model) lanesView() string {
	if len(m.y.Lanes) == 0 {
		return styMuted.Render("  no worktrees in this repository\n")
	}

	// Size the branch column to the content, within sane bounds.
	branchW := 20
	for _, l := range m.y.Lanes {
		if n := len(l.Branch); n > branchW {
			branchW = n
		}
	}
	branchW = min(branchW, max(20, m.width-56))

	var b strings.Builder
	b.WriteString("  " + styHeader.Render(fmt.Sprintf("%-10s  %-*s  %-24s  %s",
		"STATUS", branchW, "BRANCH", "SESSION", "BEADS")) + "\n")

	start, end := window(m.laneCur, len(m.y.Lanes), m.bodyHeight())
	for i := start; i < end; i++ {
		l := m.y.Lanes[i]

		cursor := "  "
		if i == m.laneCur {
			cursor = styAccent.Render("▍ ")
		}

		status := statusStyle(l.Status()).Render(pad(l.Status(), 10))

		branch := pad(truncate(l.Branch, branchW), branchW)
		if i == m.laneCur {
			branch = stySelected.Render(branch)
		}

		session := "-"
		if p := l.Primary(); p != nil {
			suffix := ""
			if n := len(l.Sessions); n > 1 {
				suffix = fmt.Sprintf(" +%d", n-1)
			}
			session = truncate(p.Name, 24-len(suffix)) + suffix
		}

		counts := l.CountByPriority()
		beads := styFaint.Render("–")
		if n := len(l.Beads); n > 0 {
			parts := []string{fmt.Sprintf("%d", n)}
			for p, c := range counts {
				if c > 0 && p <= 2 {
					parts = append(parts, priorityStyle(p).Render(fmt.Sprintf("P%d:%d", p, c)))
				}
			}
			beads = strings.Join(parts, " ")
		}

		b.WriteString(fmt.Sprintf("%s%s  %s  %s  %s\n",
			cursor, status, branch, styMuted.Render(pad(session, 24)), beads))
	}

	if n := len(m.y.Untagged); n > 0 {
		b.WriteString("\n  " + styFaint.Render(fmt.Sprintf("%d untagged beads — press 2 to browse", n)) + "\n")
	}
	return b.String()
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

	laneW := min(28, max(12, m.width-64))
	b.WriteString("  " + styHeader.Render(fmt.Sprintf("%-3s %-22s  %-*s  %s",
		"PRI", "ID", laneW, "LANE", "TITLE")) + "\n")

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
		lane, laneStyle := truncate(r.Lane, laneW), styMuted
		if r.Lane == "" {
			lane, laneStyle = "—", styFaint
		}

		title := truncate(r.Title, max(10, m.width-laneW-36))
		if i == m.beadCur {
			title = stySelected.Render(title)
		}

		b.WriteString(fmt.Sprintf("%s%s %s  %s  %s\n",
			cursor, pri, styAccent.Render(pad(r.ID, 22)), laneStyle.Render(pad(lane, laneW)), title))
	}
	return b.String()
}

func (m Model) detailView() string {
	var b strings.Builder

	if m.tab == tabLanes {
		if m.laneCur >= len(m.y.Lanes) {
			return styMuted.Render("  nothing selected\n")
		}
		l := m.y.Lanes[m.laneCur]
		b.WriteString("  " + styTitle.Render(l.Branch) + "\n\n")
		b.WriteString(field("status", statusStyle(l.Status()).Render(l.Status())))
		b.WriteString(field("worktree", shortenPath(l.Worktree.Path)))
		b.WriteString(field("head", shortSHA(l.Worktree.Head)))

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
					truncate(bd.Title, max(20, m.width-32))))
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
	if r.DependencyCount > 0 || r.DependentCount > 0 {
		b.WriteString(field("deps", fmt.Sprintf("%d blocking · %d dependent",
			r.DependencyCount, r.DependentCount)))
	}

	if desc := strings.TrimSpace(r.Descriptio); desc != "" {
		b.WriteString("\n")
		limit := m.bodyHeight() - 10
		for i, line := range strings.Split(desc, "\n") {
			if limit > 0 && i >= limit {
				b.WriteString(styFaint.Render("  … truncated — bd show "+r.ID) + "\n")
				break
			}
			b.WriteString("  " + styMuted.Render(truncate(line, max(20, m.width-4))) + "\n")
		}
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
