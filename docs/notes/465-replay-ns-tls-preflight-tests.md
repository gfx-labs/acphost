# #465 Tests for replay, namespace, TLS and preflight helpers

2026-12-21

Part of #458. Master's profile had `replay` 76.0%, `checkNS` 69.0%,
`nsName` and `nsIno` 75.0%, `newTLSReloader` and `setUserTimeout` 75.0%,
`PreflightIsolation` and `callerHoldsGID` 75.0%. After this change all of
them are 100% except `checkNS` (86.2%). No root, pasta, bwrap or systemd.

Files in `pkg/acphost`: `helpers465_test.go` (internal),
`tls_reload_test.go` (external, reuses `newCA` and `writePKI`) and
`export_helpers_test.go`, which exports `newTLSReloader`'s error and
`setUserTimeout` to the external package. All are `_test.go`; there is no
production change.

- `replay`: from before the oldest line (the journal starts at seq 5),
  from past the newest, `to <= from`, a stop at `to`, requests, client
  frames, junk and an unterminated last line skipped, an offset past EOF,
  a negative offset, a missing journal, a journal that is a directory, and
  write and flush errors.
- `checkNS`, `nsName`, `nsIno`: missing link, directory and file that are
  not namespaces, a link of another type, root and join.user shortcuts, an
  unprivileged net join, and a user namespace owned by another uid.
  `nsName` for every known flag and unknown ones; `nsIno` on a plain file,
  a missing path and a `/proc/self/ns` link.
- `newTLSReloader`: good pair, missing cert and key, garbage pair,
  mismatched pair, missing client CA, a CA file with no PEM.
- `setUserTimeout`: sets 5000 ms (read back), closed conn, zero-value
  conn, negative timeout (EINVAL). A nil `*net.TCPConn` panics in Go 1.27,
  so it is not tested.
- `callerHoldsGID`: egid, supplementary gid, a gid not held, a failing
  `Getgroups`.
- `PreflightIsolation` with options (through a fixture host), plus the
  cgroup parent that is a file, no controllers wanted, a missing
  `subtree_control`, and `resolveCommand`.

Skipped when run unprivileged: the `checkNS` success path for a user
namespace the caller owns, which needs to run inside one (the case skips
when our namespace is owned by uid 0). Left uncovered in `checkNS`: the
`Fstat` and `NS_GET_USERNS` failure returns.

Observation, not changed here: `resolveCommand` turns an empty PATH entry
into ".", but `filepath.Join(".", cmd)` drops the "./", so the lookup
searches PATH for the bare name and the entry never finds a file in the
current directory. The test pins the current result.
