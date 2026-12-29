# Plan: MCP tells a bot *why* a job is queued (`dependency` + `waiting_for`)

## What and why (one paragraph)

`docs/designs/job-dependencies.md` says a job blocked by a dependency must say so on **every**
surface a person or bot looks at — the job-detail API, the MCP tools and the web UI — and that all
of them must derive the answer from one rule. Slice 1 (the HTTP detail payload) and slice 3 (the
web job page) are merged (PR #15); slice 2, MCP, never happened: `mcp_http.go` contains no
`dependency`, `waiting_for` or `waiting_for_labels` at all, so an MCP client sees only a bare
`depends_on` string and cannot tell whether a `queued` job is waiting for a pull request to merge
or for a runner with the right label to come online. `VISION.md`'s "Next" section says "Nothing
queued", and every `docs/plans/*.md` plan is already merged, so the repo's own roadmap is
exhausted and this is the unfinished slice it names: the previous plan
(`docs/plans/mcp-runs-on-retry-after-parity.md`, "Resolved (auto)") records
"Should MCP also expose `waiting_for` / `waiting_for_labels`? — No; … is a separate ticket
(recorded here for the next one)". The job is additive and backwards-compatible: it reuses
`Engine.DependencyLanded`, `waitingForFrom`, `effectiveRunsOnFrom`, `factoryForTicket` and
`Store.Fleet` exactly as `tickets_http.go` already does, and it also fixes the stale
"in progress · Slices: 1 of 3" header on the design spec.

## Reproduction (real output, not inference)

I copied this checkout to `/tmp/probe` (workspace code untouched) and ran a throwaway test that
creates a parent job, a child with `depends_on: parent-key` and `runs_on: ["gpu"]`, ticks the
engine so a `RunQueued` run row exists, polls a runner advertising `cpu`, then reads both surfaces
for the same job:

```
HTTP  GET /api/v1/tickets/t_eba45ff77af1cbbd
  "dependency":{"id":"t_7f40cae452310320","landed":false,"pr_state":"","state":"working","title":"parent job"}
  "waiting_for_labels":["gpu"]
MCP   get_job  -> {"id":"t_eba45ff77af1cbbd",...,"runs_on":["gpu"],"state":"queued",
                   "depends_on":"t_7f40cae452310320","steps":[{"name":"work","state":"pending"}],...}
Engine.DependencyLanded(child) = false
```

Same job, same engine, two surfaces, one of them silent about the reason.

## Design decisions

- **Reuse the rule, never re-derive it.** `landed` comes from
  `s.engine.DependencyLanded(ctx, ticket)` (`internal/engine/engine.go:486`), the same call
  `Assign` uses, so MCP can never claim a job is unblocked while the engine still refuses to claim
  it. `waiting_for` / `waiting_for_labels` come from `waitingForFrom(...)` in
  `internal/controlplane/runners_http.go:111`.
- **Mirror the HTTP condition for the runner wait.** Emit `waiting_for`/`waiting_for_labels` only
  when the newest run row has status `RunQueued` (`tickets_http.go:192`), not whenever the MCP
  state is `queued`. `mcpJobState` maps `StateWorking` with no running run to `queued`, which
  includes a brand-new job with no run row yet; copying the HTTP condition keeps both surfaces
  byte-identical in meaning.
- **Same field names, same shapes where it matters.** MCP uses structs, so `pr_state` on a
  dependency with no pull request is dropped by `omitempty` instead of emitted as `""`. The
  meaning is unchanged and the docs say "when it has one".
- **`list_jobs` stays cheap.** `Store.Fleet` is fetched at most once per `list_jobs` call (only if
  some matched job's latest run is queued), and the dependency lookup only happens for tickets that
  have `depends_on`. Default limit is 50 (`mcp_http.go:28`), and `Assign` already does the same
  per-ticket `Store.Ticket` lookup.
- **One change covers every MCP job payload.** `mcpJobDetail` is the single builder behind
  `run_job`, `get_job`, `cancel_job`, `approve_job`, `deny_job` and `rerun_job`, so adding the
  fields there lands on all of them; `mcpJobSummary` covers `list_jobs`.
- **No new design spec.** `AGENTS.md` reserves `docs/designs/` for multi-ticket or architectural
  work; this ticket completes an existing spec, so it only updates that spec's status header.
- **`CHANGELOG.md` is release-generated** by `scripts/release-notes.sh`, so no subtask hand-edits
  it. `ARCHITECTURE.md` needs no change: no boundary or contract changes, the MCP surface is
  documented in `docs/mcp.md`.
- **Frontend untouched**, so CI's check that the tracked `internal/controlplane/web/dist` bundle is
  current is unaffected.

## Subtasks

| # | Title | Depends on | Files |
| --- | --- | --- | --- |
| 1 | MCP reports the dependency and the runner wait (Go + tests) | — | `internal/controlplane/mcp_http.go`, `internal/controlplane/mcp_http_test.go` |
| 2 | `docs/mcp.md` and the job-dependencies spec match the tools | 1 | `docs/mcp.md`, `docs/designs/job-dependencies.md` |

The seam is real: all Go changes live in one package and one pair of files, so a second Go subtask
would collide. Subtask 2 is chained because it documents fields that must exist on the branch it
checks out; its wording is pinned to subtask 1 so the two cannot drift. Baseline on this checkout:
`go test -race ./internal/controlplane` → **284 passed**, green.

**Subtask 1 — MCP reports the dependency and the runner wait.** Write the failing tests first
(red), then implement (green), per the repo's test-before-behaviour convention.

**Subtask 2 — docs match the tools.** Docs only.

## Open questions

None. Every ambiguity below was resolved from a source in the repo.

## Resolved (auto)

- Resolved (auto): Which condition triggers `waiting_for` in MCP? — Mirror HTTP exactly: only when
  the newest run row is `RunQueued` (`internal/controlplane/tickets_http.go:192`). Verified in the
  probe above; "emit whenever the MCP state is `queued`" is left as a possible follow-up ticket.
- Resolved (auto): Where does `landed` come from? — `Engine.DependencyLanded`, the single rule the
  spec demands and the one `Assign` uses (`internal/engine/engine.go:486,509`). Not a new helper.
- Resolved (auto): Should a missing dependency record report `pr_state:""` like HTTP? — MCP uses a
  struct, so `omitempty` drops it. Chosen: omit it and document "the dependency's pull request
  state, when it has one". Semantics unchanged.
- Resolved (auto): Is `Store.Fleet` per ticket in `list_jobs` too expensive? — No: one call per list
  call, only when some job's latest run is queued.
- Resolved (auto): Does the run API (`GET /machinist/jobs/{id}` in `run_http.go`) need the same
  fields? — Out of scope; `docs/run-api.md:102` already points at the ticket-detail endpoint for
  `dependency`/`waiting_for`. Recorded as a follow-up, not invented work here.
- Resolved (auto): Are the web UI and board payload already covered? — Yes: slice 3 shipped
  (`internal/controlplane/web/src/agents.js:33` `waitingForJob`, tested in `agents.test.js:33`),
  and the spec's Out of scope section says board cards get no dependency record. Nothing to do.
- Resolved (auto): Other stale spec headers (`docs/designs/loop-steps.md` "draft",
  `failure-fixer.md` "draft") are real but belong to those features, not this slice. Only
  `job-dependencies.md` is touched.

## plan.json

```json
{
  "task": "mcp-dependency-waiting-for-parity",
  "repo": "MorenoS96/machinist",
  "summary": "docs/designs/job-dependencies.md requires that a dependency-blocked job says so on every surface, and derives the answer from one rule; slices 1 (HTTP detail) and 3 (web job page) are merged but slice 2 (MCP) never landed, so MCP get_job/list_jobs expose only a bare depends_on string and no reason for a queued state. Reproduced on this checkout against the real fixture: the HTTP detail for a job with depends_on and runs_on [\"gpu\"] returns dependency {id, landed:false, title, state, pr_state} and waiting_for_labels [\"gpu\"], while MCP get_job for the same job returns neither key. This ticket closes the gap the repo names as the next one (docs/plans/mcp-runs-on-retry-after-parity.md, Resolved (auto): 'Should MCP also expose waiting_for / waiting_for_labels? - No; ... is a separate ticket'), by emitting dependency, waiting_for and waiting_for_labels from mcpJobSummary and mcpJobDetail using Engine.DependencyLanded, waitingForFrom, factoryForTicket and Store.Fleet exactly as tickets_http.go does, with tests, and by updating docs/mcp.md plus the stale status header of the job-dependencies spec. Baseline is green: 284 tests pass in internal/controlplane.",
  "open_questions": [],
  "subtasks": [
    {
      "id": 1,
      "title": "MCP reports the dependency and the runner wait (Go + tests)",
      "prompt": "Repo MorenoS96/machinist. Work only in internal/controlplane/mcp_http.go and internal/controlplane/mcp_http_test.go. Goal: an MCP client reading a job must be able to tell WHY it is queued - the dependency it is blocked on, and the runner requirements no online runner satisfies - matching GET /api/v1/tickets/{id}.\n\nReproduce the gap first. grep -n 'waiting_for|dependency' internal/controlplane/mcp_http.go finds nothing, while internal/controlplane/tickets_http.go:184-207 emits both for the same job. Verified with a real fixture run: for a child job with depends_on and runs_on [\"gpu\"] and one runner advertising only cpu, HTTP returns \"dependency\":{\"id\":\"t_...\",\"landed\":false,\"pr_state\":\"\",\"state\":\"working\",\"title\":\"parent job\"} and \"waiting_for_labels\":[\"gpu\"], and MCP get_job returns neither key.\n\nWrite the failing tests FIRST in internal/controlplane/mcp_http_test.go, then implement. Helpers to use: newFixture(t) (server_test.go:37, fakegh + SQLite + token 'runner-1' RoleAll), f.connect(t), f.mcpTool(t, token, name, map[string]any), decodeMCPToolJSON[T](t, result), f.newScopedToken(t, name, tickets.ScopeRun|tickets.ScopeRead), f.call(t, method, path, token, body), and the error pattern res.IsError || strings.Contains(res.Content[0].Text, ...). Copy the shape of TestMCPRunJobDependsOn (mcp_http_test.go:859) and, for the runner case, TestPollRecordsLabelsAndSurfacesMissingRunsOnLabels (runners_http_test.go:398): set f.server.factory and f.server.engine.Factory, POST /api/v1/runners/poll with protocol.PollRequest{Harnesses, Labels, Kind, Slots, Probed}, then call f.server.engine.Tick(ctx) so a RunQueued run row exists.\n\nRequirements (what must be true, not how):\n1. mcpJobSummary and mcpJobDetail gain Dependency *mcpDependency `json:\"dependency,omitempty\"`, WaitingFor []string `json:\"waiting_for,omitempty\"`, WaitingForLabels []string `json:\"waiting_for_labels,omitempty\"`. Define type mcpDependency struct { ID string `json:\"id\"`; Landed bool `json:\"landed\"`; Title string `json:\"title,omitempty\"`; State string `json:\"state,omitempty\"`; PRState string `json:\"pr_state,omitempty\"` }.\n2. dependency is present whenever ticket.DependsOn != \"\", exactly like tickets_http.go:186. Landed MUST come from s.engine.DependencyLanded(ctx, ticket) (internal/engine/engine.go:486) - never re-derive the rule. Title/State/PRState come from s.store.Ticket(ctx, ticket.DependsOn) when that record exists, and are absent when it does not.\n3. waiting_for/waiting_for_labels come from waitingForFrom(s.factoryForTicket(ticket), s.onlineRunners(runners), ticket.Agent, ticket.Harness, ticket.Model, ticket.RunsOn) (internal/controlplane/runners_http.go:111), emitted ONLY when the newest run row has status tickets.RunQueued - the identical condition to tickets_http.go:192. In mcpListJobs fetch the fleet with s.store.Fleet(ctx) at most once per call (only if some matched job's latest run is queued), outside the ticket loop, and reuse the loaded factory you already have for effectiveRunsOnFrom.\n4. Because mcpJobDetail is the single builder behind run_job, get_job, cancel_job, approve_job, deny_job and rerun_job (mcp_http.go:936,961,990,1018,1046,1073), filling it covers all of them; mcpJobSummary covers list_jobs.\n\nTests must cover: a job blocked by a dependency that is still working (landed:false, with the dependency's title/state/pr_state) visible from run_job's result, get_job and list_jobs; a dependency that is done with a merged PR -> landed:true; a dependency whose ticket record does not exist -> only id and landed (no title/state); a job whose runs_on labels no online runner advertises -> waiting_for_labels names the missing labels and waiting_for is absent; a runner that DOES advertise them -> neither key present; no runner online at all -> neither key; a done or running job -> no dependency or waiting_for keys even when depends_on is set (depends_on is still reported); and that the MCP dependency agrees with Engine.DependencyLanded rather than with ticket.DependsOn alone.\n\nVerify with: go test -race ./internal/controlplane, go test -race ./..., go vet ./..., go build ./..., just format-check, just staticcheck. Commit with a Conventional Commit message (CONTRIBUTING.md). Do NOT touch internal/engine/, internal/tickets/, internal/sources/, internal/runner/, internal/ship/, run_http.go, tickets_http.go, runners_http.go, internal/fakegh/, internal/e2e/, internal/controlplane/web/, CHANGELOG.md (release-generated by scripts/release-notes.sh), VISION.md, docs/designs/ or docs/."
    },
    {
      "id": 2,
      "after": 1,
      "title": "docs/mcp.md and docs/designs/job-dependencies.md match the MCP tools",
      "prompt": "Repo MorenoS96/machinist. Docs only - change no Go, JS or web file. Branch is chained off the merged Go subtask, so the fields you document already exist in internal/controlplane/mcp_http.go; read it and docs/run-api.md:102 and write only what the code actually does.\n\n1. docs/mcp.md Tools table: the list_jobs row (line ~40) and get_job row (line ~43) currently list depends_on, retry_after and runs_on. Add, in the same row style and wording as docs/run-api.md: `dependency` (present when the job has `depends_on`: `id` is the dependency's job ID and `landed` is whether that job is `done` with its pull request merged - the same rule that keeps this job queued - plus `title`, `state` and `pr_state` when the dependency's record exists), and `waiting_for` / `waiting_for_labels` (the harnesses and runner labels no online runner advertises, returned only while the job's latest run is queued, beside `dependency` because a job can wait for both). Also add to the list_jobs row that jobs in `queued` state can be waiting on a dependency, so a bot can tell them apart from jobs waiting for a runner.\n2. docs/designs/job-dependencies.md: the header reads 'Status: in progress ... Slices: 1 of 3' although the HTTP detail (slice 1) and the web job page (slice 3, internal/controlplane/web/src/agents.js waitingForJob) are already merged, and MCP (slice 2) is now merged by this branch. Update the header to Status: implemented and Slices: 3 of 3, and update the Files section so it names internal/controlplane/mcp_http.go and docs/mcp.md as the slice-2 files rather than 'Slices 2 and 3 add'.\nDo not invent semantics; do not touch VISION.md, CHANGELOG.md, docs/plans/, docs/run-api.md, docs/factory.md or any code. Verify nothing broke: go test -race ./internal/controlplane and go build ./... (docs-only, so they must stay green)."
    }
  ]
}
```
