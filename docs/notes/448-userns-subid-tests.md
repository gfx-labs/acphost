# 448: test userns.ReadSubIDs and Check

2026-12-07

Part of #447 item 1. Both functions were at 0.0% in `pkg/userns`;
`pkg/userns` went from 80.4% to 96.8%, both functions to 100%.

`pkg/userns/subid_read_test.go` points `hostenv.SubUIDPath` and
`SubGIDPath` at a temp dir and `PATH` at a temp dir holding empty
executable `newuidmap` and `newgidmap` files (`Check` only looks them
up). It stubs `hostenv.Getegid` and `Getgroups` so the result does not
depend on the caller's groups.

Cases: missing file, own uid by number and by name (skipped when the
caller has no non-numeric user name), malformed line, unreadable file,
a span that does not fit one entry (the PermanentError names the file),
`map_uid` outside the ranges, and each of `newuidmap` and `newgidmap`
missing from PATH.

"Unreadable" uses a directory in place of the file, which fails the read
for root too; the `chmod 0` variant is skipped as root. No root,
namespaces or systemd needed. The `pkg/userns` floor (93) is not changed
here.
