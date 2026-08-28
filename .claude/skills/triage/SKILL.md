---
name: triage
description: Put trains on tracks with the least conflict — decide which loose beads get lanes, in what order, on what base, and when to hold. The track-lease model: a lane is a lease on territory, granted by the Assistant Train Master, escalated to the Train Master when contended. Use when assigning work to lanes, when the user says "triage the pool", "which of these can run", "get more trains rolling", or before crewing anything while other lanes are live.
---

# Triage

Trains require clear track. A collision here is two lanes editing the same
files, and it is discovered at merge — long after both crews have done the
work twice or wrongly. Triage exists to grant track *before* a train moves.

## The lease model

A lane is a **lease on territory**: the set of files and subsystems its beads
will touch, held from when the lane is crewed until its work lands on main
and the lane is retired. The Assistant Train Master grants leases; the Train
Master resolves contention the ATM cannot.

The lease record is the tracker itself — `branch=` metadata says who holds a
lease, and the lane's tagged beads say what territory it covers. There is no
separate registry to drift out of date.

**Compute territory before granting anything:**

```bash
# what a live lane has already touched
git -C <lane-worktree> diff <base>...HEAD --name-only
# what it will still touch: read its remaining beads' descriptions
bd list --metadata-field branch=<branch> --json --limit 0
```

A candidate bead's territory comes from its description; when the description
does not say, read the code it names. A bead whose territory cannot be
determined does not get a lease — investigate first or ask.

## Granting

- **Clear track** — no file overlap with any live lease → cut, tag, crew
  (see the `lane` skill). Say what territory the lease covers when reporting.
- **Overlap with a live lease** — never grant a parallel lease on the same
  files. Choose, in order of preference:
  1. **Hold**: queue the bead behind the leaseholder; record on the bead why
     and behind whom (a territory note saves the next triage pass).
  2. **Stack**: base the new lane on the leaseholder's branch when the work
     *extends* what the leaseholder is building. Stacking trades start time
     for a rebase burden if the base changes under review — the TM decides,
     because the burden lands at merge time, which is theirs.
  3. **Adopt**: the leaseholder takes the bead into its own lane. This widens
     an authorized PR scope, which is always the TM's call, never the ATM's.
- **Ambiguous or contended** — two beads of equal priority want the same
  track, or territory cannot be settled: escalate to the TM with the options
  laid out. Do not guess; a wrong lease costs more than the question.

## Ordering

- **Priority first.** Higher-priority trains get leases first. A P1 may take
  the track a P3 was queued for — but never by breaking a lease already
  granted; running lanes are not interrupted for priority.
- **Dependencies gate departure.** A bead blocked in the tracker does not get
  a lane, whatever its priority. When work in one lane needs another lane's
  *shape* (not its merge), the departure signal is the leaseholder's radio
  call that the shape is stable — agree on that signal explicitly when the
  lease is granted, and pre-stage the dependent lane so departure is
  immediate: tag the bead and agree the signal, nothing more. Cutting a
  worktree takes seconds and there is nothing to save by doing it early — it
  is cut, and the lane crewed, only once the signal fires (see the `lane`
  skill's Tag and Open sections). The rule runs in reverse too: a worktree
  with no live session, no in-flight bead, no commits ahead, and a clean
  tree should not exist — see the `lane` skill's Retire section for the
  check.
- **Small independent work rides early.** Single-bead lanes on clear track
  (docs, tooling, leaf-file bugs) cost nothing to run alongside epics and
  clear the pool. Batch bugs that will *review well together* onto one train
  rather than cutting a lane per bead.

## Communication

Trains in adjacent territory hear about each other from the ATM — location
and speed, both ways. When a new lease borders a live one, tell both
conductors what the other is touching and which rule resolves a meeting
(usually: second to land re-syncs). When a lane's landing moves main under
another lane's feet, radio the affected conductor with the commits and the
files. A conductor should never learn about a neighbouring train at merge
time.

## What this is not

Triage grants track; it does not drive trains. Scope widening, loosening
cautionary limits, merges, and teardown stay with the Train Master at every
step. And a lease is not a claim on beads — the crew claims its own work;
the lease only says no other train will be on those files.
