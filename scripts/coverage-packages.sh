#!/usr/bin/env bash
# Print statement coverage per package from a coverage profile (#357),
# lowest first: "<percent> <package>". go tool cover -func has no
# per-package total.
#
# usage: coverage-packages.sh PROFILE
set -euo pipefail

awk '
NR == 1 { next }
{
	file = $1
	sub(/:.*/, "", file)
	sub(/\/[^\/]*$/, "", file)
	stmts[file] += $2
	if ($3 > 0) covered[file] += $2
}
END {
	for (p in stmts) printf "%.1f %s\n", 100 * covered[p] / stmts[p], p
}' "$1" | sort -n
