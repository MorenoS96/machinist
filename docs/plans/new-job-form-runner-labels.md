# Plan: the New job form can target runner labels (`runs_on`)

## What and why

Runner labels are how a team sends a job to the machine that can run it (a GPU box, a macOS host).
Every surface of Machinist already speaks them — pipelines (`runs_on:` in `factory/pipelines/*.yaml`),
the run API (`docs/run-api.md:25`), automations front matter (`docs/factory.md:748`) and MCP
`run_job` (`docs/mcp.md:42`) — and the web app already *displays* them: the job page shows "Runs on"
pills (`internal/controlplane/web/src/job-page.jsx:824`), the Runners page lists each runner's
labels (`runners.jsx:169`), and the job page warns when no online runner advertises a job's labels
(`runners.jsx:288`). The **New job form** is the one place in the control plane that cannot set them:
`runRequest` (`internal/controlplane/web/src/new-job.js:87`) never emits `runs_on`, and grepping
`internal/controlplane/web/src` for `runs_on` finds it only in the automations editor and in read-only
display. So a team that has a labelled runner must hand-edit pipeline YAML, `curl` the run API, or
use MCP to reach it from the web UI. "Copy as new" makes it worse: it prefills pipeline, repo, base
branch, harness, model, inputs and prompt (`new-job-page.jsx:133-141`) but drops `runs_on`, so
duplicating a label-targeted job silently loses its target. This is the gap the repo itself names
twice as "its own ticket" (`docs/designs/job-dependencies.md` out-of-scope list, and
`docs/plans/run-api-retry-after-parity.md` "Resolved (auto)"). `VISION.md` §Next says "Nothing
queued", so this is rule 2 of the brief: a concrete, testable parity gap in shipped behaviour.

## Reproduction (real output, not inference)

```sh
cd internal/controlplane/web && node --input-type=module -e "
import { runRequest } from './src/new-job.js';
console.log(JSON.stringify(runRequest({ key: 'ui-1', pipeline: 'default', repo: 'owner/app', prompt: 'Do the thing', harness: 'pi' })));"
# {"key":"ui-1","pipeline":"default","vars":{"repo":"owner/app"},"prompt":"Do the thing","harness":"pi"}
```

No `runs_on`, and no form field to type it. Meanwhile `internal/controlplane/run_http_test.go:431-444`
proves the same endpoint accepts and normalises `runs_on` (`["gpu","linux"]`), and `run_http.go`'s job
payload returns it. The server is ready; the form is not.

## Design decisions

1. **One text input, comma-separated.** Matches the form's existing optional fields (`base_branch`,
   `harness`, `model`) and needs no new component. Not a multi-select: the labels a runner reports are
   free-form and users type them in `runner.yaml` as a list.
2. **Emit `runs_on` only when the field is non-empty**, mirroring `automationPayload`
   (`internal/controlplane/web/src/automations.js:139-142`). Empty or omitted means "inherit the
   pipeline's labels", which is exactly what `docs/run-api.md:25` already promises, so nothing
   server-side changes.
3. **Validation stays server-side.** `config.NormalizeLabels` (`internal/config/runner.go:25`)
   trims, lowercases, dedupes, sorts and rejects bad labels with a clear message; the form's
   `ErrorBanner` already surfaces API errors. No client-side regex, no duplicated rule.
4. **Labels join the idempotency key.** `keyFor` reuses one key for identical fields
   (`new-job.js:46-52`); if labels are not in the normalised fields, editing labels after a failed
   submit re-sends the old key and the run API answers with the old job. Normalise in
   `normalizedKeyFields` (trim, lowercase, drop empties) so the key matches what is sent.
5. **"Copy as new" prefills labels** from `ticket.runs_on`, which the detail endpoint already returns
   (`internal/controlplane/tickets_http.go:177`). This is a bug fix, not a new feature: today copying
   loses the labels.
6. **Show what is available.** The `/api/v1/runners` payload already carries each runner's `labels`
   (`internal/tickets/runners.go:24`) and the form already loads runners for the harness warning, so
   the hint can list the labels runners advertise using the existing `.runner-labels` / `.runner-label`
   styles (`styles.css:465-466`). No new API call.
7. **Out of scope:** `depends_on` in the New job form (a separate ticket, named in
   `docs/designs/job-dependencies.md`), a labels editor in the automations or pipeline editors, and a
   label filter on the Jobs board. The job detail page already shows labels, so no display work is
   needed.
8. **`CHANGELOG.md` is release-generated** by `scripts/release-notes.sh`; do not hand-edit it.
   `ARCHITECTURE.md` needs no change: no contract or boundary changes, only a UI field.

## Subtasks

| # | Title | Files | Depends on |
|---|---|---|---|
| 1 | New job form: a Runner labels field, its tests, and the rebuilt bundle | `internal/controlplane/web/src/new-job.js`, `new-job-page.jsx`, `new-job.test.js`, `styles.css` if needed, `internal/controlplane/web/dist/` | — |
| 2 | `docs/runners.md` says the form can set labels | `docs/runners.md` | — |

The seam is real: all code lives in one package of the frontend and one test file, so a second code
subtask would collide on the same files. The docs sentence describes semantics the run API already
implements (`docs/run-api.md:25`), so it does not need the code to land first and can run in parallel;
its prompt spells out the exact wording.

**Subtask 1 — frontend.** Add a `runs_on` field to the New job form. Test-first in
`new-job.test.js`: `runRequest` with `runs_on: ["GPU", " gpu ", ""]` emits `runs_on: ["gpu"]`; with
`[]` or `""` it emits no `runs_on` key at all (so the existing body assertions at lines 8-40 stay
true); `keyFor` gives a new key when labels change and the same key when they are merely re-typed with
different case or spacing; a rendered form contains a labelled input `new-job-runner-labels` and a
hint. Then wire it into `new-job-page.jsx` (state, submit, and the copy-from prefill), rebuild
`dist` with `npm run build` and commit it — CI fails if the tracked bundle is not current
(`.github/workflows/ci.yml:47-50`, `CONTRIBUTING.md:41-45`). Verify with `npm test`,
`npm run build`, `git status --porcelain -- internal/controlplane/web/dist` empty, `go build ./...`
and `go test -race ./internal/controlplane`.

**Subtask 2 — docs.** One sentence in the runner-label section of `docs/runners.md` naming the
**New job** form as a way to set a job's `runs_on`, in the same style as the existing sentence that
names the pipeline, the API and MCP.

## Resolved (auto)

- Resolved (auto): Which roadmap item? — `VISION.md:126` says "Nothing queued", so the brief's rule
  2 applies and the chosen item is the parity gap `docs/designs/job-dependencies.md` and
  `docs/plans/run-api-retry-after-parity.md` both name as "its own ticket".
- Resolved (auto): Why labels and not `depends_on` in the same ticket? — `depends_on` needs a job
  picker and dependency validation in the UI; labels need one text field. Splitting keeps this job
  finishable in one pass.
- Resolved (auto): Free text or multi-select? — Free text, comma-separated, matching the optional
  string fields already in the form; the server already validates and normalises.
- Resolved (auto): Should an empty field send `runs_on: []`? — No. `[]` and absent are the same thing
  to `NormalizeLabels` (it returns nil), and "clear the pipeline's labels" is not a documented use
  case for a job started from the form.
- Resolved (auto): Should the form validate label syntax client-side? — No; the server's message is
  already clear and the form already shows API errors in an `ErrorBanner`.
- Resolved (auto): Is `preset` (the legacy alias) worth sending? — No; the form sends `pipeline` only
  and the API accepts both, so adding nothing keeps the payload minimal.
- Resolved (auto): Baseline is green — `npm test` 219/219 pass, `go test -race ./internal/controlplane`
  294 pass, `npm run build` reproduces the committed `dist` byte-for-byte (`git status` clean).

## Open questions

None. There was no `answers.md`, and every question the draft left open is already
resolved above from the repo's own code and docs (`runRequest` at `new-job.js:87`,
`keyFor`/`normalizedKeyFields` at `new-job.js:35-52`, the `runs_on` pattern at
`automations.js:139-142`, `docs/run-api.md:25`, `docs/runners.md:77`).

## plan.json

```json
{
  "task": "new-job-form-runner-labels",
  "repo": "MorenoS96/machinist",
  "summary": "Runner labels (runs_on) decide which machine can take a job, and every surface of Machinist already supports them: pipelines, the run API, automations and MCP. The web app displays them on the job page and the Runners page but the New job form cannot set them, and 'Copy as new' drops them, so a team with a GPU or macOS runner has to leave the web UI to target it. This ticket adds a Runner labels field to the New job form — comma-separated, sent only when non-empty, part of the idempotency key, prefilled when copying a job, with a hint listing labels the online runners advertise — plus frontend tests and the rebuilt committed dist bundle, and one sentence in docs/runners.md naming the form as a way to set runs_on. No server change is needed: config.NormalizeLabels and internal/sources/run.go already accept, normalise and validate runs_on, and run_http_test.go already proves it.",
  "open_questions": [],
  "subtasks": [
    {
      "id": 1,
      "title": "New job form: a Runner labels field, tests, and the rebuilt bundle",
      "prompt": "Repo MorenoS96/machinist. Work only in internal/controlplane/web (source and the committed dist bundle). Goal: the New job form can set a job's runner labels (runs_on), like the run API, MCP and automations already can.\n\nRead first: internal/controlplane/web/src/new-job.js (runRequest at line 87, keyFor/normalizedKeyFields at 36-52), internal/controlplane/web/src/new-job-page.jsx (NewJobPage, loadCopy 101-111, loadOptions 113-141, submit 181-199, form markup 200-265), internal/controlplane/web/src/new-job.test.js (runRequest assertions lines 8-40, keyFor retry test 61-76, form render tests 143-261), internal/controlplane/web/src/automations.js lines 139-142 (the house pattern for emitting runs_on only when non-empty), internal/controlplane/web/src/styles.css lines 420-431 and 465-466 (.new-job, .new-job-fields-row, .runner-labels, .runner-label), internal/controlplane/web/src/runners.jsx line 169 (how labels are displayed). The server side is already correct: internal/sources/run.go accepts runs_on and config.NormalizeLabels (internal/config/runner.go:25) trims, lowercases, dedupes, sorts, and rejects a label that does not match ^[a-z0-9][a-z0-9._-]*$ with a clear error; /api/v1/runners returns each runner's labels (internal/tickets/runners.go:24); the job detail returns runs_on (internal/controlplane/tickets_http.go:177). Do not change any Go file.\n\nWrite the tests FIRST in internal/controlplane/web/src/new-job.test.js, then implement (red-green). Required behaviour:\n1. runRequest accepts a runsOn argument and puts an array of labels in the body ONLY when at least one label survives normalisation (trim, lowercase, drop empty strings). With [], '' or omitted, the body has no runs_on key at all, so every existing assertion in new-job.test.js keeps passing.\n2. The label list participates in the idempotency key: keyFor returns the same key for identical labels and a NEW key when the labels change, and labels typed as ['GPU', 'gpu ', ''] and ['gpu'] must produce the same key (normalise in normalizedKeyFields).\n3. A pure helper exported from new-job.js (e.g. runnerLabels(runners)) returns the sorted unique labels advertised by the runners array, ignoring runners with no labels; test it in new-job.test.js.\n4. The rendered form has a labelled text input with id 'new-job-runner-labels', label 'Runner labels' and an '(optional)' marker like the Base branch field, placeholder 'e.g. gpu, macos', placed after the pipeline/inputs block and before the harness/model row; a field-hint says only runners that advertise these labels can take the job. When the loaded runners report labels, show them as a pill list using the existing .runner-labels/.runner-label classes so users know what is available. The input is disabled while the submit is pending, like the other fields, and Ctrl/⌘+Enter still submits.\n5. Submitting sends runs_on to POST /machinist/run; if the server rejects a label the existing ErrorBanner shows the message (no new error handling).\n6. Copying a job ('#/new?from=<id>') prefills the labels field from the copied ticket's runs_on; today it is dropped.\n\nThen rebuild the committed bundle and commit it: cd internal/controlplane/web && npm ci && npm test && npm run build. CI checks that internal/controlplane/web/dist is committed and current (git diff --exit-code -- internal/controlplane/web/dist), so the dist change must be in the commit. Verify: npm test (219 tests must still pass, plus the new ones), npm run build, git status --porcelain -- internal/controlplane/web/dist shows nothing uncommitted after committing, go build ./... and go test -race ./internal/controlplane (294 tests, untouched, must stay green). Commit on the branch you were created on with Conventional Commit messages (see CONTRIBUTING.md); never push or merge. Do NOT touch CHANGELOG.md (release-generated by scripts/release-notes.sh), docs/, any Go file, or any other frontend page."
    },
    {
      "id": 2,
      "title": "docs/runners.md names the New job form as a way to set runs_on",
      "prompt": "Repo MorenoS96/machinist. Docs only — change no code.\n\nIn docs/runners.md, the runner-label paragraph (line 77) currently says a pipeline or 'a job/automation request (via runs_on in the API or automation front matter)' can require labels, and that MCP run_job takes the same field. Add the web app to that list: state that the New job form has a Runner labels field that sets the job's runs_on (comma-separated labels, only applied when non-empty; leaving it blank inherits the pipeline's labels), and that the job page shows the labels under 'Runs on'. Keep the sentence style and the existing links (mcp.md, run-api.md) intact, and do not invent semantics beyond what docs/run-api.md:25 already states.\n\nDo not touch any other file, any Go or JS code, CHANGELOG.md or docs/designs/. Verify nothing broke with: go build ./... and go test -race ./internal/controlplane (docs-only, so they must stay green). Commit with a Conventional Commit message, e.g. 'docs(runners): the New job form can set runner labels'."
    }
  ]
}
```
