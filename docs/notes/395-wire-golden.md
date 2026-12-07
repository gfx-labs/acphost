# #395 Wire golden files

2026-12-07

- `pkg/acphost/testdata/wire/` holds the bytes v0.29.10 writes: hello
  (with and without `since`), welcome, `spec.json`, `exit.json` (a signal
  exit and a spawn failure), `listen.json`, `isolation.json` and journal
  lines of each kind (controller and agent: request, response,
  notification).
- `wire_golden_test.go` writes the values through the host's own writers
  and compares byte for byte, then reads the golden bytes back through the
  readers (`ReadSpec`, `ReadExit`, `ReadIsolation`, `ReadListen`,
  `ReadJournal`, and `hello` for the welcome) and checks the values. The
  welcome and the `since` hello are marshaled as the host does, because
  the host builds them inline.
- The journal `t` is the wall clock, so it is replaced by a fixed value
  before the comparison.
- A failing golden test means the wire format changed. Before running
  `go test ./pkg/acphost -run TestWireGolden -update`, ask whether an older
  client or host breaks on the change. If so, `Protocol` bumps (AGENTS.md).
  An added `omitempty` field an old reader ignores does not break one, but
  the golden file still changes in the same PR.
- The test runs no external tool, so it is fine for `minimal-path`.
