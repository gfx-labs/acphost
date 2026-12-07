# 418: warn when a non-release PR type changes Go code

2026-12-07

#413 was titled `test(host): ...` but changed `writeLoop` to fix a shared
line write race. release-please releases only `feat`, `fix` and `perf`, so
the fix shipped in no release until something else cut one.

`scripts/check-pr-type.sh TITLE [FILE...]` prints a `::warning::`
annotation when the title type is `test`, `ci`, `chore`, `build` or
`refactor` and a changed file is a non-`_test.go` Go file under `pkg/`,
`internal/` or `cmd/`. The files come from the arguments or from stdin.
It always exits 0: a `refactor` or `chore` can touch Go code on purpose,
and the author decides. `scripts/check_pr_type_test.go` covers the cases.

The `pr-type` job in the `ci` workflow runs it on pull requests, with the
title in `PR_TITLE` and the files from `git diff --name-only HEAD^1 HEAD`
(the checkout of a pull request is a merge commit, so `HEAD^1` is the
base). `pr-title.yml` still accepts the same titles.
