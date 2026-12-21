# #462 Tests for the cmd/acphost detached-session helpers

2026-12-21

Part of #458. Master's coverage profile had `stop` 55.6%, `exitCode`
66.7%, `startHost` 71.4%, `stopWait` 81.8%, `signalNumber` 66.7%,
`version` 66.7% and `cmdRun` 76.9%. `cmd/acphost/helpers_test.go` covers
them in-process through `run`, reusing `shAgent`, `statusOf` and `parse`.
Package coverage goes from 88.5% to 96.6%.

- `stop`: a session that already exited; a command that ignores SIGTERM
  and outlasts `--grace` (supervisor killed, exit 1, "killed supervisor"),
  then a second `stop` and `wait` on the dir with no `exit.json`.
- `startHost`: bad config, state dir under a file, unwritable `spec.json`,
  `host.log` that is a directory (StartDetached fails), agent whose
  interpreter is missing (spawn failure, 125).
- `signalNumber` as it is: `TERM` and `terminated` work, `SIGTERM` and
  `term` give 0, because the function prepends `SIG` and `proc.Exit` holds
  `syscall.Signal.String()`. The test pins this; it is not changed here.
- `cmdRun`: the `host` command, spawn check failure, `--config -`,
  `-v`, a signal exit.

Production change: `version` calls the new `versionOf(bi, ok)` so a test
can give it build info; a test binary has no module version. Behaviour is
the same. Left uncovered: `stopWait`'s `Stop` error and `cmdRun`'s
`proc.Start`/`Wait` errors, which need a failing kill or fork.
