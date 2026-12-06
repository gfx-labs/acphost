# 373: coverage floor per package, warn only

2026-12-06

Part of #364. #357 reports coverage per package in the `coverage report`
step of the `go` job. This adds a minimum per package so a drop shows up
in the job summary.

## What it does

- `scripts/coverage-floor.txt`: one line per package,
  `<minimum percent> <package>`; `#` starts a comment. The values are 1
  to 2 points under master run 47714742410 (head dbb43e2), rounded down.
- `scripts/coverage-floor.sh [--strict] coverage-packages.txt scripts/coverage-floor.txt`
  prints a markdown list: packages under their minimum, floored packages
  missing from the report, and report packages with no floor line. With
  nothing to list it says so. Without `--strict` it exits 0.
  `--strict` exits 1 when a package is under or a floored package is
  missing; a package with no floor line never fails. A malformed floor
  line or unreadable file exits 2 either way.
- The `coverage report` step appends the output under "Coverage floor" in
  the job summary. The step keeps `continue-on-error`, so it cannot fail
  the job.
- `scripts/coverage_test.go` has table tests: above, at, under, no floor
  line, missing package, `--strict`, bad input.

## Changing a floor

Edit `scripts/coverage-floor.txt` in the PR that moves the number. Take
the new value from the `coverage` artifact of the latest master run
(`gh run download <id> -n coverage`, file `coverage-packages.txt`) and
set the floor 1 to 2 points under it. Raise a floor when a package
improves. Lower one only with a reason in the PR. Add a line for a new
package; remove the line of a deleted one (strict mode fails on it).

## Making it a gate

1. Watch a few weeks of master runs with no false warnings: a warning
   with no real drop (a skipped test on a runner, a flaky measurement)
   means the floor is too tight or the measurement is not stable yet.
2. Drop `continue-on-error` from the `coverage report` step and pass
   `--strict` to the script. Note the step also writes the other
   coverage files; a failure of the merge would then fail the job too.
3. Decide whether PR runs or only master runs gate. A gate on PRs blocks
   a change that lowers a package; a gate on master only reports after
   the merge. Add `if: github.ref == 'refs/heads/master'` to the strict
   call for the second.
