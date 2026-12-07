# 449: test cgroup Kill, Populated, WaitEmpty and Delegated

2026-12-07

Part of #447 item 2. These were 0.0%. In the local run `pkg/cgroup`
went from 71.8% to 74.9%; the four are now 100%.

`pkg/cgroup/cgroup_events_test.go` uses a temp dir for the cgroup dir:

- `Kill`: writes `1` to an existing `cgroup.kill`; a vanished dir and a
  read-only file (skipped as root) report false.
- `Populated`: `populated 1`, `populated 0`, a missing file and a missing
  key.
- `WaitEmpty`: already empty, vanished dir, a goroutine that replaces
  `cgroup.events` (by rename, so the poller never reads a truncated file)
  with `populated 0` while it polls, and a timeout that returns false.
- `Delegated`: a smoke test of the wrapper, skipped when
  `/proc/self/cgroup` has no `0::` line.

One difference from the issue text: `Kill` on a plain dir without
`cgroup.kill` returns true, because `os.WriteFile` creates the file. On
cgroupfs the create fails, so it reports false there; a temp dir cannot
show that case, so the test covers a vanished dir instead. Code not
changed here.

No root, namespaces or systemd needed.
