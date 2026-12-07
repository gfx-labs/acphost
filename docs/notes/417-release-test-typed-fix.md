# 417: releasing a fix that merged with a `test:` title

2026-12-07

#413 (`test(host): ...`) fixed a data race in `writeLoop` but its type is
`test`, which `release-please-config.json` does not list, so release-please
skipped it and `git log v0.29.10..HEAD` showed a fix in no release.

## Route used: commit override in the merged PR body

release-please reads a `BEGIN_COMMIT_OVERRIDE` block from the body of the
PR a commit was merged through, and uses it in place of the squash commit
message. It works after the merge, so no history is rewritten:

1. Append to the merged PR body (`gh pr edit <n> --body-file <file>`; write
   the file first, never pipe into `--body-file -`):

       BEGIN_COMMIT_OVERRIDE
       fix(host): <summary> (#<issue>)
       END_COMMIT_OVERRIDE

   One line per commit. Several lines make several changelog entries.
2. Re-run the `release` workflow of the newest master push
   (`gh run rerun <run id>`); an older run reads the same master head but
   the newest is the one that matches it.
3. Check the release PR: its CHANGELOG diff has the entry, with the
   original merge commit linked.

Done for #413: the rerun opened release PR #422 (0.29.11) with
"Bug fixes: **host:** copy a shared journal line before appending a newline
in writeLoop (#407)".

## Fallback (not needed)

If the override were not read, open a small `fix(host):` PR that touches
the fixed line (a regression test or a why-comment) so the squash commit has
a releasable type.

## Prevention

Use `fix(...)` as the PR title type when the change fixes behaviour, even if
most of the diff is tests. See #416 for the check that warns on this.
