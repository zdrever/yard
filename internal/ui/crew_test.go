package ui

import (
	"reflect"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/zachdrever/yard/internal/yard"
)

// TestResidentCrewsAreTheTwoNamedResidents pins the registry to exactly the
// two residents the parent lane's Design names explicitly (point 5): a test
// that iterated agents/*.md instead would defeat the point of the registry
// being explicit rather than discovered.
func TestResidentCrewsAreTheTwoNamedResidents(t *testing.T) {
	var got []string
	for _, c := range residentCrews {
		got = append(got, c.name)
	}
	want := []string{"yard-crew", "maintenance-crew"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("residentCrews names = %v, want %v", got, want)
	}
}

// TestCrewDefaultCommand pins the exact argv the parent lane's Design
// specifies: "claude --agent <name> --continue". --continue is not optional
// dressing — it is what lets a crew killed by a yard restart recover its
// prior conversation, so a test that only checked the agent name would miss
// a regression that silently dropped it.
func TestCrewDefaultCommand(t *testing.T) {
	c := crew{name: "yard-crew"}
	want := []string{"claude", "--agent", "yard-crew", "--continue"}
	if got := c.defaultCommand(); !reflect.DeepEqual(got, want) {
		t.Fatalf("defaultCommand() = %v, want %v", got, want)
	}
}

// TestCrewPaneKeyRoundTrips proves crewPaneKey and crewForKey are inverses
// for every resident — the property paneLabel and (later) the rail's start/
// stop keys depend on to ever show a crew's real label instead of its raw
// key.
func TestCrewPaneKeyRoundTrips(t *testing.T) {
	for _, c := range residentCrews {
		key := crewPaneKey(c.name)
		got, ok := crewForKey(key)
		if !ok {
			t.Fatalf("crewForKey(%q) ok = false, want true", key)
		}
		if got.name != c.name {
			t.Fatalf("crewForKey(%q).name = %q, want %q", key, got.name, c.name)
		}
	}
}

// TestCrewForKeyRejectsNonCrewKeys is the other half of the round trip: a
// key that is not a crew's — the orchestrator sentinel, an ordinary branch,
// a branch that merely starts with the same letters as a crew's key — must
// not be mistaken for one. A false positive here would mean paneLabel (or a
// later rail lookup) treating a train's pane as a crew's.
func TestCrewForKeyRejectsNonCrewKeys(t *testing.T) {
	for _, key := range []string{
		orchestratorPane,
		"feat/widget",
		"crew:not-a-real-resident",
		"crewyard-crew", // no colon: must not be mistaken for the namespaced form
	} {
		if _, ok := crewForKey(key); ok {
			t.Fatalf("crewForKey(%q) ok = true, want false", key)
		}
	}
}

// TestCrewPaneKeyNeverCollidesWithOrchestratorOrABranch documents why
// crewPaneKeyPrefix is safe to introduce without cross-checking it against
// live lane data: git-check-ref-format(1) forbids a colon in any ref name,
// so no real branch, and no synthetic "(detached) <sha>" pseudo-branch
// lane.go emits for a detached worktree, can equal or begin with "crew:".
// This test pins the prefix itself, since the safety argument depends on
// its exact spelling.
func TestCrewPaneKeyNeverCollidesWithOrchestratorOrABranch(t *testing.T) {
	if crewPaneKeyPrefix != "crew:" {
		t.Fatalf("crewPaneKeyPrefix = %q, want %q", crewPaneKeyPrefix, "crew:")
	}
	for _, key := range []string{orchestratorPane, "feat/widget", "(detached) abc1234"} {
		if _, ok := crewForKey(key); ok {
			t.Fatalf("crewForKey(%q) ok = true, want false", key)
		}
	}
}

// TestPaneLabelRendersACrewsOwnLabel is the hazard this bead's brief called
// out by name: paneLabel used to derive a pane's name from its key alone, so
// a raw crew key would title its box literally "crew:yard-crew" instead of
// the resident's own name.
func TestPaneLabelRendersACrewsOwnLabel(t *testing.T) {
	for _, c := range residentCrews {
		if got, want := paneLabel(crewPaneKey(c.name)), c.label; got != want {
			t.Fatalf("paneLabel(%q) = %q, want %q", crewPaneKey(c.name), got, want)
		}
	}
}

// TestPaneLabelUnaffectedForOrchestratorAndTrains guards the fallthrough
// paths paneLabel already had, so crewForKey's addition cannot have changed
// what either of them renders.
func TestPaneLabelUnaffectedForOrchestratorAndTrains(t *testing.T) {
	if got, want := paneLabel(orchestratorPane), "orchestrator"; got != want {
		t.Fatalf("paneLabel(orchestratorPane) = %q, want %q", got, want)
	}
	if got, want := paneLabel("feat/widget"), "feat/widget"; got != want {
		t.Fatalf("paneLabel(%q) = %q, want %q", "feat/widget", got, want)
	}
}

// TestCrewSpecForUsesDefaultAbsentOverride is crewSpecFor's base case: a
// Model built with no CrewCommand override runs a resident's own
// defaultCommand, in the repo root — the same directory the orchestrator
// pane uses, since a crew is not scoped to any one train's worktree.
func TestCrewSpecForUsesDefaultAbsentOverride(t *testing.T) {
	m := New(Config{Dir: "/repo", Interval: time.Hour})
	c := crew{name: "yard-crew"}

	spec := m.crewSpecFor(c)
	if want := c.defaultCommand(); !reflect.DeepEqual(spec.argv, want) {
		t.Fatalf("argv = %v, want %v", spec.argv, want)
	}
	if spec.dir != "/repo" {
		t.Fatalf("dir = %q, want %q", spec.dir, "/repo")
	}
}

// TestCrewSpecForHonoursOverride proves a flag-configured command replaces
// the default outright rather than merging with it — mirroring how --term's
// own override is used verbatim, with no implicit --continue appended.
func TestCrewSpecForHonoursOverride(t *testing.T) {
	m := New(Config{
		Dir:      "/repo",
		Interval: time.Hour,
		CrewCommand: map[string][]string{
			"yard-crew": {"echo", "hi"},
		},
	})
	c := crew{name: "yard-crew"}

	spec := m.crewSpecFor(c)
	if want := []string{"echo", "hi"}; !reflect.DeepEqual(spec.argv, want) {
		t.Fatalf("argv = %v, want %v", spec.argv, want)
	}
}

// TestCrewSpecForEmptyOverrideFallsBackToDefault covers the empty-value
// decision this bead made explicitly: unlike --term (where an empty spec
// means "run $SHELL"), an empty or absent crew override means "no override"
// — a crew is a specific identity, not an arbitrary hosted terminal, so
// there is no bare-shell state for it to mean instead of its own default.
func TestCrewSpecForEmptyOverrideFallsBackToDefault(t *testing.T) {
	m := New(Config{
		Dir:      "/repo",
		Interval: time.Hour,
		CrewCommand: map[string][]string{
			"yard-crew": {},
		},
	})
	c := crew{name: "yard-crew"}

	spec := m.crewSpecFor(c)
	if want := c.defaultCommand(); !reflect.DeepEqual(spec.argv, want) {
		t.Fatalf("argv = %v, want %v", spec.argv, want)
	}
}

// TestCrewSpecForOverridesAreIndependentPerCrew guards the map lookup being
// keyed correctly: overriding one resident must never leak into another's
// spec, which a bug indexing by position rather than name would produce.
func TestCrewSpecForOverridesAreIndependentPerCrew(t *testing.T) {
	m := New(Config{
		Dir:      "/repo",
		Interval: time.Hour,
		CrewCommand: map[string][]string{
			"yard-crew": {"echo", "hi"},
		},
	})
	mc := crew{name: "maintenance-crew"}

	spec := m.crewSpecFor(mc)
	if want := mc.defaultCommand(); !reflect.DeepEqual(spec.argv, want) {
		t.Fatalf("argv = %v, want %v", spec.argv, want)
	}
}

// TestSKeyStartsSelectedCrew is s's whole job on a crew that has never run:
// spawn it under its own namespaced pane key, from exactly the spec
// crewSpecFor resolves — not a hand-built argv/dir pair — and take focus so
// the reader lands straight on it rather than having to press enter next.
func TestSKeyStartsSelectedCrew(t *testing.T) {
	dir := t.TempDir()
	var m tea.Model = New(Config{
		Dir:         dir,
		Interval:    time.Hour,
		CrewCommand: map[string][]string{"yard-crew": {"cat"}},
	})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m, _ = m.Update(refreshedMsg{multi: multiOf(&yard.Yard{Root: dir})})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	defer func() { cleanup(m) }()

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")}) // orchestrator -> yard-crew

	crewKey := crewPaneKey("yard-crew")
	if mm := m.(Model); mm.paneCur != crewKey {
		t.Fatalf("setup: paneCur = %q, want %q", mm.paneCur, crewKey)
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})

	mm := m.(Model)
	if childOf(m, crewKey) == nil {
		t.Fatal("s on a crew row must spawn its child")
	}
	if got, want := specOf(m, crewKey), mm.crewSpecFor(crew{name: "yard-crew"}); !reflect.DeepEqual(got, want) {
		t.Errorf("spec = %+v, want the crew's own resolved spec %+v", got, want)
	}
	if !mm.termFocus {
		t.Error("s should take focus on the crew it just started")
	}
}

// TestSKeyOnALiveCrewFocusesRatherThanRestarts pins the ruling that s
// "echoes the Trains tab's open the session": on a crew already running, a
// second s must not tear down and relaunch the child — that would silently
// discard whatever the resident was in the middle of. The *term.Terminal
// pointer staying identical is the proof; a restart would produce a new one.
func TestSKeyOnALiveCrewFocusesRatherThanRestarts(t *testing.T) {
	var m tea.Model = New(Config{
		Dir:         t.TempDir(),
		Interval:    time.Hour,
		CrewCommand: map[string][]string{"yard-crew": {"cat"}},
	})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m, _ = m.Update(refreshedMsg{multi: multiOf(&yard.Yard{Root: "/repo"})})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	defer func() { cleanup(m) }()

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")}) // first start

	crewKey := crewPaneKey("yard-crew")
	before := childOf(m, crewKey)
	if before == nil {
		t.Fatal("setup: crew did not start")
	}

	// Release focus the way a real session does before the rail can move,
	// then press s again on the same, still-selected row.
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlX})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})

	mm := m.(Model)
	if got := childOf(m, crewKey); got != before {
		t.Error("s on an already-running crew must not restart it — the child pointer must be identical")
	}
	if !mm.termFocus {
		t.Error("s on a live crew should still focus it")
	}
}

// TestSKeyOnNonCrewRowsSetsNotice covers both rows s can land on that are not
// a crew's: the orchestrator's own pane and a train's. Neither may start
// anything — that would mean s doing sessionSpecFor's job on this tab, which
// belongs to enter and to the Trains tab's own s, not to this one.
func TestSKeyOnNonCrewRowsSetsNotice(t *testing.T) {
	wt := t.TempDir()
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m, _ = m.Update(refreshedMsg{multi: multiOf(lanesFixture(wt, "feat/a"))})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	defer func() { cleanup(m) }()

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})
	mm := m.(Model)
	if want := "orchestrator is not a crew"; mm.notice != want {
		t.Errorf("notice = %q, want %q", mm.notice, want)
	}
	if len(mm.panes) != 0 {
		t.Error("s on the orchestrator row must not spawn anything")
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})
	mm = m.(Model)
	if want := "feat/a is not a crew"; mm.notice != want {
		t.Errorf("notice = %q, want %q", mm.notice, want)
	}
	if childOf(m, "feat/a") != nil {
		t.Error("s on a train's row must not spawn anything")
	}
}

// TestXKeyStopsRunningCrewAndOnlyItsOwnChild is x's whole contract: kill the
// selected crew's child and reap its pane, and touch nothing else yard is
// hosting. The orchestrator's own child staying alive is what proves x
// reaches only the process it started for the selected crew, never anything
// yard did not spawn itself.
func TestXKeyStopsRunningCrewAndOnlyItsOwnChild(t *testing.T) {
	var m tea.Model = New(Config{
		Dir:         t.TempDir(),
		Interval:    time.Hour,
		TermCommand: []string{"cat"},
		CrewCommand: map[string][]string{"yard-crew": {"cat"}},
	})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m, _ = m.Update(refreshedMsg{multi: multiOf(&yard.Yard{Root: "/repo"})})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")}) // orchestrator starts and takes focus
	defer func() { cleanup(m) }()

	orch := childOf(m, orchestratorPane)
	if orch == nil {
		t.Fatal("setup: orchestrator did not start")
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlX}) // release, so j moves the rail rather than the orchestrator's child
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")}) // start the crew, takes focus

	crewKey := crewPaneKey("yard-crew")
	if childOf(m, crewKey) == nil {
		t.Fatal("setup: crew did not start")
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlX}) // release, so x reaches yard rather than the crew's child
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})

	mm := m.(Model)
	if mm.paneFor(crewKey) != nil {
		t.Error("x must delete the crew's pane outright, not merely stop its child")
	}
	if got := childOf(m, orchestratorPane); got != orch {
		t.Error("x must kill only the selected crew's child, leaving the orchestrator's untouched")
	}
}

// TestXKeyOnNonCrewRowSetsNoticeAndLeavesTheChildAlive is x's declined path:
// selecting a row that is not a crew's must set the same notice s gives, and
// must never reach for stopPane on a pane x has no business touching.
func TestXKeyOnNonCrewRowSetsNoticeAndLeavesTheChildAlive(t *testing.T) {
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour, TermCommand: []string{"cat"}})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m, _ = m.Update(refreshedMsg{multi: multiOf(&yard.Yard{Root: "/repo"})})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")}) // orchestrator starts and takes focus
	defer func() { cleanup(m) }()

	orch := childOf(m, orchestratorPane)
	if orch == nil {
		t.Fatal("setup: orchestrator did not start")
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlX}) // release, so x reaches yard rather than the orchestrator's child
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})

	mm := m.(Model)
	if want := "orchestrator is not a crew"; mm.notice != want {
		t.Errorf("notice = %q, want %q", mm.notice, want)
	}
	if got := childOf(m, orchestratorPane); got != orch {
		t.Error("x on a non-crew row must leave that pane's child running")
	}
}

// TestXKeyOnANeverStartedCrewIsANoOp exercises the case the brief called out
// explicitly: delete on a nil map entry is a safe no-op in Go, and stopPane
// already tolerates a pane that was never allocated, so x here must do
// nothing observable — no panic, and no pane conjured into existence.
func TestXKeyOnANeverStartedCrewIsANoOp(t *testing.T) {
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m, _ = m.Update(refreshedMsg{multi: multiOf(&yard.Yard{Root: "/repo"})})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	defer func() { cleanup(m) }()

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")}) // select yard-crew, never started

	crewKey := crewPaneKey("yard-crew")
	if mm := m.(Model); mm.paneFor(crewKey) != nil {
		t.Fatal("setup: crew pane should not exist yet")
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})

	if mm := m.(Model); mm.paneFor(crewKey) != nil {
		t.Error("x on a never-started crew must not create a pane")
	}
}

// TestStartedCrewPaneSurvivesARefreshTick is the regression the brief warned
// about by name. reapPanes already guards on railIndexOf(key) >= 0, and a
// resident crew's key always resolves to a rail index — but nothing before
// this bead could ever put a live crew pane in m.panes in the first place, so
// that guard has never actually been exercised against one. This is the
// first test that can.
func TestStartedCrewPaneSurvivesARefreshTick(t *testing.T) {
	var m tea.Model = New(Config{
		Dir:         t.TempDir(),
		Interval:    time.Hour,
		CrewCommand: map[string][]string{"yard-crew": {"cat"}},
	})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m, _ = m.Update(refreshedMsg{multi: multiOf(&yard.Yard{Root: "/repo"})})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	defer func() { cleanup(m) }()

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})

	crewKey := crewPaneKey("yard-crew")
	before := childOf(m, crewKey)
	if before == nil {
		t.Fatal("setup: crew did not start")
	}

	m, _ = m.Update(refreshedMsg{multi: multiOf(&yard.Yard{Root: "/repo"})})

	mm := m.(Model)
	if mm.paneFor(crewKey) == nil {
		t.Fatal("a refresh must not reap a running crew's pane")
	}
	if got := childOf(m, crewKey); got != before {
		t.Error("a refresh must not restart or replace the crew's live child")
	}
}

// TestStoppedCrewIsNotResurrectedByTabEntry is the property stopCrew's
// doc comment makes the whole point of deleting the pane: with it gone,
// currentSpec falls through to sessionSpecFor(nil) — "no train selected" —
// for a key that names no branch, so neither startTerm directly nor the keys
// that call it (3, tab) can bring a stopped crew back. Only s can.
func TestStoppedCrewIsNotResurrectedByTabEntry(t *testing.T) {
	var m tea.Model = New(Config{
		Dir:         t.TempDir(),
		Interval:    time.Hour,
		CrewCommand: map[string][]string{"yard-crew": {"cat"}},
	})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m, _ = m.Update(refreshedMsg{multi: multiOf(&yard.Yard{Root: "/repo"})})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	defer func() { cleanup(m) }()

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlX})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})

	crewKey := crewPaneKey("yard-crew")
	mm := m.(Model)
	if mm.paneFor(crewKey) != nil {
		t.Fatal("setup: x should have reaped the pane")
	}

	mm.startTerm(false)
	if got := mm.paneFor(crewKey); got != nil {
		t.Error("startTerm must not resurrect a stopped crew")
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	if mm := m.(Model); mm.paneFor(crewKey) != nil {
		t.Error("pressing 3 again must not resurrect a stopped crew")
	}
}

// TestCurPaneNoticeOnStoppedCrewNamesS pins the inline hint curPaneNotice
// now gives on a crew's own pane before it has ever run — the only
// discoverability path for s besides the help table, since termFooter's
// hint line is too width-constrained to carry it.
func TestCurPaneNoticeOnStoppedCrewNamesS(t *testing.T) {
	var m tea.Model = New(Config{Dir: t.TempDir(), Interval: time.Hour})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m, _ = m.Update(refreshedMsg{multi: multiOf(&yard.Yard{Root: "/repo"})})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	defer func() { cleanup(m) }()

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")}) // select yard-crew, never started

	mm := m.(Model)
	want := "Yard crew is not running · press s to start"
	if got := mm.curPaneNotice(); got != want {
		t.Errorf("curPaneNotice() = %q, want %q", got, want)
	}
}
