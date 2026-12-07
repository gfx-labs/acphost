# 419: fuzz sandbox.BuildArgs, Args and PastaPrefix

2026-12-07

`FuzzBuildArgs` in `pkg/sandbox/fuzz_test.go` (part of #416 item 3). Plain
`go test` runs the seeds and `testdata/fuzz/FuzzBuildArgs/`. No new
dependency, no wire or API change, `Protocol` stays 1.

    go test ./pkg/sandbox -run '^$' -fuzz='^FuzzBuildArgs$' -fuzztime=30s

`.github/workflows/fuzz.yml` takes every `Fuzz*` target from
`go test -list`, so there is no matrix to edit: the weekly run picks the
target up on its own (#409).

## Input

A flags word and strings build a `Sandbox`: RO and RW mounts (a missing one
with and without `SkipMissing`, a nested RW), tmpfs, hide, overlays (ro,
tmp, persist), network (none, pasta, or a raw string), deny CIDRs (one per
line), DNS, `ResolvConf`, `ExtraArgs`, `EnvKeep`, `OpenParents`, and an
empty `Bwrap` or `Pasta` to take the PATH lookup. The sources are real
dirs under a temp dir. PATH is a temp dir holding empty `bwrap`, `pasta`,
`nft` and `sh`, so the deny path runs on a host without nft; nothing is
executed.

## Properties

`BuildArgs` is parsed by flag arity (a destination can be any string), then:

- Error: nil argv and nil network result, and `Args` fails too. Success:
  `Args` returns the same argv, the network result is set.
- The bwrap flags are the fixed head, then `--unshare-net` iff network
  `none`, `--cap-drop ALL` iff `pasta`, mounts, one `--clearenv`, the
  `--setenv` pairs for the `EnvKeep` names that are set, `--chdir`, the
  `ExtraArgs`, `--`, cmd and args, exactly.
- Writable mounts (`--bind`, `--overlay`) are exactly the RW mounts and the
  persist overlays. RO, tmpfs, hide and `resolv_conf` are never writable.
  The `--ro-bind` set is the RO mounts whose source exists, plus
  `resolv_conf`, which is the last one.
- Each hide is a `--tmpfs` after every other mount (`resolv_conf` aside).
- `dir` lies inside an RW destination.
- Network mode matches. Deny, DNS and a pasta result without pasta fail.
- `PastaPrefix`: error gives nil slices. Success starts with the pasta
  binary, has `--config-net`, `--dns-forward` iff DNS is set. With no deny
  it ends in `--` and returns no CIDRs. With deny it returns one normalized
  (masked) CIDR per input, each in the nft rules, which hold only
  `[a-z0-9 .:/,;{}]`, so no input text reaches the shell or nft. In
  `BuildArgs` under pasta the prefix is the start of the argv.

## Where the issue text differs from the code

- "A path in the deny list is never mounted writable": `Deny` is a list of
  CIDRs, not paths. The path analogue is `Hide`, checked above, and the CIDR
  property is the rules one.
- "The first element is the bwrap binary": under pasta the first element is
  pasta and bwrap follows the prefix. Checked at that offset.
- "PastaPrefix consistent with the network mode": `PastaPrefix` does not look
  at `Network`; `BuildArgs` is what refuses deny and DNS without pasta.

## Found

Nothing in a 30s run (about 330k execs) and the seeds. With deliberate
breaks in `BuildArgs` (an RO mount as `--bind`, `--cap-drop` not `ALL`, a
CIDR left unmasked) the seeds fail, so the properties do check.
