#!/usr/bin/env bash
# Compare per-package coverage with a floor (#373) and print a markdown
# list of what is under it. Warn mode exits 0 always; --strict exits 1
# when a package is under its minimum or a floored package is missing
# from the report, so turning this into a gate is a one-flag change.
#
# usage: coverage-floor.sh [--strict] PACKAGES FLOOR
#   PACKAGES  coverage-packages.txt: "<percent> <package>" lines
#   FLOOR     coverage-floor.txt: "<minimum percent> <package>" lines,
#             blank lines and # comments allowed
#
# A package in the report with no floor line is listed but never fails.
set -euo pipefail

strict=0
args=()
for a in "$@"; do
	case "$a" in
	--strict) strict=1 ;;
	*) args+=("$a") ;;
	esac
done
if [ "${#args[@]}" -ne 2 ]; then
	echo "usage: coverage-floor.sh [--strict] PACKAGES FLOOR" >&2
	exit 2
fi
packages=${args[0]}
floor=${args[1]}
for f in "$packages" "$floor"; do
	if [ ! -r "$f" ]; then
		echo "coverage-floor.sh: cannot read $f" >&2
		exit 2
	fi
done

# awk reads the floor first (FNR == NR), then the report. Its exit code
# says whether anything failed; the printed list is the same either way.
rc=0
awk -v strict="$strict" '
FNR == NR {
	sub(/#.*/, "")
	if (NF == 0) next
	if (NF != 2 || $1 !~ /^[0-9]+(\.[0-9]+)?$/) {
		printf "coverage-floor.sh: bad floor line %d: %s\n", FNR, $0 > "/dev/stderr"
		bad = 1
		next
	}
	min[$2] = $1
	order[++no] = $2
	next
}
NF == 2 {
	seen[$2] = 1
	if (!($2 in min)) {
		nofloor[++nn] = $2
	} else if ($1 + 0 < min[$2] + 0) {
		under[++nu] = sprintf("`%s` is %.1f%%, minimum %s%%", $2, $1, min[$2])
	}
}
END {
	for (i = 1; i <= no; i++) if (!(order[i] in seen)) missing[++nm] = order[i]
	if (nu + nm + nn == 0) print "No package is under its minimum."
	for (i = 1; i <= nu; i++) print "- under: " under[i]
	for (i = 1; i <= nm; i++) print "- missing from the report: `" missing[i] "`"
	for (i = 1; i <= nn; i++) print "- no floor line: `" nofloor[i] "`"
	if (bad) exit 2
	if (strict && nu + nm > 0) exit 1
}' "$floor" "$packages" || rc=$?
exit "$rc"
