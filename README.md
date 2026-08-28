# yard

A dashboard for parallel agent work. One row per lane: which branch, which
worktree, which Claude Code session is on it, what beads it carries, and which
lanes are blocked waiting on you.

```
Lanes (10)   Beads (432)   ~/Code/work/ccc-v2/conduit-tms   ● 1 need you

  STATUS      BRANCH                                SESSION                   BEADS
▍ attention   feat/manifest-run-sheet               manifest-routing-pdf      3 P0:1 P1:1
  shell       feat/pull-delivery-hardening          conduit-tms-74            1 P1:1
  idle        feat/subscription-audience-scope      subscription-audience-s…  2 P1:2
  idle        main                                  manifest-charge-to-a… +2  –
  unattended  fix/claim-heartbeat                   -                         1 P2:1
```

## Why

Ten terminals, ten worktrees, ten agents, and no way to see which one is
stuck. The data to answer that already exists — it is just scattered across
three places that never get joined:

| source | gives you |
|---|---|
| `~/.claude/sessions/*.json` | live session registry: name, status, cwd |
| `git worktree list` | branch → worktree path |
| `bd list --json` | beads, and which branch they are tagged onto |

yard joins them on the branch and renders the result. It does not scrape
terminal panes, and it does not need tmux.

## The split

**yard reads. The orchestrator agent writes.**

yard's own code has no path that mutates anything — no tagging, no dispatch,
no git. That is deliberate: it makes the dashboard safe to leave running, and
it puts every dangerous operation in one reviewable place. To act, talk to the
`yard` agent (see `agents/yard.md`), which tags beads, dispatches instructions
to lane sessions via `SendMessage`, and reports what needs you.

The Terminal tab is where that conversation happens — it hosts the agent
rather than reimplementing it, so the invariant holds: the dashboard still
writes nothing of its own.

## The Terminal tab

Press `3` for a real terminal embedded in yard, running `claude --agent yard`
by default. It is a genuine VT emulator on a pty, so full-screen programs work
— Claude Code renders inside it exactly as it would in its own window.

While the terminal has focus every key goes to the child, including `q` and
the digits. **`ctrl+x` takes focus back**; `enter` gives it again.

`ctrl+x` is left-hand and is the one such chord that neither Claude Code nor
zsh binds directly, so nothing in the agent is shadowed. The only cost is that
zsh treats it as an emacs prefix, so a shell in the pane loses chords like
`^X^E`. Change it with:

```bash
yard --release-key "ctrl+f"
```

### Restarting the orchestrator

| key | |
|---|---|
| `r` | restart, **resuming** the same conversation |
| `R` | restart with a **fresh** conversation |

`R` strips the resume flags from the configured command rather than needing a
second one. The old conversation is not destroyed, only left behind — it is
still reachable with `claude --resume`.

The child's cursor is painted into the frame as a reverse-video block —
Bubble Tea can show or hide the real cursor but cannot place it at an
arbitrary cell, so without this the input line would be impossible to
navigate.

```bash
yard --term "claude --agent yard --continue"   # the default
yard --term "$SHELL"                           # a plain shell
yard --term ""                                 # also a shell ($SHELL, or /bin/sh)
```

**The orchestrator survives restarts.** Quitting yard kills the child, so the
default carries `--continue`: the next time you open the tab, the conversation
picks up where it left off instead of starting cold. In a directory with no
prior conversation `--continue` just starts a fresh one, so it is safe
everywhere.

Mouse input is not forwarded yet, so mouse-driven programs in the pane will
not respond to clicks. Keyboard-driven ones are fine.

## Install

Requires Go 1.24+, plus [`bd`](https://github.com/steveyegge/beads) and `git`
on `PATH`.

```bash
go install github.com/zachdrever/yard@latest
```

Or from a clone:

```bash
make install    # builds into ~/.local/bin; override with BINDIR=/path
```

### The agents

Agents are per-repo unless installed globally, and you will want both of
these everywhere — `yard` is the orchestrator that writes on the dashboard's
behalf, and `conductor` is what a lane's session runs so it radios the
orchestrator instead of being polled:

```bash
ln -s "$PWD/agents/yard.md" ~/.claude/agents/yard.md
ln -s "$PWD/agents/conductor.md" ~/.claude/agents/conductor.md
```

### The attention hook

The session registry cannot tell you a session is parked on a permission
prompt — `idle` looks identical whether it finished or is waiting for you.
This hook records the difference.

```bash
mkdir -p ~/.claude/hooks
ln -s "$PWD/hooks/attention.sh" ~/.claude/hooks/attention.sh
```

Then in `~/.claude/settings.json`:

```json
{
  "hooks": {
    "Notification": [
      {"hooks": [{"type": "command", "command": "sh ~/.claude/hooks/attention.sh raise"}]}
    ],
    "UserPromptSubmit": [
      {"hooks": [{"type": "command", "command": "sh ~/.claude/hooks/attention.sh clear"}]}
    ],
    "Stop": [
      {"hooks": [{"type": "command", "command": "sh ~/.claude/hooks/attention.sh clear"}]}
    ]
  }
}
```

Without it yard still works; lanes just never show `attention`.

## Usage

```bash
yard                      # the TUI, for the repo you are standing in
yard -C /path/to/repo     # a specific repo
yard --plain              # one-shot table, pipe-friendly
yard --json               # the full join, for scripts and the agent
yard --closed             # include closed beads
yard --all-repos          # every repo discovered from live session cwds, grouped
yard --interval 2s        # fast tick: sessions and worktrees (default 5s)
yard --slow-interval 1m   # how often beads are re-read (default 30s)
yard --term "$SHELL"      # what the Terminal tab runs
yard --release-key ctrl+f # chord that leaves the Terminal tab
```

`--all-repos` discovers repos from every live session's cwd (plus the one you
started in), groups the Lanes tab by repo, and adds a REPO column to the
Beads tab. The Terminal tab stays pinned to the repo you started in either
way — it hosts one child process, not one per repo.

### Keys

| key | |
|---|---|
| `1` `2` `3` `tab` | switch between Lanes, Beads and Terminal |
| `j` `k` `↑` `↓` | move |
| `g` `G` | top / bottom |
| `enter` | detail for the selected row |
| `/` | filter beads (`esc` clears) |
| `r` | refresh now |
| `?` | help |
| `q` | quit |
| `ctrl+x` | take focus back from the terminal (`--release-key`) |
| `r` / `R` | restart the terminal, resuming / fresh |

## Tagging beads onto lanes

A branch holds many beads, so the bead carries the branch — not the reverse:

```bash
bd update <bead-id> --set-metadata branch=feat/manifest-run-sheet
```

Anything untagged shows up in the Beads tab with an em-dash lane and in
`--json` under `untagged[]`. In practice you ask the orchestrator agent to do
this rather than running it by hand.

One wrinkle worth knowing: `bd` has no way to *delete* a metadata key.
`--set-metadata branch=` sets it to an empty string, which yard treats as
untagged and which drops out of `--metadata-field` filters — so it works, but
the key stays in the bag.

## Scope

yard is scoped to one repository — the worktrees of the repo you run it in,
and the sessions sitting inside them. Sessions in other repos are not shown.
That matches how `git` and `bd` already behave.
