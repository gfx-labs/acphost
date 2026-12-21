# #463 Tests for readConfig and argv

2026-12-21

Part of #458. `readConfig` was at 76.9% and `(*app).argv` at 80.0% in
master's coverage profile; both are now 100%. `cmd/acphost/config_read_test.go`
holds two table tests.

- `readConfig`: no path, a file, an empty file, a `null` file, a missing
  file, a directory, an unknown key and a mount without `src` (error text
  includes the path prefix), stdin, empty stdin, bad stdin, a failing stdin
  reader, and (skipped as root) an unreadable file. Error strings are
  compared whole, so a wording change shows up.
- `argv`, through the `parse` helper: no `--`, only after `--`, flag then
  `--`, a command that starts before `--` (the `--` becomes one of its
  arguments), a `--` inside the command, and nothing after `--`.

No production change. `fuzz_config_test.go` still covers arbitrary input;
these tests pin fixed results.
