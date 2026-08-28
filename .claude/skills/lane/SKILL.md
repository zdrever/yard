---
name: lane
description: Open, crew, or retire a yard lane — cut the branch and worktree, tag the bead that names its job, start the Claude session inside it, and tear the whole thing down once the work has landed. Use when the user says "hook up a train", "add a lane for <bead>", "get the trains rolling", "crew that lane", "remove <branch>", or "that lane is done".
---

# lane

A lane is a branch, the worktree checked out on it, the Claude session sitting
in that worktree, and the beads tagged onto the branch. All three share one
slug, so they read as the same thing everywhere.

`agents/yard.md` covers reading lane state, tagging, and dispatching. This
skill is the lifecycle: how a lane comes into being and how it goes away.

## Open

```bash
wt switch --create feat/<slug> --yes
```

`--yes` is not optional from an agent. The project's pre-start hooks shell out
(`go mod download`, and the `.envrc` that points `BEADS_DIR` at the main
worktree's database) and wt wants approval for both. Without the flag it fails
with `Cannot prompt for approval in non-interactive environment`.

Name the branch after the work, not the bead: `feat/tui-cockpit`, not
`feat/yard-gcm`. The bead id lives in the tag, and bead ids do not belong in
branch-adjacent prose that ends up in commits or PRs.

## Tag

Tag the one bead that names the lane's job:

```bash
bd update <bead-id> --set-metadata branch=feat/<slug>
```

The same bead can carry the lane's autonomy at tagging time:

```bash
bd update <bead-id> --set-metadata limits=clear   # restricted | cautionary | clear
```

Absent means `cautionary`, so set it only when the user wants this lane
watched more closely or let run. `agents/conductor.md`'s "Cautionary limits"
section is the contract; loosening to `clear` is the user's call, not yours.

**For an epic, tag the epic and stop.** `/deliver` decides PR sequencing with
the user and cuts its own per-feature branches; pre-tagging every child onto
one branch fights it and produces a lane that claims work it will never do.

To untag, use `--unset-metadata branch` — it removes the key outright. Do not
use `--set-metadata branch=`, which sets an empty string that reads as
untagged but leaves the key behind.

Clearing a stale claim is three fields, not one:

```bash
bd update <bead-id> --status=open --assignee="" --unset-metadata branch
```

`started_at` survives this and `bd show` keeps rendering a `Started:` line on
an open bead. That is cosmetic; there is no flag to reset it, so do not
pretend otherwise.

## Crew

A lane with no session is a parked train. Starting one needs a real TTY, which
an agent does not have, so shell out to the terminal emulator:

```bash
/usr/bin/osascript <<'END'
tell application "Terminal"
  activate
  do script "cd <worktree-path> && claude --agent conductor '/deliver <bead-id>'"
end tell
END
```

`--agent conductor` is what makes the lane radio the orchestrator instead of
being polled (see `agents/conductor.md`). Check it resolves **before**
crewing — `test -e ~/.claude/agents/conductor.md` — because a resolution
failure happens inside the new window where nobody is reading. If it is
missing, point the user at the README's symlink first; crewing a bare
`claude` instead leaves a watch-only lane that looks identical to a crewed
one in `yard --json`, so say so plainly if that is what you did.

Two constraints:

- **This is Terminal.app only.** Check `TERM_PROGRAM` first; iTerm, Ghostty
  and WezTerm each need their own scripting dialect.
- **Apple events are blocked in the agent sandbox.** The failure is
  misleading — `Terminal got an error: Application isn't running. (-600)`
  while Terminal is plainly running, alongside `Connection Invalid error for
  service com.apple.hiservices-xpcservice`. Re-run outside the sandbox.

Do not spawn a session onto a detached pty instead. It registers and is
addressable by `SendMessage`, but the user can never attach to it, and
`/deliver` stops at checkpoints expecting a human — so it stalls out of sight.
`yard-9el` tracks doing this properly, with an upstream report path.

Give the session a few seconds, then confirm with `yard --plain` that the lane
shows a session name rather than `-`.

## Retire

**Check content, not commit counts.** A squash-merged branch reads as ahead of
main by every commit it ever had, while containing nothing new:

```bash
git -C <worktree> rev-list --left-right --count main...HEAD   # says 1  5
git -C <worktree> diff main HEAD --name-only                  # says nothing
```

An empty diff means it landed. A non-empty diff means it did not — stop and
ask.

```bash
wt remove -y --foreground -f <branch>
```

`-f` is needed because the generated `.envrc` is untracked and wt refuses to
remove a worktree with untracked files. Add `-D` only for a squash-merged
branch, whose commits are not ancestors of main and which plain `-d` will
refuse. A lane that never committed needs neither.

`wt` removes the directory but its branch delete fails —
`cannot delete branch ... used by worktree at ...` — because the stale
registration is still in `.git/worktrees/`. Finish by hand:

```bash
git worktree prune -v
git branch -d <branch>      # -D if squash-merged
```

The prune writes inside `.git/`, which the sandbox denies with
`Operation not permitted`. Re-run outside it.

## What stays the human's

Removing a lane destroys work if the merge check was wrong, so `wt remove`,
branch deletion and force deletion happen **only when the user has asked for
that specific lane**. Never as tidy-up you decided on. Everything in
`agents/yard.md` under "What you must not do" still holds: no merges, no PR
operations, no closing another agent's bead.
