package acphost

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// bigJournal has n frames, enough for several index records.
func bigJournal(n int) []byte {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, `{"seq":%d,"t":%d,"from":"agent","msg":{"method":"session/update"}}`+"\n", i, 1000+i)
	}
	return []byte(b.String())
}

// realIndex is the index a host writes for data: the first frame and
// every IndexEvery-th after it.
func realIndex(data []byte) []byte {
	var idx []byte
	lines, ends := lineEnds(data)
	var last int64
	var start int64
	for i, line := range lines {
		var fr Frame
		if json.Unmarshal(line, &fr) == nil && fr.Seq > 0 && (last == 0 || fr.Seq-last >= IndexEvery) {
			idx = appendIdx(idx, idxRec{fr.Seq, start})
			last = fr.Seq
		}
		start = ends[i]
	}
	return idx
}

// journalOracle reads data the slow way: every whole line, no index.
// valid is true if each line is a frame and the seqs increase, which is
// what a host writes; then a reader must return exactly the oracle's
// frames whatever the index holds.
func journalOracle(data []byte) (frames []Frame, valid bool, tailSeq, tailT int64) {
	valid = true
	lines, _ := lineEnds(data)
	var prev int64
	for _, line := range lines {
		var fr Frame
		if json.Unmarshal(line, &fr) != nil {
			valid = false
		} else {
			frames = append(frames, fr)
			if fr.Seq <= prev {
				valid = false
			}
			prev = max(prev, fr.Seq)
		}
		var e struct {
			Seq int64 `json:"seq"`
			T   int64 `json:"t"`
		}
		if json.Unmarshal(line, &e) == nil && e.Seq > 0 {
			tailSeq, tailT = e.Seq, e.T
		}
	}
	return frames, valid, tailSeq, tailT
}

// wantRead is what ReadJournal(since) returns on a journal with these
// frames.
func wantRead(frames []Frame, since int64) []Frame {
	var out []Frame
	for _, fr := range frames {
		if since < 0 || fr.Seq > since {
			out = append(out, fr)
		}
	}
	if since < 0 && int64(len(out)) > -since {
		out = out[int64(len(out))+since:]
	}
	return out
}

// FuzzJournalIndex feeds an arbitrary journal.idx, a cut journal and a cut
// .zst to the tail and seek code. docs/notes/408-fuzz-frames-index.md
// lists the properties.
func FuzzJournalIndex(f *testing.F) {
	big := bigJournal(600)
	sample, err := os.ReadFile("testdata/journal.ndjson")
	require.NoError(f, err)
	realIdx, err := os.ReadFile("testdata/journal.idx")
	require.NoError(f, err)
	for _, s := range [][]byte{sample, journalSeeds()[0], big} {
		for _, cut := range []int{-1, 0, len(s) / 2, len(s) - 1} {
			f.Add(s, realIndex(s), cut, int64(3), false)
			f.Add(s, []byte(nil), cut, int64(-3), false)
			f.Add(s, []byte(nil), cut, int64(0), true)
			f.Add(s, []byte(nil), cut, int64(300), true)
		}
	}
	f.Add(sample, realIdx, -1, int64(2), false)
	f.Add(big, realIndex(big)[:20], -1, int64(300), false)        // a torn record
	f.Add(big, realIndex(big)[16:], -1, int64(300), false)        // no record for seq 1
	f.Add(big, appendIdx(nil, idxRec{1, 7}), -1, int64(1), false) // an offset inside a line
	f.Add(big, appendIdx(nil, idxRec{9, 0}), -1, int64(-5), false)
	f.Add(big, bytes.Repeat([]byte{0xff}, 48), -1, int64(1), false)
	f.Add(big, make([]byte, 64), -1, int64(1), false)
	for _, s := range frameSeeds() {
		f.Add(s, []byte(nil), -1, int64(1), false)
		f.Add(s, []byte(nil), -1, int64(1), true)
	}

	f.Fuzz(func(t *testing.T, data, idx []byte, cut int, since int64, zst bool) {
		dir := t.TempDir()
		jpath := filepath.Join(dir, JournalFile)
		require.NoError(t, os.WriteFile(jpath, data, 0o600))
		oracleData := data
		whole := true // every byte of the journal is there
		if zst {
			// Small blocks, so even a short journal has several.
			setMaxBlock(t, 200)
			if CompressJournal(dir, 1) != nil {
				t.Skip()
			}
			if cut >= 0 && cut < fileSize(t, jpath+".zst") {
				require.NoError(t, os.Truncate(jpath+".zst", int64(cut)))
				whole = false
			}
		} else if cut >= 0 && cut < len(data) {
			oracleData = data[:cut]
			require.NoError(t, os.Truncate(jpath, int64(cut)))
		}
		if idx != nil {
			// After the compress, which writes its own index.
			require.NoError(t, os.WriteFile(filepath.Join(dir, IndexFile), idx, 0o600))
		}
		frames, valid, tailSeq, tailT := journalOracle(oracleData)

		// A tail is a frame the journal has, the last one when the
		// bytes are all there.
		seq, tm := journalTail(jpath)
		if seq == 0 {
			require.True(t, tm.IsZero())
		} else {
			require.Equal(t, time.UnixMilli(tm.UnixMilli()), tm)
		}
		if whole {
			require.Equal(t, tailSeq, seq)
			if seq > 0 {
				require.Equal(t, tailT, tm.UnixMilli())
			}
		} else if seq > 0 {
			var found bool
			for _, fr := range frames {
				found = found || (fr.Seq == seq && fr.T == tm.UnixMilli())
			}
			require.True(t, found, "tail %d not in the journal", seq)
		}

		got, off, err := ReadJournal(jpath, since)
		if err != nil {
			return
		}
		require.GreaterOrEqual(t, off, int64(0))
		if !zst {
			require.LessOrEqual(t, off, int64(len(oracleData)))
		}
		if valid && (whole || zst) {
			want := wantRead(frames, since)
			if whole {
				require.Equal(t, want, got, "since %d", since)
			} else {
				// A cut .zst: a clean end at a block boundary is a
				// prefix of the journal, anything else an error.
				require.LessOrEqual(t, len(got), len(want))
				for _, fr := range got {
					require.Contains(t, frames, fr)
				}
			}
		}
	})
}

func fileSize(t *testing.T, path string) int {
	st, err := os.Stat(path)
	require.NoError(t, err)
	return int(st.Size())
}
