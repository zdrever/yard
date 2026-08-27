package ui

import "github.com/charmbracelet/lipgloss"

// Colours are set as ANSI 256 indices so yard inherits the terminal's theme
// rather than fighting it. Status colours are the only place hue carries
// meaning: everything else is weight and dimming.
var (
	colAttention = lipgloss.Color("203") // red — a human is blocked
	colBusy      = lipgloss.Color("214") // amber — agent is working
	colShell     = lipgloss.Color("111") // blue — dropped to a shell
	colIdle      = lipgloss.Color("108") // green — waiting, nothing wrong
	colMuted     = lipgloss.Color("243")
	colFaint     = lipgloss.Color("240")
	colAccent    = lipgloss.Color("147")

	styTitle    = lipgloss.NewStyle().Bold(true)
	styHeader   = lipgloss.NewStyle().Bold(true).Foreground(colMuted)
	styMuted    = lipgloss.NewStyle().Foreground(colMuted)
	styFaint    = lipgloss.NewStyle().Foreground(colFaint)
	styAccent   = lipgloss.NewStyle().Foreground(colAccent)
	stySelected = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("231"))
	styErr      = lipgloss.NewStyle().Foreground(colAttention)

	styTab       = lipgloss.NewStyle().Padding(0, 2).Foreground(colMuted)
	styTabActive = lipgloss.NewStyle().Padding(0, 2).Bold(true).Foreground(colAccent).
			Underline(true)
)

// statusStyle maps a lane status to its colour.
func statusStyle(status string) lipgloss.Style {
	switch status {
	case "attention":
		return lipgloss.NewStyle().Bold(true).Foreground(colAttention)
	case "busy":
		return lipgloss.NewStyle().Foreground(colBusy)
	case "shell":
		return lipgloss.NewStyle().Foreground(colShell)
	case "idle":
		return lipgloss.NewStyle().Foreground(colIdle)
	default:
		return styFaint
	}
}

// priorityStyle dims anything below P1 so the urgent rows carry the eye.
func priorityStyle(p int) lipgloss.Style {
	switch p {
	case 0:
		return lipgloss.NewStyle().Bold(true).Foreground(colAttention)
	case 1:
		return lipgloss.NewStyle().Foreground(colBusy)
	case 2:
		return lipgloss.NewStyle().Foreground(colMuted)
	default:
		return styFaint
	}
}
