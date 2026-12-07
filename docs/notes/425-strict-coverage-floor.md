# 425: the coverage floor gates pull requests

2026-12-07

Item 6 of #416. This is step 2 and 3 of "Making it a gate" in
`docs/notes/373-coverage-floor.md`, with the pull request choice.

## What changed

- The `coverage report` step in the `go` job no longer runs the floor. It
  still merges, writes `coverage-func.txt` and `coverage-packages.txt`,
  writes the summary, and cannot fail the job.
- A new last step, `coverage floor`, runs
  `scripts/coverage-floor.sh` and appends its output to the job summary.
  It passes `--strict` when the event is `pull_request`, so a package under
  its minimum, or a floored package missing from the report, fails the PR.
  On master pushes it runs without `--strict` and has `continue-on-error`,
  so it cannot fail the job.
- It has `if: success()`: it runs only after every test step passed. A
  failed test step already fails the job, and its missing `cover-*.out`
  would make a package look like a coverage drop.
- It is after the lint step, so a floor failure does not skip lint, and
  after the `coverage` artifact upload, so the artifact exists when the
  floor fails.
- `scripts/coverage_test.go` pins this wiring in `ci.yml`
  (`TestCoverageFloorWorkflowWiring`). `--strict` exiting 1 was already
  tested in `TestCoverageFloor`.

## Floors lowered

Checked against the `coverage` artifact of master runs 47768864870,
47763021265 and five older ones, all green. On the same code
`pkg/acphosttest` measured 94.5 five times and 92.7 twice (the floor was
93), and `pkg/acphost` 90.0 to 91.0 (the floor was 90). A gate on those
floors fails a PR with no real drop, so they are now 91 and 88, 1 to 2
points under the lowest value seen. The cause of the swing is not
investigated here: a branch in each package is reached by some runs only.
Making that deterministic would let the floors go back up.

## Lowering a floor

Edit `scripts/coverage-floor.txt` in a PR, with the reason in the PR body.
Take the value from the `coverage-packages.txt` of the latest master
`coverage` artifact (`gh run download <id> -n coverage`) and set the floor
1 to 2 points under it. Raise a floor when a package improves. A package
that is a new line gets a floor; a deleted package loses its line, or
strict mode fails on it. This extends the "Changing a floor" section of
note 373, which is not edited.
