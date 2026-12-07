# 436: tests for the argv and env builders in pkg/proc

2026-12-07

`sandboxWithEnv`, `joinPrefix`, `rootModeArgs` and `usernsCommand` built
the bwrap, nsenter and userns helper command lines, but only the
isolation tests (which need namespaces) reached them. `pkg/proc/argv_test.go`
covers them with no namespaces and no root.

- `sandboxWithEnv`: env pairs come before existing args, a value keeps
  its `=`, an entry without `=` is dropped, duplicates keep their order
  (bwrap applies the last), the caller's args are not modified.
- `joinPrefix`: a fake `nsenter` alone on PATH, regular files for the
  namespace paths. Flags follow `JoinTypes` order whatever the map order,
  `--preserve-credentials` only with `user`, `--wdns` last, unknown types
  ignored, a bad path or a missing `nsenter` is a `PermanentError`.
- `rootModeArgs`: exact args, with and without groups.
- `usernsCommand`: every error return (no `MaybeChild`, unreadable or
  malformed subuid/subgid, a map_uid the caller cannot map, root mode that
  does not apply), the `cmd` rewrite (path, args, clone flag, ambient caps,
  an unresolved command), root mode with a subuid range, and the start
  function. The start test clears `CLONE_NEWUSER` and the ambient caps
  after `usernsCommand` returns, so the helper runs as the caller. The
  fake `newuidmap`/`newgidmap` are symlinks to the test binary, which
  `TestMain` makes exit with the code in `PROC_TEST_MAPTOOL_EXIT`. The
  `true` binary is the only tool run; those tests skip without it.

Not covered: the `Readlink` error in `rootModeArgs`, and the `Marshal` and
`Pipe` errors in the start function (they cannot fail in a test).

No bug found; no code change, no Protocol bump.
