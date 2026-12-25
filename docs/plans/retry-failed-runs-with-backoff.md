# Plan: retry a failed run with backoff

## What and why

`VISION.md` "## Next" (lines 116-122) lists exactly one unfinished roadmap item:

> **Retry a failed run.** Retry a run that failed with backoff, not only one whose runner
> was lost.

Everything else in the roadmap is already shipped (PR Steward, loops, gates, webhooks,
retention), there is no ROADMAP/TODO file, and `CHANGELOG.md` has no "Unreleased" section.
Today only a *lost runner* is requeued: `decide` in `internal/engine/engine.go:1320-1352`
maps `RunInterrupted` → `StateWorking`, and every other failure → `StateFailed`, which is
terminal (`TestEveryJobEndsDoneOrFailed`, `internal/engine/engine_test.go:410-413`). So an
infra-shaped failure — a step that errored, a run that timed out, a run that ended with no
report at all — leaves a job `failed` waiting for a person to press "rerun", even though a
plain rerun is exactly what fixes it (`docs/designs/failure-fixer.md` §Problem class 1:
"Infra / transient … A plain rerun fixes these").

The next logical step is therefore **engine-side automatic retry of transient failures,
with a backoff delay, bounded by the attempt cap that already exists**. When a run ends
failed with no report and the job still has attempts left, the control plane keeps the job
`working`, writes a timeline message naming the failure and the retry, and refuses to queue
the next run until the backoff has passed. When the cap is reached the job ends `failed`
exactly as it does today, so nothing that a human currently has to do about a genuinely
dead job changes.

Baseline measured on this branch: `go test -race ./...` passes (1843 tests, 23 packages).

## Design decisions

1. **Which failures are retryable: "failed with no report".** The engine has no error
   taxonomy, and the fixer's string list (`docs/designs/failure-fixer.md`) is deliberately
   outside the engine. A run that produced an agent report (`failed`, `no_change`) is the
   agent's verdict — that is a semantic failure and belongs to a person. A run that ended
   `RunFailed`, `RunTimedOut` or `RunInterrupted` *without* a report is infra-shaped, so it
   is retried. This is the same split `decide` already makes between the `report != nil`
   branch and the `"The run ended without a report: "` branch.
2. **The delay is a durable column, not an in-memory timer.** Cloud Run replicas restart
   constantly (`docs/cloud-run.md`), so an in-process schedule would lose the backoff. One
   additive column, `tickets.retry_after TEXT`, written by `applyTransition` and checked by
   `TicketsAwaitingRun` — the only place a job is ever queued (`advance`, engine.go:409).
   There is no due-time scheduling anywhere today: `TicketsAwaitingRun` (store.go:2211) and
   `ClaimRun` (store.go:2341) have no time predicate, so this is genuinely new.
3. **Reuse the existing attempt cap.** `maxAttempts = 3` (engine.go:26-28) counted by
   `Store.TurnsSinceHuman` already bounds runs per human input. A retry consumes that cap;
   no second counter. That keeps "a job cannot run forever" true and keeps the "Stopped
   after 3 attempts" message that tests and users already know.
4. **Retry fresh, not resume-from-step.** Checkpoints are deleted when a run ends failed
   (store.go:2571-2581), and resume-from-step is already a human-facing feature
   (`Store.RerunFromStep`). `failure-fixer.md` §2 rule 2 explicitly separates "retry as-is"
   from "artifact recovery". Resume-on-retry is a follow-up ticket.
5. **Constants, not config.** No `retry.backoff_seconds` key in v1: nothing asked for
   tunability, and the repo has a precedent for a constant with a 5-minute ceiling
   (`maxBackoff = 5 * time.Minute`, internal/sources/tracker.go:17-18). Backoff is 30s for
   the first retry, 60s for the second.
6. **Lost runners get the backoff too.** The roadmap line says retries "with backoff", and
   today a lost runner is requeued on the next tick (~1s), which hammers a runner that keeps
   dying. Same code path, same delay.
7. **A transition clears the delay.** `applyTransition` writes `retry_after` from the
   transition, so any transition without a `RetryAfter` (a human rerun, a cancel, a gate
   decision, a final failure) clears it. This reuses the existing `clearResume` idea at
   store.go:2064-2107 and means no extra "clear the schedule" code paths.
8. **No UI change.** The job stays `working` during the wait, and `needsPerson`
   (internal/engine/notify.go:118-121) only fires on `failed`, so a job waiting out a
   backoff correctly does not alert anyone. A "Retrying" badge is out of scope.

## Subtasks

| # | Title | Files | Depends on |
|---|---|---|---|
| 1 | Store: a durable "run this job no earlier than X" | `internal/tickets/store.go`, `internal/tickets/postgres.go`, `internal/tickets/store_test.go` | — |
| 2 | Engine: decide to retry, and when | `internal/engine/engine.go`, new `internal/engine/retry_test.go`, `internal/engine/engine_test.go`, `internal/engine/notify_test.go` | 1 |
| 3 | End-to-end proof that a flaky job recovers on its own | new `internal/e2e/retry_test.go` | 2 |
| 4 | Docs: the roadmap line, and what shipped | `VISION.md`, `docs/factory.md`, `docs/run-api.md`, new `docs/designs/retry-failed-runs.md` | — |

Subtasks 1 and 4 run in parallel. 2 follows 1 because it needs the `Transition.RetryAfter`
field and the store predicate to exist. 3 follows 2 because it is the acceptance test for
the behaviour, not its implementation. File sets do not overlap.

### 1. Store: schedule a run for a later time

Add `retry_after TEXT` to `tickets` in both dialects — SQLite through the `addColumns`
chain in `internal/tickets/store.go` (the pattern at lines 613-660), PostgreSQL through a
new migration version (the list currently ends at `version: 13` in
`internal/tickets/postgres.go`) with `ALTER TABLE tickets ADD COLUMN IF NOT EXISTS
retry_after TEXT`. Expose it as `Ticket.RetryAfter *time.Time`, add it to `ticketColumns`
and `scanTicket`, add `RetryAfter *time.Time` to `Transition` (store.go:438-465), and have
`applyTransition` write it — setting the value when a transition carries one, clearing it
whenever it does not. Make `TicketsAwaitingRun` skip tickets whose `retry_after` is later
than `s.now()`, using the same `IS NOT NULL AND <=?` + `stamp(now)` style as `ExpireGates`
(store.go:1686-1690) so both dialects share one query.

Verify: `go test -race ./internal/tickets/...` then `go test -race ./...`. New tests in
`store_test.go`: a working ticket with a future `retry_after` is not listed by
`TicketsAwaitingRun`; after `SetClock` moves past it it is listed; a human transition
(rerun or cancel) clears it; a transition that sets it survives a tick that does not run
the job.

### 2. Engine: retry transient failures with backoff

In `Complete`'s transition construction, when an agent run on a working ticket would end
`StateFailed` and there is no report, and the job has attempts left
(`TurnsSinceHuman` < `maxAttempts`, read before the run is recorded so the current run is
counted), make the transition `StateWorking` with `RetryAfter = e.now() + backoff` and a
message naming both the failure and the retry, e.g.
`The run ended without a report: exit status 1. Retrying automatically in 30s (attempt 1
of 3).`. Give the `RunInterrupted` branch the same delay. When the cap is reached, the job
goes `failed` with a message that still starts with "Stopped after 3 attempts" (drop the
"because the runner was lost each time" clause, since the causes can now be mixed). Do not
retry: a run that ended with a report, a gate with no timeout on an automation
(`automationNoTimeout`), a missing preset, or a job whose attempts are spent.
Update the three tests that assert immediate requeue —
`TestStoppedRunnerRequeuesWithoutBotheringAPerson` (engine_test.go:418),
`TestALostRunnerIsRetriedAtMostThreeTimes` (engine_test.go:440), and the
"lost runner maxAttempts in Tick" case in notify_test.go:382 — to advance the store clock
past the backoff (`e.Store.SetClock`, the pattern in engine/gate_test.go:24) before the
next `Tick`.

Verify: `go test -race ./internal/engine/...`, `go test -race ./...`,
`go vet ./...`, `just format-check`, `just staticcheck`.

### 3. End-to-end proof

`internal/e2e/retry_test.go`, following `internal/e2e/rerun_test.go`: a preset with a step
that fails the first time (marker file trick) and succeeds afterwards, started with
`startWith(t, options{factory: ...})` and `POST /machinist/run`. What must be true, with
no `POST /machinist/jobs/{id}/rerun` call anywhere in the test: the job's timeline contains
the retry message, a second agent run is recorded, and the job does not end `failed` after
the first attempt. Assert the retry message and the number of runs; take the end state from
what the shipped factory actually produces for that preset rather than forcing one.

Verify: `go test -race ./internal/e2e/...` (this package needs `go build ./...` for the
binary it runs), then the full `just check`.

### 4. Docs

- `VISION.md`: remove the "Next" item, and add the shipped behaviour to "Where it is" next
  to the existing "Runs that stall stop" bullet. Also fix line 41 — "There are no loops,
  branches or parallel steps inside a pipeline" is now factually wrong (loops shipped:
  `internal/runner/loop.go`, `examples/pipelines/review-loop.yaml`, `docs/factory.md:86,307`).
- `docs/run-api.md` (around line 114, "A run whose runner is lost is retried, at most three
  times in all") and `docs/factory.md` "### PR Steward" (578-592): one sentence each on
  automatic retry of runs that failed without a report, the backoff, and the cap.
- Short spec `docs/designs/retry-failed-runs.md` in the existing Engineering Spec format
  (Author / Status / Date / Issues / Baseline, then Summary), status `Implemented`.

Verify: no Go code touched; `just check` still passes since docs are not compiled.

## Resolved (auto) — questions that could not be asked

- Resolved (auto): which failures count as retryable? — Only runs that ended failed with
  no report, plus interrupted/lost-runner runs, because the engine has no error taxonomy
  and a report is the agent's verdict (engine.go:1341-1352; failure-fixer.md §1).
- Resolved (auto): should backoff be configurable? — No, constants in v1
  (30s/60s, capped at 5 minutes like tracker.go's `maxBackoff`); nothing asked for a knob.
- Resolved (auto): durable schedule or in-memory? — A column on `tickets`, because Cloud
  Run replicas restart and would lose an in-memory timer (docs/cloud-run.md).
- Resolved (auto): resume from the failed step or start fresh? — Fresh: checkpoints are
  deleted on a failed transition (store.go:2571-2581) and resume-from-step is a human
  feature (`Store.RerunFromStep`).
- Resolved (auto): does this conflict with the fixer automation? — No. The fixer claims
  only `failed` jobs (`tickets_http.go:646-660`); engine retries happen before a job ever
  reaches `failed`.
- Resolved (auto): is a "Retrying" badge needed? — Not for correctness; the job stays
  `working` and the timeline message records the retry. Badge/step-path UI is out of scope.
- Resolved (auto): existing tests that assert instant requeue will need the fake clock
  advanced — that is part of subtask 2, not a regression.
- Resolved (auto): no hand-written CHANGELOG entry; `just release-notes <version>`
  generates it from commits at release time.

## Assumptions

- The job-level attempt cap (3 agent runs since the last human input) is the retry bound;
  no new counter.
- Retryable means "no report", not a parsed error string.
- Backoff is 30s then 60s; no config key in v1.
- `retry_after` lives on `tickets`, not on `runs`.
- Lost-runner retries also wait, since the roadmap asks for retries "with backoff".
- The stale "no loops" sentence in VISION.md is corrected while editing that file.

## plan.json

```json
{
  "task": "retry-failed-runs-with-backoff",
  "repo": "MorenoS96/machinist",
  "summary": "VISION.md's only remaining roadmap item is \"Retry a failed run ... with backoff, not only one whose runner was lost\". Today only a lost runner is requeued; any other failure ends the job failed and waits for a person. Add engine-side automatic retry for runs that ended failed with no report (step error, timeout, no report, lost runner): keep the job working, write a timeline message naming the failure and the retry, and hold the next run back until a backoff has passed, using the existing maxAttempts=3 cap. The delay is a new additive tickets.retry_after column so it survives Cloud Run restarts. Four subtasks: the store column and due-time predicate, the engine retry decision plus its unit tests, an end-to-end test proving a flaky job recovers with no human rerun, and the docs/roadmap update.",
  "open_questions": [],
  "subtasks": [
    {
      "id": 1,
      "title": "Store: schedule a run for a later time (tickets.retry_after)",
      "prompt": "Work in the machinist repo (Go, SQLite + PostgreSQL storage in internal/tickets). Goal: a job can be told 'do not run me again before time X'.\n\n1. Add an additive column `retry_after TEXT` to `tickets` in both dialects: in internal/tickets/store.go follow the existing `addColumns(db, \"tickets\", ...)` chain (around lines 613-660); in internal/tickets/postgres.go add a new migration version with `ALTER TABLE tickets ADD COLUMN IF NOT EXISTS retry_after TEXT` (the list currently ends at version 13).\n2. Expose it as `RetryAfter *time.Time` on the `Ticket` struct: add the column to `ticketColumns` and to `scanTicket` (timestamps are stored via the existing `stamp()` helper; see how `gate_timeout_at` is scanned elsewhere).\n3. Add `RetryAfter *time.Time` to the `Transition` struct (store.go:438-465) and have `applyTransition` (store.go:2064+) write `retry_after` from it: set the value when the transition carries one, and clear it (NULL) whenever it does not, so any human action or final state clears the schedule. Follow the existing `clearResume` handling as the model.\n4. Make `TicketsAwaitingRun` (store.go:2211) skip tickets whose `retry_after` is in the future, using one query for both dialects, in the same style as `ExpireGates` (store.go:1686-1690): `AND (t.retry_after IS NULL OR t.retry_after <= ?)` bound to `stamp(s.now())`.\n\nDo not touch internal/engine, internal/runner, internal/controlplane/web, config, or the fixer endpoints.\n\nWrite the tests in internal/tickets/store_test.go (use `store.SetClock` for a fake clock, as in internal/engine/gate_test.go): (a) a working ticket with a future retry_after is NOT returned by TicketsAwaitingRun; (b) after the clock moves past it, it is; (c) a transition that sets retry_after is stored, and a later transition without one clears it; (d) a human rerun or cancel clears it.\n\nVerify with: `go test -race ./internal/tickets/...`, then `go test -race ./...`, `go vet ./...`, `just format-check`, `just staticcheck`. Postgres tests need DATABASE_URL and are skipped without it; make sure the SQLite path is green. Commit on the task branch. Add result.md naming what you did."
    },
    {
      "id": 2,
      "after": 1,
      "title": "Engine: retry a run that failed with no report, with backoff",
      "prompt": "Work in the machinist repo. The interface subtask 1 provides (and which will be on the task branch before you start): `Transition.RetryAfter *time.Time` in internal/tickets/store.go, a `retry_after TEXT` column on `tickets`, and a due-time filter in `TicketsAwaitingRun`. If those are not yet present in your clone, add exactly those names as subtask 1 describes before writing the engine code, so the two subtasks still meet.\n\nRequirements (what must be true, not how):\n- In `Complete` (internal/engine/engine.go, ~622-800) and the `decide` table (~1320-1352), when an agent run on a working ticket ends failed and produced NO report (status RunFailed, RunTimedOut, or the `RunInterrupted`/lost-runner path), and the job still has attempts left, the job stays `working` and is scheduled to run again after a backoff: `RetryAfter = e.now() + backoff`, where backoff is 30s for the first retry and 60s for the second (constants, no config key). Count attempts with `e.Store.TurnsSinceHuman(ctx, ticket.ID)` read BEFORE the run is recorded, so the current run is included; cap is the existing `maxAttempts = 3` (engine.go:26-28).\n- The timeline message must name both the failure and the retry, e.g. `The run ended without a report: exit status 1. Retrying automatically in 30s (attempt 1 of 3).`\n- When the cap is reached the job ends `failed` as it does today, with a message that still starts with \"Stopped after 3 attempts\" (remove the \"because the runner was lost each time\" clause, since causes can now be mixed). Keep the guard in `advance` (engine.go:409-421) as a safety net.\n- Do NOT retry: a run that ended with an agent report (outcome `failed` or `no_change`), an automation gate with no timeout (`automationNoTimeout`), a ticket whose preset is missing, or a job whose attempts are spent.\n- A retried job must not alert a webhook: it stays `working`, and needsPerson (internal/engine/notify.go:118-121) only fires on `failed`. Add a test proving this.\n\nDo not touch internal/runner, internal/ship, internal/controlplane/web, the fixer claim API, or internal/tickets (subtask 1 owns it).\n\nWrite tests first in a new file internal/engine/retry_test.go using the harness in internal/engine/engine_test.go (`newEngine(t)`, `newTicket`, `assignRun`, `succeed`, `state`, `lastMessage`, injected `e.FindPR`) and `e.Store.SetClock(...)` for the fake clock: (1) a run that completes with State RunFailed and no report leaves the job working with a retry scheduled, and no run is queued until the clock passes the backoff; (2) a lost-runner (RunCancelled) retry is also delayed; (3) after 3 attempts the job ends failed and the message contains \"Stopped after 3 attempts\"; (4) a run whose report says outcome `failed` is NOT retried; (5) an automation with a gate that has no timeout is not retried; (6) a human rerun rearms the budget (a new input entry makes TurnsSinceHuman restart); (7) no webhook fires while waiting out a backoff.\n\nAlso update the three existing tests that assert instant requeue: TestStoppedRunnerRequeuesWithoutBotheringAPerson (engine_test.go:418), TestALostRunnerIsRetriedAtMostThreeTimes (engine_test.go:440), and the \"lost runner maxAttempts in Tick\" case in internal/engine/notify_test.go:382.\n\nVerify with: `go test -race ./internal/engine/...`, `go test -race ./...` (1843 tests must stay green), `go vet ./...`, `just format-check`, `just staticcheck`. Commit on the task branch; put your resolved design choices in result.md."
    },
    {
      "id": 3,
      "after": 2,
      "title": "End-to-end test: a flaky job retries on its own",
      "prompt": "Work in the machinist repo. By the time you start, subtasks 1 and 2 are on the task branch: the engine retries a run that ended failed with no report, waits out a 30s/60s backoff, and never alerts a person while waiting. Write the acceptance test in a new file internal/e2e/retry_test.go. If the retry code is not in your clone yet, run `grep -n Retrying internal/engine/engine.go` first and report in result.md rather than inventing your own wording.\n\nModel it on internal/e2e/rerun_test.go, which uses `startWith(t, options{factory: func(t *testing.T, directory string) { ... }})` to write a preset into `factory/presets/`, `s.call(t, \"POST\", \"/machinist/run\", ...)`, `s.waitForState(t, id, state)`, and a marker file so a shell step fails on its first execution and succeeds afterwards (`test -e MARKER || { touch MARKER; exit 1; }`).\n\nWhat must be true, with NO call to `/machinist/jobs/{id}/rerun` in the test: the job's timeline contains a retry message (contains \"Retrying automatically\"), a second agent run is recorded for the job, and the job is not left `failed` after the first attempt. Read the job's entries/log through the existing helpers in internal/e2e (run_test.go's `jobView`/`s.job`) or via `s.waitForState` on `working`. Assert the retry line and the run count; do not force an end state the shipped factory would not produce for a preset without a pull request step. Also assert the bounded case: a preset whose step fails every time ends `failed` and its log contains \"Stopped after 3 attempts\".\n\nDo not modify engine or store code — this subtask only adds internal/e2e/retry_test.go. If the e2e harness needs a helper, add it inside internal/e2e only.\n\nVerify with: `go build ./...`, `go test -race ./internal/e2e/...`, then `go test -race ./...` and `just check` (which also runs the python tests in scripts/ and deploy/ and the site/web npm tests). Note e2e tests build the machinist binary and take time; keep the waits deadline-aware using `eventually`/`waitForState` as the existing tests do. Commit on the task branch and note in result.md what the test proves."
    },
    {
      "id": 4,
      "title": "Docs: roadmap line, retry behaviour, and a stale VISION claim",
      "prompt": "Work in the machinist repo. Documentation only — do not touch any Go file.\n\n1. VISION.md: the \"## Next\" section (lines 116-122) currently lists only \"Retry a failed run. Retry a run that failed with backoff, not only one whose runner was lost.\" Remove it, and add the shipped behaviour as a bullet in \"Where it is\", next to the existing \"Runs that stall stop ... a run whose runner is lost is retried, at most three times in all\" bullet: a run that fails without a report is retried automatically after a backoff (30s, then 60s), at most three times in all, and a person is only bothered when the attempts run out.\n2. VISION.md line 41 says \"There are no loops, branches or parallel steps inside a pipeline\". That is now wrong — loop steps shipped (internal/runner/loop.go, examples/pipelines/review-loop.yaml, docs/factory.md lines 86 and 307). Correct the sentence to match reality.\n3. docs/run-api.md, near line 114 (\"A run whose runner is lost is retried, at most three times in all\"): add the automatic retry of runs that ended failed with no report, the backoff, and the cap. Keep the tone and length of the surrounding text.\n4. docs/factory.md, the \"### PR Steward\" section (lines 578-592): one sentence distinguishing PR Steward's CI/merge requeues from the new engine-side retry of failed runs.\n5. Add docs/designs/retry-failed-runs.md, a short spec following the format of the existing files in docs/designs (Engineering Spec header: Author / Status / Date / Issues / Baseline, then Summary and sections), Status: Implemented. Cover: which failures are retryable (no report), which are not (an agent report, a missing preset, attempts exhausted), the backoff, the attempt cap, and the `tickets.retry_after` column.\n\nDo not add a CHANGELOG entry by hand — `just release-notes <version>` generates it at release time.\n\nVerify: `go test -race ./...` still green (you changed no code), `just check` unaffected. Commit on the task branch and list the docs touched in result.md."
    }
  ]
}
```
