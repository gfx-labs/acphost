# Tests for fromController, Connect and WriteSpec (#481)

2026-12-24. Part of #477 item 4. Tests only; no behavior, wire or API
change, no `Protocol` bump, no new seam. Percentages are
`go tool cover -func` for `pkg/acphost` from a local run (package 92.7%
before, 93.3% after).

| Function | Before | After |
| --- | --- | --- |
| `fromController` | 69.4% | 91.7% |
| `Connect` | 78.6% | 100.0% |
| `WriteSpec` | 75.0% | 75.0% (see below) |

## What is covered

- `fromController`: a non-JSON line (logged, not forwarded or journaled),
  `$/cancel_request` (dropped), a repeated `initialize` (answered from the
  cached result, journaled, not sent to the agent), a request renumbered
  to `h<N>` with its call recorded, a response clearing an agent request,
  `stop`, and a failed write to the agent (logged, connection stays up).
- `Connect`: the socket closed without a welcome with a fresh spawn
  failure on disk (a `*SpawnError`), without one (the plain read error),
  and with a stale `exit.json` (plain error); the dial error with and
  without a spawn failure. The fake host reads the hello before it hangs
  up, or the client's write races the close.
- `WriteSpec`: round trip, mode 0600, indented output, overwrite by a
  shorter spec, and the write error for a missing directory.

## Not covered

- `WriteSpec`, the `json.MarshalIndent` error. Every `Spec` field is a
  string, int, slice, map or struct of those, and none has a custom
  marshaler, so no `Spec` value fails to marshal. The error return stays
  as a guard for a later field. Statement coverage cannot pass 75% here
  (the `os.WriteFile` error shares one statement with its return), so the
  90% goal does not apply to it.
- `fromController`, the `setID` error. A line only reaches `setID` when
  it decoded as a frame with a method and an id, so it is a JSON object
  and `setID` cannot fail on it.

## Floors

`scripts/coverage-floor.txt` is unchanged: `pkg/acphost` is not yet 3
points over its floor (88) in three master runs
(`docs/notes/373-coverage-floor.md`).
