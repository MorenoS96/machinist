# Plan: make job dependencies visible on every surface

## What and why (one paragraph)

`depends_on` is implemented in the engine, the ticket store and the run API, but it is
invisible everywhere else: MCP `run_job` rejects the field (its input schema at
`internal/controlplane/mcp_http.go:126-139` lists ten properties with
`additionalProperties: false`, and args are decoded with `DisallowUnknownFields`), MCP
`get_job`/`list_jobs` never report it (`mcpJobSummary` at :537-559 and `mcpJobDetail` at
:568-599 have no `depends_on`), `GET /api/v1/tickets/{id}` exposes the dependency only as
a bare string inside the embedded `ticket` object with nothing that explains the wait, and
the web job page labels a dependency-blocked job as "Waiting for a runner with Codex" —
which is false. The next logical step for this repo is to finish that feature on the
surfaces people actually use: one shared "has the dependency landed?" rule in Go, a
`dependency` view in the job-detail API, `depends_on` in the MCP tools, and a correct
status sentence plus a "Depends on" link in the web UI. No engine behaviour changes; the
semantics in `docs/run-api.md` stay exactly as they are.

## Why this is the next step

- `VISION.md` "Next" (line 117) lists one roadmap item, "Retry a failed run" (line 121).
  It is already implemented end to end by open PR #11 (`machinist/t_3d50e8d7cc99ea23`,
  "Retry a run that ends with no report: 30s then 60s backoff", still OPEN — checked with
  `gh pr list --repo MorenoS96/machinist --state open`, which returns #13 and #11).
  Re-implementing it would collide with a reviewed, green PR, so the roadmap is exhausted.
- Recent commits name a half-finished feature: `feat: tickets persist depends_on`,
  `feat: a job is only claimed once its dependency merged`, `feat: run API accepts
  depends_on`, `test: a dependency done with no pull request unblocks its child`.
  Engine + store + run API + docs landed; MCP, the detail endpoint and the UI did not.
- Verified baseline (run in this checkout by the planning step):
  `go test -race ./internal/engine ./internal/controlplane` → 517 tests pass;
  `cd internal/controlplane/web && npm test` → 217 tests pass. There is no regression to
  fix first.
- `docs/run-api.md:111` already says `queued` means "Waiting for a runner, **or for the
  job named in `depends_on` to merge**", while
  `internal/controlplane/web/src/agents.js:24` only renders the first half. The
  documentation promises something the product does not show — that gap is the concrete
  code-quality improvement.

## Design decisions

1. **One rule, not two copies.** `dependencyLanded`
   (`internal/engine/engine.go:446-455`, called only from `Assign`'s accept filter at
   engine.go:469) is the only definition of "the dependency has landed": true when
   `DependsOn` is empty, or when the dependency ticket is `StateDone` and either has no PR
   (`PRNumber == 0`) or its PR is merged. Export it as `Engine.DependencyLanded(ctx,
   ticket)` and let the control plane call it, instead of writing a second
   `StateDone && PRState == PRMerged` check in `tickets_http.go`. The control plane already
   owns the engine (`Server.engine`, `internal/controlplane/server.go:53`), so no new
   plumbing is needed.
2. **Structured data in the API, sentences in the frontend.** The repo already sends
   `waiting_for` / `waiting_for_labels` (`tickets_http.go:191,194`) and builds the sentence
   in `agents.js`. The new field follows the same shape:
   `dependency: {id, title?, state?, pr_state?, landed}`. The UI decides the wording. This
   keeps the wording in one place and testable.
3. **A job can be blocked by both a dependency and missing runners.** Both stay in the
   payload; the UI prefers the dependency sentence when `landed` is false. No new state.
4. **MCP `depends_on` applies to custom jobs only.** `RunOverrides`
   (`internal/sources/schedule.go:31-45`) has no dependency field, so `run_job` with
   `automation` + `depends_on` returns an error rather than silently ignoring it.
   Validation is reused from `internal/sources/run.go` (`RunRequest.DependsOn`, :50, and
   `dependency(ctx, ref, ownKey)`, :109-122: "a job cannot depend on itself" /
   `depends_on %q does not name a job`), so MCP cannot invent its own rules.
5. **UI shows the dependency only on the job page.** The board payload (`jobs-page.jsx`
   `JobCard`) has no dependency record, so a "not landed" badge there would need a second
   fetch. Out of scope for one job.
6. **Spec first, per AGENTS.md.** This is a three-ticket feature across Go and JS, so a
   short `docs/designs/job-dependencies.md` (same header style as
   `docs/designs/loop-steps.md`: `# Design: ...` then
   `Status: ... · Author: ... · Ticket: ...`) is written by subtask 1 and the other subtasks
   get their requirements spelled out directly in their prompts.

## Subtasks

- **1. Spec + dependency rule and detail API (Go, `docs/designs/`, `internal/engine/`,
  `internal/controlplane/tickets_http.go`, `docs/run-api.md`).** Export
  `Engine.DependencyLanded`, unit-test it directly in `internal/engine/depends_test.go`,
  and add a `dependency` view to `GET /api/v1/tickets/{id}`. Update `docs/run-api.md`.
- **2. MCP parity (Go, `internal/controlplane/mcp_http.go`, `docs/mcp.md`).** Independent
  of 1: `run_job` accepts `depends_on`, `get_job`/`list_jobs` report it, docs updated.
- **3. Web UI (JS, `internal/controlplane/web/src/`) — after 1**, because it consumes the
  new `dependency` field from the detail endpoint.

1 and 2 run in parallel; 3 waits for 1. Their file sets do not overlap.

## Verification required of every subtask

- Go: `go test -race ./internal/engine ./internal/controlplane`, `go vet ./...`,
  `go build ./...`, `just format-check`.
- JS: `cd internal/controlplane/web && npm test`.
- Full gate when possible: `just check` (runs python suites, web tests+build, gofmt, vet,
  staticcheck, `go test -race ./...`, `go build`).
- Reproduce the bug before fixing it: start a dependency job and a dependent job through
  the run API, tick the engine, `GET /api/v1/tickets/{child}`, and show that the detail has
  no dependency information before the change and the new fields after.

## Open questions

None. Every question raised by the draft was resolved from the repository's own code and
docs (auto mode); the decisions are listed below so a reviewer can see what was decided
without asking.

## Resolved (auto)

- **Resolved (auto): should this job implement "Retry a failed run" (VISION "Next")?**
  No — PR #11 already implements it and is still open; duplicating it would conflict.
  Confirmed with `gh pr list --repo MorenoS96/machinist --state open` → #13, #11.
- **Resolved (auto): is the dependency feature genuinely unfinished?** Yes —
  `docs/run-api.md:26,31-36,97,111` document a dependency wait that no MCP tool, no
  detail-endpoint field and no UI renders (`grep depends_on docs/mcp.md` → no matches).
- **Resolved (auto): should a dependent job fail when its dependency fails?** No —
  `docs/run-api.md:31-36` and `internal/engine/depends_test.go` deliberately keep the child
  queued for a human. This job only makes that state legible.
- **Resolved (auto): where does the UI get the dependency's title?** From a new
  `dependency` view added to `GET /api/v1/tickets/{id}` by subtask 1; the ticket JSON only
  carries the ID (`internal/tickets/store.go:313`).
- **Resolved (auto): does MCP also need `runs_on`?** Out of scope — a different parity gap;
  noted in the spec as a follow-up ticket.
- **Resolved (auto): does the web "New job" form need a `depends_on` field?** Out of scope
  for one job; dependencies are machine-driven today. Recorded in the spec's scope.
- **Resolved (auto): should the board card show a dependency badge?** No — the list payload
  has no dependency record; a badge would need an extra fetch.
- **Resolved (auto): CHANGELOG has no section since v0.6.0** (newest section is
  `CHANGELOG.md:5 ## v0.6.0 (2026-12-05)`). Not chosen: it is release-prep tied to tagging
  (`just release-notes <version>`) and overlaps with PR #11.
- **Resolved (auto): duplicated step-failure code in `internal/runner/loop.go` and
  `internal/runner/workspace.go`.** Not chosen: it is fully tested and the refactor has no
  user-visible gain, so it is a separate cleanup ticket.

## Files touched

`docs/designs/job-dependencies.md` (new), `internal/engine/engine.go`,
`internal/engine/depends_test.go`, `internal/controlplane/tickets_http.go`,
`internal/controlplane/tickets_http_test.go`, `docs/run-api.md`,
`internal/controlplane/mcp_http.go`, `internal/controlplane/mcp_http_test.go`,
`docs/mcp.md`, `internal/controlplane/web/src/agents.js`,
`internal/controlplane/web/src/agents.test.js`,
`internal/controlplane/web/src/job-page.jsx`,
`internal/controlplane/web/src/job-page.test.js`.

## plan.json

```json
{
  "task": "job-dependency-parity",
  "repo": "MorenoS96/machinist",
  "summary": "depends_on is implemented in the engine, store and run API but invisible on the surfaces people use: MCP cannot start or report a dependent job (run_job's input schema has no depends_on and rejects unknown args; mcpJobSummary/mcpJobDetail have no depends_on), the job-detail endpoint says nothing about the wait beyond a bare depends_on string inside the ticket object, and the web job page labels a dependency-blocked job as \"Waiting for a runner\". This job exports the engine's single \"has the dependency landed?\" rule (Engine.DependencyLanded), exposes a dependency view in GET /api/v1/tickets/{id}, adds depends_on to the MCP run_job/get_job/list_jobs tools reusing internal/sources/run.go validation, and renders a correct status sentence plus a \"Depends on\" link in the web UI. No engine semantics change; docs/run-api.md already fixes the semantics and stays true.",
  "open_questions": [],
  "subtasks": [
    {
      "id": 1,
      "title": "Spec, exported dependency rule, and dependency view in the job-detail API",
      "prompt": "Repo: MorenoS96/machinist (Go control plane + engine).\n\nContext: the job-dependency feature already works in the engine. internal/engine/engine.go:446-455 defines `func (e *Engine) dependencyLanded(ctx context.Context, ticket tickets.Ticket) bool` — it returns true when ticket.DependsOn is empty, when the dependency lookup fails, or when the dependency is tickets.StateDone and (dep.PRNumber == 0 || dep.PRState == tickets.PRMerged). It is called only at engine.go:469, inside Assign's accept filter, so a dependent job stays `queued` with no runner until its dependency lands. docs/run-api.md:26, :31-36 and :97 already document depends_on and its semantics (:111 defines `queued` as \"Waiting for a runner, or for the job named in `depends_on` to merge\"). internal/controlplane/tickets_http.go:142-198 `getTicket` (GET /api/v1/tickets/{id}, the payload the web job page reads — see tickets_http_test.go:572) returns the map keys `ticket`, `entries`, `runs`, `figures`, `steps`, plus conditionally `parent_id` (:172), `children` (:175), `runs_on` (:178), `waiting_for` (:191), `waiting_for_labels` (:194). The dependency is only visible as the raw `depends_on` string inside the embedded `ticket` object (internal/tickets/store.go:313); nothing explains the wait. Server already holds the engine: internal/controlplane/server.go:53 `engine *engine.Engine`, set at :256. Existing dependency tests: internal/engine/depends_test.go (:23 TestAJobWaitsForItsDependencyToMerge, :62 TestAChildWaitsWhenItsDependencyProducedNothing, :94 TestAChildRunsOnceItsDependencyIsDoneWithNoPullRequest, with local helper `newDepTicket(t, e, dependsOn)` at :11 and engine helpers newEngine/newTicket/succeed from internal/engine/engine_test.go) and internal/controlplane/run_http_test.go:92-118 TestRunDependsOnWaitsForAnotherJob.\n\nResolved (auto): a failed or cancelled dependency keeps its dependents queued for a human — do not change that; this subtask only makes the state legible.\n\nDeliverables:\n1. Write docs/designs/job-dependencies.md following the header style of docs/designs/loop-steps.md (`# Design: ...`, then `Status: ... · Author: ... · Ticket: ...`, then Problem / Goal / Scope sections). State the requirement: a job blocked by its dependency must say so on every surface a person or bot looks at (API detail, MCP, web UI). Explicitly put these out of scope: changing the wait semantics, `depends_on` for scheduled automation runs, the web \"New job\" form, board-card badges, MCP `runs_on` parity.\n2. Rename `dependencyLanded` to the exported `DependencyLanded` on Engine and update its single call site at engine.go:469. Do not change its logic.\n3. Add direct unit tests in internal/engine/depends_test.go for DependencyLanded, creating tickets with e.Store.CreateTicket and calling e.DependencyLanded(t.Context(), ticket) without assigning a runner: no dependency -> true; dependency still queued -> false; dependency done with an open PR -> false; dependency done and merged -> true; dependency done with no PR at all -> true; unknown dependency ID -> true.\n4. In getTicket, when `ticket.DependsOn != \"\"`, add a `dependency` object to the detail map: `{\"id\": ticket.DependsOn, \"landed\": <s.engine.DependencyLanded result>}`, plus `title`, `state` and `pr_state` when the dependency ticket record exists (use s.engine.DependencyLanded so there is exactly one rule). Leave the existing `waiting_for` / `waiting_for_labels` block untouched: a job can be blocked by both.\n5. Update docs/run-api.md: add a `dependency` row to the job-detail field table describing `id`, `landed`, `title`, `state`, `pr_state`, and keep the existing `depends_on` and `queued` rows as they are.\n\nTests to add (write them first, watch them fail, then implement) in internal/controlplane/tickets_http_test.go: start a dependency job and a child with depends_on using the fixture helpers — `f := newFixture(t)`, `f.connect(t)` (tickets_http_test.go:21), `dep := f.run(t, \"dep-job\")` (run_http_test.go:31), then POST /machinist/run with `runRequest(\"child\")` (run_http_test.go:27) whose `DependsOn` field is set to dep.ID; advance the engine with `f.server.engine.Tick(t.Context())` (the pattern used at run_http_test.go:184); GET /api/v1/tickets/{child} via `f.call(t, http.MethodGet, \"/api/v1/tickets/\"+id, f.token, nil)` and assert the detail contains a `dependency` object with the dependency's ID and `landed == false` while the dependency is still queued, then drive the dependency to done with a merged PR (the way engine depends_test.go does) and assert `landed == true`. Also assert the pre-existing keys (`waiting_for`, `waiting_for_labels`, `ticket`) are still present. Mirror the key-shape style of tickets_http_test.go:829 / :889.\n\nVerify: `go test -race ./internal/engine ./internal/controlplane`, `go vet ./...`, `go build ./...`, `just format-check`.\n\nDo not touch internal/controlplane/mcp_http.go, the web frontend, internal/fakegh, runner execution, checkpoints, gates or loops."
    },
    {
      "id": 2,
      "title": "MCP can start and report jobs with dependencies",
      "prompt": "Repo: MorenoS96/machinist (Go control plane).\n\nContext: internal/controlplane/mcp_http.go defines the MCP tools. The `run_job` tool is at :122-141 and its inputSchema properties (:126-138, with `\"additionalProperties\": false` at :139) accept only automation, repo, base_branch, prompt, pipeline, preset, vars, harness, model, key — no `depends_on`. `mcpRunJob` is at :817 with its args struct at :818-829, decoded by `decodeMCPArgs` (:830), which calls `decoder.DisallowUnknownFields()` (:473), so a bot cannot express a dependency that docs/run-api.md:26 documents. `mcpJobSummary` (:537-559) and `mcpJobDetail` (:568-599, with `mcpRunJobResult` at :601 wrapping it) have no `depends_on` field, while internal/controlplane/run_http.go:47 (populated at :121) already has it for the HTTP job payload. Validation lives in internal/sources/run.go: `RunRequest.DependsOn` (:50) is checked by `Run` (:83-88) through `dependency(ctx, ref, ownKey)` (:109-122), which returns `invalid(\"a job cannot depend on itself\")` for a self reference and `invalid(\"depends_on %q does not name a job\", ref)` for an unknown reference. Reuse it — do not write new validation.\n\nResolved (auto): `depends_on` in MCP run_job applies to custom `repo`+`prompt` jobs only, because RunOverrides (internal/sources/schedule.go:31-45) has no dependency field; with `automation` the tool returns an error instead of silently ignoring the field.\n\nDeliverables:\n1. Add `depends_on` to the `run_job` input schema (description matching run-api semantics: a job ID `t_...` or the `key` of another run request; the job stays queued until that job is done and its pull request merged). Add `DependsOn string \"json:\\\"depends_on\\\"\"` to the args struct and pass it into the `sources.RunRequest` for custom jobs so the existing validation and its errors are shared.\n2. `depends_on` with `automation` is not supported: return a clear error such as \"depends_on cannot be used with an automation run\" rather than ignoring it. Record this in docs/mcp.md.\n3. Add `DependsOn string \"json:\\\"depends_on,omitempty\\\"\"` to `mcpJobSummary` and `mcpJobDetail`, filled from `ticket.DependsOn`, so `get_job` and `list_jobs` report it.\n4. Update docs/mcp.md: the `run_job` line (:42) gains `depends_on` (custom jobs only), and the `list_jobs` (:40) and `get_job` (:43) lines mention it.\n\nTests to add first (they must fail before the change) in internal/controlplane/mcp_http_test.go using the existing helper `f.mcpTool(t, token, name, args map[string]any)` (:24) and the error-assertion pattern at :664-667 (`res.IsError` plus `strings.Contains(res.Content[0].Text, ...)`): start a job with `depends_on` naming an existing job (or another request's key) and assert the returned job carries it; assert an unknown reference and a self-reference produce an error; assert `automation` + `depends_on` errors; assert `get_job` and `list_jobs` include `depends_on` for a job started that way. Keep the existing bad-args lists working (mcp_http_test.go:415-425, :791-797).\n\nVerify: `go test -race ./internal/controlplane`, `go vet ./...`, `go build ./...`, `just format-check`.\n\nDo not touch internal/engine, internal/controlplane/tickets_http.go, the HTTP run API (it is already correct), or the web frontend."
    },
    {
      "id": 3,
      "after": 1,
      "title": "Web UI: a dependency-blocked job says what it waits for",
      "prompt": "Repo: MorenoS96/machinist (frontend in internal/controlplane/web/src; node test files sit next to the source).\n\nThis subtask builds on subtask 1, which adds to `GET /api/v1/tickets/{id}` (the payload the job page fetches) a `dependency` object whenever the ticket has `depends_on`: `{\"id\": ..., \"landed\": true|false, \"title\": ..., \"state\": ..., \"pr_state\": ...}`. `landed` is false while the dependency is not done, or is done with an unmerged pull request. The endpoint still returns `waiting_for` and `waiting_for_labels` as before.\n\nDeliverables:\n1. internal/controlplane/web/src/agents.js: add `waitingForJob(dependency)` next to `waitingForRunner` (comment at :22-23, function at :24). It returns \"\" when there is no dependency or `dependency.landed` is true; otherwise `Waiting for <title> to merge` when the dependency already has a pull request (pr_state present and not merged), and `Waiting for <title> to finish` otherwise, using `dependency.title || dependency.id` as the label. Keep `waitingForRunner` byte-for-byte identical — its wording is pinned by agents.test.js:27-30.\n2. internal/controlplane/web/src/job-page.jsx: the detail is destructured at line 765 — destructure `dependency` as well. The queued status text at :352-353 currently reads `waitingForRunner(waitingFor, waitingForLabels)`; when the job is queued and `waitingForJob(dependency)` is non-empty, use that instead. Add a \"Depends on\" row in the job-facts list beside the \"Parent job\" row (:819) that links to the dependency's job page via the existing `jobHref` helper (web/src/routes.js:51-53, imported at job-page.jsx:10), showing the dependency title (or its ID when there is no title).\n3. Tests, written first and expected to fail before the change: agents.test.js pins the four `waitingForJob` cases (no dependency, landed dependency, dependency with an open PR -> \"Waiting for X to merge\", dependency with no PR -> \"Waiting for Y to finish\"). job-page.test.js uses the existing per-test pattern `const { JobView } = await server.ssrLoadModule(\"/src/job-page.jsx\"); const page = detail => renderToStaticMarkup(React.createElement(JobView, { detail }));` (see :14-15, fixture ticket at :9) to assert that a detail with a `dependency` renders the dependency sentence instead of \"Waiting for a runner\" and contains a \"Depends on\" link to the dependency's job page, and that a detail with a landed dependency still renders the normal `waitingForRunner` sentence.\n\nResolved (auto): the board (jobs-page.jsx JobCard, jobs.js stateLabels) is out of scope — the list payload carries no dependency record, so no badge there; do not change the \"New job\" form; do not touch Go code or docs.\n\nVerify: `cd internal/controlplane/web && npm test` (217 tests pass before this change) and `npm run build`."
    }
  ]
}
```
