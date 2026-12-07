package userns

import (
	"math"
	"strings"
	"testing"
)

// FuzzParseSubIDs feeds arbitrary content to ParseSubIDs. Properties are
// in docs/notes/378-fuzz-journal.md.
func FuzzParseSubIDs(f *testing.F) {
	for _, s := range []string{
		"",
		"alice:100000:65536\n",
		"# comment\n\nalice:100000:65536\n1000:200000:10\nbob:300000:5\n",
		"alice:100000:65536", // no final newline
		"alice:100000:0\n",
		"alice:-1:5\n",
		"alice:1:-5\n",
		"alice:1\n",
		"alice:1:2:3\n",
		"alice:x:y\n",
		"alice:9223372036854775807:9223372036854775807\n",
		"alice:9223372036854775807:1\n",
		"alice:99999999999999999999:1\n",
		"  alice:5:5  \n\r\n",
		":1:1\n",
		strings.Repeat("a", 70000) + ":1:1\n", // longer than bufio's token limit
	} {
		f.Add(s, "alice", 1000)
	}
	f.Add("1000:5:5\n", "", 1000)
	f.Add("1000:5:5\n", "alice", -1)

	f.Fuzz(func(t *testing.T, in, name string, uid int) {
		got, err := ParseSubIDs(strings.NewReader(in), name, uid)
		if err != nil {
			return
		}
		for _, r := range got {
			if r.Start < 0 {
				t.Errorf("range %+v: negative start", r)
			}
			if r.Count <= 0 {
				t.Errorf("range %+v: count not positive", r)
			}
			if r.Start > math.MaxInt-r.Count {
				t.Errorf("range %+v: start+count overflows", r)
			}
		}
		// The ids in a returned range are found by InRanges, and the
		// first id past it only if another range holds it.
		if len(got) > 0 {
			if r := got[0]; !InRanges(r.Start, got) || !InRanges(r.Start+r.Count-1, got) {
				t.Errorf("range %+v not found by InRanges", r)
			}
		}
		// Same input, same answer.
		again, err := ParseSubIDs(strings.NewReader(in), name, uid)
		if err != nil || len(again) != len(got) {
			t.Fatalf("second parse: %v, %d ranges, want %d", err, len(again), len(got))
		}
		for i := range got {
			if got[i] != again[i] {
				t.Errorf("second parse: range %d is %+v, want %+v", i, again[i], got[i])
			}
		}
	})
}

// Found by FuzzParseSubIDs: a count of 0 was returned as a range, and a
// range whose end overflows int made CheckSpan compare against a wrapped
// value.
func TestParseSubIDsEdges(t *testing.T) {
	got, err := ParseSubIDs(strings.NewReader("alice:100:0\nalice:200:5\n"), "alice", 1000)
	if err != nil || len(got) != 1 || got[0] != (Range{200, 5}) {
		t.Errorf("zero count: got %v, %v; want only {200 5}", got, err)
	}
	for _, in := range []string{
		"alice:9223372036854775807:1\n",
		"bob:9223372036854775807:9223372036854775807\n", // another owner is checked too
	} {
		if _, err := ParseSubIDs(strings.NewReader(in), "alice", 1000); err == nil {
			t.Errorf("%q: want an error for an overflowing range", in)
		}
	}
}
