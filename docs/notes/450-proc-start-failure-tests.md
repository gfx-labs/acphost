# 450: test proc accessors and Start failure paths

2026-12-07

Part of #447 item 3. In the local run `pkg/proc` went from 65.8% to
70.3%. `LimitsDir`, `Stdin` and `CgroupDir` were 0.0%; `start` went from
26.0% to 35.4% and `prepareCgroup` from 0.0% to 60.0%. The rest of
`prepareCgroup` is the systemd driver, which needs a systemd manager and
stays untested here.

`pkg/proc/start_fail_test.go`:

- `LimitsDir`: table test, Leaf set or not.
- `Stdin`: `cat` echoes the reader; a reader that fails ends the copy,
  `Wait` returns that error, and a second `Wait` returns the same result.
- `Start` failures with no namespaces: command not found, a missing
  working dir, a bad session name (PermanentError, nothing created), a
  missing `Cgroup.Parent`, a limit file that cannot be written, and a
  `Parent` that is a plain temp dir (no `cgroup.controllers`): the
  session dir is made, the clone into it fails, and Start removes it.
- `CgroupDir`: empty without `Spec.Cgroup`; with a delegated cgroup it
  is `<parent>/<name>` (skipped, with the reason, when none is writable).

Only `cat` and `sh`: `true` is a shell builtin, so the `minimal-path` job's symlink for it dangles. No root,
namespaces or systemd needed.
