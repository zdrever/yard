// Command yard is a dashboard for parallel agent work: which lanes exist,
// which Claude Code session is on each, what beads they carry, and which ones
// are blocked waiting on you.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/zachdrever/yard/internal/ui"
	"github.com/zachdrever/yard/internal/yard"
)

func main() {
	var (
		asJSON   = flag.Bool("json", false, "print the joined view as JSON and exit")
		plain    = flag.Bool("plain", false, "print a one-shot table instead of starting the TUI")
		closed   = flag.Bool("closed", false, "include closed beads")
		dir      = flag.String("C", "", "run as if yard was started in this directory")
		interval = flag.Duration("interval", 5*time.Second, "how often the TUI refreshes")
		termCmd  = flag.String("term", "claude --agent yard --continue", "command run in the Terminal tab (empty to use $SHELL)")
		relKey   = flag.String("release-key", ui.DefaultReleaseKey, "chord that takes focus back from the Terminal tab")
		version  = flag.Bool("version", false, "print version and exit")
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
		y, err := yard.Build(cwd, *closed)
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
		printPlain(y)
		return
	}

	p := tea.NewProgram(
		ui.New(cwd, *interval, *closed, terminalCommand(*termCmd), *relKey),
		tea.WithAltScreen(),
	)
	if _, err := p.Run(); err != nil {
		fail(err)
	}
}

// printPlain is the pre-TUI view: enough to read the join at a glance and to
// keep yard useful in a pipe once the TUI exists.
func printPlain(y *yard.Yard) {
	fmt.Printf("yard: %s\n\n", y.Root)
	fmt.Printf("%-11s  %-38s  %-26s  %s\n", "STATUS", "BRANCH", "SESSION", "BEADS")
	for _, l := range y.Lanes {
		session := "-"
		if p := l.Primary(); p != nil {
			// Truncate the name before appending the count, so a long name
			// never swallows the marker saying other sessions share the lane.
			suffix := ""
			if len(l.Sessions) > 1 {
				suffix = fmt.Sprintf(" (+%d)", len(l.Sessions)-1)
			}
			session = truncate(p.Name, 26-len(suffix)) + suffix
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
		fmt.Printf("%-11s  %-38s  %-26s  %s\n", l.Status(), truncate(l.Branch, 38), session, beads)
	}

	fmt.Printf("\n%d untagged open beads", len(y.Untagged))
	if len(y.Orphans) > 0 {
		fmt.Printf(", %d sessions outside any worktree", len(y.Orphans))
	}
	fmt.Println()
}

// terminalCommand resolves what the Terminal tab runs. The default is the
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

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if n <= 1 {
		return s[:n]
	}
	return s[:n-1] + "…"
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "yard:", err)
	os.Exit(1)
}
