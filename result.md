# Result: end-to-end test for a loop whose last child is a gate

## What was added

`internal/e2e/loop_gate_test.go` (no changes to `internal/runner`, `internal/controlplane` or
`internal/engine`). It builds a pipeline in the e2e factory whose `loop:` step ends with a
`gate:` child, starts a job on a real control plane and a real runner, and drives it through
the pause/approve/resume chain over HTTP.

Helpers in the same file: `installLoopGatePipeline`, `loopRuns`, `approveGate`.

Tests:

1. `TestLoopGateClosingAnIterationBreaksBeforeTheNextOne`
   - job pauses with state `waiting`, gate step `rev#1:approve`; the paused run's steps are
     only iteration 1's children (`checkout=succeeded rev#1:work=succeeded
     rev#1:approve=waiting publish=skipped merge-gate=skipped merge=skipped`);
   - `POST /api/v1/tickets/<id>/approve` resumes the run;
   - the resumed run's steps contain no `rev#2:*` at all — the loop breaks at the gate
     because the verdict file written by iteration 1 is restored from the checkpoint —
     and the job reaches `done` with its pull request merged.
2. `TestLoopGateRunsTheNextIterationWhenTheBreakIsNotMet`
   - same pause, but the first round writes `verdict: revision_needed`;
   - after the approve the run really runs `rev#2:work` and pauses again at `rev#2:approve`;
   - approving the second gate resumes at `publish` (the step after the exhausted loop),
     the job reaches `done`, and the pull request is merged.

## Commands run

- `go test -race ./internal/e2e` — ok, 77s (the suite builds the machinist binary in TestMain)
- `go test -race -count=2 -timeout 600s -run 'TestLoopGate' ./internal/e2e` — ok, 26s
- `go test -race ./...` — all packages ok
- `go vet ./...` — clean
- `gofmt -l internal/e2e/loop_gate_test.go` — no output
- `go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...` — no output (as CI runs it)

## What the e2e harness could not do, and why the pipeline commits

The harness itself drives a gate pause and an approve end to end, so the runner-level fallback
was not needed. One thing had to be worked around inside the test pipeline:

A gate checkpoint is restored with `git am --3way`. If the checkpoint's commit patch contains
only empty commits, `git am` exits 128 with "Patch is empty", the resumed run fails at the loop
step, and the job ends `failed` with
"The run ended without a report: restore checkpoint: apply checkpoint commits: ...".
The first version of this test hit that: the shipped `default` pipeline's fake implement agent
commits with `git commit --allow-empty`, so a gate reached right after `implement` pauses on a
checkpoint with nothing but an empty commit. Reproduced outside the harness too:

```
git commit --allow-empty -m 'use postgres'      # only commit beyond origin/HEAD
git format-patch --stdout --binary origin/HEAD..HEAD | git clone-into-workspace: git am --3way
=> "Patch is empty."  (exit 128)
```

With a non-empty commit in the same patch, `git am --3way` applies cleanly (verified with the
same commands).

So the test pipeline makes each loop round write a real file into the workspace and commit it.
That is realistic (a real agent commits real work) and keeps the test inside its scope.

**Possible follow-up, out of scope here:** `restoreSavedCheckpoint` in
`internal/runner/checkpoint.go` could pass `--allow-empty` to `git am` (or skip patches that
contain no content) so a job that pauses at a gate before any real commit can still resume.

## Review fixes (second pass)

`review.json` verdict `revision_needed`: the two sentences `docs/factory.md` added about a gate
that closes a loop iteration described the *pre-fix* behaviour, i.e. the opposite of
`internal/runner/loop.go` and of the tests on this branch. Both were rewritten to match the code:

- the `break_when` bullet now says a resumed run checks the break condition at the end of the
  iteration it resumes in, and — when it resumes at the first child of a new iteration — straight
  after the checkpoint restore, before that child runs;
- item 3 of "How a loop runs" now says the resumed run restores its checkpoint at that first child
  and evaluates `break_when` there before running it, so a loop whose break condition is already
  met ends at the gate and the steps after the loop run.

No code changed. I confirmed the shipped behaviour myself, not just from the review: with the
four-line boundary check in `runLoopStep` removed, `TestLoopGateClosingAnIterationBreaksBeforeTheNextIteration`
fails with `rev#2:work` executed ("command exited with status 99: extra iteration ran"); with it
in place the test and `TestLoopGateClosingAnIterationRunsTheNextIterationWhenTheBreakIsNotMet` pass.

Commands run after the doc change:

- `go test -race -run 'TestLoopGate' -v ./internal/e2e` — ok (2 tests)
- `go test -race ./internal/runner` — ok (121 tests)
- `go test -race ./...` — ok, 1847 tests in 23 packages
- `go vet ./...`, `go build ./...`, `gofmt -l $(git ls-files '*.go')` — clean
- `go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...` — no output
- `python3 -m unittest discover -s scripts -p 'test_*.py'` (21), `-s deploy/kubernetes` (14),
  `-s deploy/cloudrun` (5) — all ok

`just check`'s npm steps (`.github/site`, `internal/controlplane/web`) were not run: `just` is not
installed in this environment and the change touches no JS. `internal/controlplane/web/dist` is
untouched.
