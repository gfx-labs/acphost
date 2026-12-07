# 427: the scheduled fuzz run opens an issue when a target fails

2026-12-07

Item 5 of #416. `fuzz.yml` (#409) is not a required check and nobody reads
a red Monday run. A failing target now becomes a GitHub issue.

## How it works

- The `fuzz` job keeps `contents: read`. A second job, `report`, runs when
  the first failed (`always() && needs.fuzz.result == 'failure'`; without
  `always()` a failed needed job skips it). It has `contents: read` and
  `issues: write`, uses `GITHUB_TOKEN` and the first-party
  `actions/checkout` and `actions/download-artifact`. No new secret.
- It downloads the `fuzz-failures` artifact and runs
  `scripts/report-fuzz-failures.sh fuzz-failures`. There is one log per
  failing target, `<package with / as _>-<Target>.log`. A package whose
  `go test -list` fails to build now also gets a log,
  `<package>-build.log`, written by the fuzz job.
- Per log, the title is `fuzz: <package> <target>`, or
  `fuzz: <package> build`. If an open issue has exactly that title, the
  script adds a comment with the run URL and the failing input. Otherwise it
  opens one with the input, the last 30 log lines (without the progress
  lines), the run URL and the reproduce steps. The label is `bug` when the
  repo has it.
- No logs: no `gh` call, exit 0. A `gh` failure for one log does not stop
  the others; the script exits 1 at the end. `GH` replaces the `gh`
  command, which is how `scripts/report_fuzz_failures_test.go` runs it
  against a fake.

A job that failed before its loop (setup, the cache restore) leaves no
artifact and so no issue; the red run is all there is.

## Closing one

Fix the bug and commit the failing input as a seed in the same PR:
download `fuzz-failures` from the run named in the issue, copy the input
file into `<pkg>/testdata/fuzz/<Target>/` as it is, and check it with
`go test <pkg> -run '<Target>/<file>'` (note 409, "A failing input").
`Closes #<issue>` in the PR closes it. A `build` issue closes when the
package builds again.

If the next run passes with no fix (the input was a one-off of the fuzzer's
cache), close the issue by hand with that run's URL.

## Not tested here

The script and its `gh` calls are tested with a fake. The `report` job
itself only runs when `fuzz` fails on a real run.
