# 377: dependabot for gomod and github-actions

2026-12-07

`.github/dependabot.yml` checks `gomod` and `github-actions` weekly.
Both use `commit-message.prefix: chore(deps)`, so the PR title is
`chore(deps): bump ...`: a conventional commit with a lowercase
summary, which `pr-title.yml` accepts.

## Grouping

- gomod: one `go-deps` group for minor and patch bumps, so a week of
  small updates is one PR and one CI run. A major bump is not in the
  group: it comes as its own PR, because it can change an API this
  library uses.
- github-actions: one `actions` group for every update. Action bumps
  are small and CI shows a break at once.

## release-please

`chore` is not in `changelog-sections` (release-please-config.json), so
a dependency PR does not change CHANGELOG or start a release by itself.
If a bump must ship (a security fix in a dependency), retitle the PR
`fix(deps): ...` before the squash merge.

## Secrets

Workflows triggered by dependabot get a read-only `GITHUB_TOKEN` and no
Actions secrets. `ci.yml` uses no secret, and `pr-title.yml` only needs
the read-only token (`pull-requests: read`). `release.yml` uses
`RELEASE_APP_ID` and `RELEASE_APP_KEY`, but runs on push to master, so
it runs as usual after a merge and never on a dependabot PR. Whether
the `ubicloud` runners pick up dependabot-triggered jobs shows on the
first dependabot PR.

## Merging a dependency PR

Same as any PR: CI green, squash merge, title stays the commit
subject. For a gomod PR also read the `go.mod` diff:

- AGENTS.md "keep the dependency list short" still applies. Reject (close
  the PR, or edit it) an update that adds a new direct `require`, or
  raises the `go` line without a reason the library needs.
- A bump of a module the code only reaches through a test is still a
  real change: run the tests, not only read the diff.

To stop updates for one module add an `ignore` entry to the gomod block
with the reason in a comment, and link the issue.

## How the file was checked

Validated against the SchemaStore dependabot-2.0 JSON schema
(https://www.schemastore.org/dependabot-2.0.json) with a small throwaway
Go program (`santhosh-tekuri/jsonschema/v6`, kept outside this repo, so
no dependency is added). It reports `valid`, and a deliberate typo
(`interval: weekyl`) is rejected. GitHub also reports parse errors of
the file under Insights > Dependency graph > Dependabot once merged.
