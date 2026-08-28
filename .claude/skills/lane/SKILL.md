---
name: lane
description: Open, crew, or retire a yard lane — tag the bead that names its job, then cut the branch and worktree and start the Claude session inside it together at departure, and tear the whole thing down once the work has landed. Use when the user says "hook up a train", "add a lane for <bead>", "get the trains rolling", "crew that lane", "remove <branch>", or "that lane is done".
---

# lane

A lane is a branch, the worktree checked out on it, the Claude session sitting
in that worktree, and the beads tagged onto the branch. All three share one
slug, so they read as the same thing everywhere.

`agents/yard.md` covers reading lane state, tagging, and dispatching. This
skill is the lifecycle: how a lane comes into being and how it goes away.

## Tag

Tag the one bead that names the lane's job. This is the parked state: a lane
can sit tagged — no worktree, no session — for as long as priority or
dependencies hold it back.

A parked lane is invisible to the dashboard: `internal/yard/lane.go` only
builds a lane from a live worktree, so a bead tagged with no worktree surfaces
as an untagged bead, not as a lane. The orchestrator currently reads that
signal as a lane that was merged and cleaned up while its bead stayed open —
worth raising with the user — so expect a parked lane to be raised as an
anomaly until the dashboard learns to represent this state.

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

Nothing below this line happens until departure — a leaseholder's radio call,
or whatever else signals the crew is about to start work.

## Open

Open and Crew happen together, at departure — not when the bead is tagged.
Cutting a worktree takes seconds; there is nothing to save by doing it early,
and a worktree sitting uncrewed reads as a parked train and pollutes the
lease/territory picture triage computes from worktree state.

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

## Crew

A lane with no session is a parked train. Start one as a detached background
session, working directory set to the lane's worktree:

```bash
cd <worktree-path> && claude --bg '/deliver <bead-id>' --agent conductor
```

No TTY needed — `--bg` handles that itself. Verified by a probe on
2026-08-28: the session survives its parent shell, reparented to the claude
daemon (`TTY=??`); the CLI writes `~/.claude/sessions/<pid>.json` with a
`sessionId` and a working `messagingSocketPath`; and the session shows up in
`yard --json` joined to the tracked worktree — `kind: bg` surfaces with no
yard code change.

`--agent conductor` is what makes the lane radio the orchestrator instead of
being polled (see `agents/conductor.md`). Check it resolves **before**
crewing — `test -e ~/.claude/agents/conductor.md` — because with a background
session a resolution failure is even less visible than before: there is no
window at all for anyone to notice it in. If it is missing, point the user at
the README's symlink first; crewing a bare `claude` instead leaves a
watch-only lane that looks identical to a crewed one in `yard --json`, so say
so plainly if that is what you did.

Do not call the lane crewed until registration is confirmed: check that
`~/.claude/sessions/<pid>.json` exists, or that `yard --json` shows the
session joined to the lane's worktree. A `yard --plain` check showing a
session name rather than `-` is still a fine way to look, but the
registry/JSON check is the criterion.

The user watches a crewed lane through the session rail on yard's Conductor
tab — a narrow column down the left listing the orchestrator first, then
every train. There is no window to notice a stalled session in; the
conductor agent is what makes that safe, radioing the orchestrator instead of
waiting to be noticed. The rail hosts a real client, though: moving the rail
cursor onto the lane's train lazily spawns a viewer for it —
`claude --resume <sessionId>` in that train's worktree, a second client on
the session's transcript rather than the process itself — and `enter` gives
it focus, which is how a human answers a checkpoint or permission prompt.
From a plain terminal, `claude attach <jobId>` — as the CLI documents — does
the same.

The jobId comes from `claude agents`, which lists live sessions — pass
`--all` to include ones that have already stopped. To stop a background
session:

```bash
claude stop <jobId>
```

This vacuums the process, its registry file, key file, and socket — runtime
artifacts only. The conversation itself is kept and resumable with
`claude attach <jobId>`, per the CLI's own documentation; that part was not
covered by the probe.

Spawning needs write access to `~/.claude/jobs`, which the default agent
sandbox denies — the first attempt fails with `EPERM`. Re-run outside it.

Permission prompts for tool-using background tasks are unverified by the
probe above. When crewing a lane whose work will need interactive permission
grants, treat that path as unproven and say so when reporting the lane
crewed.

## Retire

**A worktree should not persist unattended.** One exists only as a lane about
to be crewed or currently crewed, or one mid-teardown after its work landed.
Test disposability by the working tree, not the commit graph: a worktree with
no live session, no in-flight bead, and no content of its own — whether
because it never got commits ahead of main or because the commits it has
already landed — should not exist.

**Check content, not commit counts.** A squash-merged branch reads as ahead of
main by every commit it ever had, while containing nothing new — and a plain
`git diff` against main is only reliable when the branch is not behind main.
On a branch that is behind, main's own later changes render as reversals in
that diff: the same sweep found three strays tens of commits behind their
base, where a single-commit branch's diff against base showed "60 files, 1357
insertions, 2978 deletions." `git cherry` looks like the fix — it compares
commits by patch id, so it claims to hold up regardless of how far behind the
branch is — but a squash merge collapses every commit of a branch into one
commit whose patch id matches none of the originals. On a multi-commit branch
that was squash-merged, `git cherry` marks every commit `+` (not upstream) and
reports work that landed as if it never did. Compare trees instead — it does
not care how the merge happened:

```bash
git -C <worktree> rev-list --left-right --count main...HEAD   # says 1  5
git -C <worktree> merge-tree --write-tree main HEAD           # says 4a1b2c3...
git -C <worktree> rev-parse main^{tree}                       # says 4a1b2c3..., same oid
```

Requires git 2.38+ for `merge-tree --write-tree` (this project runs 2.54).
Identical tree oids mean merging the branch into main would change nothing —
the content already landed, squash-merged or not. Different oids mean it did
not land — stop and ask.

**Check the tree is clean before removing anything, on either path above** —
zero commits ahead or content confirmed landed:

```bash
git -C <worktree> status --porcelain
```

Zero commits ahead is not enough on its own, and neither is a confirmed
landing: a live sweep found a real worktree with nothing ahead of main still
holding uncommitted work (a modified file and an untracked probe), and `-f`
below exists precisely to force past that kind of guard. Anything holding
uncommitted content, tracked or not, is a stop-and-ask, not a sweep target —
check this immediately before every removal, not only when nothing is ahead
of main.

```bash
wt remove -y --foreground -f <branch>
```

`-f` is needed because the generated `.envrc` is untracked and wt refuses to
remove a worktree with untracked files — that is what makes the clean-tree
check above load-bearing rather than optional. Add `-D` only for a
squash-merged branch, whose commits are not ancestors of main and which plain
`-d` will refuse. A lane that never committed needs neither.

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
