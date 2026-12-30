# Plan: the New job form can declare a job dependency (`depends_on`)

## What and why

A job started with `depends_on` stays `queued` until the job it waits for is `done` and its pull
request is merged. Every way of starting a job can say that except the human one: the run API takes
`depends_on` (`docs/run-api.md:26`), MCP `run_job` takes it (`docs/mcp.md`), the job page already
shows a "Depends on" link (`internal/controlplane/web/src/job-page.jsx:820`), yet the **New job
form** has no field for it and `runRequest` (`internal/controlplane/web/src/new-job.js:105`) never
emits it — `grep -rn depends internal/controlplane/web/src` finds nothing. So a person who wants a
second job to wait for the first one's pull request to land has to leave the web app and `curl`.
The repo names this exact gap twice: `docs/designs/job-dependencies.md:80` lists "The web 'New job'
form: dependencies are declared by machines today, not by a human filling in a form" as out of
scope, and the ticket that just shipped, `docs/plans/new-job-form-runner-labels.md:58`, says
"**Out of scope:** `depends_on` in the New job form (a separate ticket, named in
`docs/designs/job-dependencies.md`)" — the split was made precisely because "`depends_on` needs a
job picker" (line 97). `VISION.md` §Next says "Nothing queued", so this is the smallest item on the
repo's own dependency thread that can be finished in one job.

## Reproduction (real output, not inference)

```sh
cd internal/controlplane/web && node --input-type=module -e "
import { runRequest } from './src/new-job.js';
console.log(JSON.stringify(runRequest({ key: 'ui-1', pipeline: 'default', repo: 'owner/app', prompt: 'Do the thing', harness: 'pi' })));"
# {"key":"ui-1","pipeline":"default","vars":{"repo":"owner/app"},"prompt":"Do the thing","harness":"pi"}
```

No `depends_on`, and no field to type it. Meanwhile the same endpoint already accepts it:
`internal/sources/run.go:50` has `RunRequest.DependsOn`, `Run` validates it through
`dependency(ctx, ref, ownKey)` (`run.go:107-121`, self-reference → `a job cannot depend on itself`,
unknown → `depends_on %q does not name a job`), and `internal/controlplane/run_http.go:47` returns
`depends_on` in the job payload. The server is ready; the form is not.

Baseline measured on this checkout: `go test ./...` green (1877 tests across 23 packages, including
the ~6.5 min `internal/e2e` suite), and `cd internal/controlplane/web && npm ci && npm test` → 224
frontend tests pass.

## Design decisions

1. **A picker, not a free-text field.** A human cannot guess a `t_…` job ID, and the repo's own
   reasoning for deferring this field was that it "needs a job picker"
   (`docs/plans/new-job-form-runner-labels.md:97`). The picker reads `GET /machinist/jobs`
   (`run_http.go:193-210`), which the web session can already read and which returns recent jobs
   newest first, capped at 200 (`tickets.DefaultTicketLimit`). No new endpoint.
2. **Only jobs that can still block are offered.** A dependency only matters while it has not
   landed: keep `queued`, `running`, `waiting`, and a `done` job whose `pr_state` is `open` (its
   pull request has not merged, so the wait is real); drop `done`, `failed` and `cancelled` jobs.
   This mirrors the engine rule (`Engine.DependencyLanded`, `internal/engine/engine.go:486`) using
   the two fields the payload already carries, and it does not re-implement anything server-side —
   it only decides what to list. A finished dependency is still expressible through the API or MCP,
   so the docs must not claim the form covers every reference.
3. **Emit `depends_on` only when non-empty**, mirroring `runs_on` in `runRequest` (`new-job.js:127`)
   and `automationPayload` (`automations.js:139-142`), so every existing body assertion in
   `new-job.test.js:8-40` keeps passing.
4. **It joins the idempotency key.** `keyFor`/`normalizedKeyFields` (`new-job.js:35-62`) already
   normalise `harness`, `model`, `base_branch`, `runs_on`. Without `depends_on`, editing the
   dependency after a failed submit re-sends the old key and the run API answers with the old job.
   `""` and absent must hash the same.
5. **Validation stays server-side.** The `ErrorBanner` already surfaces 400 messages; adding a
   client-side check would duplicate `dependency()` and drift from it. Same call the labels ticket
   made (decision 3 of `docs/plans/new-job-form-runner-labels.md`).
6. **"Copy as new" does not prefill the dependency.** `runs_on` prefills because the target machine
   is a stable property of the pipeline; a dependency is a one-off temporal relationship that may
   already have merged. Prefilling it would silently make a copy wait for a job it has nothing to
   do with.
7. **No new design spec.** `AGENTS.md` reserves `docs/designs/` for multi-ticket features; this
   completes the existing `docs/designs/job-dependencies.md`, whose out-of-scope bullet and Files
   section are edited instead.
8. **The committed bundle is part of the change.** CI runs `npm run build` then
   `git diff --exit-code -- internal/controlplane/web/dist` (`.github/workflows/ci.yml:45-51`), and
   `dist/` is git-tracked (`.gitignore` re-includes it), so `dist` must be rebuilt and committed.
   `CHANGELOG.md` is release-generated by `scripts/release-notes.sh` — do not hand-edit it.
9. **No `e2e` fixture work.** `grep new-job internal/e2e` finds nothing, so the Playwright suites do
   not touch the New job form.

## Resolved (auto)

- **Picker or text field?** Picker over recent jobs from `GET /machinist/jobs`; no free-text field.
  (`docs/plans/new-job-form-runner-labels.md:97` says `depends_on` "needs a job picker".)
- **Which jobs are listed?** In-flight jobs only: `queued`, `running`, `waiting`, or `done` with
  `pr_state` `open`. Finished dependencies are still settable via the API/MCP.
- **Does "copy as new" carry the dependency over?** No — a dependency is one-off, not a property of
  the pipeline. The existing copy-prefill test stays unchanged.
- **Client-side validation of the reference?** None; the server's 400 shows in `ErrorBanner`.
- **Does the new fetch break "NewJobPage still loads when /api/v1/runners fails"
  (`new-job.test.js:316`)?** Only if unhandled. The new fetch uses the same tolerant
  `.catch(() => ({ loaded: false, jobs: [] }))` shape as `loadRunners`, so a failing stub degrades to
  an empty list instead of throwing.
- **Is `depends_on` supported for automations?** No, and this ticket does not change that
  (`docs/designs/job-dependencies.md:73-74`); the form is a run request, not a schedule.
- **Which ticket?** Rule 1 of the brief: the roadmap (`VISION.md` §Next) is exhausted, and two plan
  files name this field as a deferred separate ticket. Rejected as too big for one job:
  `docs/designs/egress-credential-proxy.md` (Status *Proposed*, 3 slices), the failure-fixer poller
  (slices live in the separate `machinist-workspace` repo), fakegh fork/upstream emulation
  (`docs/plans/fakegh-clone-flags.md:45`, "a future ticket"). The unchecked boxes in
  `docs/designs/loop-steps-plan.md` are stale text — slices 1–6 shipped (`pipelines.js` has `loop`
  in `STEP_KINDS`, `step-editor-page.jsx` has the loop form).

## Subtasks

| # | Title | Files | Depends on |
|---|---|---|---|
| 1 | New job form: a "Depends on" picker, its tests, and the rebuilt bundle | `internal/controlplane/web/src/new-job.js`, `internal/controlplane/web/src/new-job-page.jsx`, `internal/controlplane/web/src/new-job.test.js`, `internal/controlplane/web/dist/**` | — |
| 2 | The job-dependencies spec and README say the form can declare a dependency | `docs/designs/job-dependencies.md`, `README.md`, `docs/run-api.md` | 1 |

The seam is the same one the previous ticket used: all code is in one frontend module and its one
test file, so a second code subtask would collide on the same files. Subtask 2 is chained because its
wording has to describe the shipped picker (which jobs it lists), not a guess about it.

**Subtask 1 — frontend.** Add a "Depends on" picker to the New job form, test-first. Requirements:
`runRequest` accepts `dependsOn` and emits `depends_on` only when the trimmed value is non-empty;
`keyFor` treats a changed dependency as an edit and `""` as equal to absent; a new pure helper
`dependencyOptions(jobs)` in `new-job.js` turns the `/machinist/jobs` payload into
`{ id, label }` options per decision 2, in the payload's order; the form renders a `Select` with id
`new-job-depends-on`, label "Depends on (optional)" (`.field-label` + `.field-optional`), first
option "No dependency" with value `""`, placed after the Runner labels block and before the
harness/model row, with a `.field-hint` naming the wait rule, disabled while the submit is pending;
`submit` sends it; `loadOptions` fetches `/machinist/jobs` with the tolerant `loadRunners` pattern so
a failure yields an empty list and the page still renders. Verify: `npm test` (all 224 existing
frontend tests plus the new ones), `npm run build`, then commit `dist`; `go build ./...` and
`go test -race ./internal/controlplane` stay green (no Go change).

**Subtask 2 — docs.** Drop the "web New job form" out-of-scope bullet from
`docs/designs/job-dependencies.md`, state the picker in its Goal and Files, add the field to the
New job row of the README trigger table (`README.md:154`), and note in `docs/run-api.md`'s
`depends_on` row that it can be set from the form. Semantics are quoted from
`docs/run-api.md:26`, not invented. Verify `go build ./...` and `go test -race ./internal/controlplane`.

## Open questions

None. Every ambiguity found is resolved above and grounded in a file in this checkout.

## plan.json

```json
{
  "task": "new-job-form-depends-on",
  "repo": "MorenoS96/machinist",
  "summary": "A job with depends_on waits for its dependency's pull request to merge, and every surface that starts a job already supports the field except the web New job form: runRequest never emits it and the form has no field, so a human must curl or use MCP to sequence jobs. docs/designs/job-dependencies.md lists the form as out of scope and docs/plans/new-job-form-runner-labels.md defers it to 'a separate ticket', while VISION.md says nothing else is queued, so this is the repo's own next item. The change is frontend-only: the server already validates depends_on (internal/sources/run.go dependency(), 400 on unknown or self reference) and GET /machinist/jobs already returns recent jobs with id, title, state and pr_state. Tests are written first in new-job.test.js, then runRequest emits depends_on only when non-empty, keyFor includes it in the idempotency key, a pure dependencyOptions(jobs) helper lists only jobs that can still block (queued, running, waiting, or done with an unmerged pull request), and the form renders a Select (id new-job-depends-on, 'Depends on (optional)', 'No dependency' default, hint about the wait rule) fetched with the same tolerant pattern as loadRunners. The committed dist bundle is rebuilt because CI fails on a stale one, and a chained docs subtask removes the out-of-scope bullet in the design spec and adds the field to README and docs/run-api.md. No Go code changes.",
  "open_questions": [],
  "subtasks": [
    {
      "id": 1,
      "title": "New job form: a Depends on picker, its tests, and the rebuilt bundle",
      "prompt": "Repo MorenoS96/machinist. Work ONLY inside internal/controlplane/web (source plus the committed dist bundle). Change no Go file, no docs, no CHANGELOG.md, no internal/e2e, no other frontend page.\n\nGoal: the New job form can name the job the new one waits for, and POST /machinist/run receives depends_on.\n\nRead first: internal/controlplane/web/src/new-job.js (normalizedKeyFields ~35-52, keyFor ~57, normalizeLabels ~65, runnerLabels ~72, runRequest ~105 which already emits runs_on only when non-empty at ~127, canStart ~133); internal/controlplane/web/src/new-job-page.jsx (NewJobPage state block ~85-92, loadOptions ~113-156 with the tolerant loadRunners catch at ~114-120, derived values ~168-170, submit ~184-207, form markup ~210-300; the Runner labels block at ~279-289 is the sibling to copy); internal/controlplane/web/src/new-job.test.js (runRequest body assertions 8-40, the keyFor retry test, the render test 'NewJobPage shows a Runner labels field, lists the labels runners advertise, and sends runs_on' ~397, the copy/prefill test ~451, and 'NewJobPage still loads when /api/v1/runners fails' ~316 — keep all of them passing unchanged); internal/controlplane/web/src/components/ui/select.jsx (the app's Select: <Select id value onChange disabled>{options}</Select>); internal/controlplane/web/src/jobs.js (stateLabels, isFinished); internal/controlplane/web/src/styles.css (.field-label, .field-optional, .field-control, .field-hint — reuse them, no new CSS).\n\nThe server already does its job and must not change: internal/sources/run.go:50 has RunRequest.DependsOn and dependency() at run.go:107-121 accepts a job ID (t_...) or another run request's key, rejects a self reference ('a job cannot depend on itself') and an unknown reference ('depends_on %q does not name a job') with 400; GET /machinist/jobs (internal/controlplane/run_http.go listJobs ~193-210) returns {\"jobs\":[...]} with id, title, state (queued|running|waiting|done|failed|cancelled) and pr_state, newest first, capped at 200.\n\nWrite the tests FIRST in internal/controlplane/web/src/new-job.test.js (red), then implement (green). Required behaviour:\n1. runRequest accepts a dependsOn argument and puts it in the body as depends_on ONLY when the trimmed value is non-empty. Omitted, '' and whitespace-only must add no depends_on key, so every existing body assertion keeps passing.\n2. depends_on participates in the idempotency key through normalizedKeyFields: identical or trimmed-different-but-equal values keep the same key, '' and absent are equal, and changing the dependency produces a new key.\n3. A new pure helper exported from new-job.js, dependencyOptions(jobs), takes the array from the /machinist/jobs payload and returns the jobs a new job can still wait for, in input order (the payload is newest first), each as { id, label }. Keep a job when its state is queued, running or waiting, or when its state is done and its pr_state is 'open' (its pull request has not merged, so the wait is still real). Drop done, failed and cancelled jobs and any entry without an id. label is '<title or id> · <state label>' using stateLabels from jobs.js (Queued, Running, Waiting, Done), falling back to the bare id when the job has no title. Unit-test it directly with a small fixture covering each state and the missing-title case.\n4. The rendered form has a Select with id 'new-job-depends-on' whose label text matches /Depends on/ and carries a .field-optional span, a first option 'No dependency' with value '', then one option per dependencyOptions entry. It sits after the Runner labels field and before the harness/model row (assert the order with the same technique the Runner labels test uses). A .field-hint says the job stays queued until that job is done and its pull request is merged. The select is disabled while the submit is pending, like the other fields, and Ctrl/⌘+Enter still submits.\n5. loadOptions fetches /machinist/jobs using the same tolerant pattern as loadRunners: on any non-signed-out failure return { loaded: false, jobs: [] } so the page still renders and the existing runners-failure test still passes. Store the list in options (e.g. options.dependencies) and derive the options with dependencyOptions.\n6. Submitting sends depends_on to POST /machinist/run; choosing 'No dependency' sends no depends_on key. If the run API replies 400 with an error such as 'depends_on \"t_nope\" does not name a job', the existing ErrorBanner shows the message (no new error handling).\n7. Do not prefill the dependency when copying a job ('#/new?from=<id>'); the copy test must keep passing unchanged.\n\nThen rebuild the committed bundle and commit it: cd internal/controlplane/web && npm ci && npm test && npm run build. CI checks internal/controlplane/web/dist is committed and current (git diff --exit-code -- internal/controlplane/web/dist and git status --porcelain --untracked-files=all -- internal/controlplane/web/dist), so the dist change must be in your commit.\n\nVerify: npm test in internal/controlplane/web (all 224 existing frontend tests plus the new ones pass), npm run build, go build ./..., go test -race ./internal/controlplane (untouched, must stay green). Commit on the branch you were created on with Conventional Commit messages (see CONTRIBUTING.md), for example 'feat(new-job): the New job form can set depends_on'. Never push to main and never merge."
    },
    {
      "id": 2,
      "after": 1,
      "title": "docs: the job-dependencies spec and README name the New job form dependency picker",
      "prompt": "Repo MorenoS96/machinist. Docs only — change no code, no dist bundle, no CHANGELOG.md (it is release-generated by scripts/release-notes.sh).\n\nSubtask 1 shipped a 'Depends on (optional)' picker in the New job form: it lists jobs that can still block a new job — state queued, running or waiting, plus a done job whose pr_state is 'open' — from GET /machinist/jobs, sends depends_on only when a dependency is chosen, and does not prefill it when copying a job.\n\nRead first: docs/designs/job-dependencies.md (Status line, Goal section, 'Out of scope' list whose third bullet at ~80 says 'The web \"New job\" form: dependencies are declared by machines today, not by a human filling in a form', and the Files section at ~88-92 which already says slice 3 adds internal/controlplane/web/src/); docs/run-api.md around line 26 for the depends_on semantics you must quote accurately; README.md line ~154, the 'New job' row of the page table; docs/plans/new-job-form-runner-labels.md line ~77 for the sentence style the previous ticket used.\n\nMake these things true: (a) remove the New job form from the design spec's Out of scope list and state in the Goal (or a short new section) that the web New job form now offers a Depends on picker listing in-flight jobs, and that a finished dependency can still be declared through the run API or MCP; (b) name internal/controlplane/web/src/new-job.js and internal/controlplane/web/src/new-job-page.jsx in the spec's Files section; (c) add the dependency field to the README's New job row so a reader sees the form can sequence jobs; (d) in docs/run-api.md's depends_on row, mention that the web app's New job form sets the same field. Do not change the wait semantics: the job stays queued until the dependency is done and its pull request merged, a failed or cancelled dependency keeps dependents queued, and depends_on is still unsupported for scheduled automation runs.\n\nVerify nothing broke: go build ./... and go test -race ./internal/controlplane (docs-only, must stay green). Commit on the branch you were created on with a Conventional Commit message such as 'docs(dependencies): the New job form can declare a dependency'. Never push to main and never merge."
    }
  ]
}
```
