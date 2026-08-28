package ui

import (
	"fmt"
	"os"
	"strconv"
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

// Truncate shortens s to n display columns, marking the cut with an
// ellipsis. Exported so main.go's --plain table shares the TUI's
// display-width arithmetic instead of fmt's %-Ns, which counts runes.
func Truncate(s string, n int) string {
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

// formatThousands renders an integer with thousands separators. Token counts
// run to six and seven digits, and an unseparated run of them cannot be read
// at a glance. The sign is split off first so a negative never picks up a
// separator immediately after its minus.
func formatThousands(n int) string {
	s := strconv.Itoa(n)
	sign := ""
	if strings.HasPrefix(s, "-") {
		sign, s = "-", s[1:]
	}

	var b strings.Builder
	for i := range len(s) {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteByte(s[i])
	}
	return sign + b.String()
}

// Cell fits s into exactly n display columns: truncated with an ellipsis when
// it is too wide, right-padded when it is too narrow. One helper so the TUI
// and --plain size cells the same way; fmt's %-Ns counts runes, not columns,
// and the em dash GitCell renders for the default branch is one rune but not
// necessarily one column.
func Cell(s string, n int) string { return pad(Truncate(s, n), n) }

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
