#!/usr/bin/env bash
# Fail when README.md is behind CHANGELOG.md (#341): the newest
# "## [x.y.z]" heading in the changelog needs a "vX.Y.Z (" entry in the
# README release notes and must be the end of the range in the
# "`Protocol` is ... (v0.1.0 to vX.Y.Z)" line.
#
# usage: check-readme-releases.sh [CHANGELOG [README]]
#
# release-please cannot edit the README in its release PR, so the check
# is skipped when PR_TITLE starts with "chore(master): release" or
# PR_BRANCH starts with "release-please--". CI runs it on pull requests
# only (docs/notes/341-readme-release-check.md).
set -eu

changelog=${1:-CHANGELOG.md}
readme=${2:-README.md}

case "${PR_TITLE:-}" in
"chore(master): release"*)
	echo "release PR (title): README check skipped"
	exit 0
	;;
esac
case "${PR_BRANCH:-}" in
release-please--*)
	echo "release PR (branch): README check skipped"
	exit 0
	;;
esac

ver=$(sed -n 's/^## \[\([0-9][0-9.]*\)\].*/\1/p' "$changelog" | head -1)
if [ -z "$ver" ]; then
	echo "no '## [x.y.z]' heading in $changelog" >&2
	exit 1
fi

bad=0
if ! grep -q "^v$ver (" "$readme"; then
	echo "$readme: no 'v$ver (' entry in the Release notes section ($changelog is at $ver)" >&2
	bad=1
fi
if ! grep -q '^`Protocol` is .*(v0\.1\.0 to v'"${ver//./\\.}"')' "$readme"; then
	echo "$readme: the '\`Protocol\` is ... (v0.1.0 to v$ver)' line does not name v$ver" >&2
	bad=1
fi
[ "$bad" = 0 ] || exit 1
echo "README release notes cover v$ver"
