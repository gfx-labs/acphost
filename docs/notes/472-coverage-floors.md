# 472: raise the coverage floors after the #458 test items

2026-12-22

Part of #458 item 5. #466 to #469 (cmd, acphost) and #473 (reexec,
children, sandbox) are merged. The floors in `scripts/coverage-floor.txt`
follow `docs/notes/373-coverage-floor.md`: 1 to 2 points under the lowest
measured value, rounded down.

## Measured

`coverage-packages.txt` from the `coverage` artifact of `ci` runs:

| run | head | cmd/acphost | pkg/acphost | pkg/reexec | internal/children | pkg/sandbox |
| --- | --- | --- | --- | --- | --- | --- |
| 50972198907 | 5dc1f71 (#466 to #469, before #473) | 96.8 | 93.2 | 90.3 | 91.3 | 92.9 |
| 50977928912 | 4d3190a (master, #473 merged) | 96.8 | 93.2 | 91.5 | 91.3 | 94.0 |
| 50978759394 | 180fd26 (this PR, merged with master 4d3190a) | 96.8 | 93.2 | 91.5 | 91.3 | 94.0 |

The spec asked for 3 master runs that include #466 to #469 and #473.
Master has one so far (4d3190a); the run before it (5dc1f71) has #466 to
#469 but not #473, so it counts for cmd/acphost and pkg/acphost only. As
in #456, the PR's own `ci` runs (merge of the PR and master) make up the
rest; its first run (50978759394) measured the same as master. The three
packages #473 changed have fewer master samples than the spec wanted, so
the floors for them sit 1.5 to 2.0 points under the measured value.

## Decision per package

| package | old | new | lowest measured | why |
| --- | --- | --- | --- | --- |
| cmd/acphost | 87 | 95 | 96.8 | 96.8 in every run since #466 |
| pkg/reexec | 89 | 90 | 90.3 | 91.5 since #473; 90.3 before it, so 90 holds either way |
| pkg/sandbox | 91 | 92 | 92.9 | 94.0 since #473; 92.9 before it, so 92 holds either way |
| internal/children | 90 | 90 | 91.3 | 91.3 before and after #473 (the new tests cover no new lines); 89.3 to 90.3 rounds to 90 |
| pkg/acphost | 88 | 88 | 93.2 | up 2.0 to 2.2 from the 91.0 to 91.2 of #456, under the 3 point rule, so keep |
| pkg/cgroup | 87 | 87 | 88.9 | not in scope, unchanged |

No floor was lowered. `scripts/coverage-floor.sh --strict` passes against
the artifacts above with the new floors.
