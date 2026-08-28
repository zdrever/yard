package ui

import (
	"github.com/charmbracelet/lipgloss"

	"github.com/zachdrever/yard/internal/yard"
)

// The palette is a signal box. Colours are set as ANSI 256 indices so yard
// inherits the terminal's theme rather than fighting it, and the hues divide
// into three groups:
//
//   - SIGNAL hues carry agent state — stop, caution, shunt, clear. They are
//     the loudest thing on screen because an agent waiting on a human is the
//     one fact the dashboard exists to surface.
//   - LINE hues, a smaller set drawn from the same four, carry the state of a
//     train's line: its git position and its pull request. They reuse the
//     signal hues on purpose, so "something wants you" reads the same whether
//     it comes from the agent or from the branch.
//   - RAIL is everything else — structure, weight and dimming, plus colRail
//     for a railyard's own label, which must stay distinct from the trains
//     standing in it.
//
// Every hue is paired with a word, and never replaces one. --plain and piped
// output carry no styling at all, and a terminal may be monochrome, so a
// colour — or an icon — is emphasis on top of a status the row already spells
// out. It is never the only thing that says what a row's state is.
var (
	colStop    = lipgloss.Color("203") // red — a human is blocked
	colCaution = lipgloss.Color("214") // amber — agent is working
	colShunt   = lipgloss.Color("111") // blue — dropped to a shell
	colClear   = lipgloss.Color("108") // green — waiting, nothing wrong
	colRail    = lipgloss.Color("109") // desaturated teal — a railyard's label
	colMuted   = lipgloss.Color("243")
	colFaint   = lipgloss.Color("240")
	colAccent  = lipgloss.Color("147")
	colBright  = lipgloss.Color("231")

	styTitle  = lipgloss.NewStyle().Bold(true)
	styHeader = lipgloss.NewStyle().Bold(true).Foreground(colMuted)
	// styRailyard labels a railyard, and only a railyard. Column headers keep
	// styHeader so a group label and a table header stop looking identical.
	styRailyard = lipgloss.NewStyle().Bold(true).Foreground(colRail)
	styMuted    = lipgloss.NewStyle().Foreground(colMuted)
	styFaint    = lipgloss.NewStyle().Foreground(colFaint)
	styAccent   = lipgloss.NewStyle().Foreground(colAccent)
	stySelected = lipgloss.NewStyle().Bold(true).Foreground(colBright)
	styErr      = lipgloss.NewStyle().Foreground(colStop)

	styTab       = lipgloss.NewStyle().Padding(0, 2).Foreground(colMuted)
	styTabActive = lipgloss.NewStyle().Padding(0, 2).Bold(true).Foreground(colAccent).
			Underline(true)
)

// statusStyle maps a lane status to its colour.
func statusStyle(status string) lipgloss.Style {
	switch status {
	case "attention":
		return lipgloss.NewStyle().Bold(true).Foreground(colStop)
	case "busy":
		return lipgloss.NewStyle().Foreground(colCaution)
	case "shell":
		return lipgloss.NewStyle().Foreground(colShunt)
	case "idle":
		return lipgloss.NewStyle().Foreground(colClear)
	default:
		return styFaint
	}
}

// statusIcon is the signal lamp for a status: one ASCII byte, or a single
// space. ASCII on purpose — an emoji or a box-drawing glyph measures
// differently depending on the font and would shear the column it sits in.
//
// Idle and unattended get no lamp. A signal lamp is lit when something is
// happening, and a calm list is the point: a column of symbols beside every
// row would make the two rows that need a human harder to find, not easier.
// The STATUS column spells every state out in words regardless, so the lamp
// is emphasis and never the carrier of the meaning.
func statusIcon(status string) string {
	switch status {
	case "attention":
		return "!"
	case "busy":
		return "~"
	case "shell":
		return "$"
	default:
		return " "
	}
}

// gitStyle colours the GIT column, and nothing else. Behind and dirty are the
// states that ask something of you — a rebase, a commit — so they take the
// caution hue. Ahead alone is just work that exists here and nowhere else,
// which is the ordinary condition of a working lane rather than a problem.
// A lane with no state read, the default branch's own lane, and a lane exactly
// in sync all stay faint: there is nothing there to look at.
func gitStyle(g *yard.GitState) lipgloss.Style {
	switch {
	case g == nil, g.IsBase, g.Ahead == 0 && g.Behind == 0 && !g.Dirty:
		return styFaint
	case g.Behind > 0, g.Dirty:
		return lipgloss.NewStyle().Foreground(colCaution)
	default:
		return lipgloss.NewStyle().Foreground(colClear)
	}
}

// prStyle colours the card's pr line, and nothing else. The whole line takes
// the colour of its WORST state, since that is the one you need to see: a PR
// that is approved but failing checks is a failing PR. The order of the cases
// below is that precedence and is load-bearing: a closed or merged PR is
// checked before a red rollup, because LoadPullRequests runs `gh pr list
// --state all` and prOutranks keeps a closed/merged PR when no open one
// matches the branch. A closed PR with failing checks is the ordinary shape
// of an abandoned branch — open, go red, close, leave the worktree — and
// nothing about it is actionable, so it must not compete for colStop, the
// hue reserved for a human being blocked. A draft, by contrast, is still
// live: a red draft still wants attention, so IsDraft stays in the loud path
// and only a non-open PR is pulled out ahead of it.
func prStyle(pr *yard.PR) lipgloss.Style {
	switch {
	case pr == nil:
		return styFaint
	case pr.State != "OPEN":
		return styMuted
	case pr.ChecksState == "failure", pr.ReviewDecision == "CHANGES_REQUESTED":
		return lipgloss.NewStyle().Bold(true).Foreground(colStop)
	case pr.ChecksState == "pending":
		return lipgloss.NewStyle().Foreground(colCaution)
	case pr.IsDraft:
		return styMuted
	case pr.ChecksState == "success", pr.ReviewDecision == "APPROVED":
		return lipgloss.NewStyle().Foreground(colClear)
	default:
		return lipgloss.NewStyle()
	}
}

// beadStatusStyle colours a car's status in the Cars detail pane. Blocked is
// the one that wants a human, in motion is the one that is moving, and closed
// is history.
func beadStatusStyle(status string) lipgloss.Style {
	switch status {
	case "in_progress":
		return lipgloss.NewStyle().Foreground(colCaution)
	case "blocked":
		return lipgloss.NewStyle().Bold(true).Foreground(colStop)
	case "closed":
		return styFaint
	default:
		return styMuted
	}
}

// issueTypeStyle colours a car's type in the Cars detail pane, so the shape of
// the work is legible at a glance rather than read word by word.
func issueTypeStyle(t string) lipgloss.Style {
	switch t {
	case "epic":
		return lipgloss.NewStyle().Foreground(colAccent)
	case "bug":
		return lipgloss.NewStyle().Foreground(colStop)
	case "feature":
		return lipgloss.NewStyle().Foreground(colClear)
	default:
		return styMuted
	}
}

// priorityStyle dims anything below P1 so the urgent rows carry the eye.
func priorityStyle(p int) lipgloss.Style {
	switch p {
	case 0:
		return lipgloss.NewStyle().Bold(true).Foreground(colStop)
	case 1:
		return lipgloss.NewStyle().Foreground(colCaution)
	case 2:
		return lipgloss.NewStyle().Foreground(colMuted)
	default:
		return styFaint
	}
}
