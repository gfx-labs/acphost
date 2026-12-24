# 478: set oom_score_adj before the command runs (systemd driver)

2026-12-24

Until now the systemd driver wrote `/proc/<pid>/oom_score_adj` after the
command started (334, 339 "Not done"). A command that exhausts memory in
its first microseconds kept 0 and the holder could be picked first.

Now the command is started through a re-exec helper, `acphost-oom`
(`reexec.Oom`, `reexec.OOMWrap`). It raises its own score to 1000 and
`syscall.Exec`s the command. The score is inherited over fork and exec,
so nothing the command forks has a lower one. The helper is the
outermost process, in front of the userns helper, pdeath, nsenter and
bwrap, because it is the first process cloned into the leaf. It runs
after an exec, so the process is dumpable and may write its own
`/proc/self` file even after the userns helper switched ids.

- The helper stays on the main thread (`LockOSThread`) so the exec keeps
  the parent-death signal Start set on it.
- Fallback: a failed write is ignored and the command runs with the
  inherited score, as before. The post-start write in `Start` is removed:
  if the helper cannot write, the host would not be able to either.
- A command that would not start anyway (failed lookup, not executable)
  is not wrapped, so Start reports the same error as before and not an
  exit 127 from the helper.
- Cost: one extra exec of the host binary per command with the systemd
  driver, a few milliseconds. cgroupfs and no-cgroup commands are
  unchanged.
- No wire format change; `Protocol` stays. The helper name is internal
  (`reexec` is not a stable API).

Test: `TestSystemdOOMScoreBeforeStart` (agent reads its own score as its
first action), and the helper's own tests in `pkg/reexec`.
