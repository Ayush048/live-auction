# How to run a phase

Each `PHASE-N.md` is a self-contained spec. Hand one phase to the implementation model per
session — never more than one, and never the roadmap as a whole.

## The prompt

```
Implement Phase N of this project.

Read AGENTS.md first, then docs/phases/PHASE-N.md, and implement it exactly.
Reference docs/ARCHITECTURE.md and docs/FRONTEND.md for design detail.

Do not implement anything from a later phase.
Do not add dependencies that are not listed.
Run every verification command in the acceptance criteria and report the real output.
If a criterion fails, fix it rather than explaining it away.
If the spec is ambiguous or wrong, stop and say so instead of guessing.
```

## Why one phase per session

Each spec assumes the previous phase exists and is correct. A model given several phases at
once tends to build a thin version of all of them rather than a complete version of the
first, and the acceptance criteria stop being meaningful.

## Checking the work

Before accepting a phase, run the acceptance criteria yourself. Models frequently report
criteria as passing without having executed them — the Phase 1 and Phase 4 concurrency
tests in particular, which take real effort to run properly.

Then check the four rules that smaller models break most often, because each produces a bug
that is invisible until the system is under load:

1. **Events published inside the transaction** instead of after commit. Grep the bid path
   for `Publish` between `BEGIN` and `COMMIT`.
2. **Blocking sends** — `c.send <- data` with no `default` case. Grep for `send <-`.
3. **Missing `seq` tracking** on the client, so reconnects can apply stale events.
4. **`FOR UPDATE` quietly replaced** with a version check or an application mutex.

## When something is wrong

Point at the specific criterion rather than describing the symptom:

```
Phase N, criterion 6 fails: <what you observed>.
Fix it without weakening the criterion or changing the spec.
```

Resist accepting a phase with a criterion marked "mostly working". Phase 5 depends on Phase
4's reconnection being exactly right, and a weakness carried forward is much more expensive
to find later than to fix now.
