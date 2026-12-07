# 442: the first full fuzz run and the default FUZZTIME

2026-12-07

Part of #434 item 1. The fuzz workflow (#409) was dispatched on master:
[run 47778552036](https://github.com/gfx-labs/acphost/actions/runs/47778552036),
green, with the default `FUZZTIME` of 2m.

## Measured

| | |
| --- | --- |
| Started | 2026-12-07 08:14:35 UTC |
| Whole run | 32m02s (job 08:14:55 to 08:46:36) |
| `fuzz` step | 31m26s (08:15:04 to 08:46:30) |
| Targets | 15 groups in the log (the issue said 14); master has 16 now, `FuzzReadStats` (#435) came later |
| Per target, `go test` | 120.0 to 121.2s |
| Per target, start to start | 121.1 to 123.0s, except the first: 156s |
| Before the first target | 26s (module download, `go list`, `go test -list`) |
| Outside the step | about 35s (runner start, checkout, setup-go, cache save, post steps) |

A target costs `FUZZTIME` plus about 3s for building its test binary.
The first one costs 35s more for a cold build cache. The baseline-coverage
pass runs inside the `-fuzztime` window (the log's first line is `fuzz:
elapsed: 0s, gathering baseline coverage`), so it adds nothing.

## Model

    total = 95s + targets x (FUZZTIME + 3s)

95s is 26s before the first target, 34s for the cold first build and 35s
outside the step. Check: 95s + 15 x 123s = 1940s = 32m20s, against 32m02s
measured, so the model errs high.

The limit is 75% of the 120 minute job timeout: 90 minutes, 5400s. That
leaves 30 minutes for a slow runner or a long build.

| FUZZTIME | Per target | Run with 16 targets (master) | % of 120 min | Targets that fit in 90 min | More than 16 |
| --- | --- | --- | --- | --- | --- |
| 2m (before) | 123s | 34m | 29% | 43 | 27 |
| 3m | 183s | 50m | 42% | 28 | 12 |
| 4m | 243s | 66m | 55% | 21 | 5 |
| 5m | 303s | 82m | 69% | 17 | 1 |

## Chosen: 3m

Half as long again as before, 50 minutes with today's 16 targets, and
room for 12 more before the 90 minute line. 4m would double the time per
target but leaves room for only 5, and #434 is adding fuzz targets, so
room matters more than depth. Revisit when a run passes about 80 minutes:
lower the default or dispatch with a shorter `fuzztime` input.

`fuzz.yml` has the default in two places, the `fuzztime` input and the
`FUZZTIME` fallback the schedule uses (it has no inputs). Both are `3m`.
The timeout, the schedule and the report job are unchanged.

## After merge

Dispatch on master with `gh workflow run fuzz.yml --ref master`, and put
the run id and duration on #434. Expected: about 50 minutes. A failing
input is fixed with the input committed under `testdata/fuzz/` in a
separate PR (see #409).
