package ui

import (
	"reflect"
	"testing"
	"time"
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
