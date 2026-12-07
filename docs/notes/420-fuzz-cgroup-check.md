# 420: fuzz cgroup.Check, validCPUMax, validBytes and ValidSlice

2026-12-07

`FuzzCgroupCheck` in `pkg/cgroup/fuzz_test.go` (part of #416 item 4).
Plain `go test` runs the seeds. No new dependency, no wire or API change,
`Protocol` stays 1.

    go test ./pkg/cgroup -run '^$' -fuzz='^FuzzCgroupCheck$' -fuzztime=30s

`.github/workflows/fuzz.yml` takes every `Fuzz*` target from
`go test -list`, so there is no entry to add: the weekly run picks the
target up on its own (#409).

## Input

A cpu.max string, three byte limits, `PidsMax` and a slice name, in a
`Cgroup` with the systemd driver. That driver's `Check` looks at the values
and the slice name only and never reads the file system, so the run is
deterministic. The validators are also called directly.

## Properties

A reference grammar is written in the test (it shares no code with the
package). Then:

- `Check` returns nil exactly when the reference accepts every set field
  (empty is unset, `PidsMax` at least 0, an empty parent is the default
  slice). That covers both directions: nothing the reference rejects
  passes, and nothing it accepts fails. A rejection is a permanent error.
- `validCPUMax`, `validBytes` and `ValidSlice` each agree with the
  reference on their own.
- A name `ValidSlice` accepts has no `/`, NUL or newline, no leading `-`,
  and ends in `.slice`.

Where the code is narrower than the kernel on purpose, the reference says
so in a comment: byte limits are digits or `max` with no `K`/`M`/`G`
suffix (the field documents "a byte count or max"); cpu.max needs both
the quota and the period; the ranges the kernel enforces on them are left
to the kernel, and `Check` only refuses zero; `-.slice` is refused.

## Found, fixed here

`validCPUMax` split with `strings.Fields`, which splits at all Unicode
white space. `"100\u00a0200"` passed `Check` and would have been written
to `cpu.max`, which parses with the kernel's ASCII-only `isspace`. It now
splits at ASCII white space (space and `\t` to `\r`). The seed `100 NBSP
200` fails without the change. This is a `fix:` for that reason.

Other than that, a 30s run (about 270k execs) found nothing. The
`cpu.max` side of this was read from the kernel source, not tested
against a live cgroup.
