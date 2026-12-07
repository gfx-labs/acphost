# #406 Compat fixtures from v0.28.0

2026-12-07

`pkg/acphost/testdata/wire/v0.28.0/` holds bytes written by the v0.28.0
release, the version jobshop stays on. `compat_v028_test.go` reads them
with today's readers. The `testdata/wire/*.json` files from #395 are what
master writes; these are what an older host or client wrote, so together
they cover both directions.

## What is checked

- `spec.json` (every field the version has) and `spec-minimal.json` (only
  the fields it always writes) through `ReadSpec`. The minimal one shows
  the defaults: every optional field is its zero value.
- `exit.json`, `exit-spawn-failed.json`, `exit-clean.json` through
  `ReadExit`; `isolation.json` and `isolation-none.json` through
  `ReadIsolation`; `listen.json` through `ReadListen`. v0.28.0 lacks
  `cgroup.leaf` in the isolation record (added by #339), and the test
  asserts it reads as empty.
- `journal.ndjson` with its `journal.idx`: 520 frames, so the index has
  records for seq 1, 257, 513 and the last frame. Read whole, with
  `since`, with a negative `since` (tail), through `JournalTail` and
  `ReadFrom`. A reader leaves a valid index as it is, and rebuilds a
  missing one to the same bytes v0.28.0 wrote.
- `hello.json`, `hello-since.json`: a master host (`serveConn`) answers
  both with a welcome. `welcome.json`: a master client (`hello`) reads it,
  and the hello it sends is byte for byte the v0.28.0 one.

## How the fixtures were made

A throwaway worktree at tag `v0.28.0` (commit
`32b075fd5955576de1871b9ab0c338d5e2a50c73`):

    git worktree add --detach /tmp/w028 v0.28.0

and one test file in `pkg/acphost` of that worktree, not committed, that
runs v0.28.0's own code and writes the files to `$COMPAT_OUT`:

    COMPAT_OUT=/tmp/out go test ./pkg/acphost -run TestGenCompat

- `WriteSpec` for the specs; `Host.writeExit`, `Host.writeIsolation` and
  `writeListen` for the records.
- `Host.record` for 520 journal frames (the six kinds from #395, then
  agent notifications), and `writeIdx` as `run` does, including the record
  for the last frame at exit. The journal `t` was replaced by
  1793516305387, the same width, so the index offsets are unchanged.
- The client hello comes from v0.28.0's `hello`; the welcome from its
  `serveConn` with seq 17, one prompt in flight and an initialize result.
  The pids were replaced by 4242 and 4243. `hello-since.json` is
  `json.Marshal(Hello{Since: 12})`, since no v0.28.0 caller sets `Since`
  through `Connect`.

## A failure

A failing compat test means a change breaks an older client or host. The
fixtures are not regenerated to fix it. `Protocol` must bump (AGENTS.md),
and the old fixtures stay as they are for as long as a release that wrote
them is in use.

The test runs no external tool, so it is fine for `minimal-path`.
