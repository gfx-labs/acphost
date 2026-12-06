# 366: coverage of the re-executed helpers in pkg/reexec

2026-12-06

`usernsInit`, `usernsChild`, `becomeUser`, `execArgs`, `pdeathChild` and
`dnsCheckChild` run in a re-executed copy of the test binary, so the
parent's own counters never see them (#357). `pkg/reexec` had no tests of
its own; its 64.6% in CI came from other packages' tests.

## Can child coverage be measured?

Yes, with the plain `go test -coverprofile`. `go test` sets `GOCOVERDIR`
for a test binary built with `-cover`, the child inherits it, writes its
counters there when it ends with `os.Exit`, and `go test` merges them
into the profile. Nothing to configure, and it works with `-race` and
`-coverpkg=./...`.

Two limits:

- A child that ends in a successful `syscall.Exec` writes nothing, so
  what it ran is counted only when another test reaches the same
  statements and ends in `os.Exit` (an exec that fails does).
- A child that kills itself with a signal writes nothing. The signal
  branch of `exitLike` is therefore not counted (`exitLike` shows 63.6%),
  though `TestPdeathExitsBySameSignal` runs it.

A child that does not get `GOCOVERDIR` prints `warning: GOCOVERDIR not
set, no coverage data emitted` on stderr, which would break an assertion
on its output. The test helper (`run` in `pkg/reexec/reexec_test.go`)
always passes the variable: the caller's value when set, else a temp dir.

## What the tests cover

`pkg/reexec/reexec_test.go`, with a `TestMain` that calls `MaybeChild`:

- `parseInitEnv` and `InitEnv`: valid, empty group list, several groups,
  wrong field count, bad uid, gid and group, in-process.
- `usernsInit`: bad or missing env (exit 127), no command, command not
  found, exec with the caller's own ids (the id switch is then a no-op,
  so no user namespace is needed), and the `setgroups`, `setresgid` and
  `setresuid` failures with `credState` in the message. The last three
  skip when the test runs as root.
- `usernsChild`: no config fd, host gave up, bad JSON, wrong parent,
  root mode with and without `Path`, ambient caps cleared, no command,
  exec failure.
- `pdeathChild`: missing and bad config, no command, start failure, exit
  code and signal passed through.
- `credState`, `readConfig`, `ConfigPipe`, `SetExtraFile`, `Check`,
  `PdeathWrap`, the pin helper and the DNS check helper.

None of these need bwrap, pasta or a user namespace, so no skip helper is
used. Tools the children run (`sh`, `true`, `echo`) are looked up with
`exec.LookPath` and the test skips when one is missing (`minimal-path`).

## Result

`go test -race -coverpkg=./... ./pkg/reexec` alone reports 89.0% for the
package (was 64.6% in the full CI run, which includes other packages'
tests). No behavior change.
