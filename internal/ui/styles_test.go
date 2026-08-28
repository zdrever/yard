package ui

import (
	"testing"

	"github.com/charmbracelet/lipgloss"

	"github.com/zachdrever/yard/internal/yard"
)

// prStyle's case order is precedence, not just a switch — see the doc comment
// on prStyle. These pin one test per branch, including the stale-red case
// that motivated reordering it: a closed PR with a red rollup must read as
// muted, not as colStop, the hue reserved for "a human is blocked".
func TestPRStyle(t *testing.T) {
	stop := lipgloss.NewStyle().Bold(true).Foreground(colStop)
	caution := lipgloss.NewStyle().Foreground(colCaution)
	clear := lipgloss.NewStyle().Foreground(colClear)
	plain := lipgloss.NewStyle()

	cases := []struct {
		name string
		pr   *yard.PR
		want lipgloss.Style
	}{
		{
			name: "nil PR is faint",
			pr:   nil,
			want: styFaint,
		},
		{
			name: "closed PR with failing checks is muted, not stale-red",
			pr:   &yard.PR{State: "CLOSED", ChecksState: "failure"},
			want: styMuted,
		},
		{
			name: "merged PR with changes requested is muted, not stale-red",
			pr:   &yard.PR{State: "MERGED", ReviewDecision: "CHANGES_REQUESTED"},
			want: styMuted,
		},
		{
			name: "open PR with failing checks is loud",
			pr:   &yard.PR{State: "OPEN", ChecksState: "failure"},
			want: stop,
		},
		{
			name: "open PR with changes requested is loud",
			pr:   &yard.PR{State: "OPEN", ReviewDecision: "CHANGES_REQUESTED"},
			want: stop,
		},
		{
			name: "open draft with failing checks stays loud",
			pr:   &yard.PR{State: "OPEN", IsDraft: true, ChecksState: "failure"},
			want: stop,
		},
		{
			name: "open PR with pending checks is caution",
			pr:   &yard.PR{State: "OPEN", ChecksState: "pending"},
			want: caution,
		},
		{
			name: "open draft with no other signal is muted",
			pr:   &yard.PR{State: "OPEN", IsDraft: true},
			want: styMuted,
		},
		{
			name: "open PR with passing checks is clear",
			pr:   &yard.PR{State: "OPEN", ChecksState: "success"},
			want: clear,
		},
		{
			name: "open PR approved is clear",
			pr:   &yard.PR{State: "OPEN", ReviewDecision: "APPROVED"},
			want: clear,
		},
		{
			name: "open PR with no signal at all is plain",
			pr:   &yard.PR{State: "OPEN"},
			want: plain,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := prStyle(tc.pr); got.Render("x") != tc.want.Render("x") {
				t.Errorf("prStyle(%+v) = %q, want %q", tc.pr, got.Render("x"), tc.want.Render("x"))
			}
		})
	}
}
