# Tests for six low-coverage functions (#471)

2026-12-22. Part of #458 item 5. Tests only; no behavior, wire or API
change, no `Protocol` bump. Percentages are `go tool cover -func` from a
local run without root or systemd.

| Function | Before | After |
| --- | --- | --- |
| `reexec.ConfigPipe` | 60.0% | 70.0% |
| `reexec.exitLike` | 63.6% | 50.0% (see below) |
| `reexec.exitStatus` (new) | n/a | 100.0% |
| `children.childPids` | 69.2% | 69.2% |
| `children.procState` | 80.0% | 80.0% |
| `sandbox.within` | 66.7% | 100.0% |
| `sandbox.Mount.UnmarshalJSON` | 84.6% | 100.0% |

## What is covered

- `ConfigPipe`: structs, maps and nil round-trip through the read end.
  A channel, a func and a nested func return the marshal error, return nil
  files and leave the open fd count unchanged. With the fd limit lowered
  to the open count, `os.Pipe` fails and its error comes back.
- `exitLike`: the exit code and signal choice moved into a pure
  `exitStatus(err) (code, sig)` with the same logic, and `exitLike` calls
  it. The table covers nil, exit 0, a nonzero exit, a wrapped exit error,
  SIGTERM and SIGKILL deaths, and an error that is not an exit status
  (127). `exitLike` itself only exits or signals the process, so the
  in-process profile cannot reach it. The helper-process tests
  (`TestPdeathExitsLikeChild`, `TestPdeathExitsBySameSignal`) still run it.
  Its percent fell because the branches moved out of it.
- `procState`: a child whose name is `a b) (c) S 1 2` (a symlink name, as
  the kernel takes comm from the exec path), a zombie child (state `Z`,
  listed by `childPids` and `zombieChildren`), and a pid that was waited
  for (the "cannot be read" result, no longer listed).
- `within`: equal path, child, parent, sibling with the same prefix,
  `/` as root, `..` not cleaned, trailing slashes, relative and empty
  inputs. The table records what it does today: it does not clean, and an
  empty root acts as `/`.
- `Mount.UnmarshalJSON`: string, `{src,dst}`, missing dst, empty string,
  `null`, empty object, and the error text for a wrong JSON type, a wrong
  field type, truncated and invalid JSON, and empty input. The method is
  called directly, since `json.Unmarshal` checks syntax first.

## Not covered

The rest needs a failure that has no seam, and the issue says not to add
one:

- `procState`: a stat line without `)`, a short line, a non-numeric ppid.
- `childPids`: `/proc/self/task` unreadable, a kernel without the
  `children` file, a non-numeric entry, a thread that exits mid-read.
- `ConfigPipe`: a failed write to the pipe (the payload fits the buffer).
