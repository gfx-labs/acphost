# #342 README release notes for v0.11.0 to v0.21.0

2026-12-04. Item 4 of #335. Docs only: README "Release notes" now has one
entry per release v0.11.0 to v0.21.0 (18 tags), closing the gap recorded in
`docs/notes/309-upgrade-v0.28.md`. The other outcome (a sentence under
"Upgrading") was not needed.

## Sources

- CHANGELOG.md for each release: title, BREAKING lines and issue numbers
  (issue then PR, as in the other entries).
- `git log -1 --format=%cs <tag>` for each tag: all 18 are 2026-11-06,
  matching the CHANGELOG dates.
- `git grep -E '^const Protocol' <tag> -- '*spec.go'` for each tag from
  v0.11.0 to v0.21.0: `Protocol = 1` in all of them, so every entry that
  names it says "stays 1".
- `docs/upgrade-v0.6-v0.22.md`: the four BREAKING releases in the range
  (v0.11.0, v0.12.0, v0.14.0, v0.20.0) are the ones it has sections for;
  their entries link it. v0.14.0's "JSON wire format is unchanged" is the
  CHANGELOG's own wording.
- `docs/notes/157-maybechild.md` and `164-pkg-layout.md` exist and are linked.

## Not checked

- Behavior of each release at run time: entries restate CHANGELOG lines and
  were not re-tested.
- Releases v0.11.x to v0.21.0 are listed under the old module path
  `github.com/elee1766/acphost`; the entries do not repeat it (the Upgrading
  list covers it, v0.24).

The README check (`scripts/check-readme-releases.sh`) is unaffected: it reads
only the newest release.
