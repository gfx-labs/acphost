# 334: TestSystemdOOM failed again, oom_score_adj 500 was not enough

2026-12-03

Master CI at 9546367c (docs only) and the release-please branch failed
TestSystemdOOM the same way as in #320 (OOMKill false, stats 0), both
times in the first of the `-count=3` runs. A rerun passed.

The holder is the test binary re-exec'd, built with -race: 27 MiB
resident, against a 32 MiB memory.max in the test. The kernel scores a
task as rss plus adj/1000 of the limit. With adj 500 the command scored
its rss plus 16 MiB, which a 27 MiB holder can beat when the command has
only a few MiB resident. Not reproduced locally (300 runs under load),
so this is the arithmetic, not an observed trace.

Fix: adj 1000. The command then scores its rss plus the whole limit,
more than any holder that fits in it. Cost: with the systemd driver the
command is also the first victim in a host-wide OOM. Its scope has a
memory limit anyway, so it is the process the operator asked to bound.

Not done: the adj is still written after the command starts, so a
command that exhausts memory in its first microseconds keeps 0. Closing
that needs an exec wrapper that sets it first.
