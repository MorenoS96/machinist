# Plan: automatic retry of failed runs with backoff

## What and why

`VISION.md`'s "Next" roadmap has exactly one item: **"Retry a failed run. Retry a run
that failed with backoff, not only one whose runner was lost."** Today, a run that
reports failure moves the ticket straight to `failed` (`decide()` in
`internal/engine/engine.go`) and waits for a human; only lost-runner (`RunInterrupted`)
runs are requeued, capped at 3 automatic attempts by `maxAttempts` and
`Store.TurnsSinceHuman`. This job makes a `failed` run keep the ticket `working`,
record a backoff delay, requeue a fresh attempt when the delay has passed, and only
move the job to `failed` once the automatic attempts are used up — with a message that
names the attempts and the last error. All other roadmap items are shipped (all specs
in `docs/designs/` are Implemented or explicitly out of repo scope; loop-steps slices
1–5 done; failure-fixer repo slice landed), so this is the logical next step.

## Design decisions

1. **Which failures retry:** only `RunFailed` completions (agent ran and reported a
   failure, or ended without a report). `RunInterrupted` already retries via the
   existing lost-runner path. Human cancellations (`RunCancelled` with
   `CancelRequested`) and gate denials are never retried. `RunTimedOut` is **not**
   retried: a timeout burns the whole run budget, and the failure-fixer's
   classification table (outside this repo) is the right place for failure triage.
2. **Retry count:** reuse the existing cap. `advance()` already fails tickets after
   `maxAttempts = 3` automatic runs since the last human input (`TurnsSinceHuman`,
   verified to read 1 after the first agent run and 2 after the second, because the
   `EntryRequest` is consumed by run 1). A failed run that stays `working` is
   requeued by exactly that machinery, so the ladder is: attempt 1 → fail → +30s →
   attempt 2 → fail → +60s → attempt 3 → fail → `failed` with a message naming the
   attempts. No second counter. `TicketsAwaitingRun` lists working tickets with no
   queued or running agent run, so a `working` ticket parked with a future
   `retry_after` is picked up by `advance()` once the delay has passed — no new
   queue query is needed.
3. **Opt-out:** `server.retry_failed_runs` (bool, default `true`) so a deployment that
   does not want to spend tokens on retries can turn it off, and so the existing e2e
   tests that assert "one failed run ⇒ StateFailed" stay deterministic.
4. **Backoff is hardcoded** (30s then 60s, doubling — same idiom as
   `internal/agentrunner/daemon.go`), no new config key. Engine tests use the fake
   clock (`e.now = func() time.Time { ... }`), so no test actually sleeps.
5. **No ticket history entry for the retry.** Input-kind entries (`EntryRequest`,
   `EntryComment`, `EntryReview`, `EntryCI`) reset `TurnsSinceHuman` and would make
   retries infinite. The retry is recorded only as an engine log line and as the
   extra failed run in the job's existing run history.
6. **Interaction with the failure-fixer:** the fixer poller only claims tickets in
   state `failed`, so it now acts only after the automatic attempts are exhausted —
   a feature (retry → fixer → human ladder), stated in the spec.
7. **Due check in Go, not SQL:** `advance()` skips a ticket whose `RetryAfter` is in
   the future (`e.now()`), instead of changing `TicketsAwaitingRun`'s signature.
   `QueueRun` clears `retry_after` so a queued attempt is not "not yet due".

## Subtasks

1. **Design spec** — `docs/designs/retry-failed-runs.md` (repo template; the ladder
   above). No code. *(parallel)*
2. **Store: persist `retry_after`** — SQLite + Postgres columns, `Ticket`/`Transition`
   fields, `applyTransition` writes it, `QueueRun` clears it, store tests. *(parallel)*
3. **Engine + config: the retry policy** — depends on 2 (needs the `RetryAfter` field
   to compile). Config key `retry_failed_runs` with default/validation, `Options`
   field, wiring in `server.go`, retry decision in the run-completion path, skip in
   `advance()`, exhaustion message, engine tests with the fake clock. *(after 2)*
4. **Docs + e2e determinism** — `docs/configuration.md` (sample block + key table),
   `VISION.md` (remove roadmap item 1, update the retry sentence), `ARCHITECTURE.md`
   (run/retry contract), and one line in the shared e2e config adding
   `retry_failed_runs: false`. *(after 3, because the YAML key must exist)*

Note: 2 and 3 were kept separate because store and engine are independent seams, but
config and engine are merged into subtask 3: the config field, the `Options` field and
the `server.go` wiring are mutually compile-dependent, so splitting them would create
a circular dependency between two parallel jobs.

## Open questions

None — all ambiguities were resolved (see below).

## Resolved (auto)

- Resolved (auto): Which failures retry? — Only `RunFailed`; not timeouts, not human
  cancels, not gate denials (VISION item 1; `failure-fixer.md` §2 already classifies
  outside the engine).
- Resolved (auto): On by default? — Yes; the Vision states it as core behaviour;
  `retry_failed_runs: false` is the off switch (a retry costs tokens).
- Resolved (auto): Backoff length? — Hardcoded 30s then 60s (doubling), no config key
  (KISS; same idiom as `agentrunner/daemon.go` backoff).
- Resolved (auto): How does the operator see a retry? — Engine log line + the failed
  run already visible in run history; deliberately **no** input-kind entry, because
  it resets `TurnsSinceHuman` and would retry forever.
- Resolved (auto): New attempt counter or reuse `maxAttempts`? — Reuse: 3 automatic
  runs total, whichever path queued them (`engine.go:27`, `advance()`).
- Resolved (auto): Add an e2e test proving retry end-to-end? — No new e2e test; engine
  tests with the fake clock are the proof, and the shared e2e config turns the feature
  off so existing failure assertions stay deterministic (a real-agent e2e retry test
  would add ~90s to CI for no extra confidence).
- Resolved (auto): Config key shape — `server.retry_failed_runs` bool (default true),
  not an int count; the cap is already `maxAttempts`.

Sources: repo README/VISION.md/AGENTS.md/CONTRIBUTING.md, `docs/designs/`,
`docs/configuration.md`, engine/store/config sources verified line by line, and the
research digest (`research.md`). The Obsidian vault was searched for
"machinist"/"retry"/"backoff" notes; the project notes there
(`machinist-plan-pipeline`, `agent-kafka-loop`) contain no retry plan, so they do not
change this split.

## plan.json

```json
{
  "task": "retry-failed-runs-with-backoff",
  "repo": "MorenoS96/machinist",
  "summary": "Implement VISION.md's roadmap item: a failed run is retried automatically with backoff (30s, then 60s) inside the existing maxAttempts=3 cap, instead of the job going straight to failed. Only RunFailed completions retry (not timeouts, human cancels, or gate denials); server.retry_failed_runs (bool, default true) is the off switch; the retry is logged by the engine, not written as a ticket history entry, because input-kind entries reset TurnsSinceHuman. Docs, ARCHITECTURE.md, and e2e determinism follow.",
  "open_questions": [],
  "subtasks": [
    {
      "id": 1,
      "title": "Design spec: docs/designs/retry-failed-runs.md",
      "prompt": "Write the engineering design spec docs/designs/retry-failed-runs.md, following the template of docs/designs/gates-and-triggers.md (Engineering Spec header: Author / Status / Date / Issues / Baseline, then Summary and detailed sections). Do not touch any code. Content must state, exactly: (1) today only RunInterrupted (lost-runner) runs are requeued, capped at maxAttempts=3 automatic runs since the last human input via Store.TurnsSinceHuman (internal/engine/engine.go ~line 27 and advance()); (2) the new rule: when a run completes as RunFailed (agent reported failure or ended without a report) on a ticket nobody cancelled, and fewer than maxAttempts automatic runs have occurred since the last human input, the ticket stays working, gets a retry_after time = now + 30s for the first retry and + 60s for the second, and is requeued once the delay passes; on the third failure the ticket becomes failed with a message naming the attempts and the last error. (3) Never retry: human cancellation (CancelRequested), RunTimedOut, gate deny/timeout transitions. (4) No ticket history entry is written for a retry, because EntryRequest/EntryComment/EntryReview/EntryCI reset TurnsSinceHuman (internal/tickets/store.go TurnsSinceHuman) and would make retries infinite; an engine log line plus the visible run history is the record. (5) The automation ladder: engine retry (up to 3 attempts) -> failure-fixer (which only claims state failed, see docs/designs/failure-fixer.md) -> human. (6) Opt-out key server.retry_failed_runs (bool, default true). (7) Consequence for e2e tests: the shared e2e config gains retry_failed_runs: false so existing single-run failure assertions stay deterministic. Status: Implemented when the PR merges."
    },
    {
      "id": 2,
      "title": "Store: persist retry_after (SQLite + Postgres) with tests",
      "prompt": "Add a retry_after timestamp to tickets so the engine can defer a requeued run. Files you may touch: internal/tickets/store.go, internal/tickets/postgres.go, internal/tickets/store_test.go (and new test files under internal/tickets/ if preferred). Do NOT touch internal/engine or internal/config. Requirements: (a) add RetryAfter *time.Time to the Ticket struct and to tickets.Transition (internal/tickets/store.go, Transition is the struct with Gate/RemainingTimeoutMillis fields); (b) add a retry_after column to the SQLite schema in the tickets table and to the additive addColumns migration (precedent: fixer_attempts added via addColumns, store.go ~585), and add an equivalent ALTER to the Postgres migrations in internal/tickets/postgres.go (precedent: the fixer_attempts ALTER at the end of the migration list); (c) include retry_after in ticketColumns so it is scanned into Ticket; (d) in applyTransition, when a Transition carries RetryAfter, write it to the ticket (mirror how Gate and RemainingTimeoutMillis are persisted); (e) in QueueRun, clear retry_after to NULL so a freshly queued attempt is no longer 'not yet due'; keep it NULL/untouched otherwise. Tests in store_test.go using the existing openTestStore pattern (which also runs Postgres when TEST_POSTGRES_URL is set): writing a transition with RetryAfter round-trips into Ticket.RetryAfter; QueueRun clears it; a transition without RetryAfter does not set or clear it spuriously. Verify with: go build ./... && go test -race ./internal/tickets/... . Commit message style: 'feat: tickets can defer a retry run' (Conventional Commits per CONTRIBUTING.md)."
    },
    {
      "id": 3,
      "after": 2,
      "title": "Engine + config: retry failed runs with backoff, tests first",
      "prompt": "Implement the engine retry policy. Precondition already in the repo: tickets.Transition and tickets.Ticket have RetryAfter *time.Time (written by applyTransition, cleared by QueueRun) — verify with grep before starting. Files you may touch: internal/engine/engine.go, internal/engine/engine_test.go (or a new retry_test.go in internal/engine), internal/config/config.go, internal/config/config_test.go, internal/controlplane/server.go. Do NOT touch docs, e2e, or the store schema. Behaviour: (1) Config: add yaml key retry_failed_runs (bool) to the Server struct, default true in applyServerDefaults (see run_timeout precedent); document nothing here — docs are another subtask. Add config_test.go tests for default true and explicit false (precedent: TestLoadConfigStewardRetriesBounds). (2) Wire it: add RetryFailedRuns bool to engine.Options and pass machinistConfig.Server.RetryFailedRuns in engine.New call in internal/controlplane/server.go. (3) In the run-completion path (engine Complete/completeRunWithResult, where decide() maps a RunFailed status to StateFailed): when the completion status is RunFailed, the run was NOT cancelled by a human (store keeps RunCancelled with CancelRequested; only retry when decide() would say failed for a RunFailed run), RetryFailedRuns is true, and Store.TurnsSinceHuman(ticket) < maxAttempts (3), transition to StateWorking with RetryAfter = e.now() + backoff, where backoff is 30s for the first retry and 60s for the second (TurnsSinceHuman == 1 -> 30s, == 2 -> 60s; it is 1 after the first agent run and 2 after the second), and write a line to e.Log naming the job, the attempt, and the delay. When TurnsSinceHuman >= maxAttempts, keep StateFailed and make the failure message name the attempts, e.g. append 'Stopped after 3 automatic attempts.' to the decide message. Never retry RunInterrupted (already requeued), RunTimedOut, human cancels, or gate transitions. (4) In advance(), at the top, skip a ticket (return nil) if ticket.RetryAfter is set and e.now() is before it. (5) Tests, using the fake-clock pattern from internal/engine/gate_test.go (e.now = func() time.Time {...}): transient failure then success ends done; repeated failure ends failed after exactly 3 runs with an 'attempt' message and a log line naming the retries; with RetryFailedRuns false, one failure ends failed immediately (no extra runs); a cancelled run is not retried; while retrying, the notify webhook does NOT fire a failed notification (ticket stays working — see internal/engine/notify.go, assert it does not fire until the final failure). Verify with: go build ./... && go test -race ./internal/engine/... ./internal/config/... ./internal/controlplane/... . Commit message: 'feat: a failed run is retried with backoff'."
    },
    {
      "id": 4,
      "after": 3,
      "title": "Docs + e2e determinism",
      "prompt": "Finish the docs and make the e2e suite deterministic. Precondition (already merged by an earlier subtask): the engine retries RunFailed runs with 30s/60s backoff inside the maxAttempts=3 cap, and config key server.retry_failed_runs (bool, default true) exists. Files you may touch: docs/configuration.md, docs/designs/retry-failed-runs.md (only to align wording with the shipped behaviour if it differs), ARCHITECTURE.md, VISION.md, internal/e2e/run_test.go. Requirements: (1) docs/configuration.md: add retry_failed_runs to the sample config block and to the key table, one row: default true, set false to send failures straight to a person; match the table's tone and length (see the github.steward_retries row). (2) VISION.md: remove item 1 of the '## Next' list (it is now shipped) and update the shipped-features sentence 'a run whose runner is lost is retried, at most three times in all' to say a failed run is also retried with backoff, at most three automatic attempts in all. (3) ARCHITECTURE.md: update the run/retry contract where lost-runner retries are described, so it names the failed-run retry and the retry_after deferral. (4) internal/e2e/run_test.go: the shared e2e config written around line 217-218 gains 'retry_failed_runs: false' inside the server: block, so the existing e2e tests that expect a single failed run -> StateFailed (steps_test.go, rerun_test.go, restart_test.go, completion_test.go, base_branch_test.go, run_test.go) keep their exact behaviour. Add one e2e test only if it is cheap with the existing fake-agent harness (config retry_failed_runs: true, a fake agent that fails once then succeeds, assert the job ends done with 2 runs); if the harness makes this awkward, skip it and note the skip in the commit message. Do not change engine or store logic. Verify with: go build ./... && go test ./internal/e2e/... (run the faster targeted e2e tests if the full suite is too slow; at minimum run the failure-asserting tests listed above) and go vet ./... . Commit message: 'docs: retry failed runs with backoff'."
    }
  ]
}
```
