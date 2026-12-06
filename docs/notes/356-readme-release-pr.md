# 356: the release workflow opens the README release-notes PR

2026-12-04

Each release needed a hand-filed docs issue and `pr-work` run to catch the
README up (#309, #313, #328, #340, #342, #350, #353). The check from #341
only reports the drift. `scripts/readmerelease` now writes the fix.

## What it does

`go run ./scripts/readmerelease [CHANGELOG [README]]` reads the newest
`## [x.y.z] (date)` section of `CHANGELOG.md` and, in the README:

- adds a `vX.Y.Z (date): ...` entry at the top of "Release notes", with
  one bullet per changelog item (`Docs:` for the Documentation section,
  `scope:` for a scoped fix, issue and PR numbers in brackets). A release
  with only Documentation items starts with "docs only.". The entry says
  "`Protocol` stays N", with N read from the `Protocol` line;
- moves the end of the range in "`Protocol` is N in every release to date
  (v0.1.0 to vX.Y.Z)" to the new version.

A second run changes nothing. An entry already in the README (written by
hand) is kept as it is; only the `Protocol` line is moved if it is behind.
`scripts/readmerelease/main_test.go` covers this on fixture files and runs
`scripts/check-readme-releases.sh` on the output.

## In the release workflow

When release-please reports `release_created`, `release.yml` runs the
generator on the tagged commit. If `README.md` changed it pushes branch
`readme-release-vX.Y.Z` and opens a PR with the App token (a PR opened
with `GITHUB_TOKEN` gets no CI runs). No change, no PR; a rerun reuses the
open PR. The branch is force-pushed, so a rerun does not fail on it.

The PR title is `chore: add vX.Y.Z to README release notes`, not `docs:`
as the issue asked: a `docs:` commit makes a release (note 261), and that
looped once (note 341, #351). Merge it as soon as CI is green: until it
merges, every other pull request is red in `readme-releases`.

## By hand

Run `go run ./scripts/readmerelease` on master after a release, review
`git diff README.md`, and commit with a `chore:` title.

## What stays manual

- A `Protocol` bump. The generator only handles the "`Protocol` is N in
  every release to date" line and fails (so the workflow step fails
  visibly) when that line has been reworded. Edit the line and the entry
  by hand.
- The wording of a breaking change. Items under a BREAKING CHANGES heading
  get a `Breaking:` bullet taken from the commit text; add the upgrade
  detail and a link to the upgrade note yourself.
- Prose. The bullets repeat the commit subjects. Rewrite them in the
  PR if a release needs a better summary, and add the `Details in
  docs/notes/...` link when there is a note.
