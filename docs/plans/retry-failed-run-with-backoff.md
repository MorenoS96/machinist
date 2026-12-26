# Plan: retry a failed run with backoff

## What and why

`VISION.md:114-121` is the repository's only roadmap, and its one open item is:

> **Retry a failed run.** Retry a run that failed with backoff, not only one whose runner was lost.

Today the engine only repeats a run when its runner is lost (`decide` in
`internal/engine/engine.go:1320` sends `RunInterrupted` to `StateWorking`); every other
end-of-run failure — a step that errored, a run that timed out, a run that ended without any
report — goes straight to `StateFailed` and the job is over. Nothing retries it, and the
behaviour has no test that exercises a second attempt after a failure. This job makes a run that
fails without a report (the infra-shaped class of failure) retry, spaced by a backoff, under the
attempt cap the engine already enforces. It is the smallest roadmap item that can be finished in
one job: one decision, one delay, one set of tests, four doc lines.

Everything the retry needs already exists. `maxAttempts = 3` (`engine.go:28`) and the cap check in
`advance` (`engine.go:409-416`) already stop a job after three runs using
`Store.TurnsSinceHuman`, which counts agent runs since the last human input entry
(`internal/tickets/store.go:2228`). A run whose runner was lost is already retried through
`StateWorking`; a no-report failure can use the exact same path. The backoff needs no new column:
`Store.Runs(ticketID)` (`store.go:989`) returns each run with its `EndedAt`, so `advance` can
refuse to queue a run until the delay since the last failed run has passed, and `Tick` (1s,
`engine.go:26`) will try again on a later tick.

## Design decisions

1. **Retry only failures with no report.** A run that ends with the agent's own verdict
   (`protocol.OutcomeFailed`, e.g. "Check test failed") is a real answer, not an infra failure;
   retrying it burns three agent runs on a deterministic result. `decide` already separates the
   two cases (`engine.go:1341-1361`: `report != nil` returns the report, otherwise the message is
   `"The run ended without a report: <reason>"`). So the retry applies exactly to the
   "no report" branch, covering `RunFailed` and `RunTimedOut`.
2. **Reuse the existing cap, do not invent one.** The retried job stays `StateWorking`, so
   `advance`'s `attempts >= maxAttempts` check is the stop condition — "at most three times in all"
   keeps its meaning. Do **not** retry through `Store.Rerun`/`Store.reply`: those add an input
   entry and reset `turnsSinceHuman`, which would make retries unbounded.
3. **Backoff lives in `advance`, not in the schema.** Delay = 30s after the 1st failed run, 60s
   after the 2nd, computed from the last ended agent run's `EndedAt` and the attempt number
   already in hand in `advance`. 30s is the repo's existing backoff constant
   (`deliverBackoff`, `internal/engine/outbox.go:14`); a tick-based delay is cheap because `Tick`
   runs every second. A `retry_after` column would need sqlite and postgres migrations
   (`store.go:605`, `postgres.go:273`) for no gain — rejected.
4. **The "Stopped after 3 attempts" message keeps its prefix.** Existing tests match
   `"Stopped after 3 attempts"` (`engine_test.go:452`, `notify_test.go:382`). The trailing clause
   "because the runner was lost each time" is no longer always true, so it becomes the reason of
   the last failed run.
5. **No new design spec.** `AGENTS.md` asks for `docs/designs/` specs for multi-ticket features or
   architectural changes; this is one behaviour in one package, documented in the docs update.
6. **Checkpoints are not used for the retry.** A retry reruns from the first step. The store
   already clears checkpoints when a run ends failed (`store.go:2573-2577`), and resuming from the
   failed step is the fixer's and the rerun API's job (`docs/run-api.md:47`,
   `docs/designs/failure-fixer.md`). Out of scope here.
7. **The fixer is unaffected.** The fixer only acts on jobs already in `StateFailed`
   (`Store.ClaimFixerAttempt`, `store.go:1892-1906`); engine retries happen before a job ever
   reaches that state, so a job gets its three attempts before the fixer can claim it.
8. **Notifications stay correct without code.** `needsPerson` (`internal/engine/notify.go:97`)
   fires on `StateFailed`, so a person is alerted only when the retries are exhausted.

## Subtasks

1. **Retry a run that failed without a report, with backoff (Go, tests first)** — files:
   `internal/engine/engine.go`, `internal/engine/*_test.go`, and the existing test assertions in
   `internal/engine/*_test.go` and `internal/controlplane/*_test.go` that currently expect an
   instant `StateFailed`.
2. **Document the retry in the prose docs** — files: `VISION.md`, `ARCHITECTURE.md`,
   `docs/runners.md`, `README.md` if it mentions retry. No code, runs in parallel with 1.

There is no dependency between the two: 2 touches only markdown, 1 touches only Go. (Subtask 1's
doc-free assertions must be true by the time CI runs the combined branch; the wording in 2 is
written from the decisions above, not from 1's diff.)

## Verification

- New tests in `internal/engine` (the harness is `newEngine(t)`, `newTicket`, `assignRun`,
  `state`, `lastMessage`, and the engine clock `e.now` — see `internal/engine/gate_test.go:23`;
  advance `e.now` and `Store.SetClock` (`store.go:717`) together, since the delay is measured
  against the run's `ended_at` written by the store clock):
  - a run completed with `State: tickets.RunFailed` and no `Report` leaves the job `StateWorking`
    and queues a second run once the backoff has elapsed, and not before;
  - a second backoff is longer than the first (30s then 60s);
  - after three no-report failures the job is `StateFailed` with a message containing
    `"Stopped after 3 attempts"`;
  - a run that reports `OutcomeFailed` is `StateFailed` immediately, with no retry;
  - a retry does not reset the attempt counter (three runs total, not three retries).
- Then `go test -race ./...` and the full `just check` (python unittests for `scripts/`,
  `deploy/kubernetes`, `deploy/cloudrun`; npm tests for `.github/site` and
  `internal/controlplane/web`; `just format-check`, `go vet`, `just staticcheck`,
  `go test -race ./...`, `go build ./...`). Baseline on this branch: green
  (`go test ./internal/engine ./internal/tickets` → 466 passed).
- Do not hand-edit `CHANGELOG.md`; it is generated by `just release-notes <version>` from PR
  titles. Use a Conventional Commit message per `CONTRIBUTING.md`.

## Open questions

None — every ambiguity below was resolved from the sources.

## Resolved (auto)

- **Which failures retry?** Only ones with no agent report (`RunFailed`/`RunTimedOut` with no
  report), because `decide` already distinguishes them from reported outcomes
  (`internal/engine/engine.go:1341-1361`).
- **Does a permanent config failure retry?** A missing preset never reaches a run: `advance`
  fails the ticket before queueing (`engine.go:418-420`). A GitHub App token or bot identity
  failure raised in `Assign` (`engine.go:489-549`) does retry — it is network-shaped. A gate with
  no timeout on an automated job also retries; accepted, the cap bounds it to three runs.
- **Where is the delay stored?** Nowhere new — derived from the last ended run's `EndedAt` via
  `Store.Runs` (`store.go:989`), to avoid a sqlite+postgres migration.
- **Backoff values?** 30s then 60s, reusing the repo's existing 30s backoff
  (`internal/engine/outbox.go:14`) and `maxAttempts = 3`.
- **Does the retry resume from the failed step?** No — plain rerun from step 1. Checkpoint resume
  stays the fixer's and the rerun API's job (`docs/designs/failure-fixer.md`, `docs/run-api.md:47`).
- **Cap shared with lost-runner retries?** Yes, `TurnsSinceHuman` + `maxAttempts = 3`
  (`engine.go:28,409`), matching VISION's "at most three times in all".
- **Is a `docs/designs/` spec needed first?** No — `AGENTS.md` scopes specs to multi-ticket or
  architectural work; the docs update carries the description.
- **UI/API changes needed?** No. A retried job simply reads as `working` again; `internal/controlplane/web/src`
  and `docs/run-api.md` need no change.

## Assumptions

- "Retry with backoff" means engine-side automatic retry, not a config knob or a new endpoint.
- Advancing both the engine clock (`e.now`) and the store clock (`Store.SetClock`) is the accepted
  pattern for time-dependent tests, as `gate_test.go` already does.
- The ~18 existing assertions that expect `StateFailed` after a single no-report run
  (`internal/engine/engine_test.go`, `notify_test.go`, `pulls_test.go`, `checkpoint_test.go`,
  `on_merge_test.go`, `outbox_test.go`, `trigger_test.go`, plus
  `internal/controlplane/{server,roles,tickets_http,checkpoint_http,trigger_http}_test.go`) are
  updated by completing `maxAttempts` runs or by using a reported failure, not by weakening the
  retry.

## plan.json

```json
{
  "task": "retry-failed-run-with-backoff",
  "repo": "MorenoS96/machinist",
  "summary": "VISION.md's one open roadmap item is \"Retry a failed run. Retry a run that failed with backoff, not only one whose runner was lost.\" Today only a lost runner repeats a run: any other end-of-run failure with no report (step errored, run timed out, run ended without a report) goes straight to StateFailed and the job ends. This job makes a no-report failure keep the job in StateWorking so the engine queues another attempt, spaced by a backoff derived from the last failed run's ended_at, under the attempt cap (maxAttempts = 3) the engine already enforces via Store.TurnsSinceHuman. Failures the agent itself reported (OutcomeFailed) are not retried, checkpoints are not used for the retry, and no schema, API, or UI change is needed.",
  "open_questions": [],
  "subtasks": [
    {
      "id": 1,
      "title": "Retry a run that failed without a report, with backoff, plus tests",
      "prompt": "Work in internal/engine only (Go). Write the tests first, then the behaviour.\n\nRequired behaviour: when an agent run ends with State RunFailed or RunTimedOut and NO report (the 'The run ended without a report: <reason>' branch of decide in internal/engine/engine.go:1320-1361), the job stays tickets.StateWorking instead of tickets.StateFailed, so it is retried, until the attempt cap already enforced in advance (internal/engine/engine.go:409-416, maxAttempts = 3 at engine.go:28, using Store.TurnsSinceHuman) is reached. A run that ends with a report (e.g. Report.Outcome = protocol.OutcomeFailed) must still fail immediately, exactly as today. A run whose runner was lost (RunInterrupted) already retries and must keep working unchanged. Do NOT use Store.Rerun or Store.reply for the retry: they add an input entry and reset turnsSinceHuman (internal/tickets/store.go:2228), which would make retries unbounded.\n\nBackoff: the next attempt must not be queued until a delay after the failed run ended - 30s after the first failure, 60s after the second. Enforce it in advance (engine.go:409) using e.now() and the most recent ended agent run's EndedAt from Store.Runs(ctx, ticketID) (internal/tickets/store.go:989); return nil so the ticket stays working and Tick (1s, engine.go:26) queues it on a later tick. No new column, no schema migration, no config knob.\n\nMessages: the retry transition should say what failed and that it is being retried (for example \"Attempt 1 of 3 failed: exit 7. Retrying in 30s.\"); the stop message must keep the existing \"Stopped after 3 attempts\" prefix (tests at engine_test.go:452 and notify_test.go:382 match it) but the trailing \"because the runner was lost each time\" clause is no longer accurate - name the last failure's reason instead.\n\nTests to add in internal/engine (use the existing harness: newEngine(t), newTicket(t, e, \"api\"), assignRun(t, e), state(t, e, id), lastMessage(t, e, id); control time with the engine's unexported e.now and Store.SetClock (internal/tickets/store.go:717) together - see internal/engine/gate_test.go:23 for the pattern, and TestALostRunnerIsRetriedAtMostThreeTimes at engine_test.go:435 for the shape). Cover: (a) a RunFailed completion with no report leaves the job StateWorking and queues a second run; (b) the retry does not start before the backoff has elapsed (Tick at now finds no run queued, Tick after now+30s does); (c) the second delay is longer than the first (30s then 60s); (d) after maxAttempts no-report failures the job is StateFailed with a message containing \"Stopped after 3 attempts\"; (e) a completion that reports OutcomeFailed is StateFailed immediately with no second run; (f) retries do not reset the attempt counter (three runs in total).\n\nThen update the existing assertions that expect StateFailed after a single no-report run - roughly 18 sites in internal/engine/engine_test.go, notify_test.go, pulls_test.go, checkpoint_test.go, on_merge_test.go, outbox_test.go, trigger_test.go and internal/controlplane/{server,roles,tickets_http,checkpoint_http,trigger_http,retention}_test.go. Fix them by completing maxAttempts runs in the test or by giving the run a Report; do not weaken the retry. Tests that already report an outcome keep their meaning.\n\nDo not touch: the fixer claim API (internal/tickets/store.go:1892-1906), gates, triggers, merge/steward logic, internal/runner, the postgres schema, internal/controlplane/web, CHANGELOG.md.\n\nVerify with: go test -race ./... and just check (go vet, just staticcheck, just format-check, go build, plus the python and npm suites). Commit on the task branch with a Conventional Commit message."
    },
    {
      "id": 2,
      "title": "Document the retry in VISION, ARCHITECTURE and docs/runners",
      "prompt": "Markdown only - do not touch any Go file.\n\nUpdate these docs so they match the new behaviour (a run that fails without a report is retried up to three attempts in all, with a 30s then 60s backoff; a run the agent itself reported as failed is not retried; a lost runner's run is still retried):\n\n- VISION.md: the \"## Next\" section (around lines 114-121) lists \"Retry a failed run. Retry a run that failed with backoff, not only one whose runner was lost.\" as the roadmap item. Remove it from Next and state the shipped behaviour in the \"What it does\" bullet list, next to the existing line \"Runs that stall stop. A step that prints nothing for its idle_timeout is stopped, and a run whose runner is lost is retried, at most three times in all.\"\n- ARCHITECTURE.md: line 134 lists when a job is failed (\"...or the runner was lost three times\") and line 137 says \"A run whose runner is lost is retried up to three times in all.\" Update both so the cap covers any run that ends without a report, and mention the backoff.\n- docs/runners.md: the \"## When a runner is lost\" section (around line 235) explains the lease expiring and the job starting again from the first step. Add the retry-with-backoff rule there, and keep the existing note that the retry starts from the first step (checkpoints are cleared on a failed run; resuming from the failed step is the rerun API's job, documented in docs/run-api.md).\n- README.md: check whether it describes retry or attempts; if it does, update it, otherwise leave it alone.\n\nFollow the tone and length of the surrounding prose (short declarative sentences, no headings added). Do not edit CHANGELOG.md - it is generated by `just release-notes <version>` from pull request titles. Commit on the task branch with a Conventional Commit message. Verification: `go test -race ./...` must stay green (docs do not affect it) and CI's markdown/Go checks are unaffected; a human reads the wording in the pull request."
    }
  ]
}
```
