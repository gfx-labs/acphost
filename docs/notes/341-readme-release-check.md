# 341: CI checks README release notes against CHANGELOG

2026-12-04

The README fell behind the CHANGELOG after #309, #313, #328 and v0.29.4
to v0.29.5. `scripts/check-readme-releases.sh` now fails when the newest
`## [x.y.z]` heading in CHANGELOG.md has no `vX.Y.Z (` line in README.md,
or when the "`Protocol` is ... (v0.1.0 to vX.Y.Z)" line does not end at
that version. `scripts/check_readme_releases_test.go` runs it on fixture
files (in sync, missing entry, wrong Protocol line, release PR skipped).

The `readme-releases` job in the `ci` workflow runs it on pull requests
only, with the PR title and head branch in `PR_TITLE` and `PR_BRANCH`.

## The rule for the release PR

release-please builds the release PR from the changelog and cannot edit
the README in the same commit, so the check is skipped for it (title
starts `chore(master): release`, or branch starts `release-please--`).

The check does not run on pushes to master. After a release-please merge
master is, by design, one release ahead of the README. The first
non-release PR after a release must carry the README entry for that
release and move the `Protocol` line; until then every other PR is red
in `readme-releases`. That is intended: the PR author sees the failure
and the message names the missing version.

Side effects to know about:

- An open PR goes red when it is next re-run or updated after a release
  merges, since pull request CI uses the merge with master. Rebase and
  add the entry.
- A `docs:` commit makes a release (note 261). The PR that adds a
  release's README entry should therefore use a type that does not
  release (`ci`, `chore`, `test`), or it creates the next release and the
  entry for that one is missing again, as happened with v0.29.4 to
  v0.29.6. If the README entry is the only change, `chore:` is fine.
- The loop happened once: #351 added the v0.29.8 entry with a `docs:`
  title, which released v0.29.9 and needed another entry (#350, #351,
  #353). Use `chore:`.
- Run it locally with `scripts/check-readme-releases.sh`.
