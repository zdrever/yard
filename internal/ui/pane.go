package ui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// splitWidth is the display-column threshold at or above which a tab renders as
// a left list pane and a right detail pane. Below it the right pane collapses
// and the tab renders list-only. One threshold serves every tab on purpose: a
// second one would mean the dashboard reflows differently depending on which
// tab you happen to be looking at.
const splitWidth = 100

// splitPanes reports whether the terminal is wide enough for the two-pane
// layout.
func (m Model) splitPanes() bool { return m.width >= splitWidth }

// paneWidths divides total display columns between the list pane and the detail
// pane, with a gutter between them. The 40/30 floors are only meaningful for a
// caller that has already gated on splitPanes(): below that threshold the
// right pane's floor wins and the left pane gets whatever is left over, which
// can be too narrow for the list's own fixed chrome. Both returns are clamped
// to zero, so no caller — gated or not — is ever handed a negative width.
func paneWidths(total int) (left, right int) {
	const gutter = 2
	avail := max(0, total-gutter)

	left = max(avail*55/100, 40)
	if right = avail - left; right < 30 {
		// The detail pane's floor wins; the list takes whatever is left.
		right = min(30, avail)
		left = avail - right
	}
	return max(0, left), max(0, right)
}

// joinPanes lays two rendered blocks side by side, clipped to maxRows. Both
// blocks arrive already styled, which is why every width calculation here runs
// through the ANSI-aware helpers below rather than pad() and truncate(). A
// left-pane line too wide for its column is cut with a visible marker: a cut
// that ends dead mid-word reads as the whole value.
func joinPanes(left, right string, leftW, maxRows int) string {
	l, r := splitBlock(left), splitBlock(right)

	n := max(len(l), len(r))
	if maxRows > 0 && n > maxRows {
		n = maxRows
	}

	var b strings.Builder
	for i := range n {
		var ll, rl string
		if i < len(l) {
			ll = l[i]
		}
		if i < len(r) {
			rl = r[i]
		}

		row := padANSI(truncANSIMark(ll, leftW), leftW)
		if rl == "" {
			// Nothing to sit beside, so do not ship trailing whitespace.
			b.WriteString(strings.TrimRight(row, " "))
		} else {
			b.WriteString(row + "  " + strings.TrimRight(rl, " "))
		}
		b.WriteString("\n")
	}
	return b.String()
}

// clipBlock trims every line of a rendered block to n display columns, so one
// over-long line cannot push a neighbouring pane off screen. The cut
// announces itself — a title that stops dead mid-word gives a reader no way
// to tell it was clipped rather than being the whole of what there was.
func clipBlock(s string, n int) string {
	lines := splitBlock(s)
	for i, l := range lines {
		lines[i] = truncANSIMark(l, n)
	}
	return strings.Join(lines, "\n") + "\n"
}

// splitBlock breaks a rendered block into lines, dropping the single empty
// trailing line that a block ending in a newline produces.
func splitBlock(s string) []string {
	lines := strings.Split(s, "\n")
	if n := len(lines); n > 0 && lines[n-1] == "" {
		lines = lines[:n-1]
	}
	return lines
}

// padANSI right-pads a possibly-styled string to n display columns. Unlike
// pad(), it discounts ANSI escape sequences, which is what makes it safe on
// lipgloss output.
func padANSI(s string, n int) string {
	w := ansi.StringWidth(s)
	if w >= n {
		return s
	}
	return s + strings.Repeat(" ", n-w)
}

// truncANSI shortens a possibly-styled string to n display columns. Naive byte
// indexing would slice an escape sequence in half and spill it into the frame.
func truncANSI(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if ansi.StringWidth(s) <= n {
		return s
	}
	return ansi.Truncate(s, n, "")
}

// truncANSIMark is truncANSI with a visible marker on the cut. A silently
// clipped value reads as the whole value; a reader who sees "changes req"
// with no marker has no way to know "uested · checks failing" was cut off
// after it. The marker is ASCII ">" rather than "…": ansi.StringWidth counts
// "…" as 1 column unconditionally, but go-runewidth counts it as 2 once
// EastAsianWidth is on (its init() sets that from the locale), which would
// widen every clipped row by one column in a CJK locale — decision 8 rules
// out exactly this kind of font/locale-dependent glyph. ansi.Truncate treats
// n as the total width INCLUDING the tail it is given, so passing ">" as
// that tail is enough on its own to keep the result within n — even down to
// n as small as the marker itself.
func truncANSIMark(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if ansi.StringWidth(s) <= n {
		return s
	}
	return ansi.Truncate(s, n, ">")
}

// wrapLine soft-wraps s to n display columns, breaking on word boundaries
// where it can and hard-breaking a single word too wide for the line where it
// can't. ansi.Wrap already accounts for wide runes and would preserve any
// escape sequences in s, so a description line that later gains styling stays
// safe to wrap the same way a styled pane row is safe to truncate. Every
// output line is still run through truncANSI as a defensive floor — width
// arithmetic on wide runes is exactly where an off-by-one would overrun the
// pane, and this is a cheap no-op whenever ansi.Wrap already held the limit.
func wrapLine(s string, n int) []string {
	if n <= 0 {
		return nil
	}
	lines := strings.Split(ansi.Wrap(s, n, ""), "\n")
	for i, l := range lines {
		lines[i] = truncANSI(l, n)
	}
	return lines
}
