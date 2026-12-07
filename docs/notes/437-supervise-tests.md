# 437: tests for Supervise and writeAtomic failure paths

2026-12-07

`pkg/proc/supervise_test.go` covers the state-dir helpers with temp dirs,
no root and no child processes. Local coverage: `Supervise` 50% -> 100%,
`writeAtomic` 57% -> 100%.

- `Supervise`: the pid file holds the decimal pid, mode 0600; a second
  supervisor on a locked dir fails with "locked by another supervisor" and
  leaves the holder's pid file alone (flock conflicts between open file
  descriptions, so one process can play both); after `Close` the dir can
  be taken again and `Close` keeps the lock and pid files for `Open`.
- Failures: a missing dir, a dir that is a file, an unwritable dir, a
  directory in the lock file's place, and a directory in the pid file's
  place (this one also checks the lock is dropped). The unwritable-dir
  cases skip as root, which writes anywhere; the directory-in-the-way
  cases fail for root too.
- `writeAtomic`: new file, replacing a longer file whole, missing dir,
  unwritable dir keeps the old file, rename onto a non-empty directory
  fails and removes its temp file, and a directory on the temp path fails
  without being removed. No temp file is left after any case.
- `WriteExit` and `WriteIsolation`: written content, replacement, an
  unencodable value, and a dir that vanished.

No bug found, no code change, no Protocol bump. `go test -race -count=20
./pkg/proc` passes. The argv builder tests (#436) are in other files.
