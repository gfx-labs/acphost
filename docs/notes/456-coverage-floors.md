# 456: raise the pkg/userns and pkg/proc coverage floors

2026-12-07

Part of #447 item 5. #452 (userns), #453, #454 (proc) and #455 (acphost)
are merged. The floors in `scripts/coverage-floor.txt` follow the rule in
`docs/notes/373-coverage-floor.md`: 1 to 2 points under the lowest
measured value, rounded down.

## Measured

`coverage-packages.txt` from the `coverage` artifact of `ci` runs:

| run | head | cgroup | proc | acphost | userns |
| --- | --- | --- | --- | --- | --- |
| 47895126025 | #453 | 88.5 | 90.8 | 90.9 | 94.3 |
| 47896097979 | #452 | 88.5 | 90.8 | 91.0 | 96.8 |
| 47897360281 | #454 | 88.9 | 91.0 | 90.9 | 96.8 |
| 47898509322 | #455 | 88.9 | 91.0 | 91.0 | 96.8 |
| 47909483369 | this PR (9d99867) | 88.9 | 91.0 | 91.2 | 96.8 |

The last row is this PR's own `ci` run, which measures the merge of the
PR and master. It is the third run at 91.0 or more for `pkg/proc`.

## Decision per package

| package | old | new | lowest measured | why |
| --- | --- | --- | --- | --- |
| pkg/userns | 93 | 95 | 96.8 | 4 runs at 96.8 since #452 (94.3 before it) |
| pkg/proc | 89 | 90 | 91.0 | 3 runs at 91.0 or more since #454 (90.8 before it) |
| pkg/cgroup | 87 | 87 | 88.5 | lowest since #453 is 88.5; 86.5 to 87.5 rounds to 87 |
| pkg/acphost | 88 | 88 | 90.0 | same code measured 90.0 to 91.0 (see #425), so keep |

No floor was lowered. The strict check passes against the artifacts of
runs 47898509322 and 47909483369.
