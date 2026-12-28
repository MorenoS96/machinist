# Plan: MCP parity for runner labels (`runs_on`) and pending retries (`retry_after`)

## What and why

The MCP tool surface is the only place in the control plane that does not tell the truth about two
things the HTTP run API already handles: which runner labels a job requires, and whether the job has
a pending automatic retry. `docs/mcp.md` (rows for `list_jobs` and `get_job`) already *claims*
`retry_after` is returned, and `run_job`'s schema has `additionalProperties: false`, so an agent
that wants to route a job to a GPU or macOS runner gets
`invalid arguments: json: unknown field "runs_on"`. Verified against the real fixture, not inferred:
`POST /machinist/run` with `runs_on: ["gpu","macos"]` returns `runs_on` in the job view, while MCP
`get_job`/`list_jobs` for the same job return keys with neither `runs_on` nor `retry_after`, and MCP
`run_job` with `runs_on` errors. This is the step the repo itself names as the next one:
`docs/designs/job-dependencies.md` (line 84, *Out of scope*) says "MCP `runs_on` parity: a separate
gap, tracked as its own ticket", and the dependency parity that preceded it is already merged (PR
#15). `VISION.md`'s "Next" section says "Nothing queued", so the roadmap is exhausted and this
tracked follow-up is the smallest item that moves the project forward and closes in one job.

## Design decisions

- **Report effective labels, not raw ticket labels.** `internal/engine/engine.go:474`
  (`EffectiveRunsOn`) and `internal/controlplane/tickets_http.go:487` (`effectiveRunsOnFrom`) already
  define the rule the HTTP job detail uses (`tickets_http.go:177`). MCP reporting `ticket.RunsOn`
  alone would show nothing for a job whose labels come from its pipeline, which would contradict
  `docs/run-api.md:25`. Reuse `effectiveRunsOnFrom(s.factoryForTicket(ticket), ticket)`.
- **Reuse existing validation, do not add any.** `config.NormalizeLabels`
  (`internal/config/runner.go:25`) already trims, lowercases, dedupes and rejects bad labels, and
  `internal/sources/run.go:74` wraps the error for custom jobs. MCP just passes `runs_on` through.
- **Automations accept `runs_on`; `depends_on` does not.** `sources.RunOverrides` already has
  `RunsOn`/`OverrideRunsOn` (`internal/sources/schedule.go:41-42`, applied at `:257-259`) and
  `docs/factory.md:757` documents it for `POST /api/v1/automations/<name>/run`, so MCP can support it
  with zero new engine work.
- **An empty or omitted `runs_on` means "inherit", never "clear".** A plain `[]string` cannot
  distinguish `[]` from absent, and clearing labels has no documented use case; the docs will say so.
  This mirrors how `depends_on` behaves for automations (error), and avoids inventing a "clear"
  semantic nobody asked for.
- **`retry_after` is emitted, not deleted from the docs.** The docs are the wrong side of the
  discrepancy, so the fix is to emit `RetryAfter *time.Time \`json:"retry_after,omitempty"\`` from
  `ticket.RetryAfter` (`internal/tickets/store.go:301`) — the same field the HTTP detail already
  exposes — rather than removing the documented promise.
- **No new design spec.** `AGENTS.md` reserves `docs/designs/` for multi-ticket features or
  architectural changes; this is one ticket completing an existing spec. Only `docs/mcp.md` (and one
  sentence in `docs/runners.md`) change.
- **`CHANGELOG.md` is release-generated** by `scripts/release-notes.sh`; subtasks must not hand-edit
  it. `ARCHITECTURE.md` is untouched because no boundary or contract changes — the MCP tool surface
  is documented in `docs/mcp.md`.
- **Frontend untouched**, so the CI check that the tracked `internal/controlplane/web/dist` bundle is
  current is unaffected.

## Subtasks

| # | Title | Depends on | Files |
| --- | --- | --- | --- |
| 1 | MCP routes by runner label and reports a pending retry (Go + tests) | — | `internal/controlplane/mcp_http.go`, `internal/controlplane/mcp_http_test.go` |
| 2 | `docs/mcp.md` and `docs/runners.md` match the tools | — | `docs/mcp.md`, `docs/runners.md` |

The split is along a real seam: all Go changes live in one package and one pair of files, so a second
Go subtask would collide on the same files. The docs describe semantics that are already fixed by
`docs/run-api.md` and `docs/factory.md`, so they do not need the code to land first and can run in
parallel. Both prompts spell out the exact wording/field names so the two branches cannot drift.

**Subtask 1 — MCP routes by runner label and reports a pending retry.**
Write the failing tests in `internal/controlplane/mcp_http_test.go` first (red), then implement in
`internal/controlplane/mcp_http.go` (green). Requirements:

1. `run_job`'s `InputSchema` gains `"runs_on": {"type":"array","items":{"type":"string"}, ...}` and
   `mcpRunJob`'s args struct gains `RunsOn []string \`json:"runs_on"\``.
   - Custom job: pass `RunsOn: args.RunsOn` into `sources.RunRequest{...}` so validation and error
     messages come from `sources.Run` / `config.NormalizeLabels` (e.g. `runs_on: invalid label "gpu "`).
   - Automation run: when `len(args.RunsOn) > 0`, set `overrides.RunsOn = args.RunsOn` and
     `overrides.OverrideRunsOn = true`; otherwise leave the automation's own labels in effect.
2. `mcpJobSummary` and `mcpJobDetail` gain
   `RunsOn []string \`json:"runs_on,omitempty"\`` (filled with
   `effectiveRunsOnFrom(s.factoryForTicket(ticket), ticket)`) and
   `RetryAfter *time.Time \`json:"retry_after,omitempty"\`` (from `ticket.RetryAfter`), populated in
   both `mcpListJobs` and `mcpJobDetail`.
3. `mcpAutomation` gains `RunsOn []string \`json:"runs_on,omitempty"\`` from `status.RunsOn` in
   `mcpListAutomations`.
4. Tests must cover: a custom job with labels (normalised/lowercased, deduped) visible in `run_job`'s
   result, `get_job` and `list_jobs`; a custom job with no labels whose *pipeline* has labels shows
   the pipeline's labels; an automation run with a `runs_on` override; an automation run without an
   override keeps the automation's labels; an invalid label returns a tool error (`res.IsError`);
   `retry_after` appears while a retry is pending (set via a `StateWorking` transition carrying
   `RetryAfter`, as the existing retry tests do) and is absent otherwise; `list_automations` reports
   `runs_on`.
5. Verify: `go test -race ./internal/controlplane`, `go test -race ./...`, `go vet ./...`,
   `go build ./...`, `just format-check`, `just staticcheck` (and `just check` if the environment has
   the npm toolchains).
6. Must NOT touch: `internal/engine/`, `internal/tickets/`, `internal/sources/`, `internal/runner/`,
   `internal/ship/`, `run_http.go`, `tickets_http.go`, `internal/fakegh/`, `internal/e2e/`, the
   frontend, `CHANGELOG.md`, `VISION.md`, `docs/designs/`.

**Subtask 2 — docs match the tools.**
Update `docs/mcp.md`: the `run_job` row adds `runs_on` (array of runner labels; for an automation run
it overrides the automation's labels; an omitted or empty list inherits the automation's or the
pipeline's labels), the `list_jobs` and `get_job` rows add `runs_on` (effective labels: the job's own
labels, otherwise the pipeline's) next to the already-documented `retry_after`, and
`list_automations` mentions `runs_on`. Add one sentence in `docs/runners.md` (near the paragraph at
line ~77 that already mentions `runs_on` in "the API") naming MCP `run_job` as a way to set `runs_on`.
No code changes. Verify `go test -race ./internal/controlplane` still passes (docs-only, so it must)
and that every claim matches the wording implemented in subtask 1. Must NOT touch any Go/JS file,
`VISION.md`, or `docs/designs/*`.

## Resolved (auto)

- Resolved (auto): Should MCP `run_job` accept `runs_on` for automations? — Yes, because
  `RunOverrides` already carries `RunsOn`/`OverrideRunsOn` (`internal/sources/schedule.go:41-42,257-259`)
  and `docs/factory.md:757` documents it for the automation run endpoint.
- Resolved (auto): Does `runs_on: []` clear the labels? — No; it means "inherit". A plain `[]string`
  cannot distinguish `[]` from absent and no source documents a "clear labels" use case.
- Resolved (auto): Report `ticket.RunsOn` or the effective labels? — Effective, matching
  `tickets_http.go:177` and `docs/run-api.md:25`, so pipeline-routed jobs are not reported as label-less.
- Resolved (auto): Fix the docs by deleting the `retry_after` claim, or emit the field? — Emit it;
  the HTTP detail already exposes `retry_after` (`internal/tickets/store.go:301`), so the code is the
  side that is wrong.
- Resolved (auto): Is a new `docs/designs/` spec needed? — No; `AGENTS.md` limits specs to
  multi-ticket/architectural work and this ticket is named in an existing spec's out-of-scope section.
- Resolved (auto): Should `list_jobs` gain a `runs_on` filter? — No, not requested, not documented,
  and the store filter has no label column; leaving it out keeps the ticket to parity.
- Resolved (auto): Should MCP also expose `waiting_for` / `waiting_for_labels`? — No; that gap needs
  the online-runner fleet and harness matching and is a separate ticket (recorded here for the next one).

## Open questions

None. Every ambiguity above was resolved from a source in the repo.

## plan.json

```json
{
  "task": "mcp-runs-on-retry-after-parity",
  "repo": "MorenoS96/machinist",
  "summary": "The MCP tool surface is the only part of the control plane that disagrees with the run API about runner labels and automatic retries: docs/mcp.md promises retry_after on get_job/list_jobs that the code never emits, and run_job's schema rejects runs_on, so MCP clients cannot route a job to a labelled runner or see a pending retry. This ticket closes the gap the repo already names as the next step (docs/designs/job-dependencies.md, Out of scope: \"MCP runs_on parity: a separate gap, tracked as its own ticket\") by adding runs_on to run_job (custom jobs via sources.RunRequest, automation runs via sources.RunOverrides), reporting effective runs_on and retry_after in mcpJobSummary/mcpJobDetail and runs_on in mcpAutomation, and correcting docs/mcp.md and docs/runners.md. All semantics already exist in internal/config/runner.go, internal/sources/run.go, internal/sources/schedule.go and internal/engine/engine.go; the work reuses them rather than inventing new behaviour. Baseline main (b07d4bc) is green: 281 tests in internal/controlplane.",
  "open_questions": [],
  "subtasks": [
    {
      "id": 1,
      "title": "MCP routes jobs by runner label and reports a pending retry (Go + tests)",
      "prompt": "Repo MorenoS96/machinist. Work in internal/controlplane only. Goal: MCP must accept runner labels when starting a job and report them, plus report a pending automatic retry, so MCP agrees with the HTTP run API.\n\nReproduce the gap first. internal/controlplane/mcp_http.go has no 'runs_on' or 'retry_after' anywhere: run_job's InputSchema (around line 122-141, additionalProperties:false, already has depends_on) has no runs_on, and mcpJobSummary (line 538), mcpJobDetail (line 570) and mcpAutomation (line 620) have no RunsOn/RetryAfter fields, so MCP get_job/list_jobs cannot show them even though docs/mcp.md lines 40 and 43 already claim retry_after is returned.\n\nWrite the failing tests FIRST in internal/controlplane/mcp_http_test.go, then implement. Test helpers available: newFixture(t) (server_test.go:37, installs fakegh, SQLite store, token 'runner-1' with RoleAll), f.connect(t), f.mcpTool(t, token, name, args map[string]any), decodeMCPToolJSON[T](t, result), f.newScopedToken(t, name, tickets.ScopeRun), and the error pattern res.IsError || strings.Contains(res.Content[0].Text, ...). Copy the shape of TestMCPRunJobDependsOn (mcp_http_test.go:858) and TestMCPRunJobAcceptsHarnessAndModel (line 801, which sets f.server.schedule.Automations = []factory.Automation{...}). For the retry case, use the store transition that carries RetryAfter with State == StateWorking (see internal/tickets/store.go:473-475, 2114) the way the existing automatic-retry tests do.\n\nRequirements (what must be true, not how):\n1. run_job accepts runs_on, an array of strings, in its schema and args. For a custom job (repo+prompt) pass it into sources.RunRequest.RunsOn so validation and error text come from internal/sources/run.go:74 and config.NormalizeLabels (internal/config/runner.go:25) - labels are trimmed, lowercased, deduped, and an invalid label returns a tool error such as 'runs_on: invalid label \"GP U\"'. For an automation run, when len(runs_on) > 0 set RunOverrides.RunsOn and OverrideRunsOn = true (internal/sources/schedule.go:41-42, applied at :257-259); when it is empty or omitted the automation's own labels stay in effect. An empty array must NOT clear labels.\n2. mcpJobSummary and mcpJobDetail gain RunsOn []string `json:\"runs_on,omitempty\"` and RetryAfter *time.Time `json:\"retry_after,omitempty\"`. RunsOn is the EFFECTIVE labels: use effectiveRunsOnFrom(s.factoryForTicket(ticket), ticket) (internal/controlplane/tickets_http.go:487, used by the HTTP detail at :177), not the bare ticket.RunsOn. RetryAfter comes from ticket.RetryAfter (internal/tickets/store.go:301). Populate in both mcpListJobs and mcpJobDetail.\n3. mcpAutomation gains RunsOn []string `json:\"runs_on,omitempty\"` from status.RunsOn (internal/sources/schedule.go:330) in mcpListAutomations.\n\nTests must cover: custom job with labels visible in the run_job result, get_job and list_jobs, with labels normalised (uppercase input lowercased, duplicates removed); a custom job with no runs_on whose pipeline defines runs_on shows the pipeline's labels; an automation run with a runs_on override; an automation run without an override keeps the automation's labels; an invalid label returns res.IsError; retry_after present while a retry is pending and absent when none; list_automations reports runs_on.\n\nVerify with: go test -race ./internal/controlplane, go test -race ./..., go vet ./..., go build ./..., just format-check, just staticcheck. Commit with a Conventional Commit message (CONTRIBUTING.md). Do NOT touch internal/engine/, internal/tickets/, internal/sources/, internal/runner/, internal/ship/, run_http.go, tickets_http.go, internal/fakegh/, internal/e2e/, internal/controlplane/web/, CHANGELOG.md (release-generated by scripts/release-notes.sh), VISION.md, or docs/designs/. No new design spec is needed (AGENTS.md reserves docs/designs/ for multi-ticket work)."
    },
    {
      "id": 2,
      "title": "docs/mcp.md and docs/runners.md match the MCP tools",
      "prompt": "Repo MorenoS96/machinist. Docs only - do not change any Go, JS, or web file.\n\nIn docs/mcp.md the Tools table (lines ~40-43) must state the truth about runner labels:\n- run_job row: add `runs_on` to the list of optional arguments, described as an array of runner labels; note that for an `automation` run it overrides the automation's own labels, and that an omitted or empty `runs_on` inherits the automation's labels (for a custom job, the pipeline's labels). Keep the existing wording style of the table row (one long row, backticked field names).\n- list_jobs row: add `runs_on` next to the already-documented `retry_after`, noting it is the job's effective labels (the job's own `runs_on` if set, otherwise the pipeline's).\n- get_job row: same - add `runs_on` alongside `retry_after` with the same 'effective labels' note.\n- list_automations row: mention `runs_on` (the labels the automation requires).\nThen add one sentence in docs/runners.md in the paragraph near line 77 that already says 'a job/automation request (via `runs_on` in the API or automation front matter)' so that MCP `run_job` is named as a way to set `runs_on`.\n\nThe semantics are already fixed by docs/run-api.md (runs_on row line 25, retry_after row line 95) and docs/factory.md (line 748 and 757). Do not invent new semantics; only document what the run API already does, since the Go subtask makes MCP match it exactly. Do not touch VISION.md, docs/designs/*, CHANGELOG.md, or any code. Verify nothing broke with: go test -race ./internal/controlplane and go build ./... (docs-only, so they must stay green)."
    }
  ]
}
```
