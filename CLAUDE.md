# yard

A read-only dashboard joining Claude Code sessions, git worktrees, and beads
into lanes. See README.md for what it is and how it installs.

## Architecture

- `internal/yard/` — the data layer. Three loaders (`session.go`,
  `worktree.go`, `bead.go`) plus the join in `lane.go`. No UI imports here.
- `internal/ui/` — Bubble Tea model and views. Reads `*yard.Yard`, renders it,
  mutates nothing.
- `main.go` — flags, one-shot `--plain` / `--json` modes, TUI startup.
- `agents/yard.md` — the orchestrator agent. Every write the dashboard needs
  — tagging, dispatch — lives behind this.
- `agents/conductor.md` — the lane-session agent. Crewed lanes run it so they
  report state to the orchestrator instead of being polled.
- `internal/term/` — pty + VT emulator behind the Terminal tab. Knows nothing
  about lanes or beads.
- `hooks/attention.sh` — Notification hook feeding the attention signal.

## The invariant that matters

**yard's own code never mutates.** No keybinding may tag a bead, dispatch a
message, or touch git. If a feature needs to write, it belongs in the
orchestrator agent, not here. This is what makes the dashboard safe to leave
running. The Terminal tab does not breach this: it hosts a child process the
user chose, it does not grow write paths of its own. Neither does pruning
stale files from yard's own attention drop directory: it deletes only records
`LoadSessions` already ignores, so nothing the dashboard shows can change.

## Gates

```bash
gofmt -l .        # must be empty
go mod tidy -diff # must be empty
go vet ./...
go test ./...
```

## Things learned the hard way

- `pad()` counts display width, so it must run on **raw** text. Padding a
  lipgloss-styled string counts ANSI escapes as visible columns.
- Session liveness is `Signal(syscall.Signal(0))`; `EPERM` means the process
  exists but is not signalable, which still counts as alive. `Signal(nil)`
  is not valid.
- Worktree siblings (`repo` vs `repo.feat-x`) are string prefixes but not path
  prefixes. Session attachment compares path segments for this reason.
- `bd list` excludes ephemeral (wisp) beads entirely — do not use a wisp to
  test anything that reads through `bd list`.
- `bd` serialises metadata as an object in some commands and as a JSON-encoded
  string in others; `Metadata.UnmarshalJSON` accepts both.
- **A terminal is not write-only.** Programs query it (cursor position,
  background colour) and block for an answer. `x/vt` queues those replies on an
  internal pipe; if nothing drains it, the parser blocks inside `emu.Write`
  while the pty pump holds the mutex, and the UI deadlocks on the next render.
  `drainReplies` exists for exactly this, and takes no lock on purpose.
- A child inherits `cmd.Dir`. If that directory does not exist, exec fails with
  a message that blames the *binary* — a confusing hour if you trust it.
- `go test -tags smoke ./internal/term/ -run Smoke -v` drives the real binary
  on a pty and prints the frames. It is how the deadlock above was found.
- Bubble Tea v1 has ShowCursor/HideCursor but **no way to position the cursor**,
  so a hosted child's cursor must be painted into the frame. `drawCursor` uses
  `ansi.Cut` for width-aware slicing; naive byte indexing would split escape
  sequences.
- Quitting yard kills the terminal child, so the default term command carries
  `claude --continue`. Without it the orchestrator would forget the yard on
  every restart. `--continue` in a directory with no prior conversation starts
  a fresh one rather than failing.
- Picking a release chord is constrained. Extract the child's own table with
  `strings $(command -v claude) | grep -oE '"ctrl\+[a-z]+":"[a-zA-Z:]+"'` and
  cross-reference `zsh -c bindkey` before choosing. Of the left-hand chords
  only ctrl+x is free in both, which is why it is the default.

## Cautionary limits

Any session working a lane in this repo — crewed with the conductor agent or
not — reads its lane's autonomy setting before starting: the `limits=`
metadata on the bead tagged onto its branch
(`bd list --metadata-field branch=<branch> --json --limit 0`).

- `restricted` — radio or ask before acting on any non-trivial decision, even
  ones the lane's Design answers, and wait for the answer.
- `cautionary` — decide within the lane's Design, log every judgment call with
  its authority, hold at checkpoints, stop and surface on gaps.
- `clear` — run to lane end without intermediate checkpoints, adopting only
  fixes your own work directly caused, logging the adoption; one digest at
  the end.

Absent means `cautionary`. The floor does not move with the level: no push,
PR, merge or force push, no closing another lane's beads, provenance logged,
and stop when the brief contradicts the code. `agents/conductor.md` holds the
full contract and wins over this summary on any difference.

<!-- BEGIN BEADS INTEGRATION v:1 profile:minimal hash:6cd5cc61 -->
## Beads Issue Tracker

This project uses **bd (beads)** for issue tracking. Run `bd prime` to see full workflow context and commands.

### Quick Reference

```bash
bd ready              # Find available work
bd show <id>          # View issue details
bd update <id> --claim  # Claim work
bd close <id>         # Complete work
```

### Rules

- Use `bd` for ALL task tracking — do NOT use TodoWrite, TaskCreate, or markdown TODO lists
- Run `bd prime` for detailed command reference and session close protocol
- Use `bd remember` for persistent knowledge — do NOT use MEMORY.md files

**Architecture in one line:** issues live in a local Dolt DB; sync uses `refs/dolt/data` on your git remote; `.beads/issues.jsonl` is a passive export. See https://github.com/gastownhall/beads/blob/main/docs/SYNC_CONCEPTS.md for details and anti-patterns.

## Agent Context Profiles

The managed Beads block is task-tracking guidance, not permission to override repository, user, or orchestrator instructions.

- **Conservative (default)**: Use `bd` for task tracking. Do not run git commits, git pushes, or Dolt remote sync unless explicitly asked. At handoff, report changed files, validation, and suggested next commands.
- **Minimal**: Keep tool instruction files as pointers to `bd prime`; use the same conservative git policy unless active instructions say otherwise.
- **Team-maintainer**: Only when the repository explicitly opts in, agents may close beads, run quality gates, commit, and push as part of session close. A current "do not commit" or "do not push" instruction still wins.

## Session Completion

This protocol applies when ending a Beads implementation workflow. It is subordinate to explicit user, repository, and orchestrator instructions.

1. **File issues for remaining work** - Create beads for anything that needs follow-up
2. **Run quality gates** (if code changed) - Tests, linters, builds
3. **Update issue status** - Close finished work, update in-progress items
4. **Handle git/sync by active profile**:
   ```bash
   # Conservative/minimal/default: report status and proposed commands; wait for approval.
   git status

   # Team-maintainer opt-in only, unless current instructions forbid it:
   git pull --rebase
   git push
   git status
   ```
5. **Hand off** - Summarize changes, validation, issue status, and any blocked sync/commit/push step

**Critical rules:**
- Explicit user or orchestrator instructions override this Beads block.
- Do not commit or push without clear authority from the active profile or the current user request.
- If a required sync or push is blocked, stop and report the exact command and error.
<!-- END BEADS INTEGRATION -->
