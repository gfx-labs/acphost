#!/usr/bin/env bash
# Merge go test -coverprofile files into one (#357).
#
# usage: merge-coverage.sh OUT IN...
#
# Each CI test step runs a different subset of tests with
# -coverpkg=./..., so the same block appears in several profiles. The
# counts are summed, so a block is covered when any step ran it. The
# profiles must share one mode (-race gives "atomic"). Input files that
# do not exist are skipped: a step that did not run has no profile.
set -euo pipefail

out=$1
shift

files=()
for f in "$@"; do
	[ -f "$f" ] && files+=("$f")
done
if [ "${#files[@]}" = 0 ]; then
	echo "no coverage profiles to merge" >&2
	exit 1
fi

awk '
FNR == 1 {
	if (mode == "") mode = $0
	else if ($0 != mode) { print FILENAME ": " $0 " differs from " mode > "/dev/stderr"; bad = 1 }
	next
}
{
	# block line: "file:from,to numstmt count"
	key = $1 " " $2
	count[key] += $3
}
END {
	if (bad) exit 1
	print mode
	for (k in count) print k " " count[k]
}' "${files[@]}" | { read -r mode; echo "$mode"; sort; } >"$out"
