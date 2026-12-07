#!/usr/bin/env bash
# Open or update one GitHub issue per failing fuzz target (#427).
#
# usage: report-fuzz-failures.sh LOGDIR
#
# LOGDIR is the fuzz-failures artifact of .github/workflows/fuzz.yml: one
# log per failing target, named <package with / as _>-<Target>.log, and
# <package>-build.log for a package whose `go test -list` failed. A "_" in
# a package path would read back as "/"; this module has none, and the
# title only has to be the same every week for the dedupe to work.
#
# The issue is titled "fuzz: <package> <target>" ("fuzz: <package> build"
# for a build failure). An open issue with exactly that title gets a
# comment; otherwise one is created, labeled bug when that label exists.
# No logs, no gh calls.
#
# Environment:
#   GH       the gh command (default gh); a test points it at a fake
#   RUN_URL  link to the run; default built from GITHUB_SERVER_URL,
#            GITHUB_REPOSITORY and GITHUB_RUN_ID
#   gh itself reads GH_TOKEN and GH_REPO
set -euo pipefail

dir=${1:?usage: report-fuzz-failures.sh LOGDIR}
gh=${GH:-gh}
url=${RUN_URL:-${GITHUB_SERVER_URL:-https://github.com}/${GITHUB_REPOSITORY:-}/actions/runs/${GITHUB_RUN_ID:-}}

shopt -s nullglob
logs=("$dir"/*.log)
if [ "${#logs[@]}" -eq 0 ]; then
	echo "no fuzz failure logs in $dir"
	exit 0
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# One list of open issues, "<number><TAB><title>", and the label list.
open=$("$gh" issue list --state open --limit 200 --search 'fuzz: in:title' --json number,title --jq '.[] | "\(.number)\t\(.title)"')
labels=$("$gh" label list --limit 200 --json name --jq '.[].name')
label_args=()
if printf '%s\n' "$labels" | grep -Fxq bug; then
	label_args=(--label bug)
fi

report() {
	local log=$1 name target pkg title input num t found=
	name=$(basename "$log" .log)
	target=${name##*-}
	pkg=${name%-*}
	pkg=${pkg//_//}
	title="fuzz: $pkg $target"
	input=$(sed -n 's/^ *Failing input written to //p' "$log" | head -1)
	input=${input:-none written}

	while IFS=$'\t' read -r num t; do
		if [ "$t" = "$title" ]; then
			found=$num
			break
		fi
	done <<<"$open"

	if [ -n "$found" ]; then
		{
			echo "Failed again in $url"
			echo
			echo "Failing input: \`$input\` (in the \`fuzz-failures\` artifact of the run)"
		} >"$work/body.md"
		"$gh" issue comment "$found" --body-file "$work/body.md" || return 1
		echo "commented on #$found: $title"
		return 0
	fi

	{
		echo "The scheduled fuzz run failed for \`$pkg\` $target."
		echo
		echo "Run: $url"
		echo "Failing input: \`$input\` (in the \`fuzz-failures\` artifact of the run)"
		echo
		echo "Last 30 lines of the log:"
		echo
		echo '````'
		grep -v '^fuzz: elapsed' "$log" | tail -n 30
		echo '````'
		echo
		echo "Reproduce: download the \`fuzz-failures\` artifact, copy the input file"
		echo "into \`<pkg>/testdata/fuzz/<Target>/\` as it is, and run"
		echo "\`go test <pkg> -run '<Target>/<file>'\`. Close this issue with the fix:"
		echo "commit the input in the same PR, so plain \`go test\` runs it as a seed"
		echo "(docs/notes/409-fuzz-schedule.md, docs/notes/427-fuzz-failure-issues.md)."
		echo "A \`build\` target means \`go test -list\` failed to build the package."
	} >"$work/body.md"
	"$gh" issue create --title "$title" --body-file "$work/body.md" "${label_args[@]}" || return 1
	echo "opened: $title"
}

rc=0
for log in "${logs[@]}"; do
	report "$log" || rc=1
done
exit "$rc"
