# yard

A read-only dashboard joining Claude Code sessions, git worktrees, and beads
into lanes. See README.md for what it is and how it installs.

## Architecture

- `internal/yard/` — the data layer. Three loaders (`session.go`,
  `worktree.go`, `bead.go`) plus the join in `lane.go`. No UI imports here.
- `internal/ui/` — Bubble Tea model and views. Reads `*yard.Yard`, renders it,
  mutates nothing.
- `main.go` — flags, one-shot `--plain` / `--json` modes, TUI startup.
- `agents/yard.md` — the orchestrator agent. Everything that writes lives
  behind this.
- `hooks/attention.sh` — Notification hook feeding the attention signal.

## The invariant that matters

**The TUI never mutates.** No keybinding may tag a bead, dispatch a message,
or touch git. If a feature needs to write, it belongs in the orchestrator
agent, not here. This is what makes the dashboard safe to leave running.

## Gates

```bash
gofmt -l .        # must be empty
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
