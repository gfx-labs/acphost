#!/usr/bin/env bash
# Warn when a test, ci, chore, build or refactor PR changes non-test Go
# code under pkg/, internal/ or cmd/ (#418). release-please only releases
# feat, fix and perf; a fix under another type ships in no release (#413).
#
# usage: check-pr-type.sh TITLE [FILE...]
#
# Changed files come from the arguments, or one per line from stdin when
# there are none, so the script runs without GitHub. It prints a
# "::warning::" annotation and always exits 0: the author may mean it.
set -eu

title=${1:-}
[ $# -eq 0 ] || shift

if [ $# -gt 0 ]; then
	files=$(printf '%s\n' "$@")
else
	files=$(cat)
fi

# "type:", "type(scope):" and "type(scope)!:".
type=$(printf '%s\n' "$title" | sed -n 's/^\([a-z]*\)\(([^)]*)\)\{0,1\}!\{0,1\}:.*/\1/p')
case "$type" in
test | ci | chore | build | refactor) ;;
*)
	echo "PR type '$type': not checked"
	exit 0
	;;
esac

code=$(printf '%s\n' "$files" | grep -E '^(pkg|internal|cmd)/.*\.go$' | grep -v '_test\.go$' || true)
if [ -z "$code" ]; then
	echo "PR type '$type': no non-test Go code changed"
	exit 0
fi

list=$(printf '%s\n' "$code" | head -5 | paste -sd, - | sed 's/,/, /g')
n=$(printf '%s\n' "$code" | wc -l)
[ "$n" -le 5 ] || list="$list, and $((n - 5)) more"
echo "::warning title=PR type::The title type is '$type' but the PR changes non-test Go code ($list). If this changes behavior, use 'fix', 'feat' or 'perf' so it is released; 'refactor' is for no behavior change."
exit 0
