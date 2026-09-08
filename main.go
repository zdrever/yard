// Command yard is a dashboard for parallel agent work: which lanes exist,
// which Claude Code session is on each, what beads they carry, and which ones
// are blocked waiting on you.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/zachdrever/yard/internal/ui"
	"github.com/zachdrever/yard/internal/yard"
)

func main() {
	var (
		asJSON   = flag.Bool("json", false, "print the joined view as JSON and exit")
		plain    = flag.Bool("plain", false, "print a one-shot table instead of starting the TUI")
		closed   = flag.Bool("closed", false, "include closed beads")
		allRepos = flag.Bool("all-repos", false, "show every repo discovered from live session cwds, grouped, instead of just this one")
		// prState is the single place this flag's spelling lives — its help
		// string is the only other place naming it. --json stays fast and
		// offline by default (no GitHub round trip); this opts a --json (or
		// --json --all-repos) run into fetching PR state. --plain never
		// fetches it, flag or not: --plain has no PR column, so paying there
		// is pure waste.
		prState      = flag.Bool("pr-state", false, "fetch PR state from gh on the --json path (has no effect on --plain)")
		dir          = flag.String("C", "", "run as if yard was started in this directory")
		interval     = flag.Duration("interval", ui.DefaultInterval, "how often the TUI re-reads sessions and worktrees")
		slowInterval = flag.Duration("slow-interval", ui.DefaultSlowInterval, "how often the TUI re-reads beads")
		termCmd      = flag.String("term", "claude --agent yard --continue", "command run in the Conductor tab (empty to use $SHELL)")
		relKey       = flag.String("release-key", ui.DefaultReleaseKey, "chord that takes focus back from the Conductor tab")
		// yardCrewCmd and maintenanceCrewCmd override one resident's command
		// apiece — mirroring --term, but one flag per resident rather than a
		// single repeatable --crew name=cmd: the resident set is fixed and
		// named (see internal/ui's residentCrews), so the flags that
		// configure it are too. Left empty, each resident keeps its own
		// default rather than falling back to $SHELL — see crewCommand.
		yardCrewCmd        = flag.String("yard-crew", "", "override yard-crew's command (empty keeps its default: claude --agent yard-crew --continue)")
		maintenanceCrewCmd = flag.String("maintenance-crew", "", "override maintenance-crew's command (empty keeps its default: claude --agent maintenance-crew --continue)")
		version            = flag.Bool("version", false, "print version and exit")
	)
	flag.Parse()

	if *version {
		fmt.Println("yard dev")
		return
	}

	cwd := *dir
	if cwd == "" {
		var err error
		if cwd, err = os.Getwd(); err != nil {
			fail(err)
		}
	}

	// The one-shot modes build once and exit; the TUI owns its own refresh.
	if *asJSON || *plain {
		if *allRepos {
			runAllRepos(cwd, *closed, *asJSON, *prState)
			return
		}
		var opts []yard.BuildOption
		if wantPullRequests(*asJSON, *prState) {
			opts = append(opts, yard.WithPullRequests())
		}
		y, err := yard.Build(cwd, *closed, opts...)
		if err != nil {
			fail(err)
		}
		if *asJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			if err := enc.Encode(y); err != nil {
				fail(err)
			}
			return
		}
		printPlain(os.Stdout, y)
		return
	}

	p := tea.NewProgram(
		ui.New(ui.Config{
			Dir:           cwd,
			Interval:      *interval,
			SlowInterval:  *slowInterval,
			IncludeClosed: *closed,
			AllRepos:      *allRepos,
			TermCommand:   terminalCommand(*termCmd),
			ReleaseKey:    *relKey,
			CrewCommand:   crewCommandFlags(*yardCrewCmd, *maintenanceCrewCmd),
		}),
		tea.WithAltScreen(),
		// Cell motion (DECSET 1002 — button press, release, wheel, and
		// motion while a button is held), not all motion (1003, which adds
		// hover with no button down): yard only ever forwards a mouse event
		// into a focused, live Terminal pane, and has no use of its own for
		// hover tracking.
		tea.WithMouseCellMotion(),
	)
	if _, err := p.Run(); err != nil {
		fail(err)
	}
}

// plainLaneRow lays one lane across the lane-table column widths shared with
// the TUI. --plain and the TUI render the same table, so the widths are read
// from internal/ui rather than restated here: a hardcoded copy is how the GIT
// column's width came to exist twice.
//
// ui.Cell, not fmt's %-Ns: %-Ns counts runes, and the em dash GitCell renders
// for the default branch's lane is one rune but not necessarily one column.
func plainLaneRow(status, branch, git, session, beads string) string {
	return strings.Join([]string{
		ui.Cell(status, ui.LaneStatusW),
		ui.Cell(branch, ui.LanePlainBranchW),
		ui.Cell(git, ui.LaneGitW),
		ui.Cell(session, ui.LaneSessionW),
		beads,
	}, ui.LaneGap)
}

// printPlain is the pre-TUI view: enough to read the join at a glance and to
// keep yard useful in a pipe once the TUI exists.
func printPlain(w io.Writer, y *yard.Yard) {
	fmt.Fprintf(w, "yard: %s\n\n", y.Root)
	fmt.Fprintln(w, plainLaneRow("STATUS", "BRANCH", "GIT", "SESSION", "CARS"))
	for _, l := range y.Lanes {
		session := "-"
		if p := l.Primary(); p != nil {
			// Truncate the name before appending the count, so a long name
			// never swallows the marker saying other sessions share the lane.
			suffix := ""
			if len(l.Sessions) > 1 {
				suffix = fmt.Sprintf(" (+%d)", len(l.Sessions)-1)
			}
			session = ui.Truncate(p.Name, ui.LaneSessionW-len(suffix)) + suffix
		}
		// Only name the priorities actually present, so an empty lane reads as
		// "0" rather than a row of zeroes.
		beads := fmt.Sprintf("%d", len(l.Beads))
		parts := []string{beads}
		for p, c := range l.CountByPriority() {
			if c > 0 && p <= 2 {
				parts = append(parts, fmt.Sprintf("P%d:%d", p, c))
			}
		}
		beads = strings.Join(parts, " ")
		fmt.Fprintln(w, plainLaneRow(l.Status(), l.Branch, ui.GitCell(l.Git), session, beads))
	}

	// One row per orphan, column-for-column the TUI's own pseudo-lane row
	// (views.go's lanesView, r.orphan branch): BRANCH/GIT/CARS keep the TUI's
	// exact placeholders so an orphan reads as visibly not a lane, and STATUS
	// comes from the same attention-first derivation via the exported
	// ui.OrphanStatus rather than restating it here. y.Orphans arrives already
	// sorted attention-first by the join, so this loop does not re-sort.
	for _, s := range y.Orphans {
		fmt.Fprintln(w, plainLaneRow(ui.OrphanStatus(s), "—", ui.GitCell(nil), s.Name, "–"))
	}

	fmt.Fprintf(w, "\n%d untagged open cars", len(y.Untagged))
	if len(y.Orphans) > 0 {
		fmt.Fprintf(w, ", %d sessions outside any worktree", len(y.Orphans))
	}
	fmt.Fprintln(w)
}

// runAllRepos is the one-shot path for --all-repos --plain/--json (decision
// 9). BuildAll can return partial success: some repos joined, one did not.
// fail() would exit before printing anything, which would bury the repos that
// DID join behind the one that failed — so a partial error goes to stderr
// while whatever joined still reaches stdout, and the process exits non-zero
// afterward so a script piping the output can tell a degraded run from a
// clean one.
//
// prState only takes effect when asJSON: --plain --all-repos never fetches PR
// state, flag or not, same rule as the single-repo path.
func runAllRepos(dir string, closed, asJSON, prState bool) {
	var opts []yard.BuildOption
	if wantPullRequests(asJSON, prState) {
		opts = append(opts, yard.WithPullRequests())
	}
	multi, err := yard.BuildAll(dir, closed, opts...)
	if multi == nil {
		fail(err) // no repo joined at all — same failure shape as Build's
	}
	if asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if encErr := enc.Encode(multi); encErr != nil {
			fail(encErr)
		}
	} else {
		printPlainMulti(os.Stdout, multi)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "yard:", err)
		os.Exit(1)
	}
}

// printPlainMulti is --plain --all-repos: each repo's existing table in turn,
// blank-line separated. printPlain already opens with "yard: <root>", which
// *is* decision 11's per-repo group header — reused rather than inventing a
// second heading style.
func printPlainMulti(w io.Writer, m *yard.Multi) {
	for i, y := range m.Repos {
		if i > 0 {
			fmt.Fprintln(w)
		}
		printPlain(w, y)
	}
}

// wantPullRequests decides whether a one-shot run should opt into fetching PR
// state. --plain never does, flag or not — it has no PR column, so paying
// there is pure waste — which is why asJSON gates it rather than prState
// alone deciding.
func wantPullRequests(asJSON, prState bool) bool {
	return asJSON && prState
}

// terminalCommand resolves what the Conductor tab runs. The default is the
// orchestrator agent, which is the whole point of having a terminal in here;
// an empty value falls back to the user's login shell.
//
// --continue makes the orchestrator durable. Quitting yard kills the child, so
// without it every restart would lose the conversation and you would re-explain
// the state of the yard each time. In a directory with no prior conversation
// --continue simply starts a fresh one, so it is safe as a default.
func terminalCommand(spec string) []string {
	if fields := strings.Fields(spec); len(fields) > 0 {
		return fields
	}
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}
	return []string{shell}
}

// crewCommand splits a --yard-crew / --maintenance-crew override into argv.
// It reuses terminalCommand's strings.Fields splitting but not its
// empty-string fallback: --term falls back to $SHELL because an unconfigured
// Conductor pane still has to run something, but a crew is never
// unconfigured — every resident always has its own defaultCommand
// (claude --agent <name> --continue) to fall back to — so an empty spec here
// means exactly "no override" and is returned as a zero-length slice for
// ui.Config.CrewCommand to see through to that default.
func crewCommand(spec string) []string {
	return strings.Fields(spec)
}

// crewCommandFlags builds ui.Config.CrewCommand from this build's
// per-resident override flags. Its key set is pinned to ui.CrewNames() by
// a test in main_test.go: a resident renamed or added in internal/ui's
// registry without a matching flag here (or vice versa) fails that test
// instead of silently discarding a flag's override at runtime.
func crewCommandFlags(yardCrewCmd, maintenanceCrewCmd string) map[string][]string {
	return map[string][]string{
		"yard-crew":        crewCommand(yardCrewCmd),
		"maintenance-crew": crewCommand(maintenanceCrewCmd),
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "yard:", err)
	os.Exit(1)
}
