# Plan: the Pipelines API stops silently deleting `pull_request:`

## What and why (one paragraph)

A pipeline may declare `pull_request: false`. The factory parses it
(`internal/factory/factory.go:959`), the engine honours it (`expectsPullRequest`,
`internal/engine/engine.go:1363-1372`, and the `OutcomeNoChange` branch of `decide`,
`internal/engine/engine.go:1438-1469`), so a run that reports `no_change` with no pull
request ends `done` instead of `failed`. But the Pipelines API — `GET
/api/v1/pipelines/{name}/source`, `POST /api/v1/pipelines`, `PUT /api/v1/pipelines/{name}`,
which is what the web **Pipelines** tab reads and saves — has no `pull_request` field in its
`pipelineSource` struct (`internal/controlplane/pipelines_http.go:18-28`), even though the
comment above that struct claims "a pipelineSource covers every key the factory parser
accepts". It is the only factory key missing. So opening a pipeline in the UI and saving it
back deletes the declaration and silently changes the job's success rule from `done` to
`failed`; the key was undocumented in `docs/factory.md` even though
`docs/designs/failure-fixer.md` builds a pipeline on it. This is the smallest unfinished item
the repo itself names: `docs/plans/mcp-loop-steps-parity.md` §"Out of scope" deferred exactly
"the undocumented `pull_request:` pipeline key (`internal/factory/factory.go:959`) —
documenting it is a different ticket", and `VISION.md` §"Next" says "Nothing queued".

## Reproduction (real output, not inference)

Run in a throwaway copy of this checkout with the repo fixture (`newReloadFixture` from
`internal/controlplane/reload_test.go`, `rf.call`, `rf.postReload`) and a file
`factory/pipelines/no-pr.yaml` containing `pull_request: false` plus one shell step. Routes
verified against the mux in `internal/controlplane/server.go:648-654`: only GET has a
`/source` suffix; create and save are `POST /api/v1/pipelines` and `PUT
/api/v1/pipelines/{name}`.

```
factory NoPullRequest before round trip = true
GET /api/v1/pipelines/no-pr/source (status 200) = {"name":"no-pr","pipeline":{"description":"Branch-only pipeline.","steps":[{"name":"work","run":"echo hi"}]}}
PUT /api/v1/pipelines/no-pr body={"name":"no-pr"} -> 400 {"error":"a pipeline needs at least one step"}, file unchanged
PUT /api/v1/pipelines/no-pr body={"name":"no-pr","pipeline":<the object GET returned>} -> 200 response {"name":"no-pr"}
file no-pr.yaml = "description: Branch-only pipeline.\nsteps:\n  - name: work\n    run: echo hi\n"
  loaded no-pr NoPullRequest = false
PUT with "pull_request": false in body: status=200 body={"name":"no-pr"}   # still dropped
POST create with "pull_request": false: status=201 body={"name":"branch-only"}
  file branch-only.yaml = "description: New.\nsteps:\n  - name: work\n    run: echo hi\n"   # key gone
  loaded branch-only NoPullRequest = false
extends+pull_request: GET child source = {"name":"child","pipeline":{"description":"Child.","extends":"legacy","steps":[...]}}
  after PUT, child.yaml = "description: Child.\nextends: legacy\nsteps:\n  - name: work\n    run: echo hi\n"   # extends survives, pull_request gone
unknown key: PUT body with "bogus_key": 1 -> status 200, key silently dropped from the file
```

A pipeline with no `pull_request` key round-trips cleanly today (`presets/default.yaml` comes
back unchanged), so the fix must not write a spurious `pull_request: true` line.

## Design decisions

- **The seam is `internal/controlplane/pipelines_http.go`.** Only GET carries a `/source` suffix:
  `GET /api/v1/pipelines/{name}/source`, `POST /api/v1/pipelines`, `PUT /api/v1/pipelines/{name}`
  (`internal/controlplane/server.go:648-654`). PUT bodies are the same object GET returns.
- **`*bool`, not `bool`.** Use
  ``PullRequest *bool `yaml:"pull_request,omitempty" json:"pull_request,omitempty"``. With a
  plain `bool`, `omitempty` drops the only interesting value (`false`) from both the JSON
  response and the written YAML. `*bool` distinguishes "absent" from "explicitly false", which
  is how the factory already models it (`PullRequest *bool`, `factory.go:959`).
- **Round-trip fidelity beats tidiness.** Do not normalise. An explicit
  `pull_request: true` is written back as `true`; the factory treats `true` and absent
  identically (`NoPullRequest: done.pullRequest != nil && !*done.pullRequest`,
  `factory.go:1522`), so nothing is lost and the file keeps what the user wrote.
- **No frontend change.** Server-side only.
  `internal/controlplane/web/src/pipelines-page.jsx` stores the whole `payload.pipeline` as
  `doc` and PUTs it back verbatim (only `steps` is rewritten), so the UI preserves the field as
  soon as the server returns it. A toggle in the Pipelines tab is a separate ticket, and
  touching the JS would require rebuilding the tracked `web/dist` bundle that CI checks for
  freshness.
- **No new design spec.** AGENTS.md reserves `docs/designs/` for multi-ticket
  or architectural work; this ticket completes behaviour that already exists and ships one plan
  file in `docs/plans/`, the repo's pattern for a single-ticket plan.
- **Split along a real seam.** The Go change and the docs change touch disjoint
  files and pin the same wording in both prompts, so they run in parallel with no dependency.

## Out of scope

- **A toggle in the web Pipelines tab.** The tab stores the source object it read and PUTs it back
  (`internal/controlplane/web/src/pipelines-page.jsx`), so the field survives a save without any UI
  change. A control for it would need a rebuilt `internal/controlplane/web/dist` bundle, which CI
  checks for freshness.
- **`GET /api/v1/pipelines` and MCP.** `presetView` (`internal/controlplane/tickets_http.go:1356`)
  is a display list, not the editable document, and the MCP tools do not expose pipeline sources.
- **Rejecting unknown pipeline keys.** The API ignores them today (verified: `bogus_key` → 200 and
  dropped). The invariant the code comment states is that `pipelineSource` *covers* every factory
  key; this ticket makes that true. Strict decoding would break existing clients for no user
  benefit.
- **The factory's 1 MiB per-file cap** (`maxFileBytes`, `internal/factory/factory.go:27`, enforced
  at `factory.go:1837`) and the `github_cache` generation and expiry tests stay untouched.

## Resolved (auto)

- Should an absent `pull_request` be written back as `pull_request: true`? **No** — the factory
  treats `true` and absent identically (`factory.go:1522`), and a spurious line would change files
  that round-trip cleanly today.
- Should the API reject a pipeline file with a key it does not model? **No** — see Out of scope.
- Is the UI in scope? **No** — the Pipelines tab already preserves the field once the server returns
  it.
- Does this need a design spec? **No** — see Design decisions; one plan file is the pattern for a
  single-ticket change.

## Subtasks

1. **Pipelines API round-trips `pull_request` (tests first, then the one-line fix)** —
   `internal/controlplane/pipelines_http.go`, `internal/controlplane/pipelines_http_test.go`.
2. **Document `pull_request:` and record the plan** — `docs/factory.md`, `ARCHITECTURE.md`,
   new `docs/plans/pipelines-pull-request-parity.md`, and close the deferral bullet in
   `docs/plans/mcp-loop-steps-parity.md`. No dependency on 1: the contract is pinned below.

## Open questions

None. Every ambiguity found was resolved from the sources and recorded above.

## Assumptions

- The web Pipelines tab is the only consumer of `pipelineSource`; adding a field is
  backwards-compatible for any other client.
- "Pull request expected" is the default when `pull_request` is absent (`factory.go:1522`).
- The engine keys the expectation off the job's pipeline name (`ticket.Agent`,
  `engine.go:816`), so the docs' "a job on this pipeline" wording is correct.
- Running `go test -race` locally is acceptable verification; CI runs `just check`
  (`go test -race ./...`, `go vet ./...`, `just staticcheck`, `just format-check`,
  `go build ./...`, python unittests in `scripts/`, `deploy/kubernetes`, `deploy/cloudrun`,
  `npm ci && npm test && npm run build` in `internal/controlplane/web`, and a dist-bundle
  freshness check).
- `CHANGELOG.md` is generated by `scripts/release-notes.sh`; do not hand-edit it.

## plan.json

```json
{
  "task": "pipelines-pull-request-parity",
  "repo": "MorenoS96/machinist",
  "summary": "The Pipelines HTTP API (GET /api/v1/pipelines/{name}/source, POST /api/v1/pipelines, PUT /api/v1/pipelines/{name} — the source the web Pipelines tab edits) has no pull_request field in pipelineSource, so reading a pipeline that declares pull_request: false and saving it back deletes the declaration and silently changes the job's success rule from done to failed. The factory parses the key, the engine honours it, and docs/plans/mcp-loop-steps-parity.md explicitly deferred documenting it. This ticket makes pipelineSource cover every key the factory parser accepts (the invariant its own comment claims), proves it with round-trip tests, and documents the key.",
  "open_questions": [],
  "subtasks": [
    {
      "id": 1,
      "title": "Make the Pipelines API round-trip pull_request (tests first)",
      "prompt": "Bug fix, test-first (red-green-refactor), in the Go control plane only.\n\nCONTEXT. A pipeline file may declare `pull_request: false`. `internal/factory/factory.go:959` parses it (`PullRequest *bool `yaml:\"pull_request\"`` inside `parsePreset`) and sets `Preset.NoPullRequest` at `factory.go:1522` (unset means a pull request IS expected). `internal/engine/engine.go:1363-1372` (`expectsPullRequest`, called at engine.go:816 with the job's pipeline name) feeds `decide`, whose `protocol.OutcomeNoChange` branch (engine.go:1438-1469) ends a run with no pull request `done` when the pipeline declares it opens none, and `failed` otherwise. But `internal/controlplane/pipelines_http.go` defines `pipelineSource` (lines 18-28) with only `description, extends, timeout, harness, model, runs_on, inputs, on_merge, steps` — `pull_request` is the one factory key it is missing — and the comment above it claims \"A pipelineSource covers every key the factory parser accepts, so a decode-encode round trip through it cannot drop a field: the factory itself rejects unknown keys.\" That claim is false.\n\nReproduced on this checkout with the repo fixture (`newReloadFixture`, `rf.call`, `rf.postReload`) and `factory/pipelines/no-pr.yaml` = `pull_request: false` plus one shell step:\n  factory NoPullRequest before round trip = true\n  GET /api/v1/pipelines/no-pr/source (status 200) = {\"name\":\"no-pr\",\"pipeline\":{\"description\":\"Branch-only pipeline.\",\"steps\":[{\"name\":\"work\",\"run\":\"echo hi\"}]}}\n  PUT /api/v1/pipelines/no-pr body={\"name\":\"no-pr\"} -> 400 \"a pipeline needs at least one step\"; PUTting back the object GET returned -> 200 response {\"name\":\"no-pr\"}\n  no-pr.yaml after the PUT = \"description: Branch-only pipeline.\\nsteps:\\n  - name: work\\n    run: echo hi\\n\"\n  loaded no-pr NoPullRequest = false\nPOST create with `\"pull_request\": false` in the body likewise writes the file without the line. Routes are `GET /api/v1/pipelines/{name}/source`, `POST /api/v1/pipelines`, `PUT /api/v1/pipelines/{name}` (`internal/controlplane/server.go:648-654`) — there is NO PUT `/source` route; PUT bodies are the `{\"name\": ..., \"pipeline\": {...}}` object GET returns.\n\nWHAT MUST BE TRUE. create -> read -> save preserves `pull_request` exactly. Add to `pipelineSource` in `internal/controlplane/pipelines_http.go`, with the other top-level settings, before `Steps`:\n\n    PullRequest *bool `yaml:\"pull_request,omitempty\" json:\"pull_request,omitempty\"`\n\nIt MUST be `*bool`: a plain `bool` with `omitempty` would drop the only interesting value, `false`. Do not normalise an explicit `true` away — round-trip fidelity beats tidiness, and the factory treats `true` and absent identically.\n\nWRITE THE TESTS FIRST in `internal/controlplane/pipelines_http_test.go`; they must fail against the current code, then pass after the struct change. Use the existing helpers: `newReloadFixture(t)` (`reload_test.go`, gives `rf.server`, `rf.call(t, method, path, token, body)`, `rf.postReload(t, token)`, `rf.factoryDir`) and `getPipelineSource(t, rf, name)` (line 11 of `pipelines_http_test.go`). Check the loaded pipeline with `rf.server.state().factory.Pipeline(name)` and its `.NoPullRequest`. Add a new test function in the style of `TestPipelineSourceRoundTrip` (do not replace it) covering:\n1. POST /api/v1/pipelines with `\"pull_request\": false` -> the file under `rf.factoryDir/pipelines/` contains `pull_request: false` and the loaded pipeline reports `NoPullRequest == true` (create live-reloads, so no manual reload is needed).\n2. GET /api/v1/pipelines/<name>/source returns `pull_request\": false`, and PUTting that same object back to `/api/v1/pipelines/<name>` leaves the line in the file with `NoPullRequest == true`. This is the regression the ticket exists for. Write the pipeline file directly into `rf.factoryDir/pipelines/` and call `rf.postReload(t, rf.token)` first if you need the pre-existing declaration.\n3. PUT with `\"pull_request\": true` -> preserved in the file, `NoPullRequest == false`.\n4. A pipeline with no `pull_request` key round-trips with NO `pull_request` line written (no spurious `pull_request: true`).\n5. Round-trip a pipeline that `extends: legacy` and sets `pull_request: false` (the fixture ships `presets/default.yaml` and `presets/legacy.yaml`), confirming `extends` and `pull_request` both survive together.\n\nDO NOT TOUCH: `internal/factory/`, `internal/engine/`, `internal/sources/`, `internal/runner/`, `internal/e2e/`, `internal/fakegh/`, `internal/ship/`, the web frontend (`internal/controlplane/web/src` or `web/dist` — the Pipelines tab PUTs back the source object it read, so it preserves the field with no JS change), `CHANGELOG.md` (generated by `scripts/release-notes.sh`), `VISION.md`, anything under `docs/`. The behaviour change is confined to the HTTP payload struct.\n\nDO NOT add strict/unknown-key rejection to the JSON decoder; the API ignores unknown keys today (verified: `bogus_key` -> 200, key dropped) and that is out of scope.\n\nVERIFY. From the repo root: `go test -race ./internal/controlplane ./internal/factory ./internal/engine` (baseline is green), `go vet ./...`, `just staticcheck`, `just format-check` (`gofmt -l $(git ls-files '*.go')` must print nothing), and `go build ./...`. Commit with a Conventional Commit message, e.g. `fix(pipelines): the pipelines API round-trips pull_request`."
    },
    {
      "id": 2,
      "title": "Document the pull_request pipeline key and record the plan",
      "prompt": "Documentation-only ticket. Touch ONLY: `docs/factory.md`, `ARCHITECTURE.md`, a NEW file `docs/plans/pipelines-pull-request-parity.md`, and one bullet in the existing `docs/plans/mcp-loop-steps-parity.md`. Do NOT touch any Go or JS file, `CHANGELOG.md` (generated by `scripts/release-notes.sh`), `VISION.md`, `docs/designs/` (AGENTS.md reserves it for multi-ticket/architectural specs), `docs/mcp.md`, `docs/run-api.md`, `docs/pipelines.md`, `examples/`, or `internal/`.\n\nTHE CONTRACT BEING DOCUMENTED (already implemented in the factory; do not change it, and do not wait on the code subtask — subtask 1 makes the Pipelines API preserve it):\n- `pull_request: false` on a pipeline means a job on that pipeline is NOT expected to open a pull request. A run that reports `no_change` and has no pull request then ends `done` instead of `failed`; the result is judged by `result.md`, and the job is handed back to the person who filed it. Source: `expectsPullRequest` in `internal/engine/engine.go:1363-1372` and the `protocol.OutcomeNoChange` branch of `decide` in `internal/engine/engine.go:1441-1464`.\n- Omitting `pull_request` means a pull request IS expected (the default).\n- `pull_request: true` is allowed and is identical in effect to omitting it.\n- `extends` inherits the setting; a child pipeline that sets `pull_request` wins over the parent it extends.\n- Use it for pipelines whose work lands somewhere other than a pull request: a branch a person turns into a PR themselves, or no repository change at all (e.g. triage or research jobs that only write `result.md`). `docs/designs/failure-fixer.md` already builds such a pipeline.\n\n1. In `docs/factory.md`, in the \"## Pipelines\" section (starts at line 49, the one that explains `description`, `timeout`, `runs_on` and the step kinds), state the key in the same voice as the surrounding prose: one short paragraph plus, if it reads naturally, a `pull_request: false` line in the example pipeline block. Mention that it is a pipeline-level setting like `timeout`, that it is inherited by `extends`, and what \"done without a pull request\" means for the job's status. Link to the merge-policy/gates prose only if it does not duplicate it. Keep the file's existing heading and list style; do not restructure it.\n2. In `ARCHITECTURE.md`, update the paragraph that says \"After a completed run, the control plane checks the branch for a pull request: an open pull request puts the job in `pr_ready`, and a merged one puts it in `done`\" (around line 110) so it notes that a pipeline declaring `pull_request: false` is not expected to have one, and such a run ends `done` on a `no_change` report. CONTRIBUTING.md asks for ARCHITECTURE updates when contracts change; keep it to one or two sentences.\n3. Create `docs/plans/pipelines-pull-request-parity.md` following the structure of `docs/plans/mcp-dependency-waiting-for-parity.md` and `docs/plans/mcp-loop-steps-parity.md`: title, \"What and why (one paragraph)\", \"Reproduction (real output, not inference)\", \"Design decisions\", \"Out of scope\", \"Resolved (auto)\". Use this reproduction, run in a throwaway copy of this checkout with the repo fixture (`newReloadFixture`, `getPipelineSource`, `rf.call`, `rf.postReload`) and `factory/pipelines/no-pr.yaml` = `pull_request: false` plus one shell step:\n\n    factory NoPullRequest before round trip = true\n    GET /api/v1/pipelines/no-pr/source (status 200) = {\"name\":\"no-pr\",\"pipeline\":{\"description\":\"Branch-only pipeline.\",\"steps\":[{\"name\":\"work\",\"run\":\"echo hi\"}]}}\n    PUT /api/v1/pipelines/no-pr with only {\"name\":\"no-pr\"} -> 400; PUTting back the full object GET returned -> 200 {\"name\":\"no-pr\"}\n    no-pr.yaml after the round trip = \"description: Branch-only pipeline.\\nsteps:\\n  - name: work\\n    run: echo hi\\n\"\n    loaded no-pr NoPullRequest = false\n\n   Name `internal/controlplane/pipelines_http.go` as the seam, note that only GET has a `/source` suffix (`GET /api/v1/pipelines/{name}/source`, `POST /api/v1/pipelines`, `PUT /api/v1/pipelines/{name}`, `internal/controlplane/server.go:648-654`), and state the subtask split (1: Go + tests in internal/controlplane, 2: these docs). Under \"Out of scope\" list: no toggle in the web Pipelines tab (it PUTs back the source object it read, so the field is preserved without a UI change, and a control would need a rebuilt `web/dist` bundle); the `GET /api/v1/pipelines` list (`presetView`) and MCP do not expose pipeline sources; the API does not reject unknown pipeline keys (it ignores them — verified, `bogus_key` -> 200 and dropped); the factory's 1 MiB per-file cap and `github_cache` generation/expiry tests remain untouched.\n4. In `docs/plans/mcp-loop-steps-parity.md`, the \"Out of scope\" bullet that defers \"The undocumented `pull_request:` pipeline key (`internal/factory/factory.go:959`) — not mentioned in `docs/factory.md`; documenting it is a different ticket\" must now point at the new plan file so the deferral is closed. Keep the bullet, change only its tail.\n\nVERIFY by reading the rendered markdown for internal consistency: every claim must match the contract above, the links must resolve to files that exist in the repo (`docs/factory.md`, `docs/plans/pipelines-pull-request-parity.md`, `internal/factory/factory.go`, `internal/engine/engine.go`), and no heading or list in `docs/factory.md` is broken. Commit with a Conventional Commit message, e.g. `docs(pipelines): document the pull_request pipeline key and close the deferred parity item`."
    }
  ]
}
```
