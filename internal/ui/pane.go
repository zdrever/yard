package ui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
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

// paneRule is the single source every border in the TUI draws its glyphs
// from: the pane boxes (box and boxPanes, below), which now frame every
// bordered section the dashboard has — the Conductor's hosted pane and rail
// included — and the header/footer horizontal rule (model.go's hRule). It is
// never referenced from main.go's separate --plain render path, which is what
// keeps --plain border-free by construction rather than by an explicit flag
// check.
//
// Rounded rather than normal, because a pane is now a four-sided box and its
// corners are visible: the selected shape is `╭─ Cars ─╮`. The swap costs the
// existing callers nothing — both border sets spell the straight runs with
// the same glyphs, so .Top is still "─" and .Left/.Right are still "│", and
// only the four corners this file newly reads differ between them.
var paneRule = lipgloss.RoundedBorder()

// paneChrome is the display columns a split layout spends on everything that
// is not pane content: two borders for each of the two boxes, plus the single
// column of gap between them. It replaced a gutter of 2 when the panes stopped
// sharing one divider and grew borders of their own — a pane is now framed on
// all four sides, so each one pays for its own left and right edge.
const paneChrome = 2 + 2 + 1

// paneRowChrome is paneChrome's vertical sibling: the display rows one box
// spends on chrome rather than content, its top and bottom edge. Unlike
// paneChrome it is counted per box, not per pair — two boxes laid side by side
// share their rows, where side-by-side boxes each pay for their own columns.
//
// Stated once because two unrelated budgets subtract it — paneRows for the
// list tabs, termSize for the hosted pane — and a border that grew on one but
// not the other would overflow the window on exactly one tab, which is the
// hardest kind of layout bug to notice.
const paneRowChrome = 2

// paneWidths divides total display columns between the list pane and the detail
// pane, leaving room for the chrome between and around them. The 40/30 floors
// are only meaningful for a caller that has already gated on splitPanes():
// below that threshold the right pane's floor wins and the left pane gets
// whatever is left over, which can be too narrow for the list's own fixed
// chrome. Both returns are clamped to zero, so no caller — gated or not — is
// ever handed a negative width.
//
// Both returns are INTERIOR widths: what the pane's content gets, with its
// own border already paid for out of paneChrome.
func paneWidths(total int) (left, right int) {
	avail := max(0, total-paneChrome)

	left = max(avail*55/100, 40)
	if right = avail - left; right < 30 {
		// The detail pane's floor wins; the list takes whatever is left.
		right = min(30, avail)
		left = avail - right
	}
	return max(0, left), max(0, right)
}

// box frames a rendered block in a four-sided border with the pane's name set
// into the top edge, producing exactly (innerW+2) columns by (innerH+2) rows.
// A pane that is only ruled off from its neighbour still reads as a region of
// one large field of text; a closed box reads as a thing, and the name in its
// top edge says which thing without spending a content row on a heading.
//
// The name sits one rule character in from the corner rather than centred:
// left-flush is where the eye already is, having just read the row above.
//
// content arrives styled, so every measurement here runs through the
// ANSI-aware helpers rather than pad()/truncate(). Each row is both padded
// and clipped to innerW — the clip is a floor under the caller, not a
// substitute for it, since a caller that renders to its own width can break
// a line where a word ends instead of mid-token — and the block as a whole is
// clipped to innerH, which is the row budget the caller must have windowed
// against for the cut to land somewhere it already accounted for.
func box(content string, innerW, innerH int, title string) string {
	if innerW <= 0 || innerH <= 0 {
		// Nothing survives a border at these dimensions — the border IS the
		// whole width. Emit nothing rather than a frame around no content.
		return ""
	}
	lines := splitBlock(content)

	var b strings.Builder
	b.WriteString(boxTop(innerW, title) + "\n")
	for i := range innerH {
		var l string
		if i < len(lines) {
			l = lines[i]
		}
		b.WriteString(paneRule.Left + padANSI(truncANSIMark(l, innerW), innerW) + paneRule.Right + "\n")
	}
	b.WriteString(paneRule.BottomLeft + strings.Repeat(paneRule.Bottom, innerW) + paneRule.BottomRight + "\n")
	return b.String()
}

// boxTop draws box's top edge, setting title into it where there is room.
//
// A title that does not fit is dropped entirely rather than truncated. Every
// other cut in this file announces itself with a marker precisely so a clipped
// value is not mistaken for a whole one, and that reasoning is at its sharpest
// for a pane's name: "Trai" is not a shortened "Trains" to a reader, it is a
// different pane. A plain top edge says "unnamed", which is honest; a cut name
// says something false.
func boxTop(innerW int, title string) string {
	rule := strings.Repeat(paneRule.Top, innerW)
	// One leading rule glyph, then the name with a space each side. Anything
	// less than that and there is no edge left to read the name as set into.
	if w := ansi.StringWidth(title); title != "" && w+3 <= innerW {
		rule = paneRule.Top + " " + title + " " + strings.Repeat(paneRule.Top, innerW-w-3)
	}
	return paneRule.TopLeft + rule + paneRule.TopRight
}

// boxPanes lays two rendered blocks side by side, each in its own box, sized
// to innerW columns and innerH rows of content apiece.
//
// The two boxes do not share an edge. A single line between them would be
// ambiguous — one border serving as two panes' walls reads as one table with
// a column rule down it, which is the shape this layout is explicitly not.
// The one column of gap costs a character and removes the ambiguity, and
// paneWidths budgets for it.
//
// Both boxes are the same height whatever their content, because box pads to
// innerH. A box whose bottom edge moved as the selection changed would draw
// the eye to the frame instead of to what changed inside it.
func boxPanes(left, right string, leftW, rightW, innerH int, leftTitle, rightTitle string) string {
	l := splitBlock(box(left, leftW, innerH, leftTitle))
	r := splitBlock(box(right, rightW, innerH, rightTitle))

	var b strings.Builder
	for i := range max(len(l), len(r)) {
		var ll, rl string
		if i < len(l) {
			ll = l[i]
		}
		if i < len(r) {
			rl = r[i]
		}
		b.WriteString(ll + " " + rl + "\n")
	}
	return b.String()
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
