# 445: raise the pkg/cgroup and pkg/proc coverage floors

2026-12-07

Part of #434 item 5. #435 (PR #438), #436 (PR #439) and #437 (PR #441)
added tests for `pkg/cgroup` and `pkg/proc`. The floors in
`scripts/coverage-floor.txt` follow the rule in
`docs/notes/373-coverage-floor.md`: 1 to 2 points under the lowest
measured value, rounded down.

## Measured

`coverage-packages.txt` from the `coverage` artifact of master `ci` runs:

| run | head | pkg/cgroup | pkg/proc |
| --- | --- | --- | --- |
| 47782936591 | #438 | 88.5 | 87.5 |
| 47783764874 | release 0.29.13 | 88.5 | 87.5 |
| 47788640715 | README 0.29.13 | 88.5 | 87.5 |
| 47789294216 | #441 (b74a2b0) | 88.5 | 88.7 |
| 47789995546 | #439 (bd4ab88) | 88.5 | 90.8 |
| 47790703284 | #443 (58921ab, CI file only) | 88.5 | 90.8 |
| 47790803212 | this PR (floor file only) | 88.5 | 90.8 |

The last three runs have all three test PRs; the code is the same in
each (#443 and this PR change no Go file). Only two are master runs: no
other master run existed at or after bd4ab88 when this was written, so
the third is this PR's own `ci` run, whose coverage step measures the
merge of the PR and master.

`pkg/cgroup` did not move between runs. `pkg/proc` rose with each of
#437 and #436; its earlier values are before those tests, so they are not
a measure of run-to-run variation.

## Floors

| package | old | new | lowest measured | gap |
| --- | --- | --- | --- | --- |
| pkg/cgroup | 86 | 87 | 88.5 | 1.5 |
| pkg/proc | 86 | 89 | 90.8 | 1.8 |

No floor was lowered. The strict check passes against runs 47789995546, 47790703284 and
47790803212.
Against runs 47782936591 to 47789294216 it reports `pkg/proc` under 89;
those heads do not have #436 and #437, so that is expected.

## Other packages

Against run 47789995546 only `pkg/acphosttest` (94.5, floor 91) is more
than 3 points above its floor. It stays: #425 lowered it because it
measured 92.7 on the same code in some runs. Not changed here.
