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

The TUI has no keybinding that mutates anything — no tagging, no dispatch, no
git. That is deliberate: it makes the dashboard safe to leave running, and it
puts every dangerous operation in one reviewable place. To act, talk to the
`yard` agent (see `agents/yard.md`), which tags beads, dispatches instructions
to lane sessions via `SendMessage`, and reports what needs you.

## Install

Requires Go 1.24+, plus [`bd`](https://github.com/steveyegge/beads) and `git`
on `PATH`.

```bash
go install github.com/zachdrever/yard@latest
```

Or from a clone:

```bash
go build -o ~/.local/bin/yard .
```

### The orchestrator agent

Agents are per-repo unless installed globally, and you will want this one
everywhere:

```bash
ln -s "$PWD/agents/yard.md" ~/.claude/agents/yard.md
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
yard --interval 2s        # refresh cadence (default 5s)
```

### Keys

| key | |
|---|---|
| `1` `2` `tab` | switch between Lanes and Beads |
| `j` `k` `↑` `↓` | move |
| `g` `G` | top / bottom |
| `enter` | detail for the selected row |
| `/` | filter beads (`esc` clears) |
| `r` | refresh now |
| `?` | help |
| `q` | quit |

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
