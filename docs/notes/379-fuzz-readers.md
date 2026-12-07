# 379: fuzz the small file readers

2026-12-07

Fuzz targets for the readers of files a crashed or older host leaves
behind. Plain `go test` runs the seeds and the files under
`testdata/fuzz/<Name>/`, so CI checks them without fuzzing. No new
dependency. The journal readers and `pkg/userns` are #378's.

Run one target (30s each in the check for this note):

| Target | Command |
| --- | --- |
| FuzzReadSpec | `go test ./pkg/acphost -run '^$' -fuzz='^FuzzReadSpec$' -fuzztime=30s` |
| FuzzReadExit | `go test ./pkg/acphost -run '^$' -fuzz='^FuzzReadExit$' -fuzztime=30s` |
| FuzzReadListen | `go test ./pkg/acphost -run '^$' -fuzz='^FuzzReadListen$' -fuzztime=30s` |
| FuzzReadIsolation | `go test ./pkg/acphost -run '^$' -fuzz='^FuzzReadIsolation$' -fuzztime=30s` |
| FuzzReadFields | `go test ./pkg/cgroup -run '^$' -fuzz='^FuzzReadFields$' -fuzztime=30s` |
| FuzzParseInitEnv | `go test ./pkg/reexec -run '^$' -fuzz='^FuzzParseInitEnv$' -fuzztime=30s` |

## Properties

- `ReadSpec`, `ReadExit`, `ReadListen`, `ReadIsolation`: arbitrary
  bytes in the file, in a temp dir. No panic. An error or `ok=false`
  comes with the zero value, not the part of the file that decoded. A
  value that is returned, written (`WriteSpec`, `writeListen`, or its
  JSON) and read again gives the same bytes when marshalled. A spec
  that reads has `Protocol` equal to the build's.
- `ReadFields`: no panic; no field is empty or holds white space; the
  fields written back one per line read as the same fields; a missing
  file gives nil.
- `parseInitEnv`: no panic. On false the config is untouched. On true
  every id is in 0..2^32-2, and `InitEnv` of the result parses to the
  same ids.

## Found and fixed

All are local to the reader. None changes spec.json, exit.json,
listen.json or isolation.json: a file the old code accepted and a
current host wrote reads the same.

- `ReadSpec`, `ReadExit`, `ReadListen`, `ReadIsolation` returned the
  fields that decoded before the error (a wrong type late in the file,
  or a protocol mismatch). They return the zero value now. No caller
  used the value on error.
- `ReadFields` returned an empty non-nil slice for a missing file, but
  its comment says nil.
- `parseInitEnv` wrote the ids it had parsed into the config before it
  found a bad one, and took any int as an id. `4294967296` is truncated
  to 0 by the syscall wrapper, so the helper would have run as root, and
  `-1` means "keep" to `setresuid`. It now takes only 0..2^32-2 in
  decimal digits (no sign) and sets the config only on success. The
  value comes from the host's own environment variable, written by
  `InitEnv`, so this is hardening.

Reproducers: `pkg/reexec/testdata/fuzz/FuzzParseInitEnv/` and
`pkg/acphost/testdata/fuzz/Fuzz{ReadSpec,ReadExit,ReadListen,ReadIsolation}/`.
The 30s runs after the fixes found nothing more.
