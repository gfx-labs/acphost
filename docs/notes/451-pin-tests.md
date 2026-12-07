# 451: test Pin and Pinned.Close

2026-12-07

Part of #447 item 4. `Pin` and `Pinned.Close` were 0.0% in
`pkg/acphost/pin.go` here: the only tests that call them (`join_test.go`)
need `nsenter` and `newuidmap`, and skip without them.

`pkg/acphost/pin_test.go` needs only that a child can unshare a user
namespace (skipped, with the reason, when it cannot). `Pin` is now
92.6% and `Close` 100%.

- Unknown namespace type: error names the type, no holder started.
- No `MaybeChild` (`reexec.SetCalled(false)`): `reexec.ErrNotCalled`.
- `Pin("user")`: `Paths["user"]` is `/proc/<pid>/ns/user` of a namespace
  other than the test's; `Close` returns nil and the holder is gone from
  `/proc`; a second `Close` returns an error and does not hang.
- Without root, `Pin("uts")` also pins a user namespace (skipped as root).
- A holder killed from outside makes `Close` return a `pin:` error.

The holder ends when its stdin closes; `Close` closing the pipe is that
test. No root, nsenter or systemd needed.
