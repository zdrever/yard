# yard

A dashboard for parallel agent work. One row per train: which branch, which
worktree, which Claude Code session is on it, what cars it carries, and which
trains are blocked waiting on you.

```
  Trains (14)    Cars (50)    Conductor    ~/Code/personal/yard  ! 4 need you

  STATUS      BRANCH             GIT           CARS      feat/tui-cockpit
> attention   feat/tui-cockpit   up30 down0    1 P1:1
! attention   main               —             –         status     attention
! attention   feat/session-rail  up29 down0    –         agent      yard-feat-tui-cockpit-10 · busy>
! attention   feat/background-…  up2 down0     –                    -> Claude is waiting for your i…
  unattended  feat/cars-filter…  up8 down6 *   –         git        30 ahead, 0 behind main
  unattended  feat/cars-tree-s…  up4 down6 *   –         pr         —
  unattended  feat/context-hea…  up18 down6 *  –         context    416,582 tokens
  unattended  feat/open-sessio…  up14 down6 *  –         worktree   ~/Code/personal/yard.feat-tui-c>
  unattended  feat/pr-state      up11 down6 *  –         head       27a3a9d0
  unattended  feat/rename-trai…  up1 down6 *   –
  unattended  feat/train-statu…  up23 down6 *  –         CARS
  unattended  feat/train-theme   up29 down0    –         P1 yard-gcm                Rework the TUI …
  unattended  fix/theme-review…  up30 down0 *  –
  unattended  ops/resync-cockp…  up25 down0    –

  49 untagged cars — press 2 to browse

updated just now · ? help · q quit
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

The Conductor tab is where that conversation happens — it hosts the agent
rather than reimplementing it, so the invariant holds: the dashboard still
writes nothing of its own.

Pressing `s` on a train's row selects that train on the Conductor's rail and
opens its own Claude session there the same way: it hosts `claude --resume
<sessionId>` in the train's worktree, a second client on that session's
transcript rather than the process itself. yard is choosing which child to
host, not writing anything — no tagging, no dispatch, no git.

## The Conductor tab

Press `3` for a real terminal embedded in yard, running `claude --agent yard`
by default. It is a genuine VT emulator on a pty, so full-screen programs work
— Claude Code renders inside it exactly as it would in its own window.

While the Conductor tab has focus every key goes to the child, including `q`
and the digits. **`ctrl+x` takes focus back**; `enter` gives it again.

`ctrl+x` is left-hand and is the one such chord that neither Claude Code nor
zsh binds directly, so nothing in the agent is shadowed. The only cost is that
zsh treats it as an emacs prefix, so a shell in the pane loses chords like
`^X^E`. Change it with:

```bash
yard --release-key "ctrl+f"
```

### The rail

A narrow column down the left of the Conductor lists the orchestrator first,
then every train, in the same order as the Trains tab, then — below every
train, under a non-selectable `CREWS` header — yard's two resident crews. Every
row carries a status glyph: a dot for a live session, a hollow dot for a
viewer that has exited, a red dot for one waiting on you, and nothing for a
train — or a crew that has never been started — with no session at all.

`j` `k` `↑` `↓` move the rail's own cursor whenever the pane does not have
focus. Moving onto a train with a live session lazily spawns a viewer for
it — the same `claude --resume <sessionId>` that `s` opens from the Trains
tab — in that train's worktree; moving onto one with nothing to view just
shows the reason where the terminal frame would be, and moving back onto it
later retries cleanly rather than remembering the old failure. A viewer stays
resident once spawned: looking away never stops it, so switching between
trains is instant on the way back. yard still never spawns a session for a
train that does not have one — the rail only ever opens a second client onto
a session that is already running.

`enter` gives the selected pane focus, same as before; the release chord gives
it back. `r` and `R` now act on whichever pane the rail has selected, not
always the orchestrator.

### Crews

Below the trains, under the `CREWS` header, sit yard's two resident agents:
`yard-crew` and `maintenance-crew`. Neither has a worktree or a lane behind
it, so neither lazily spawns the way a train's viewer does — a crew only ever
runs if you start it.

`s` starts the selected crew as a hosted pane — `claude --agent yard-crew
--continue` or `claude --agent maintenance-crew --continue` by default — or
just focuses it if it is already running; a live crew is never restarted out
from under itself. `x` stops it: the child is killed immediately, with no
confirmation, and its pane is evicted outright rather than left behind in a
stopped state. That eviction is the point — a stopped crew does not come back
with `r`, because there is no pane left for `r` to restart. Starting it again
is what `s` is for. On any row that is not a crew's, both keys decline with a
notice instead of acting on the wrong pane.

A crew started this way is a hosted pane child, exactly like the
orchestrator: it dies the moment yard quits. That is the same trade the
orchestrator already makes, and it is mitigated the same way — the default
command carries `--continue`, so starting the crew again picks its
conversation back up instead of beginning cold. yard only ever stops a crew it
started itself: a resident you launched by hand, in your own terminal, is
never touched, because yard only ever signals children it hosts — the same
carve-out the Terminal tab already relies on, not a new write path.

Override either resident's command the same way `--term` overrides the
orchestrator's:

```bash
yard --yard-crew "claude --agent yard-crew --model opus"
yard --maintenance-crew ""   # empty means "no override" -- keeps its own default
```

Unlike `--term`, an empty value here does not fall back to `$SHELL`: a crew is
a specific identity, not an arbitrary hosted terminal, so leaving the flag
empty just keeps that resident's own default command.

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

Mouse input reaches the pane while it has focus, so mouse-driven programs in
it respond to clicks and the wheel. yard itself does nothing with the mouse,
and a program that never asked the terminal for mouse reporting is sent
nothing.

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

If you update the binary by hand instead of via `make install`, copy to a temp
name and rename into place rather than copying straight over the old binary:

```bash
cp yard ~/.local/bin/yard.new && mv -f ~/.local/bin/yard.new ~/.local/bin/yard
```

Copying directly onto an existing signed binary's inode leaves the kernel's
code-signature cache stale, and the next run of it gets killed (exit 137)
even though `codesign -v` still reports the file valid. Going through a temp
name and an atomic rename also means a copy that fails partway leaves the
previous working binary in place instead of no binary at all.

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
yard --term "$SHELL"      # what the Conductor tab runs
yard --release-key ctrl+f # chord that leaves the Conductor tab
yard --yard-crew "..."        # override yard-crew's command (empty keeps its default)
yard --maintenance-crew "..." # override maintenance-crew's command (empty keeps its default)
```

`--all-repos` discovers repos from every live session's cwd (plus the one you
started in). Each repo is its own railyard: the Trains tab groups by railyard
and the Cars tab gains a REPO column. The Conductor tab stays pinned to the
railyard you started in either way — it hosts one child process, not one per
repo.

### Keys

| key | |
|---|---|
| `1` `2` `3` `tab` | switch between Trains, Cars and Conductor |
| `j` `k` `↑` `↓` | move; on the Conductor, moves the rail selection |
| `g` `G` | top / bottom |
| `enter` | detail for the selected row; on the Conductor, focus the selected pane |
| `s` | open the selected train's Claude session in the Conductor; on the Conductor's rail, start the selected crew, or focus it if already running |
| `/` | filter cars (`esc` clears) |
| `r` | refresh now; on the Conductor, restart the selected pane |
| `?` | help |
| `q` | quit |
| `ctrl+x` | take focus back from the selected pane (`--release-key`) |
| `r` / `R` | restart the selected pane, resuming / fresh |
| `x` | on the Conductor, stop the selected crew (kills only the child yard started) |

## Tagging beads onto lanes

A branch holds many beads, so the bead carries the branch — not the reverse:

```bash
bd update <bead-id> --set-metadata branch=feat/manifest-run-sheet
```

Anything untagged shows up in the Cars tab with an em-dash lane and in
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
