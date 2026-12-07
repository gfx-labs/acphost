# #407 Replay property test

2026-12-07

`TestReplayModel` (`pkg/acphost/replay_property_test.go`) drives a `Host`
with no agent process: the test writes agent lines into `readAgent`
through a pipe and reads the host's lines to the agent from a channel.
Controllers are `net.Pipe` connections into `serveConn`, so a stalled
controller blocks the writer at once and the queue overflows with a small
`queueFrames` (2 to 7 per iteration). No sleeps: every step waits on an
event (a forwarded line, a received notification, `serveConn` returning).

- 200 iterations (40 with `-short`), PCG seeded from
  `ACPHOST_REPLAY_SEED` or at random; the seed is logged, and a failure
  prints the variable to set. `-run 'TestReplayModel/iter17'` repeats one.
- Operations: notification bursts, agent requests, controller calls and
  the agent's answers, answering an agent request, stall/unstall,
  abrupt disconnect, reconnect (no since, 0, random, last seen, at or past
  the tail, negative), a burst racing the connect, a barrier with an
  exact check.
- Model per connection: notifications with seq > since exactly once and in
  order; pending agent requests once at connect and none answered ones; a
  call answered once on its own connection, or one `turn_end` on the next
  for a prompt; welcome `seq` and `busy`. A connection that ended after a
  barrier is checked for equality, any other one for an in-order prefix.
- The journal has no rotation while a host runs. Every 50th iteration
  compresses the finished journal and compares `ReadJournal` before and
  after.

Found: `writeLoop` wrote `append(it.line, '\n')`. A line held in
`agentReqs` is sent to each controller that connects and has spare
capacity, so two writers stored the newline into the same array (a data
race under `-race`, no wrong output). It now writes the line and the
newline separately. `TestWriteLoopLeavesSharedLineAlone` covers it
without `-race`.

Mutating `replay`, `serveConn`'s since handling, the agent request and
turn_end hand-over and the overflow drop each fail the test.
