package ui

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/mattn/go-runewidth"
)

// pad right-pads s to n display columns. It must only ever be called on raw
// text: ANSI escapes from lipgloss would be counted as visible width.
func pad(s string, n int) string {
	w := runewidth.StringWidth(s)
	if w >= n {
		return s
	}
	return s + strings.Repeat(" ", n-w)
}

// truncate shortens s to n display columns, marking the cut with an ellipsis.
func truncate(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if runewidth.StringWidth(s) <= n {
		return s
	}
	if n == 1 {
		return "…"
	}
	return runewidth.Truncate(s, n-1, "") + "…"
}

// shortenPath replaces the home directory with ~ so paths fit a header line.
func shortenPath(p string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}
	if p == home {
		return "~"
	}
	if strings.HasPrefix(p, home+"/") {
		return "~" + p[len(home):]
	}
	return p
}

// agoPhrase renders a duration as a past-tense phrase. shortDuration already
// returns "just now" for sub-second gaps, which must not gain an "ago".
func agoPhrase(d time.Duration) string {
	s := shortDuration(d)
	if s == "just now" {
		return s
	}
	return s + " ago"
}

// shortDuration renders a coarse, single-unit age: the dashboard only needs to
// distinguish seconds from minutes from hours.
func shortDuration(d time.Duration) string {
	switch {
	case d < time.Second:
		return "just now"
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}
