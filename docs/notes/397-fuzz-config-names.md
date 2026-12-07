# 397: fuzz CLI config parsing and session names

2026-12-07

Two fuzz targets over strings that become paths. Plain `go test` runs the
seeds and `testdata/fuzz/<Name>/`. No new dependency. Part of #394.

| Target | Command |
| --- | --- |
| FuzzParseConfig | `go test ./cmd/acphost -run '^$' -fuzz='^FuzzParseConfig$' -fuzztime=30s` |
| FuzzCheckSession | `go test ./pkg/acphost -run '^$' -fuzz='^FuzzCheckSession$' -fuzztime=30s` |

## Properties

- `parseConfig`: arbitrary bytes. No panic. A config that parses has no
  `sandbox.ro` or `sandbox.rw` mount with an empty `src`.
- `parseMount`: arbitrary string. No panic. On success the mount has a
  non-empty `Src` with no `:`, and `Src[:Dst]` gives the input back. On
  error the mount is zero.
- `checkSession`: a name that passes (other than the empty one, which
  names nothing) is not `.` or `..`, has no `/` or NUL, joins to
  `<dir>/<name>` with the name as the only element after `dir`, and
  `GCRootPrefix + name` is at most 255 bytes.
- `CheckSocketPath`: no panic; it errors exactly when the socket path is
  over 107 bytes, and the error is permanent.

## Found and fixed

- `parseMount` returned a mount with an empty `Src` for `--ro ""`,
  `--rw :/dst` and the like. The config file path rejected that
  (`checkMountKeys`), the flags did not, so the failure came later as a
  stat of `""` in the sandbox. `parseMount` now returns an error and
  `--ro`/`--rw` name the flag. Input rejected now that was accepted
  before: a mount flag with an empty source. Such a start failed anyway,
  so only the message and the time of the failure change.

`checkSession` and `CheckSocketPath` held in a 30 s run; the seeds cover
the edge names. A 30 s run of each target after the change found nothing.
No wire or API change; `Protocol` stays 1.
