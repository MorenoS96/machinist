# Plan: make the run API's job view tell the truth about a pending retry

## What and why

`VISION.md` §"Next" says **"Nothing queued"** — the roadmap is empty, and every
`docs/plans/*.md` plan (fakegh-clone-flags, retry-failed-runs-with-backoff,
job-dependency-parity, mcp-runs-on-retry-after-parity) is already implemented in git
history. The remaining design gaps in `docs/designs/` are explicitly out of scope for a
single job (the egress credential proxy is a *Proposed* infra project). So the next
logical step is the one the prompt's rule 2 points at: a concrete, testable
code-quality bug.

The one found — and reproduced — is that **`docs/run-api.md` promises a field the run
API never returns**. `docs/run-api.md:95` documents `retry_after` ("When the control
plane will queue the next automatic attempt of a job that ended with no report …
Present only while a retry is pending"). The engine writes it
(`internal/engine/engine.go:1413-1416`, 30s then 60s), the store keeps it
(`internal/tickets/store.go:298-301`, cleared by `applyTransition` on any non-`working`
transition and by a human rerun at `store.go:2013`), and MCP already reports it
(`internal/controlplane/mcp_http.go:555, 590, 759, 1125`, tested at
`internal/controlplane/mcp_http_test.go:1100`). Only the HTTP run API's `job` view
(`internal/controlplane/run_http.go:24-63`) omits it. A probe test added to a throwaway
copy of the repo confirmed it fails today: a job in `queued`/`working` with a retry
scheduled returns no `retry_after`.

Two related doc lies sit in the same file, so the job fixes the file's contract in one
pass: the `steps` row (`docs/run-api.md:102`) claims `steps` comes from
`GET /machinist/jobs/{id}` — it does not; `steps` is returned by
`GET /api/v1/tickets/{id}` (`internal/controlplane/tickets_http.go:170`) and MCP
`get_job`. And the route table (`docs/run-api.md:40-47`) is missing three live routes
registered in `internal/controlplane/server.go:629, 632, 633`: `DELETE /machinist/jobs/{id}`,
`POST /machinist/jobs/{id}/notes`, `POST /machinist/jobs/{id}/fixer-claim`.

This is the smallest change that moves the project forward: it is additive,
backwards-compatible (a new optional field on a public payload), matches the "parity
across surfaces" theme of PRs #11, #15 and #16, and it is finishable with tests in one job.

## Design decisions

1. **Implement the field rather than delete the doc row.** The doc row describes the
   intended behaviour and every other surface already honours it; the HTTP job view is
   the odd one out. Deleting the row would make the docs agree with a feature the engine
   clearly has.
2. **Add it to the `job` struct, not by returning the ticket.** `run_http.go:22` says the
   view deliberately hides the ticket model. `RetryAfter *time.Time json:"retry_after,omitempty"`
   mirrors MCP's shape exactly, so the same JSON reads the same way on both surfaces.
3. **Set it in `s.job()`, not in `getJob`.** `s.job()` is the single builder used by
   `POST /machinist/run`, `GET /machinist/jobs` and `GET /machinist/jobs/{id}`, so one
   assignment makes all three payloads consistent. `children` is the only detail-view-only
   field; `retry_after` is a property of the ticket, so it belongs in the shared view.
4. **No new config knob, no new column.** The `retry_after` column and the attempt cap
   already exist. Nothing in the engine, store, or backoff gate changes.
5. **Do not add `steps` to the run API.** `GET /api/v1/tickets/{id}` and MCP `get_job`
   already return it; duplicating the step list in every job payload in the list endpoint
   adds weight for no new capability. The docs just name the wrong endpoint.
6. **No doc↔struct guard test.** There is precedent (`examples/docs_test.go` parses YAML
   out of `docs/factory.md`), but a markdown-table parser to protect one row is more
   machinery than the bug warrants. Recorded as a possible follow-up ticket, not part of
   this job.

## Subtasks

| # | Title | Files | Depends on |
|---|---|---|---|
| 1 | The run API reports a retry it has scheduled | `internal/controlplane/run_http.go`, `internal/controlplane/run_http_test.go` | — |
| 2 | Make `docs/run-api.md` match the API | `docs/run-api.md` | 1 |

Subtask 2 is chained because its prose about `retry_after` is only true once the code
from subtask 1 is on the branch it checks out (`scripts/subtask-checkout.sh` branches off
the task branch, so a chained subtask sees the merged predecessor). The docs and code
touch disjoint files, so there is no merge conflict risk.

## Verification

- Baseline on this checkout is green: `go build ./...`, `go vet ./...`, `just staticcheck`
  clean; `go test -race ./...` all 23 packages ok; `cd internal/controlplane/web && npm ci && npm test`
  219/219 pass; `python3 -m unittest discover -s scripts` 21 ok, `-s deploy/kubernetes` 14 ok,
  `-s deploy/cloudrun` 5 ok.
- Subtask 1: `go test -race ./internal/controlplane` (the new test must fail before the
  one-line change and pass after it), plus `go vet ./...` and `just format-check`.
- Subtask 2: docs only, no behaviour change; run `go test -race ./examples/...` to confirm
  nothing parses `docs/run-api.md` in a way the edit breaks, and `just check` if time
  allows (`internal/e2e` alone takes ~6.5 min, so `go test -race ./internal/e2e -timeout 900s`
  is the accepted substitute).

## Resolved (auto)

No `answers.md` was staged, so every question below is resolved from the repo itself,
re-checked on this checkout before the plan was finalised.

- **Implement `retry_after` or delete the doc row?** Implement it — the store, engine and
  MCP all expose it; only the HTTP view is missing it.
- **Should `retry_after` appear in the list payload as well as the detail?** Yes, unavoidably
  and cheaply, because `s.job()` is shared by run/list/get. The docs must say "while a retry
  is pending", not "only in the detail view".
- **Should `steps` be added to the run API to match the doc?** No — it already exists in
  `GET /api/v1/tickets/{id}` and MCP `get_job`; the doc names the wrong endpoint.
- **Which of the nearby stale claims to include?** Only the ones inside `docs/run-api.md`.
  Found and deliberately left out: `docs/mcp.md:12` says unscoped operator tokens keep MCP
  access while `mcp_http.go:279-281` returns 403 for `RoleAll` on public deployments; the web
  "New job" form has no `runs_on` control although the API/MCP/automations accept runner
  labels; `docs/designs/` status headers (job-dependencies "in progress 1 of 3", failure-fixer
  "draft") are behind shipped code. Each is its own ticket.
- **Is `retry_after` ever stale in the payload?** No: `applyTransition` (`store.go:2108-2119`)
  nulls it on any transition that is not a `working` one, and rerun clears it (`store.go:2013`).

## Open questions

None. Both subtasks are fully specified from the sources read: the repo itself
(`internal/controlplane/run_http.go`, `server.go`, `tickets_http.go`, `mcp_http.go`,
`internal/tickets/store.go`, `internal/engine/engine.go`, `docs/run-api.md`,
`docs/factory.md`, `VISION.md`, `.machinist/merge-policy.md`, `Justfile`,
`.github/workflows/ci.yml`) and the vault (searched for the project's task notes —
nothing further on this feature).

## plan.json

```json
{
  "task": "run-api-retry-after-parity",
  "repo": "MorenoS96/machinist",
  "summary": "docs/run-api.md promises a `retry_after` field on a job that the run API never returns, even though the engine schedules automatic retries and MCP already reports the deadline. Add `retry_after` to the run API's job view (the shared builder used by POST /machinist/run, GET /machinist/jobs and GET /machinist/jobs/{id}) with tests proving it appears only while a retry is pending, and fix the two other falsehoods in the same file: the `steps` row names the wrong endpoint, and three live routes (DELETE /machinist/jobs/{id}, POST /machinist/jobs/{id}/notes, POST /machinist/jobs/{id}/fixer-claim) are missing from the route table. This is the logical next step because VISION.md's roadmap says 'Nothing queued' and every docs/plans/*.md plan is already implemented, so the repo's own instruction to pick a concrete, testable code-quality improvement applies.",
  "open_questions": [],
  "subtasks": [
    {
      "id": 1,
      "title": "The run API reports a retry it has scheduled",
      "prompt": "Goal: make the HTTP run API's job payload report `retry_after`, as docs/run-api.md:95 already promises, matching what MCP and GET /api/v1/tickets/{id} already return.\n\nContext you can verify in the repo: `internal/engine/engine.go:1413-1416` sets RetryAfter (30s, then 60s) when a run ended with no report and attempts remain; `internal/tickets/store.go:298-301` has `Ticket.RetryAfter *time.Time` with json tag `retry_after,omitempty`; `applyTransition` (store.go:2108-2119) nulls it on any transition that is not a `working` one, and a rerun clears it (store.go:2013); `internal/controlplane/mcp_http.go:555, 590, 759, 1125` already expose it, tested by `TestMCPRetryAfterIsReportedWhileARetryIsPending` in internal/controlplane/mcp_http_test.go:1100. The run API's `job` struct (internal/controlplane/run_http.go:24-63) has no RetryAfter field, and `s.job()` (run_http.go:90) is the single builder for POST /machinist/run, GET /machinist/jobs and GET /machinist/jobs/{id}.\n\nDo this, test-first:\n1. In internal/controlplane/run_http_test.go, add one test (name it like TestRunAPIJobReportsAPendingRetry) using the existing fixture helpers: `newFixture(t)`, `(f *fixture) run(t, key)`, `f.call(t, method, path, token, body)`, `decodeJob(t, body)`, and `f.store.Apply(...)` exactly as the MCP test does with `tickets.Transition{State: tickets.StateWorking, RetryAfter: &retryAt}`. It must assert all four cases: (a) a freshly created job has no retry_after; (b) after the working transition carrying RetryAfter, GET /machinist/jobs/{id} returns that exact time and GET /machinist/jobs (the list payload) shows it for that job too; (c) it is gone once the job is finished or failed (Apply a transition to StateDone or StateFailed); (d) it is gone after a human rerun (POST /machinist/jobs/{id}/rerun). Run `go test -race ./internal/controlplane -run TestRunAPIJobReportsAPendingRetry` and confirm it FAILS before you change any code; paste that failure in result.md as the reproduction.\n2. Add a `RetryAfter` field of type `*time.Time` to the `job` struct, tagged retry_after,omitempty (i.e. `json` tag with omitempty so the key is absent when nil) in internal/controlplane/run_http.go with a one-line comment in the style of the neighbouring fields (DependsOn, RunsOn), and set it from ticket.RetryAfter in s.job(). Keep the JSON shape identical to MCP: *time.Time, RFC3339, omitted when nil.\n3. Re-run the test until green, then `go vet ./...`, `just format-check`, and `go test -race ./internal/controlplane`.\n\nConstraints: touch only internal/controlplane/run_http.go and internal/controlplane/run_http_test.go. Do NOT modify MCP handlers, tickets_http.go, the engine, the store, docs, the web app, or any existing test — do not weaken or delete tests. Do not add a steps field to the job view. Commit on the branch you were created on with clear messages; never push or merge."
    },
    {
      "id": 2,
      "after": 1,
      "title": "Make docs/run-api.md match the API",
      "prompt": "Goal: docs/run-api.md is the public contract for the run API, and three of its claims are false. Fix only that file, on a branch that already contains subtask 1's code (the run API now returns retry_after).\n\nRead internal/controlplane/server.go:627-635, internal/controlplane/run_http.go, internal/controlplane/tickets_http.go:170-186 and 641-689 before writing, so every sentence is true to the code.\n\nRequirements:\n1. Route table ('Follow and decide a job', docs/run-api.md:40-47): add the three registered but undocumented routes, in the same table style as the existing rows: `DELETE /machinist/jobs/{id}` (deletes the job, returns 204 with no body), `POST /machinist/jobs/{id}/notes` (requires a `run` scope token, JSON body {\"body\": \"...\"}, non-empty after trimming, max 65536 bytes, returns 201 with {\"status\":\"ok\"}, 400 when body is missing/empty), and `POST /machinist/jobs/{id}/fixer-claim` (the failure-fixer poller's one-attempt claim; optional {\"release\": true} gives the attempt back and returns 200 {\"claimed\":false}; a successful claim returns 201 {\"claimed\":true}, an already-claimed job returns 409 {\"claimed\":false}).\n2. Field table: correct the `steps` row (docs/run-api.md:102) — `steps` is returned by `GET /api/v1/tickets/{id}` and by MCP `get_job`, NOT by `GET /machinist/jobs/{id}`. Keep the description of the step objects and the loop step paths unchanged.\n3. Field table: make the `retry_after` row (docs/run-api.md:95) explicit that it appears in every job payload (run, list and detail) while a retry is pending, and link to docs/factory.md or docs/designs/retry-failed-runs.md for the backoff rules (30s, then 60s, at most three attempts, rearmed by a human rerun). Do not change any other row.\n4. Do not invent routes, fields or status codes that are not in the code; if something in the table cannot be checked against the code, leave it alone and note it in result.md.\n\nConstraints: docs/run-api.md only. Do not touch any Go, JS, Python or YAML file, any other doc, or any test. Verify with `go test -race ./examples/...` (docs parsing tests live there) and report the result in result.md; `just check` is the full gate but internal/e2e takes ~6.5 min, so `go test -race ./internal/controlplane` is the acceptable substitute if the full gate is too slow. Commit on the branch you were created on; never push or merge."
    }
  ]
}
```
