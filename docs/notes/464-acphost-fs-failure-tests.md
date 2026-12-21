# #464 Tests for file writers and journal readers on failure

2026-12-21

Part of #458. `pkg/acphost/fsfail_test.go` covers the functions that
master's coverage profile showed under 76%, using `t.TempDir` and no
sleeps. Read-only-dir cases skip as root; the others (parent is a file,
missing dir, a directory where the file goes, `/dev/full`) fail for root
too.

- `WriteSpec`, `writeListen`, `writeFileSync`: parent is a file (ENOTDIR),
  missing dir, read-only dir, a directory in the file's place, a failing
  rename, and for `writeFileSync` a write that fails with ENOSPC (tmp is a
  symlink to `/dev/full`): the tmp file is removed and nothing replaces
  the target. Note `writeListen` leaves its `.tmp` behind when the rename
  fails; the test does not assert on it.
- `writeIsolation`: a failed write is logged at error level
  ("write isolation") and not returned. The test removes the session dir
  and checks the log line and that no `isolation.json` exists.
- `firstLine`, `stamp`: tables, plus `Renderer` turn lines with an unset,
  ordinary and year-9999 time and a long or multi-line prompt.
- `JournalTail` on zero length, torn and no-newline last lines, plain and
  compressed. A complete last line without its newline counts as torn.
- `tailSeekable`: last block, a corrupt block (answers 0), no frame in any
  block, and a torn last block falling back to the one before.
- `newDirWatch` on a missing dir and under a file; `followWaiter` then
  falls back to polling.

No production change. Left uncovered: the `json.MarshalIndent` and
`json.Marshal` error returns in `WriteSpec` and `writeListen` (these
types cannot fail to marshal) and `zstd.NewReader` failing in
`tailSeekable`.
