# 435: tests for the cgroup stat readers

2026-12-07

`ReadStats`, `OOMKills`, `OOMReason`, `eventsValue` and `singleValue`
were only reached by the CI systemd job. `pkg/cgroup/cgroup_run_test.go`
now points them at a `t.TempDir()` standing in for the cgroup dir.

Cases: missing file, empty file, trailing newline, `max`, negative,
overflow, junk, repeated key (the first line wins), key that is only a
prefix of another key.

`FuzzReadStats` writes the same bytes to `memory.current`,
`memory.peak`, `cpu.stat` and `memory.events`. It must not panic, no
field of `Stats` may be negative, and `OOMKills` must equal
`ReadStats(...).OOMKills`. Run it with
`go test ./pkg/cgroup -run '^$' -fuzz='^FuzzReadStats$' -fuzztime=30s`.

## Bug found

Both readers ignored the `ParseInt` error. `-5` came back as -5, and an
overflow came back as `MaxInt64`, so a corrupt file could make
`OOMReason` see a huge oom_kill count or a negative one. Both now go
through `parseCount`: anything that is not a non-negative int64 reads as
0, like a missing file. No API or wire change, no Protocol bump.
