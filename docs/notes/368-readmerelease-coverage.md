# 368: scripts/readmerelease main at 0% in the coverage report

2026-12-06

`coverage-packages.txt` of run 47599074467 showed `scripts/readmerelease`
at 87.0% with its `main` at 0%: no test called `main`, only `run` and
`update`.

## Choice: a test, not an exclusion

Both options were open: leave `scripts/` out of `-coverpkg=./...`, or
test `main`. The test is small, so it is the one taken. Excluding the
package would also hide a real gap the next time the script grows.
`.github/workflows/ci.yml` and `scripts/coverage-packages.sh` are
unchanged, and so are the reproduce commands in `357-ci-coverage.md`.

## What the tests do

- `TestMainSuccess` calls `main` in the test process, with `os.Args` set
  (both paths, only the changelog, and none, which reads `CHANGELOG.md`
  and `README.md` from the working directory). Running it in-process is
  what puts it in the coverage profile.
- `TestMainExitsOnError` covers the exit-1 path. `main` calls `os.Exit`,
  so the test runs its own binary again with an environment variable and
  checks the status and the message on stderr. The child's coverage is
  not merged into the parent's profile, so this test checks behavior
  only; `main` shows as covered because of the in-process test.

No change to `main` or to behavior.
