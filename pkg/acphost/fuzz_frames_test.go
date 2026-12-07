package acphost

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// frameSeeds are journals as a killed host leaves them: whole lines, a
// torn last line, NUL bytes, a line cut inside a string or a number.
func frameSeeds() [][]byte {
	valid := journalSeeds()[0]
	return append(journalSeeds(),
		valid[:len(valid)-7],
		append(append([]byte(nil), valid...), 0, 0, 0, 0),
		append(append([]byte(nil), valid...), []byte("\x00\x00{\"seq\":7")...),
		[]byte("\x00\n"+string(valid)),
		[]byte(`{"seq":1,"t":1,"from":"agent","msg":{}}`+"\n"+`{"seq":2,"t":2`),
		[]byte(`{"seq":9223372036854775807,"t":1,"from":"agent","msg":{}}`+"\n"),
	)
}

// lineEnds splits the whole lines of data: for each, the line and the
// offset after it. A torn last line is left out, as the scanners do.
func lineEnds(data []byte) (lines [][]byte, ends []int64) {
	var off int64
	for {
		i := bytes.IndexByte(data[off:], '\n')
		if i < 0 {
			return lines, ends
		}
		lines = append(lines, data[off:off+int64(i)+1])
		off += int64(i) + 1
		ends = append(ends, off)
	}
}

// FuzzScanFrames feeds arbitrary bytes to the frame scanner and to
// journalOffset as journal content. docs/notes/408-fuzz-frames-index.md
// lists the properties.
func FuzzScanFrames(f *testing.F) {
	for _, s := range frameSeeds() {
		f.Add(s, int64(0))
		f.Add(s, int64(2))
		f.Add(s, int64(1<<62))
	}
	f.Fuzz(func(t *testing.T, data []byte, seq int64) {
		path := filepath.Join(t.TempDir(), JournalFile)
		require.NoError(t, os.WriteFile(path, data, 0o600))
		size := int64(len(data))

		fh, err := os.Open(path)
		require.NoError(t, err)
		defer func() { _ = fh.Close() }()

		// Offsets are the ends of whole lines: increasing, in the file.
		var prev int64
		var got []Frame
		var gotEnds []int64
		end, err := scanFramesOff(fh, func(fr Frame, end int64) {
			require.Greater(t, end, prev)
			require.LessOrEqual(t, end, size)
			require.Equal(t, byte('\n'), data[end-1])
			prev = end
			got = append(got, fr)
			gotEnds = append(gotEnds, end)
		})
		require.NoError(t, err)
		require.GreaterOrEqual(t, end, prev)
		require.Equal(t, lastLineEnd(data), end)

		// The same frames and offsets from a plain split of the bytes.
		var want []Frame
		var wantEnds []int64
		lines, ends := lineEnds(data)
		for i, line := range lines {
			var fr Frame
			if json.Unmarshal(line, &fr) == nil {
				want = append(want, fr)
				wantEnds = append(wantEnds, ends[i])
			}
		}
		require.Equal(t, want, got)
		require.Equal(t, wantEnds, gotEnds)

		// journalOffset is the end of the last frame with seq <= the
		// asked one, or 0.
		for _, q := range []int64{seq, seq - 1, 1, 2, 3} {
			var wantOff int64
			if q > 0 {
				for i, fr := range want {
					if fr.Seq <= q {
						wantOff = wantEnds[i]
					}
				}
			}
			require.Equal(t, wantOff, journalOffset(path, q), "seq %d", q)
		}
	})
}
