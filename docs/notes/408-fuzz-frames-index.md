# 408: fuzz frame scanning and the journal index

2026-12-07

Two Go fuzz targets for the code that reads files a killed host leaves
torn. Plain `go test` runs their seeds and `testdata/fuzz/<Name>/`. No new
dependency, no wire or API change; `Protocol` stays 1.

(The issue calls the input the `queue` file. `scanFramesOff` and
`journalOffset` live in `queue.go` but read the journal, so the target
feeds journal bytes.)

## FuzzScanFrames (pkg/acphost/fuzz_frames_test.go)

Run: `go test ./pkg/acphost -run '^$' -fuzz=FuzzScanFrames -fuzztime=30s`

Input: file bytes and a seq. Properties:

- No panic. Frame end offsets are after a newline, increase, and stay
  within the file; the scan stops after the last newline (a torn last
  line is left).
- The frames and offsets equal a plain split on `\n` plus
  `json.Unmarshal`.
- `journalOffset(seq)` is the end of the last frame with seq <= the
  asked one, 0 for seq <= 0 or none.

## FuzzJournalIndex (pkg/acphost/fuzz_journalindex_test.go)

Run: `go test ./pkg/acphost -run '^$' -fuzz=FuzzJournalIndex -fuzztime=30s`

Input: journal bytes, journal.idx bytes, a cut length, `since`, and
whether the bytes are a plain journal or go through `CompressJournal`
(small blocks) first. The cut truncates the plain file or the `.zst`.
Properties, against a full scan of the same bytes:

- No panic or hang in `journalTail`, `ReadJournal`, the index reader and
  the seek table reader.
- Uncut journal: `journalTail` is the last line with a seq, plain or
  compressed, whatever journal.idx holds.
- Uncut journal with strictly increasing seqs (what a host writes):
  `ReadJournal(since)` returns exactly the frames of the full scan
  (`since` > 0, < 0 and 0), whatever journal.idx holds.
- Cut `.zst`: an error, or only frames the journal has; a tail is a frame
  the journal has.

Seeds: the real `testdata/journal.ndjson` and `journal.idx`, torn and cut
forms of them, a 600 frame journal with its real index (several records),
torn and shifted indexes, NUL bytes.

## Found

A journal.idx whose last record points into the middle of a line, or at
a frame of another seq, was trusted. `ReadJournal(since)` started its
scan there and dropped frames before it. `ensureIndex` set the last seq
from the scan, so a host restarting on such an index could reuse seqs.

Fix: a scan from a record must begin at a frame with that record's seq.
`ReadJournal` otherwise reads from the start; `ensureIndex` otherwise
discards the records and rebuilds the index. A good index costs nothing
extra. The input is `testdata/fuzz/FuzzJournalIndex/idx-offset-mid-line`
and `TestIndexOffsetMidLine`.

`ensureIndex` checks only the last record and `ReadJournal` only the one
it starts from, so a bad record in between costs nothing unless it is
used, and then it is checked.
