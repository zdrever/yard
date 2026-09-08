package ui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// crew is one resident agent yard knows how to host as a Conductor pane: a
// long-lived session that runs alongside the orchestrator rather than a
// train's own Claude session. Just enough is modeled to compute its default
// command and to key its pane distinctly from the orchestrator and every
// train.
type crew struct {
	// name is the agent yard starts: the value handed to `claude --agent`,
	// and (via crewPaneKey) the identity a crew's pane is keyed by. It is
	// also the exact string a --<name> flag in main.go names, so the two
	// stay readable side by side.
	name string
	// label is what a crew is called in the rail row and the pane's own box
	// title — see paneLabel, which is where that title is actually set.
	label string
}

// residentCrews is the fixed set of residents yard can host. Explicit,
// per the parent lane's Design point 5 ("Do not scan agents/*.md to discover
// residents — explicit beats inferred here"): a third file dropped into
// agents/ must not silently grow the rail, so adding a resident is a
// deliberate edit to this slice rather than a directory listing.
var residentCrews = []crew{
	{name: "yard-crew", label: "Yard crew"},
	{name: "maintenance-crew", label: "Maintenance crew"},
}

// defaultCommand is the argv a crew starts under absent a flag override:
// `claude --agent <name> --continue`. --continue matters here the same way
// it does for the orchestrator pane (see main.go's terminalCommand): a crew
// hosted by yard dies the moment yard quits, so recovering its prior
// conversation on the next start is what makes that an acceptable cost.
// maintenance-crew's own definition already treats a restart as a first-class
// event (wake re-arm, worktree reconcile) — this is what lets it do that.
func (c crew) defaultCommand() []string {
	return []string{"claude", "--agent", c.name, "--continue"}
}

// CrewNames returns the name of every resident in residentCrews, in registry
// order. It exists so main.go's per-resident flag keys (--yard-crew,
// --maintenance-crew) can be pinned against this registry by a test rather
// than trusting a hand-typed map literal there to keep agreeing with it — a
// typo or a rename on either side would otherwise discard a flag's override
// silently, with nothing failing to say so.
func CrewNames() []string {
	names := make([]string, len(residentCrews))
	for i, c := range residentCrews {
		names[i] = c.name
	}
	return names
}

// crewPaneKeyPrefix namespaces a crew's pane key so it can never collide with
// orchestratorPane (the empty string) or a train's Lane.Branch. A colon is
// enough on its own: git-check-ref-format(1) forbids one in any ref name, so
// no branch — real or the "(detached) <sha>" pseudo-branch lane.go synthesizes
// for a detached worktree — can ever equal or begin with this prefix. That
// makes the namespace safe by construction, with nothing to reverify against
// the lane data each time a crew is added.
const crewPaneKeyPrefix = "crew:"

// crewPaneKey is the pane key resident c's pane is hosted under.
func crewPaneKey(name string) string {
	return crewPaneKeyPrefix + name
}

// crewForKey resolves a pane key back to the resident it names. ok is false
// for every key that is not a crew's — the orchestrator sentinel, a train's
// branch, or a crew name this build does not know about (an older or newer
// yard, a corrupted key) — and a caller is expected to fall through to its
// own handling for those rather than treat a missing crew as an error.
func crewForKey(key string) (crew, bool) {
	name, ok := strings.CutPrefix(key, crewPaneKeyPrefix)
	if !ok {
		return crew{}, false
	}
	for _, c := range residentCrews {
		if c.name == name {
			return c, true
		}
	}
	return crew{}, false
}

// crewSpecFor resolves the child that hosts resident c: its flag-overridden
// command if main.go configured one, else its own defaultCommand, run from
// the repo root — m.dir, the same directory the orchestrator pane uses. A
// crew is not scoped to any one train's worktree, so there is no other
// directory it could sensibly mean.
//
// Unlike sessionSpecFor there is no second return value carrying a reason.
// A train can be degraded — no session, a dead one, a worktree that vanished
// — because its spec depends on state that might not exist; a crew's spec
// depends only on local configuration, which is always resolvable, so a crew
// pane never has anything to render in place of a terminal the way a
// degraded train does.
func (m Model) crewSpecFor(c crew) termSpec {
	if argv := m.crewCmd[c.name]; len(argv) > 0 {
		return termSpec{argv: argv, dir: m.dir}
	}
	return termSpec{argv: c.defaultCommand(), dir: m.dir}
}

// startCrew is s's entire behaviour on the Conductor tab: start the selected
// crew if it has never been hosted, or simply focus it if it is already
// running. Per the parent lane's ruling that s "echoes the Trains tab's open
// the session", a live pane is never restarted here — that would throw away
// whatever the resident was in the middle of, exactly as it would for a
// train's own session. Selecting a row that is not a crew's is not silently
// ignored: it sets a notice instead, the same grammar R already uses on this
// tab to decline restarting an attached crew rather than either restarting it
// or doing nothing — a key that appears to do nothing on the wrong row would
// read as broken rather than as a deliberate refusal.
func (m Model) startCrew() (tea.Model, tea.Cmd) {
	c, ok := crewForKey(m.paneCur)
	if !ok {
		m.notice = paneLabel(m.paneCur) + " is not a crew"
		return m, nil
	}
	if p := m.paneFor(m.paneCur); p != nil && p.term != nil {
		m.termFocus = true
		p.snapLive()
		return m, nil
	}
	return m, m.startChildFocused(m.paneCur, m.crewSpecFor(c))
}

// stopCrew is x's entire behaviour on the Conductor tab: kill the selected
// crew's child, immediately and without confirmation, then delete its pane
// outright rather than leaving a stopped shell of one behind. Deleting is
// what keeps s the only way a crew ever starts — with no pane, currentSpec
// falls through to sessionSpecFor(nil), "no train selected", so neither r nor
// tab entry can resurrect what x just killed. A row that is not a crew's
// leaves every other pane alone and only sets a notice, the same as s.
func (m Model) stopCrew() (tea.Model, tea.Cmd) {
	if _, ok := crewForKey(m.paneCur); !ok {
		m.notice = paneLabel(m.paneCur) + " is not a crew"
		return m, nil
	}
	m.stopPane(m.paneCur)
	delete(m.panes, m.paneCur)
	return m, nil
}
