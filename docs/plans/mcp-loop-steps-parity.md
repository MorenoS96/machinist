# Plan: MCP `get_job` shows a `loop:` step's shape (the unfinished slice of loop-steps)

## What and why (one paragraph)

`docs/mcp.md` already promises that a `loop:` step in `get_job` "carries its `loop` block with
`max_iterations` and child `steps`", and `docs/designs/loop-steps-plan.md` Slice 4 ("API + MCP
job views") still has an open line: "`mcp_http.go` `buildMCPSteps` — loop shape". The HTTP half of
that slice landed (`presetStepView.Loop` / `stepView.Loop`, tested in
`internal/controlplane/loop_views_test.go`), but `mcpJobStep` (`internal/controlplane/mcp_http.go:581`)
has only `name`, `state`, `duration_millis`, `error`, so it structurally cannot emit a loop block.
I reproduced it with a real fixture run (see below): the HTTP detail gives the `rev` step a
`"loop":{"max_iterations":2,"steps":[{"name":"work"},{"name":"approve"},{"name":"finish"}]}` block
while MCP `get_job` returns `{"name":"rev","state":"pending"}` — no loop, no children. No MCP test
mentions a loop step at all. This is rule 1 (the repo's own plan names it unfinished) and rule 2 (a doc claim
contradicted by code, with zero tests for the behaviour) at the same time, it is additive and
backwards-compatible, and it reuses the `stepView.Loop` that `buildMCPSteps` already receives, so it
is the smallest thing that moves the project forward and can be finished in one job. The roadmap is
otherwise exhausted: `VISION.md` "Next" says "Nothing queued" and every `docs/plans/*.md` plan is
resolved.

## Reproduction (real output, not inference)

A throwaway fixture test on this checkout (`newFixture` + `useLoopGateFactory()` from
`internal/controlplane/loop_gate_test.go` — its `default` preset is `checkout`, a `rev` loop of
`max_iterations: 2` with children `work`/`approve`/`finish`, then `publish`; `POST /machinist/run`
before any run exists):

```
HTTP  GET /api/v1/tickets/<id>
  "steps":[{"name":"checkout","agents":[]},
           {"name":"rev","loop":{"max_iterations":2,
              "steps":[{"name":"work","agents":[]},{"name":"approve","agents":[]},{"name":"finish","agents":[]}]},
              "agents":[]},
           {"name":"publish","agents":[]}]
MCP   get_job
  "steps":[{"name":"checkout","state":"pending"},{"name":"rev","state":"pending"},{"name":"publish","state":"pending"}]
```

## Design decisions

- **Mirror the HTTP job-step view, not the pipeline-source view.** The loop block is
  `{"max_iterations": N, "steps": [...]}` exactly like `stepViewLoop`
  (`internal/controlplane/tickets_http.go:1400-1404`). `break_when` and `on_exhaust` live on
  `presetStepLoopView` (the pipeline source view) and are **not** in the job view; inventing them
  here would make MCP disagree with HTTP for no reason.
- **The block is emitted only while the loop step itself is still an entry.** `buildMCPSteps`
  already replaces a loop step with its executed child paths (`loopName#i:childName`,
  `mcp_http.go:1305-1318`). Once an iteration has run, re-listing planned children beside the
  executed ones would duplicate them, so the `loop` key appears only on the pending/skipped loop
  entry — which is also exactly what `docs/mcp.md` says: children appear by step path, one per
  executed iteration.
- **`max_iterations` is always present on the loop entry** (cheap, and it tells a bot the
  iteration bound even mid-run). Planned children carry the *same* state as the loop entry, so a
  loop skipped because an earlier step failed reports its children as `skipped`, not `pending`.
- **One change, every MCP job payload.** `run_job`, `get_job`, `cancel_job`, `approve_job`,
  `deny_job` and `rerun_job` all return `mcpJobDetail`, so all of them gain the shape for free.
  `list_jobs` has no `steps` field at all and stays untouched. The block is only ever one level
  deep: the factory parser rejects nested loops (`internal/factory/factory.go:1069`), so a loop
  child can never itself be a loop.
- **No frontend rebuild.** The web job page already renders loops; the tracked
  `internal/controlplane/web/dist` bundle is untouched, so CI's "bundle is current" check is
  unaffected.

## Out of scope

- **`list_jobs`.** Its payload (`mcpJobSummary`) has no `steps` field at all, so there is nothing
  there to carry a loop block.
- **The new-job web form.** It does not send `runs_on` or `depends_on` at all (no such field in
  `internal/controlplane/web/src/new-job.js`), so jobs created from the UI cannot express them.
  That is a separate parity gap, not loop-shape work.
- **The `pull_request:` pipeline key** (`internal/factory/factory.go:959`) — now documented in
  `docs/factory.md` and planned in [pipelines-pull-request-parity](pipelines-pull-request-parity.md).
- **The factory's 1 MiB per-file cap** (`maxFileBytes`, `internal/factory/factory.go:27`, enforced
  at `factory.go:1837`) — undocumented; out of scope here.
- **`github_cache` generation and expiry tests.** `internal/controlplane/github_cache.go` is only
  covered by a cache-hit test (`TestGitHubSemBypassedOnCacheHitAndRespectsContext` in
  `hardening_test.go`); writing those tests is unrelated to this shape.

## Resolved (auto)

- Should a loop entry whose iterations already ran carry its planned children? **No** — the
  executed path entries replace the loop entry, and re-listing would duplicate them
  (`docs/mcp.md`: "once an iteration runs the loop entry is replaced by its executed children,
  named by step path `loopName#i:childName`, one per executed iteration, and there is no `loop`
  key").
- Include `break_when` / `on_exhaust`? **No** — the HTTP *job* view does not carry them; only the
  pipeline source view does.
- State of planned children when the loop step is skipped? **Same as the loop entry** (`skipped`),
  because they did not run either.
- Is `list_jobs` in scope? **No** — it has no `steps` field today.
- Does this need a new design spec? **No** — loop-steps already has one
  (`docs/designs/loop-steps.md`); this job just closes a checkbox in
  `docs/designs/loop-steps-plan.md` and adds a `docs/plans/` plan file, the repo's own pattern for
  a single ticket.

## Subtasks

| id | title | files | after |
|---|---|---|---|
| 1 | MCP loop step block + tests | `internal/controlplane/mcp_http.go`, new `internal/controlplane/mcp_loop_test.go` | — |
| 2 | Docs: make `docs/mcp.md` true, close Slice 4, add the plan file | `docs/mcp.md`, `docs/designs/loop-steps-plan.md`, new `docs/plans/mcp-loop-steps-parity.md` | — |

Subtasks 1 and 2 run in parallel: they touch disjoint files, and the JSON shape is pinned verbatim
in both prompts so they cannot drift.

## Open questions

None — every ambiguity above is resolved from the sources (code, tests, docs) listed below.

## Sources read

- Repo: `README.md`, `AGENTS.md`, `CLAUDE.md`, `CONTRIBUTING.md`, `ARCHITECTURE.md`, `VISION.md`,
  `Justfile`, `.github/workflows/ci.yml`, `docs/mcp.md`, `docs/factory.md`,
  `docs/designs/loop-steps.md`, `docs/designs/loop-steps-plan.md`, all `docs/plans/*.md`,
  `internal/controlplane/mcp_http.go`, `tickets_http.go`, `mcp_http_test.go`,
  `loop_views_test.go`, `loop_gate_test.go`, `server_test.go`, `internal/factory/loop_test.go`,
  `internal/runner/loop.go`.
- Obsidian vault (`/home/morenoschuenemann/obsidian/VaultForPi/ObsidianPi`): searched for
  "machinist", "loop", "mcp" — no note for this ticket; the repo docs are the authoritative source.

## Verification

Baseline is green (`go test -race ./...` — 23 packages ok). Each subtask runs:

```
go test -race ./internal/controlplane
go vet ./...
gofmt -l $(git ls-files '*.go')   # must be empty
go build ./...
```

Subtask 1 must first show the new tests failing against the current code (red), then pass after the
`mcpJobStep` change (green).

## plan.json

```json
{
  "task": "mcp-loop-steps-parity",
  "repo": "MorenoS96/machinist",
  "summary": "docs/mcp.md and docs/designs/loop-steps-plan.md Slice 4 promise that an MCP get_job step for a `loop:` pipeline step carries its `loop` block (max_iterations and child steps), but mcpJobStep has no such field and buildMCPSteps drops the stepView.Loop it is already handed. This job adds the loop block to the MCP job step view — mirroring the HTTP job view's stepViewLoop — only while the loop step is still pending/skipped (executed iterations already appear as their own `loopName#i:childName` entries), with tests written first, and then makes the docs and the loop-steps plan say exactly what shipped.",
  "open_questions": [],
  "subtasks": [
    {
      "id": 1,
      "title": "MCP loop step block + tests (internal/controlplane)",
      "prompt": "Make MCP job payloads show a `loop:` pipeline step the way the HTTP job detail already does. Work only in internal/controlplane/mcp_http.go and a new internal/controlplane/mcp_loop_test.go. Do not touch tickets_http.go, run_http.go, runners_http.go, pipelines_http.go, the web UI, internal/runner, internal/factory, internal/engine or internal/tickets.\n\nContext: `buildMCPSteps` (internal/controlplane/mcp_http.go, ~line 1244) receives `preset []stepView` from `s.presetStepsForTicket(ticket)`. `stepView` already has `Loop *stepViewLoop` with `{MaxIterations int, Steps []stepView}` (see internal/controlplane/tickets_http.go:1394-1404). `mcpJobStep` (~line 581) currently has only name/state/duration_millis/error, so the loop shape is dropped on the floor. `buildMCPSteps` already handles executed loop children by step path: a preset step is replaced by the ran entries whose name starts with `step.Name+\"#\"`. A loop entry is emitted (as `pending` while the run is running/queued, `skipped` otherwise) only when none of its children has run yet.\n\nWrite the tests FIRST and watch them fail against the current code, then implement.\n\nRequired behaviour (pin this exact shape):\n- A new `mcpStepLoop` struct: `{\"max_iterations\": int, \"steps\": []mcpJobStep}`; `mcpJobStep` gains `Loop *mcpStepLoop json:\"loop,omitempty\"`.\n- The `loop` block is emitted ONLY on a loop step entry that is still present as its own entry (state `pending` or `skipped`), i.e. in both the `latestRun == nil` early-return path and the `!appended` branch of the preset merge. Its planned children are listed in pipeline order, each with the SAME state as the loop entry (so a loop skipped because an earlier step failed reports children as `skipped`). Do NOT emit `break_when` or `on_exhaust` — the HTTP job-step view does not have them.\n- Once any iteration has run (a ran step name starts with `loopName#`), the loop entry is replaced by the executed child path entries exactly as today, and no `loop` key is emitted for it. Keep the existing path-prefix logic byte-for-byte.\n- Nested loops are not possible: the factory parser rejects them (`internal/factory/factory.go:1069`, \"loops cannot be nested\"), so the block is only ever one level deep.\n- Non-loop pipelines are unchanged: no `loop` key appears anywhere.\n\nTests to write in internal/controlplane/mcp_loop_test.go, following the existing MCP fixture style (`newFixture(t)`, `f.connect(t)`, `f.useLoopGateFactory()` from loop_gate_test.go, `f.mcpTool(t, token, \"get_job\", map[string]any{\"id\": id})`, `decodeMCPToolJSON[mcpJobDetail]`), covering:\n1. Loop preset, no run yet: the loop step entry carries `loop.max_iterations` and its two planned children with state `pending`.\n2. Job created and queued (a RunQueued/RunRunning row exists but no stages yet): the loop entry still carries the block and the children, with the state buildMCPSteps already computes for the loop entry.\n3. A run whose stages contain `rev#1:work` and `rev#1:finish`: the executed path entries appear, the bare loop entry does NOT appear and carries no `loop` key (no duplication).\n4. A job that failed before reaching the loop: the loop entry is `skipped` and its planned children are `skipped`.\n5. A non-loop preset (the default testFactory pipeline) has no `loop` key in any step.\n6. `run_job` and `get_job` return the same loop shape (they share `mcpJobDetail`).\n\nVerify with: `go test -race ./internal/controlplane`, then `go vet ./...`, `go build ./...`, and `gofmt -l $(git ls-files '*.go')` must print nothing. Commit with a Conventional Commit message, e.g. `feat(mcp): report the loop block on loop steps in job payloads`. Do not edit CHANGELOG.md (it is generated by scripts/release-notes.sh)."
    },
    {
      "id": 2,
      "title": "Docs: make docs/mcp.md true, close loop-steps Slice 4, add the plan file",
      "prompt": "Documentation-only subtask. Touch ONLY docs/mcp.md, docs/designs/loop-steps-plan.md and a new docs/plans/mcp-loop-steps-parity.md. Do not touch any Go or JS file, VISION.md, CHANGELOG.md, docs/run-api.md or docs/factory.md.\n\nThe contract being shipped (written by subtask 1, do not change it): in MCP `get_job`, a step entry for a `loop:` pipeline step carries a `loop` object with `max_iterations` and a `steps` array of its planned child steps, but ONLY while the loop step itself is still an entry (state `pending` or `skipped`) — i.e. before any iteration has run. Once an iteration runs, the loop step entry is replaced by its executed child entries named by step path `loopName#i:childName`, one per executed iteration, and there is no `loop` key. Planned children report the same state as the loop entry. `break_when` and `on_exhaust` are NOT part of the MCP job payload (they are only on the pipeline source view).\n\n1. In docs/mcp.md, fix the `get_job` row so it states exactly the above, including when the block is present and when the children appear by step path instead. Keep the existing link style to factory.md#loop-steps.\n2. In docs/designs/loop-steps-plan.md, mark the `- [ ] `line \"`mcp_http.go` `buildMCPSteps` — loop shape\" in the Slice 4 section as done, and note that executed iterations are shown by step path while the pre-run loop entry carries `loop.max_iterations` and its planned children.\n3. Create docs/plans/mcp-loop-steps-parity.md following the structure of the existing plans (docs/plans/mcp-dependency-waiting-for-parity.md is the closest template): a title, \"What and why (one paragraph)\", \"Reproduction (real output, not inference)\" with the actual fixture output quoted (HTTP job detail shows the loop block; MCP get_job does not), \"Design decisions\", and \"Out of scope\" (list_jobs has no steps field; the new-job web form's missing runs_on/depends_on fields; undocumented `pull_request:` factory key; factory 1 MiB per-file cap; github_cache generation/expiry tests). State the subtask split (1: code+tests in internal/controlplane, 2: these docs).\n\nVerify by reading the rendered markdown for internal consistency: every claim in docs/mcp.md must match the shape above. Commit with a Conventional Commit message, e.g. `docs(mcp): document the loop block in get_job and close loop-steps slice 4`."
    }
  ]
}
```
