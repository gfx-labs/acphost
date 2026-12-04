# 339: systemd driver, limits on the leaf

2026-12-04

Problem: with the systemd driver the limits were unit properties of the
scope, and the scope's holder (the re-exec'd pin helper) lived in the
scope proper, so it counted against `memory.max`. An OOM kill could take
the holder with the command, systemd collected the empty scope, and
`proc.Wait` found no stats and no OOM report (#320, #334). oom_score_adj
(#321, #336) made that unlikely, not impossible.

Change:

- `cgroup.StartScope` starts the scope with `Delegate=yes`, accounting,
  `OOMPolicy=continue` and `CollectMode`, and no limit properties.
- It then moves the holder into `<scope>/holder`, enables the controllers
  the limits need (and memory, cpu, pids for the stats, when the manager
  has them) in the scope's `cgroup.subtree_control`, makes `<scope>/cmd`
  and writes the limit files there. The scope has no processes of its
  own, which cgroup v2 requires before it can enable controllers for its
  children.
- The command is cloned into `<scope>/cmd` as before. Stats and
  `oom_kill` are read from the leaf (`Process.CgroupDir` is the leaf now).
  The holder, outside the limits, keeps the scope alive until `Wait` ends
  it, so the leaf and its `memory.events` survive until they are read.
- CPU: `cpu.max` is written as given. Before, systemd turned it into a
  quota per second and rounded it.

Isolation: `CgroupApplied` gets `leaf`, the cgroup the limits are on; `dir`
stays the scope and `unit` its name. `Limits` are read back from the leaf.
A record without `leaf` is from an older host that put the limits on the
scope (`CgroupApplied.LimitsDir` returns the right dir either way). A limit
whose controller the manager did not delegate fails the start with an error
naming the file, so nothing is reported that was not set. The field is
additive in `isolation.json`, so `Protocol` is unchanged.

Preflight: with systemd and limits set, `cgroup.controllers` checks that
the manager's `cgroup.controllers` (the root cgroup as root, else
`user@<uid>.service`) has the controllers the limits need. It is left out
when that file cannot be read.

What a scope carries now: systemd's own default `TasksMax` stays on the
scope (it covers holder and command). `systemctl status` no longer shows
the limits; `isolation.json` and the leaf files do.

oom_score_adj: kept at 1000. The holder is outside the limits now, so the
kernel cannot pick it for a cgroup OOM and the adj no longer matters
there, so it is redundant for the lost-report race. It is kept because
the 100-run check below cannot show it is unneeded (the race was never
reproduced locally before the fix, #334), and it also keeps the command
the first victim in a host-wide OOM, as before. Dropping it is a separate
change.

Checks (local, systemd 260 user manager, `go test -race -count=100 -run
'TestSystemdOOM$' ./pkg/acphost` with four busy loops, 2026-12-04):

- with the leaf and the adj: 100 of 100 passed;
- with the leaf and the adj disabled: 100 of 100 passed.

CI runs the systemd step with `-count=3` as before.

Not done: a command that exhausts memory in its first microseconds still
has oom_score_adj 0 (see 334); with the holder outside the limits that no
longer decides whether the report survives.
