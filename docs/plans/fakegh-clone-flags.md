# Plan: teach the test fake `gh` the flags `gh repo clone` takes before `--`

## What and why

The repository's own test gate is red on `main`. Commit `1a32707` ("fix: pin GH_REPO to the job
repository so a fork never opens pull requests upstream") changed the shipped checkout script from
`gh repo clone "$MACHINIST_REPO" . -- --quiet` to
`gh repo clone "$MACHINIST_REPO" . --no-upstream -- --quiet`, but the test fake of `gh`
(`internal/fakegh/fakegh.go`) still treats every argument after the four positional ones as `git`
flags, so `--no-upstream` reaches `git clone`, which exits 129 and fails the `checkout` step. Every
end-to-end test that runs the shipped factory pipeline fails (`internal/e2e` holds 18 test functions besides `TestMain`; I reproduced `TestRunOpensAPullRequestInOneGo` failing with exactly
that stage error on this checkout). CI and `just check` run `go test -race ./...`, so no future
feature can be merged until the fake is brought up to date with the real CLI. Fixing the fake is
the smallest thing that unblocks the rest of the roadmap: the only item left in VISION.md's "Next"
list, "Retry a failed run", is already implemented and open as PR #11, so there is no queued
feature to pick instead.

Reproduced, not inferred:

- `sh` with the fake's clone branch, invoked as
  `gh repo clone owner/repo . --no-upstream -- --quiet` against a local bare remote, gives
  `error: unknown option 'no-upstream'` and exit **129** — the same exit code and message the
  failing e2e tests report.
- Applying the fix described under Design decisions to a throwaway copy of the repo and running
  `go test -race ./internal/e2e -timeout 900s` on that copy: **ok, 143s, no failures**.

## Design decisions

- **Fix the fake, not `checkout.sh`.** `--no-upstream` is genuine `gh` behaviour (the local
  `gh` 2.97 `gh repo clone --help` lists it), and it was added deliberately in `1a32707` so a
  fork clone never carries the `upstream` remote that makes `gh pr create` target the parent
  repository. Weakening the shipped script to suit the fake would undo a real bug fix.
- **The fake mirrors `gh`'s argument layout**: `gh repo clone REPO DIR [GH-FLAGS] -- GIT-FLAGS`.
  Everything before `--` is dropped; everything after it is handed to `git clone`. The plain
  `gh repo clone REPO DIR` form (used by `internal/e2e/steps_test.go` and the factory tests) must
  keep working.
- **The new test lives in the fake's own package.** `internal/fakegh` has no test file today
  (`go test ./...` reports "no test files"). A `fakegh_test.go` that installs the fake, points it
  at a local bare Git remote (the same `newRemote` pattern as `internal/e2e/run_test.go:96`) and
  runs the fake binary with `--no-upstream -- --quiet` proves the behaviour in seconds, without
  the ~10-minute e2e suite. The e2e assertions already cover the checkout indirectly; they are
  left unchanged.
- **Do not emulate the fork/upstream remote.** The fake has no concept of an `upstream` remote,
  so the `GH_REPO` pin is not exercised end to end. That is a real gap, but it is a new feature
  of the fake, not this regression; it is flagged as a future ticket rather than done here.
- **Docs subtask is separated from the code subtask** because it touches a different file and a
  different kind of staleness: `VISION.md` still says "There are no loops, branches or parallel
  steps inside a pipeline" even though `loop:` steps shipped (`docs/pipelines.md:23,113` and
  `examples/pipelines/review-loop.yaml`). It is chained after the fix so it can prove
  `just check` is green, which it cannot do on red `main`.

## Subtasks

1. **Make the fake `gh` understand `gh repo clone`'s own flags** — files: `internal/fakegh/*`.
   Patch the `"repo clone")` branch and add `internal/fakegh/fakegh_test.go`.
2. **Correct the stale pipeline description in `VISION.md`** — files: `VISION.md`. Depends on 1
   only so that the whole suite is green when it verifies.

## Open questions

None block implementation. Ambiguities I resolved myself, for the pull request:

- Resolved (auto): drop `--no-upstream` from `checkout.sh` instead? — No. It is real `gh`
  behaviour added deliberately in `1a32707` to stop a fork opening PRs upstream; the fake is the
  incomplete part.
- Resolved (auto): should the fake also validate unknown `gh` flags? — No. Silently dropping
  flags before `--` matches the real CLI's layout and keeps the fake small; tests only care that
  the clone succeeds.
- Resolved (auto): where does the regression test go? — `internal/fakegh/fakegh_test.go` rather
  than new `internal/e2e` cases, so it runs in under a second instead of the 10-minute suite.
- Resolved (auto): is VISION.md's roadmap item "Retry a failed run" the next step? — No, it is
  already implemented and open as PR #11 (`machinist/t_3d50e8d7cc99ea23`), and that PR rewrites
  VISION.md's "Next" section, so this job stays out of it to avoid a conflict.
- Resolved (auto): is `docs/designs/gates-and-triggers.md:39` ("No loops, branches, parallel
  steps") also stale? — It is a historical design spec, and specs record the state at the time
  they were written, so only the forward-looking claim in VISION.md is corrected.
- Resolved (auto): does the e2e failure list include anything besides the clone bug? — The
  research step found the other failures were deadline cascades from the same stalled checkout;
  the patched copy passed the whole package, so no separate bug is being papered over.

## Sources read

- Repo: `README.md`, `VISION.md`, `ARCHITECTURE.md`, `CONTRIBUTING.md`, `docs/development.md`,
  `docs/pipelines.md`, `docs/designs/*`, `Justfile`, `.github/workflows/ci.yml`,
  `examples/factory/scripts/checkout.sh`, `internal/fakegh/fakegh.go`,
  `internal/runner/workspace.go` (`GH_REPO` pin), `internal/e2e/*`, recent git history.
- Obsidian vault: `Projects/machinist-plan-pipeline/README.md` (the pipeline this job runs in,
  confirming subtasks branch from the task branch and never open a PR to `main`),
  `Projects/agent-kafka-loop/machinist-report.md`.
- `gh` 2.97 installed on this machine (`gh --version`).
- Not read: nothing relevant was unreadable.

## plan.json

```json
{
  "task": "fakegh-clone-flags",
  "repo": "MorenoS96/machinist",
  "summary": "The repository's test gate is red on main: the shipped checkout script now runs `gh repo clone \"$MACHINIST_REPO\" . --no-upstream -- --quiet` (added in commit 1a32707 so a fork never opens pull requests upstream), but the test fake in internal/fakegh hands every argument after the positional ones to `git clone`, so `--no-upstream` reaches git, exits 129, and fails the checkout step across the internal/e2e suite. Fix the fake so it mirrors real gh's argument layout — drop gh's own flags before `--`, pass only what follows `--` to git — and add the missing test for the fake's clone branch, which today has no test file at all. A second, small subtask fixes the stale \"no loops\" claim in VISION.md, since loop steps shipped. This is the logical next step because CI's `go test -race ./...` gate is failing, and the roadmap's remaining item (retry a failed run with backoff) is already implemented in open PR #11.",
  "open_questions": [],
  "subtasks": [
    {
      "id": 1,
      "title": "Make the fake gh understand gh repo clone's own flags",
      "prompt": "Fix the regression that makes internal/e2e red on main, and add the test the fake never had.\n\nContext: examples/factory/scripts/checkout.sh line 9 runs `gh repo clone \"$MACHINIST_REPO\" . --no-upstream -- --quiet`. internal/fakegh/fakegh.go installs a shell script named `gh` for tests; its `\"repo clone\")` branch currently reads:\n\n```sh\n\"repo clone\")\n  # gh repo clone REPO DIR -- GIT-FLAGS clones the remote the test set.\n  target=$4\n  shift 4\n  if [ \"$1\" = -- ]; then shift; fi\n  exec git clone \"$@\" \"$(cat \"$dir/remote\")\" \"$target\";;\n```\n\nBecause gh's own flags sit before the `--`, `--no-upstream` is passed to `git clone`, which errors with `unknown option 'no-upstream'` and exit 129, so the checkout step fails and the end-to-end tests that run the shipped pipeline fail.\n\nRequirements (do not change anything outside internal/fakegh/):\n1. In the `\"repo clone\")` branch, mirror the real CLI: `gh repo clone REPO DIR [GH-FLAGS] -- GIT-FLAGS`. Drop every argument before `--`, hand only the arguments after `--` to `git clone`, and keep the plain `gh repo clone REPO DIR` form (no `--`, no git flags) working exactly as before. Update the branch's comment to describe the real layout. Keep the fake shell small — a `while` loop dropping arguments until `--` is enough; do not add a flag parser, do not emulate fork/upstream remotes.\n2. Create internal/fakegh/fakegh_test.go (the package has no test file today; `go test ./...` says \"no test files\"). Use `Install(t, \"machinist-bot\")` and `SetRemote(...)` with a real local Git remote, following the bare-remote pattern in internal/e2e/run_test.go:96 (`git init --quiet --bare --initial-branch=main`, a seeded repo with an empty commit pushed to it). Run the fake binary from PATH (the fake `gh` the install puts there) and assert, for each case:\n   - `gh repo clone owner/repo <dir> --no-upstream -- --quiet` exits 0 and the cloned directory is a Git repository containing the remote's commit;\n   - `gh repo clone owner/repo <dir>` (no flags at all) still exits 0;\n   - a gh flag before `--` never reaches git: assert this by cloning with an option git would reject there, and by checking the clone succeeded. Keep the test short, one test function with subtests is fine.\n3. Write the test first, watch it fail with exit 129, then patch the fake and watch it pass.\n\nVerification (the repository's own commands, from the repo root):\n- `go test -race ./internal/fakegh` (new test passes)\n- `go test -race ./internal/e2e -timeout 900s` (this is the suite that is currently red; it must be green — it takes about 2.5 minutes here, so give it an explicit timeout)\n- `go build ./...`, `just format-check`, `go vet ./...`, `just staticcheck` clean\n- ideally `just check`; if it is too slow, say in result.md which of the above you ran and their output.\n\nDo NOT touch: examples/factory/scripts/checkout.sh, internal/runner/, internal/engine/, internal/tickets/, internal/e2e/, the frontend, docs/, or any other fake-gh verb. Commit on your branch with a Conventional Commit message describing the behaviour, e.g. `fix: the fake gh understands gh repo clone's own flags`, and open the pull request against the task branch."
    },
    {
      "id": 2,
      "after": 1,
      "title": "Correct the stale \"no loops\" claim in VISION.md",
      "prompt": "VISION.md still describes pipelines as a straight list under \"Design rules\":\n\n> **A pipeline is a straight list of steps.** Steps run in order in one workspace, and the first that fails ends the run. There are no loops, branches or parallel steps inside a pipeline; a `gate` step can pause between steps for human approval, and a `trigger` step or `on_merge` rule can start a downstream pipeline as a linked child job.\n\nThat is stale: `loop:` steps shipped. docs/pipelines.md:23 and :113 document them and examples/pipelines/review-loop.yaml ships one.\n\nRequirements:\n1. Rewrite only that bullet so it is true: a pipeline is an ordered list of steps that run in one workspace, the first failure ends the run, a `gate` step pauses for approval, a `loop` step repeats a group of steps until its break condition or its retry bound, and a `trigger` step or `on_merge` rule can start a linked child job. Keep the bullet's length and the file's voice (short declarative sentences, no new sections).\n2. Do not touch VISION.md's \"Next\" section or any other file — open PR #11 already rewrites \"Next\", and editing it here would conflict. Leave docs/designs/gates-and-triggers.md alone: it is a historical design spec.\n3. Verification: `just check` must be green (the clone-flag fix from subtask 1 is on the task branch your branch starts from, so the whole suite should pass; if `just check` is too slow, run `go test -race ./internal/e2e -timeout 900s` and `go build ./...` and record the output). No code changes, so no new tests are needed; state in result.md exactly which commands you ran.\n\nFiles you may change: VISION.md only. Commit with a message like `docs: pipelines can have loop steps` and open the pull request against the task branch."
    }
  ]
}
```
