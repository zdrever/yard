package ui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/zachdrever/yard/internal/yard"
)

func fixture() *yard.Yard {
	return &yard.Yard{
		Root: "/repo",
		Lanes: []yard.Lane{
			{
				Branch:   "feat/manifest-run-sheet",
				Worktree: yard.Worktree{Path: "/repo.feat-manifest-run-sheet", Head: "20f082031122334455"},
				Sessions: []yard.Session{{
					Name: "manifest-routing-pdf", Status: "idle",
					Attention: &yard.Attention{Message: "needs permission to use Bash"},
				}},
				Beads: []yard.Bead{
					{ID: "conduit-tms-cbl.13", Title: "Fan-out has no audience filter", Priority: 1, Status: "in_progress"},
				},
			},
			{
				Branch:   "main",
				Worktree: yard.Worktree{Path: "/repo"},
				Sessions: []yard.Session{{Name: "a", Status: "busy"}, {Name: "b", Status: "idle"}},
			},
		},
		Untagged: []yard.Bead{
			{ID: "conduit-tms-ohxu", Title: "Bound GitHub Actions job runtime", Priority: 0, Status: "open"},
		},
	}
}

// render drives the model the way Bubble Tea would: size it, hand it data,
// then apply the given keys.
func render(t *testing.T, keys ...string) string {
	t.Helper()
	var m tea.Model = New("/repo", time.Second, false, nil, "")
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{y: fixture()})
	for _, k := range keys {
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)})
	}
	return m.View()
}

func TestLanesViewShowsJoinedRow(t *testing.T) {
	out := render(t)
	for _, want := range []string{
		"feat/manifest-run-sheet", // the lane
		"manifest-routing-pdf",    // its session
		"attention",               // raised by the attention signal
		"+1",                      // main carries a second session
		"untagged",                // the backlog hint
	} {
		if !strings.Contains(out, want) {
			t.Errorf("lanes view missing %q\n---\n%s", want, out)
		}
	}
}

// The attention lane must sort above the busy one, or the dashboard buries
// the only row that actually needs a human.
func TestLanesViewOrdersAttentionFirst(t *testing.T) {
	out := render(t)
	att := strings.Index(out, "feat/manifest-run-sheet")
	main := strings.Index(out, "main")
	if att < 0 || main < 0 || att > main {
		t.Errorf("attention lane should come first\n---\n%s", out)
	}
}

func TestBeadsViewListsTaggedAndUntagged(t *testing.T) {
	out := render(t, "2")
	for _, want := range []string{
		"conduit-tms-cbl.13",      // tagged onto a lane
		"conduit-tms-ohxu",        // untagged backlog
		"feat/manifest-run-sheet", // shown as the bead's lane
	} {
		if !strings.Contains(out, want) {
			t.Errorf("beads view missing %q\n---\n%s", want, out)
		}
	}
}

func TestFilterNarrowsBeads(t *testing.T) {
	var m tea.Model = New("/repo", time.Second, false, nil, "")
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{y: fixture()})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("2")})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/")})
	for _, r := range "ohxu" {
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	out := m.View()
	if !strings.Contains(out, "conduit-tms-ohxu") {
		t.Errorf("filter should keep the match\n---\n%s", out)
	}
	if strings.Contains(out, "conduit-tms-cbl.13") {
		t.Errorf("filter should drop non-matches\n---\n%s", out)
	}
}

func TestDetailViewShowsAttentionMessage(t *testing.T) {
	var m tea.Model = New("/repo", time.Second, false, nil, "")
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{y: fixture()})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	out := m.View()
	if !strings.Contains(out, "needs permission to use Bash") {
		t.Errorf("lane detail should surface the attention message\n---\n%s", out)
	}
}

// A refresh error must not blank a good snapshot — a transient `bd` failure
// should degrade to a footer message, not an empty dashboard.
func TestRefreshErrorKeepsLastSnapshot(t *testing.T) {
	var m tea.Model = New("/repo", time.Second, false, nil, "")
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(refreshedMsg{y: fixture()})
	m, _ = m.Update(refreshedMsg{err: errBoom{}})
	out := m.View()
	if !strings.Contains(out, "feat/manifest-run-sheet") {
		t.Errorf("snapshot should survive a failed refresh\n---\n%s", out)
	}
	if !strings.Contains(out, "boom") {
		t.Errorf("error should appear in the footer\n---\n%s", out)
	}
}

type errBoom struct{}

func (errBoom) Error() string { return "boom" }

func TestViewSurvivesEmptyYard(t *testing.T) {
	var m tea.Model = New("/repo", time.Second, false, nil, "")
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m, _ = m.Update(refreshedMsg{y: &yard.Yard{Root: "/repo"}})
	if out := m.View(); out == "" {
		t.Error("empty yard should still render")
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("2")})
	if out := m.View(); !strings.Contains(out, "no beads match") {
		t.Errorf("empty beads tab should say so, got:\n%s", out)
	}
}

// A narrow terminal must not panic the column arithmetic.
func TestViewSurvivesTinyTerminal(t *testing.T) {
	var m tea.Model = New("/repo", time.Second, false, nil, "")
	m, _ = m.Update(tea.WindowSizeMsg{Width: 20, Height: 5})
	m, _ = m.Update(refreshedMsg{y: fixture()})
	_ = m.View()
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("2")})
	_ = m.View()
}

func TestTruncateAndPad(t *testing.T) {
	if got := truncate("abcdef", 4); got != "abc…" {
		t.Errorf("truncate = %q, want abc…", got)
	}
	if got := truncate("abc", 10); got != "abc" {
		t.Errorf("truncate should leave short strings alone, got %q", got)
	}
	if got := pad("ab", 5); got != "ab   " {
		t.Errorf("pad = %q, want %q", got, "ab   ")
	}
	if got := pad("abcdef", 3); got != "abcdef" {
		t.Errorf("pad must never truncate, got %q", got)
	}
}
