# Assumptions

- The e2e harness can drive a gate pause and approve, so the runner-level fallback test was not needed.
- The test pipeline is a new preset (checkout, loop, publish, merge-gate, merge) rather than `extends: default`, because a gate right after the fake implement agent pauses on a checkpoint whose patch is only an empty commit, which the runner cannot restore.
- The loop's break file stays `review.json`, since only the control files in `protocol.CheckpointControlFiles` (which include review.json) are restored into the resumed workspace.
- The gate declares `timeout: 24h` as docs/factory.md requires for a job that must not wait forever; the sweep never fires inside the test.
- In the "break not met" case the second round writes `accepted` so the job still ends `done` with its pull request merged rather than left open on a `revision_needed` verdict.
- `max_iterations` is 3 for the break-at-the-gate case and 2 for the continue case so the second pause is the loop's last iteration.
