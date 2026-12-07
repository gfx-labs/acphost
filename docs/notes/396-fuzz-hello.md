# 396: fuzz the socket handshake

2026-12-07

`FuzzHello` in `pkg/acphost/fuzz_hello_test.go` (part of #394). Plain
`go test` runs the seeds and `testdata/fuzz/FuzzHello/`. No new
dependency, no wire or API change, `Protocol` stays 1.

    go test ./pkg/acphost -run '^$' -fuzz='^FuzzHello$' -fuzztime=30s

Add `-fuzzminimizetime=1s` on a short run: minimizing a 2 MiB seed
otherwise takes the rest of the time.

## Properties

Both halves run on every input, over `net.Pipe`, with a 3s deadline.

- Host (`serveConn`): the input is the client's bytes. A line that is
  JSON with `protocol` equal to `Protocol` gets a welcome with that
  protocol and the host's seq. Anything else (no newline, non-JSON, wrong
  protocol, oversized) gets no welcome, only a closed connection. No
  panic, and `serveConn` returns once the client closes.
- Client (`hello`): the input is the host's reply. A valid welcome
  (right protocol, same method prefix) comes back whole, with the conn and
  reader. Anything else is an error with a nil conn, nil reader and the
  zero `Welcome`. The hello line it sent is valid.

## Found and fixed

- `hello` returned the half-decoded `Welcome` with an error (`{"protocol":1,"pid":"x"}`,
  or a wrong protocol). It now returns the zero value. Regression seed:
  `testdata/fuzz/FuzzHello/partial-welcome`.
- The host read the hello line with `ReadBytes`, which has no limit: a
  local process sending bytes without a newline grew host memory for 10s.
  The line is now capped at 64 KiB (`maxHelloLine`; a hello is a few dozen
  bytes). The client caps the welcome at `maxFrame`, as the agent frames
  are. The seeds include a 2 MiB line and a hello just past the cap.
- `hello` wrote the hello line without a deadline. It has the same 10s as
  the read now.

A 30s run with 4 workers after the fixes found nothing else.
