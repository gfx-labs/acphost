# 376: govulncheck in CI

2026-12-07

CI job `govulncheck` in `.github/workflows/ci.yml` runs
`CGO_ENABLED=0 go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...`.
The library parses data from disk and sockets, and CI had no
vulnerability check.

## Why `go run` with a pinned version

- No go.mod entry: the tool is not a dependency of the library, so
  importers see no extra module (AGENTS.md: keep the dependency list
  short).
- The version is pinned so a new govulncheck release cannot turn CI red
  on its own. The vulnerability database is still fetched live, so a
  new advisory can fail CI on its own; that is the point of the check.
- `go-version-file: go.mod` selects the Go toolchain, so standard
  library advisories are judged against the Go version the module
  declares.

## What fails

Default symbol mode: only a vulnerability whose vulnerable symbol the
code can reach fails the job (exit 3). A vulnerable module that is
required or imported but never called is reported as informational
and passes.

The first run, on master at the time of writing, found 0 reachable
vulnerabilities (1 in a required module, not called).

## Bump the pin

1. `curl -s https://proxy.golang.org/golang.org/x/vuln/@latest`
2. Run `CGO_ENABLED=0 go run golang.org/x/vuln/cmd/govulncheck@<version> ./...`
   locally.
3. Change the version in the `govulncheck` job and in this note.

## A real finding

Fix it by bumping the module (`go get <module>@<fixed>`) or, for the
standard library, the `go` line in go.mod, in the same PR that sees it.

## Waive a finding

govulncheck has no ignore file. If a reachable finding cannot be fixed
and is not exploitable here, change the step to
(JSON mode always exits 0, so jq sets the status):

    govulncheck -format json ./... | jq -e -s '[.[] | select(.finding != null and .finding.trace[0].function != null and .finding.osv != "GO-YYYY-NNNN")] | length == 0'

A finding whose first trace frame has a `function` is reachable. Name
the id in a workflow comment with a link to an issue that removes the
waiver, and record the reason in a new note, not in this one. Do not
disable the job.
