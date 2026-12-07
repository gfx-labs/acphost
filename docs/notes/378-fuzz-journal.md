# 378: fuzz the journal readers and ParseSubIDs

2026-12-07

Two Go fuzz targets. Plain `go test` runs their seeds and the files
under `testdata/fuzz/<Name>/`, so a regression shows in CI without
fuzzing. They add no dependency.

## FuzzReadJournal (pkg/acphost/fuzz_journal_test.go)

Run: `go test ./pkg/acphost -run '^$' -fuzz=FuzzReadJournal -fuzztime=30s`

Input: journal bytes, an optional journal.idx, `since`, a `ReadFrom`
offset, and whether the bytes are the plain journal or a `.zst`.
Properties:

- No panic in `ReadJournal`, `ReadFrom`, `scanLines`, `scanFramesOff`,
  the index reader and the seek table reader.
- Two reads of the same bytes return the same frames, offset and error
  state. The first `ReadJournal` may write journal.idx, so the second
  read goes through the index.
- Plain journal: the returned offset is within the file size, and a
  `ReadFrom` offset in the file never moves back or past the end.
- `ReadFrom(0)`, `scanLines` and `scanFramesOff` stop after the last
  newline (a half-written line is left), every line start and end is in
  the file, and they find the same number of frames.
- The `.zst` case checks no panic and the repeat property only: the
  uncompressed size is not known without decompressing.

Seeds: valid frames, a truncated last line, an empty file, a line over
the 1 MiB read buffer, blank and junk lines, out of order seqs, a bad
index, a real compressed journal and a cut one.

Found: `ReadJournal(path, math.MinInt64)` panicked, because `-since`
overflows. It now clamps `since`. The input is
`testdata/fuzz/FuzzReadJournal/min-since`. No journal or wire format
change.

## FuzzParseSubIDs (pkg/userns/fuzz_test.go)

Run: `go test ./pkg/userns -run '^$' -fuzz=FuzzParseSubIDs -fuzztime=30s`

Input: file content, owner name, uid. Properties when it returns no
error:

- No panic, also for a line longer than the scanner limit (an error).
- Every range has `Start >= 0`, `Count > 0` and `Start+Count` does not
  overflow int.
- The first and last id of a range are found by `InRanges`.
- Same input, same ranges.

Found: a count of 0 was returned as a range, and `alice:MaxInt:1` gave a
range whose end wraps in `CheckSpan` and `blockStarts`. `ParseSubIDs`
now drops zero-count ranges (they hold no id) and reports a range whose
end does not fit an int as a bad line. `TestParseSubIDsEdges` covers both.
Real subuid files hold 32-bit ids, so this changes no real file.

Not fixed here: `blockStarts` allocates a slice of `Count/size` entries,
so a root-owned file with a huge count and a small block size uses a lot
of memory. Filed as #382.
