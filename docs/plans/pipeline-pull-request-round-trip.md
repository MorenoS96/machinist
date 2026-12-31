# Plan: the Pipelines editor stops silently dropping `pull_request:`

## What and why

The factory accepts a pipeline-level `pull_request:` key (`internal/factory/factory.go:959` →
`rawPreset.pullRequest` (:604) → `Preset.NoPullRequest` (:145, set at :1522)) and the engine acts on
it (`Engine.expectsPullRequest`, `internal/engine/engine.go:1363-1372`, used by `decide` at :816: a
pipeline declaring `pull_request: false` that reports `no_change` ends `done` instead of failed). But
the control plane's pipeline editor **deletes that key on every save**: `pipelineSource`
(`internal/controlplane/pipelines_http.go:18-28`) lists every key the factory parser accepts — its
own comment states the invariant, "A pipelineSource covers every key the factory parser accepts, so
a decode-encode round trip through it cannot drop a field" — and `pull_request` is the one accepted
key missing from it. `getPipelineSource` (:155) decodes with plain `yaml.Unmarshal`, so the key is
gone before the client ever sees it, and `updatePipeline` (:200) re-marshals the struct and writes
the file without it. Anyone setting `pull_request: false` by hand, or in a recipe copied from
`docs/designs/failure-fixer.md:160`, loses it the first time they touch the pipeline through the UI
or `curl`, and the job quietly starts expecting a pull request again. The key is also undocumented:
`docs/factory.md` §Pipelines and `docs/pipelines.md` never mention it, and
`docs/plans/mcp-loop-steps-parity.md:71` explicitly defers it as "a different ticket".

`VISION.md` §Next says "Nothing queued", so the roadmap has no queued item; this is the smallest
named, deferred ticket in `docs/plans/`, and it also satisfies rule 2 directly (shipped behaviour
with no test coverage). One struct field, one test, one docs section.

## Reproduction (real output, not inference)

Run on a throwaway copy of this checkout in `/tmp/probe` (the workspace was untouched) with a
fixture pipeline `factory/pipelines/noppr.yaml`:

```yaml
description: Ship without a pull request.
pull_request: false
steps:
  - name: work
    run: echo hi
```

`go test -count=1 -race ./internal/controlplane -run TestProbePullRequestRoundTrip -v`, before the fix:

```
before: NoPullRequest=true ok=true
GET source: {"description":"Ship without a pull request.","steps":[{"name":"work","run":"echo hi"}]}
PUT status=200 body={"name":"noppr"}
file after round trip:
  description: Ship without a pull request.
  steps:
    - name: work
      run: echo hi
after: NoPullRequest=false ok=true
```

After adding `PullRequest *bool \`yaml:"pull_request,omitempty" json:"pull_request,omitempty"\`` to
`pipelineSource` (same probe):

```
GET source: {"description":"Ship without a pull request.","pull_request":false,"steps":[...]}
file after round trip: description: … / pull_request: false / steps: …
after: NoPullRequest=true ok=true
```

Baseline on this checkout: `go test ./internal/controlplane` passes; the repo reports ~1,880 Go
tests and 233 frontend tests green on main. No red baseline to fix first.

## Design decisions

1. **`*bool`, not `bool`.** `omitempty` on a plain `bool` would erase `pull_request: false` (its
   zero value) and would make "unset" and "false" indistinguishable. Verified above: a non-nil
   pointer to `false` is emitted.
2. **`pipelineSource` only, not `pipelineSourceStep`.** The factory's step schema
   (`rawStepYAML`, `internal/factory/factory.go:888-901`) has no `pull_request`; adding it to steps
   would accept keys the factory rejects.
3. **No UI change.** `internal/controlplane/web/src/pipelines-page.jsx` PUTs the whole `doc` object
   it read, so once the API carries the field the Pipelines tab preserves it without a new control.
   A checkbox in the Pipelines tab is a real follow-up, not part of this fix.
4. **A round-trip coverage test, not just the one key.** The existing comment states an invariant
   that nothing enforces. Subtask 1 adds a test that writes a pipeline exercising every top-level key
   the factory accepts, reads it back, PUTs it, and asserts every key is still in the file — the
   next key added to the factory will fail that test instead of silently vanishing. (Use `preset:`
   in `on_merge` so the `pipeline:` alias normalisation is not mistaken for a dropped key.)
5. **`extends` inheritance is documented, not implemented.** `internal/factory/factory.go:1273,
   1279-1280` already inherits `pull_request` from the base pipeline and lets the child override it.
   The docs subtask states that; no code change is needed.
6. **`CHANGELOG.md` is untouched.** It is generated at release time by `scripts/release-notes.sh`.
7. **Not taken (deliberately, larger or weaker):** `internal/ship/pr.go:42` never passes `--base`
   to `gh pr create` (real gap, but it touches the shipped scripts plus `fakegh` and `internal/e2e`);
   `github_cache.go` TTL/generation tests; the stale token-scope claim in `docs/mcp.md:15`; stale
   status headers in `docs/designs/`.

## Subtasks

**1. Keep `pull_request:` through the pipeline source round trip (Go only)**
— `internal/controlplane/pipelines_http.go`, `internal/controlplane/pipelines_http_test.go`. Tests
written first, then the field. Independent of 2.

**2. Document `pull_request:` (docs only)**
— `docs/factory.md`, `docs/pipelines.md`, `docs/plans/pipeline-pull-request-round-trip.md`.
Independent of 1 (the behaviour it documents already exists in the factory). No file overlap.

## Open questions

None. Every ambiguity found is resolved above and recorded in the `Resolved (auto)` list.

## Resolved (auto)

- **Is `pull_request` dead code or reachable?** Reachable: `TestPullRequestFlag`
  (`internal/factory/factory_test.go:1165`) and `internal/engine/engine_test.go:964` exercise
  `NoPullRequest`; the probe above shows the engine reading the value from a pipeline file on disk.
- **Should the Pipelines tab get a toggle?** No — out of scope for a round-trip bug; the UI already
  preserves the field once the API carries it. Recorded as a follow-up.
- **Should `presetView` (the pipeline list) report `pull_request`?** Not needed for the fix; recorded
  as a follow-up.
- **Which docs file?** `docs/factory.md` §Pipelines is the syntax reference, so it gets the key;
  `docs/pipelines.md` gets one line pointing at it, because that is where people copy recipes from.
- **Is the "covers every key" comment true for the rest of the struct today?** Yes for
  `pipelineSourceStep` vs `rawStepYAML` and `pipelineSourceLoop` vs `rawLoopYAML`; `pull_request` is
  the only gap. `on_merge` accepts the legacy `pipeline:` alias, which the round trip normalises to
  `preset:` — behaviour-equivalent, left alone.
- **Which tests to run?** `go test -race ./internal/controlplane`, `go vet ./...`, `just format-check`,
  `just staticcheck`, `go build ./...`. `internal/e2e` is ~8-15 min and untouched by this change, so
  subtasks skip it; `just check` (the full CI gate) still runs on the PR.

## plan.json

```json
{
  "task": "pipeline-pull-request-round-trip",
  "repo": "MorenoS96/machinist",
  "summary": "The factory and the engine honour a pipeline-level pull_request: false, but the control plane's pipeline editor drops the key on every save because pipelineSource in internal/controlplane/pipelines_http.go does not list it, silently breaking pipelines meant to end without a pull request. Fix it with one struct field plus round-trip tests, and document the key in docs/factory.md and docs/pipelines.md, which is the ticket docs/plans/mcp-loop-steps-parity.md line 71 explicitly deferred.",
  "open_questions": [],
  "subtasks": [
    {
      "id": 1,
      "title": "Keep pull_request through the pipeline source round trip",
      "prompt": "Repo: MorenoS96/machinist (Go module path github.com/owainlewis/machinist, Go 1.26, tabs, no testify, sentence-y comments).\n\nBug: internal/controlplane/pipelines_http.go defines the struct pipelineSource (lines 18-28), whose comment says \"A pipelineSource covers every key the factory parser accepts, so a decode-encode round trip through it cannot drop a field: the factory itself rejects unknown keys.\" The factory parser does accept a pipeline-level pull_request key (internal/factory/factory.go:959 parses it into rawPreset.pullRequest at :604, and :1522 turns it into Preset.NoPullRequest), and the engine acts on it (internal/engine/engine.go:1363-1372 expectsPullRequest, called by decide at :816: a pipeline with pull_request false that reports no_change ends done instead of failed). pipelineSource has no pull_request field, so GET /api/v1/pipelines/<name>/source drops it and PUT /api/v1/pipelines/<name> writes the file without it. Reproduced with real output: a pipeline file with pull_request: false came back from GET as {\"description\":...,\"steps\":[...]} with no pull_request, and after the PUT the file on disk had no pull_request line and factory.Load reported NoPullRequest=false.\n\nWrite the tests first, in internal/controlplane/pipelines_http_test.go (it already has TestPipelineSourceRoundTrip at line 24 and TestPipelineCreateValidation at line 133; reuse newReloadFixture(t), rf.call(t, method, path, rf.token, body), getPipelineSource(t, rf, name), writeFile(t, path, content) and rf.factoryDir from reload_test.go). Add TestPipelineSourcePreservesPullRequest with subtests:\n  a) write a pipeline file straight into filepath.Join(rf.factoryDir, \"pipelines\", \"no-pr.yaml\") with description, pull_request: false and one step; GET .../source must return a pipeline object whose pull_request is false (decode the JSON into map[string]any and check);\n  b) PUT that same source back to /api/v1/pipelines/no-pr, then read the file from disk: pull_request: false must still be in it, and factory.Load(rf.factoryDir) must still report NoPullRequest == true for that pipeline (writePipelineFile live-reloads, so a dropped key shows up as NoPullRequest == false);\n  c) pull_request: true also survives the GET/PUT round trip;\n  d) a pipeline with no pull_request key gains no pull_request line after a round trip;\n  e) POST /api/v1/pipelines with pull_request: false in the body writes the key into the new file.\nThen add one short test, TestPipelineSourceRoundTripKeepsEveryFactoryKey, that writes a pipeline using every top-level key the factory accepts (description, timeout, harness, model, runs_on, inputs with a default, on_merge written with preset: rather than the legacy pipeline: alias, pull_request: false, and a step with name, run, timeout, idle_timeout), GETs it, PUTs it back, and yaml.Unmarshal the file into map[string]any asserting every one of those keys is still present. That is the guard for the invariant the comment claims.\n\nRun the tests and confirm they fail. Then add to pipelineSource, placed after Model so the emitted YAML reads naturally, a field: PullRequest of type *bool with tag yaml:\"pull_request,omitempty\" json:\"pull_request,omitempty\", realigned so gofmt is happy. It must be *bool: a plain bool with omitempty would erase pull_request: false. Do NOT add the field to pipelineSourceStep (rawStepYAML in internal/factory/factory.go:888-901 has no pull_request).\n\nRe-run until green, then: go test -race ./internal/controlplane, go vet ./..., just format-check, just staticcheck, go build ./.... Skip internal/e2e (8-15 min, untouched by this change).\n\nConstraints: touch only internal/controlplane/pipelines_http.go and internal/controlplane/pipelines_http_test.go. Do not change internal/factory/*, internal/engine/*, internal/controlplane/web/*, VISION.md, CHANGELOG.md (release-generated) or docs/. Commit on your task branch with a conventional message such as: fix(pipelines): keep pull_request through the pipeline source round trip. Report the failing-then-passing test output in your result."
    },
    {
      "id": 2,
      "title": "Document the pull_request pipeline key",
      "prompt": "Repo: MorenoS96/machinist. Docs-only ticket: do not touch any Go or JS file.\n\nContext: a pipeline can declare pull_request: false. The factory parses it (internal/factory/factory.go:959 -> Preset.NoPullRequest at :145/:1522) and the engine uses it: expectsPullRequest (internal/engine/engine.go:1363-1372) means a job on such a pipeline that reports no_change ends done instead of failed, because there is no pull request for it to have opened. extends inheritance already carries the key (internal/factory/factory.go:1273 and 1279-1280 inherit it from the base pipeline and let the child override it). The key is undocumented today; docs/plans/mcp-loop-steps-parity.md line 71 defers it as \"a different ticket\", and this job is that ticket.\n\nWrite, in the voice and formatting of the surrounding docs (short declarative sentences, a fenced yaml snippet, no marketing):\n1. docs/factory.md, section ## Pipelines: in the snippet that already shows description, timeout and runs_on, add a line  pull_request: false   # optional; this pipeline's jobs do not end in a pull request  and one short paragraph after the snippet explaining that a pipeline whose steps publish their result somewhere other than a pull request (a branch a person turns into a PR, or no repository change at all) should declare pull_request: false, otherwise a run reporting no change is treated as a failure because no pull request proves the work landed; and that a pipeline using extends inherits pull_request from the base pipeline unless it sets its own. Link to the existing [Automatic retries](#automatic-retries) heading.\n2. docs/pipelines.md: one line in the intro or the recipe-gallery lead-in saying a recipe can set pull_request: false when it opens no pull request, linking to the Pipelines section of factory.md.\n3. Create docs/plans/pipeline-pull-request-round-trip.md as the ticket record, in the Engineering Spec style used by docs/designs/ (Author / Status / Date / Issues / Baseline header, then Summary): What and why; Requirements (a pipeline's pull_request key survives a read-edit-save round trip through the Pipelines tab and the pipeline API); Out of scope (no Pipelines-tab checkbox for the key, no change to merge policies or the shipped example pipelines); Acceptance criteria (a file with pull_request: false is returned by GET /api/v1/pipelines/<name>/source, survives PUT, and still reports NoPullRequest after reload; the key is documented in docs/factory.md).\n\nBefore writing any link, check the heading or path exists in the repo. Quote the exact factory.go or engine.go line you are describing. Commit on your task branch with a message such as: docs(factory): document the pull_request pipeline key."
    }
  ]
}
```
