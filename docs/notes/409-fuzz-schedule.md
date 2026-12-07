# #409 Scheduled fuzzing

2026-12-07

`go test` runs a fuzz target's seeds and the files in `testdata/fuzz/<Name>/`
only. `.github/workflows/fuzz.yml` fuzzes every target for real, weekly
(Mondays 03:17 UTC) and on `workflow_dispatch` (input `fuzztime`, default
`3m`, sized in `442-fuzz-full-run.md`). The schedule only runs from the
default branch.

## How it works

- One job. A loop takes each package from `go list ./...`, each target from
  `go test -list 'Fuzz.*' <pkg>`, and runs
  `go test -run='^$' -fuzz='^<Name>$' -fuzztime=$FUZZTIME <pkg>`. A target
  added later is picked up with no edit. `go test -fuzz` takes one package
  and one target per run, hence the loop.
- A failing target (or a package whose `go test -list` fails to build) is
  recorded and the loop goes on, so one failure does not hide the others.
  The step fails at the end.
- The corpus is `$(go env GOCACHE)/fuzz`. `actions/cache/restore` and
  `actions/cache/save` are separate steps, so the save runs when a target
  failed. The key is new each run (`fuzz-<os>-<run id>-<attempt>`); restore
  takes the newest with the prefix `fuzz-<os>-`. `setup-go` has its cache
  off, so the two do not both own that directory. GitHub evicts caches not
  used for 7 days, and a weekly run keeps the newest one alive.
- On failure: each failing target's last 30 log lines and its input file go
  to `$GITHUB_STEP_SUMMARY`, and the artifact `fuzz-failures` has the logs
  and every new file under `*/testdata/fuzz/` with its repo path.
- Actions are at the same versions as `ci.yml` (tags, as there). Permissions
  are `contents: read`.

## A failing input

1. Download `fuzz-failures` from the run (the summary names the input).
2. Copy the file into `<pkg>/testdata/fuzz/<Name>/` as it is, and reproduce
   with `go test <pkg> -run '<Name>/<file>'`.
3. Commit it with the fix. From then on plain `go test` and `ci.yml` run it
   as a regression seed.

The workflow is not a required check and does not run on pull requests: a
red run is a finding, not a blocked merge. File an issue for it.
