package acphost

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// journalSeeds are plain journals: valid frames, a truncated last line,
// an empty file, a huge line, a blank line and junk lines.
func journalSeeds() [][]byte {
	var valid strings.Builder
	for i := 1; i <= 5; i++ {
		fmt.Fprintf(&valid, `{"seq":%d,"t":%d,"from":"agent","msg":{"method":"session/update"}}`+"\n", i, 1000+i)
	}
	huge := `{"seq":1,"t":1,"from":"agent","msg":"` + strings.Repeat("x", (1<<20)+10) + `"}` + "\n"
	return [][]byte{
		[]byte(valid.String()),
		[]byte(valid.String() + `{"seq":6,"t":1006,"from":"ag`),
		nil,
		[]byte(huge),
		[]byte("\n\n" + valid.String()),
		[]byte("not json\n{\"seq\":\"x\"}\n[]\nnull\n" + valid.String()),
		[]byte(`{"seq":3,"t":1,"from":"agent","msg":{}}` + "\n" + `{"seq":2,"t":1,"from":"agent","msg":{}}` + "\n"),
	}
}

// lastLineEnd is the offset after the last newline in b: where a scan of
// whole lines must stop.
func lastLineEnd(b []byte) int64 { return int64(bytes.LastIndexByte(b, '\n') + 1) }

// FuzzReadJournal feeds arbitrary bytes to the journal readers as a plain
// journal (zst false), as a .zst (zst true) and with an arbitrary
// journal.idx. docs/notes/378-fuzz-journal.md lists the properties.
func FuzzReadJournal(f *testing.F) {
	for _, s := range journalSeeds() {
		f.Add(s, []byte(nil), int64(0), int64(0), false)
		f.Add(s, []byte(nil), int64(2), int64(3), false)
		f.Add(s, []byte(nil), int64(-2), int64(-1), false)
	}
	// Extremes: -since overflows int64 at the minimum.
	f.Add(journalSeeds()[0], []byte(nil), int64(math.MinInt64), int64(math.MaxInt64), false)
	f.Add(journalSeeds()[0], []byte(nil), int64(math.MaxInt64), int64(math.MinInt64), false)
	// An index that points into the middle of the journal.
	f.Add(journalSeeds()[0], appendIdx(appendIdx(nil, idxRec{1, 0}), idxRec{3, 150}), int64(3), int64(0), false)
	// A compressed journal, and its bytes cut short.
	dir := f.TempDir()
	require.NoError(f, os.WriteFile(filepath.Join(dir, JournalFile), journalSeeds()[0], 0o600))
	require.NoError(f, CompressJournal(dir, 3))
	zb, err := os.ReadFile(filepath.Join(dir, CompressedJournalFile))
	require.NoError(f, err)
	f.Add(zb, []byte(nil), int64(0), int64(0), true)
	f.Add(zb, []byte(nil), int64(-1), int64(0), true)
	f.Add(zb[:len(zb)/2], []byte(nil), int64(0), int64(0), true)

	f.Fuzz(func(t *testing.T, data, idx []byte, since, off int64, zst bool) {
		dir := t.TempDir()
		path := filepath.Join(dir, JournalFile)
		file := path
		if zst {
			file += ".zst"
		}
		require.NoError(t, os.WriteFile(file, data, 0o600))
		if idx != nil {
			require.NoError(t, os.WriteFile(filepath.Join(dir, IndexFile), idx, 0o600))
		}

		// Two reads of the same bytes agree. The first may write
		// journal.idx, so the second reads through it.
		fr1, off1, err1 := ReadJournal(path, since)
		fr2, off2, err2 := ReadJournal(path, since)
		require.Equal(t, fr1, fr2)
		require.Equal(t, off1, off2)
		require.Equal(t, err1 == nil, err2 == nil)

		rf1, roff1, rerr1 := ReadFrom(path, off)
		rf2, roff2, rerr2 := ReadFrom(path, off)
		require.Equal(t, rf1, rf2)
		require.Equal(t, roff1, roff2)
		require.Equal(t, rerr1 == nil, rerr2 == nil)

		if zst {
			return // sizes of the uncompressed journal are not known here
		}
		size := int64(len(data))
		if err1 == nil {
			require.GreaterOrEqual(t, off1, int64(0))
			require.LessOrEqual(t, off1, size)
		}
		if rerr1 == nil && off >= 0 && off <= size {
			require.GreaterOrEqual(t, roff1, off)
			require.LessOrEqual(t, roff1, size)
		}

		// ReadFrom(0) and the line scanners stop at the last newline.
		whole, woff, werr := ReadFrom(path, 0)
		require.NoError(t, werr)
		require.Equal(t, lastLineEnd(data), woff)

		var lines int
		end, err := scanLines(bytes.NewReader(data), 0, func(line []byte, start int64) {
			lines++
			require.GreaterOrEqual(t, start, int64(0))
			require.LessOrEqual(t, start+int64(len(line)), size)
			require.Equal(t, byte('\n'), line[len(line)-1])
		})
		require.NoError(t, err)
		require.Equal(t, lastLineEnd(data), end)
		require.Equal(t, bytes.Count(data, []byte("\n")), lines)

		fh, err := os.Open(path)
		require.NoError(t, err)
		defer func() { _ = fh.Close() }()
		var frames []Frame
		fend, err := scanFramesOff(fh, func(fr Frame, end int64) {
			require.Greater(t, end, int64(0))
			require.LessOrEqual(t, end, size)
			frames = append(frames, fr)
		})
		require.NoError(t, err)
		require.Equal(t, lastLineEnd(data), fend)
		require.Len(t, frames, len(whole))
	})
}
