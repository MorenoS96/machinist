# Design: job dependencies

Status: implemented · Author: (agent) · Ticket: job-dependency-parity · Slices: 3 of 3

## Problem

A job started with `depends_on` does not start until the job it waits for is done and its
pull request merged. That rule lives in the engine — `Assign` refuses to hand a dependent
job to a runner until the dependency has landed — and `docs/run-api.md` already describes
it. Nothing else says it. In `GET /api/v1/tickets/{id}`, the payload the web job page and
every bot read, the dependency is only a bare `depends_on` string inside the embedded ticket
object, and the `waiting_for` / `waiting_for_labels` keys describe only the runners the job
is missing. So a job that is queued because its dependency has not merged looks, on every
surface, like a job that is simply waiting for a runner.

**Requirement:** a job blocked by its dependency must say so on every surface a person or
bot looks at — the job-detail API, the MCP tools, and the web UI — and all of them must
agree, because they must derive the answer from one rule rather than each re-implementing
it.

## Goal

One exported rule answers "has this job's dependency landed?" and every surface reports it.

- `Engine.DependencyLanded(ctx, ticket)` is that single rule. It is what `Assign` already
  uses, so the API can never claim a job is unblocked while the engine still refuses to
  claim it.
- `GET /api/v1/tickets/{id}` returns a `dependency` object whenever the job has
  `depends_on`, describing *what* it waits for and *whether* it has landed.
- MCP's `run_job`, `get_job` and `list_jobs` report the same `dependency`, `waiting_for` and
  `waiting_for_labels` keys beside `depends_on`, and the web job page shows a status sentence
  and a "Depends on" link instead of "waiting for a runner".
- The web **New job** form has a **Depends on** picker, so a person can sequence a job from the
  browser instead of `curl`.

## The rule

A dependency has landed when:

- the job has no `depends_on`, or
- the dependency cannot be found (it never existed, or was deleted), or
- the dependency is `done`, and it either opened no pull request or its pull request is
  merged.

A dependency that ends `failed`, `cancelled`, or `done` with its pull request still open
keeps its dependents queued. That is deliberate: a person decides whether to rerun the
dependency or cancel the dependent. This design does not change it; it only makes the wait
visible.

## The detail payload

`dependency` is present only when the job has a dependency, and it sits beside the existing
`waiting_for` keys, because a job can wait for both a dependency and a runner at once:

```json
{
  "ticket": {"id": "t_...", "depends_on": "t_cc205867de0efc0e"},
  "dependency": {
    "id": "t_cc205867de0efc0e",
    "landed": false,
    "title": "Deploy the latest release to staging",
    "state": "pr_ready",
    "pr_state": "open"
  },
  "waiting_for_labels": ["gpu"]
}
```

`id` and `landed` are always there. `title`, `state` and `pr_state` come from the
dependency's ticket record and are left out when that record does not exist — which is the
same case the rule treats as "not blocking".

The payload carries data, not a sentence. The wording is the frontend's job, where it can be
tested with the UI.

## The New job form

The form offers a **Depends on (optional)** picker built from `GET /machinist/jobs`: it lists the
jobs that can still block a new one — `queued`, `running` or `waiting`, plus a `done` job whose
pull request is still `open` — and sends `depends_on` only when one is chosen. A dependency that
has already landed is not offered, because waiting for it changes nothing; a machine can still
name any job through the run API or MCP. "Copy as new" does not carry a dependency over, since a
dependency is a one-off relationship, not a property of the pipeline.

## Out of scope

- Changing the wait semantics — failed, cancelled, and unmerged dependencies keep their
  dependents queued.
- `depends_on` for scheduled automation runs: the schedule's run overrides have no
  dependency field, so automation runs cannot declare one.
- Dependency badges on board cards: the board payload has no dependency record, and adding
  one would need an extra fetch per card.
- MCP `runs_on` parity: a separate gap, tracked as its own ticket.

## Files

`internal/engine/engine.go` (the exported rule), `internal/engine/depends_test.go`,
`internal/controlplane/tickets_http.go`, `internal/controlplane/tickets_http_test.go`,
`docs/run-api.md` (slice 1). Slice 2 adds `internal/controlplane/mcp_http.go` and `docs/mcp.md`;
slice 3 adds `internal/controlplane/web/src/`. The form picker lives in
`internal/controlplane/web/src/new-job.js` (the `dependencyOptions` helper and the `depends_on`
field of `runRequest`) and `internal/controlplane/web/src/new-job-page.jsx` (the picker markup).
