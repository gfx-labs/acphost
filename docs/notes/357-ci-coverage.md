# 357: coverage report from the full CI job

2026-12-06

A local `go test -cover ./...` on a host without bwrap, pasta, cgroup or
systemd shows low numbers for `pkg/proc` (45.8%) and `internal/children`
(57.3%), because the tests that reach them skip. The `go` job in `ci`
has the binaries, so it is the place to measure.

## What CI does

Each test step in the `go` job (sandbox, pasta, cgroup, systemd, other)
also writes `cover-<step>.out` with `-coverprofile` and
`-coverpkg=./...`. `-coverpkg=./...` counts a statement as covered when
any test reaches it, not only the tests in its own package. The
`coverage report` step then:

- merges the profiles with `scripts/merge-coverage.sh` (counts are
  summed; the profiles must share a mode, which `-race` makes `atomic`);
- writes `coverage-func.txt` (`go tool cover -func`) and
  `coverage-packages.txt` (percent per package, lowest first, from
  `scripts/coverage-packages.sh`), and copies the package list to the job
  summary;
- uploads `coverage.out`, `coverage-func.txt` and `coverage-packages.txt`
  as the `coverage` artifact.

It is not a gate: the step has `continue-on-error`, and the existing test
steps keep their verdicts and the `failed-tests` artifact (#178, #263).
The `minimal-path` job is not measured.

## First measurement

Run 47597452467 on PR #361 (base master e30f7d9, before the tests of
#358 and #359): total 83.7% of statements.

| Package | % |
| --- | --- |
| cmd/acphost | 60.5 |
| pkg/reexec | 64.6 |
| pkg/xerr | 66.7 |
| internal/children | 79.6 |
| pkg/acphosttest | 80.0 |
| pkg/proc | 86.6 |
| pkg/cgroup | 86.8 |
| pkg/acphost | 86.9 |
| pkg/trace | 90.9 |
| pkg/sandbox | 92.6 |
| pkg/userns | 93.5 |

No package is below 60% in that run. The local numbers were low because
of skipped tests, not missing ones. `pkg/hostenv` has no statements
(variables only), so it is not listed. `cmd/acphost` is the lowest;
23 functions are at 0%, among them `main`, `check`, `printPlan`, `host`
and `userMaps` in `cmd/acphost`, `Preflight` and `WithListening` in
`pkg/acphost`, and `usernsInit` and `parseInitEnv` in `pkg/reexec` (the
last run in a re-executed child, which the profile of the parent test
process does not see).

## Reproduce locally

    TMPDIR=/tmp go test -race -coverprofile=cover-all.out -coverpkg=./... ./...
    scripts/merge-coverage.sh coverage.out cover-all.out
    go tool cover -func coverage.out | tail -1
    scripts/coverage-packages.sh coverage.out

Without the isolation binaries the isolation tests skip and the numbers
are lower than CI's. To see CI's, download the artifact of a `ci` run:

    gh run download <run-id> -n coverage

Open the HTML view with `go tool cover -html coverage.out`.
