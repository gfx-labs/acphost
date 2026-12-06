package acphost

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/gfx-labs/acphost/pkg/cgroup"
	"github.com/gfx-labs/acphost/pkg/sandbox"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTruncate(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   []byte
		want string
	}{
		{"nil", nil, ""},
		{"empty", []byte{}, ""},
		{"short", []byte("hi"), "hi"},
		{"199 bytes", bytes.Repeat([]byte("a"), 199), strings.Repeat("a", 199)},
		{"exactly 200", bytes.Repeat([]byte("a"), 200), strings.Repeat("a", 200)},
		{"201 bytes", bytes.Repeat([]byte("a"), 201), strings.Repeat("a", 200) + "..."},
		{"long", bytes.Repeat([]byte("ab"), 5000), strings.Repeat("ab", 100) + "..."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, truncate(tc.in))
		})
	}
}

func TestClipHead(t *testing.T) {
	for _, tc := range []struct {
		name string
		s    string
		n    int
		want string
	}{
		{"empty", "", 5, ""},
		{"fits", "abcdef", 6, "abcdef"},
		{"fits with room", "abc", 10, "abc"},
		{"one over keeps the end", "abcdefg", 6, "...efg"},
		{"just over the marker", "abcdefg", 4, "...g"},
		// At or under the marker's length there is no room for it: the
		// last n bytes as they are.
		{"n is the marker length", "abcdefg", 3, "efg"},
		{"n below the marker length", "abcdefg", 2, "fg"},
		{"n is one", "abcdefg", 1, "g"},
		{"n is zero", "abcdefg", 0, ""},
		// "é" is C3 A9: a cut between them leaves a stray byte that is
		// dropped, not kept as invalid UTF-8.
		{"cut inside a rune", "xxxé", 4, "..."},
		{"rune kept whole", "xxxxé", 5, "...é"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := clipHead(tc.s, tc.n)
			assert.Equal(t, tc.want, got)
		})
	}
	for n := 4; n < 12; n++ {
		got := clipHead("héllo wörld ünïcode", n)
		assert.True(t, utf8.ValidString(got), "n=%d %q", n, got)
		assert.LessOrEqual(t, len(got), n, "n=%d %q", n, got)
	}
}

func TestRawFrame(t *testing.T) {
	fr := Frame{Seq: 7, T: 1234, From: "agent", Msg: json.RawMessage(`{"jsonrpc":"2.0","id":1}`)}
	b := RawFrame(fr)
	assert.Equal(t, `{"seq":7,"t":1234,"from":"agent","msg":{"jsonrpc":"2.0","id":1}}`+"\n", string(b))

	var back Frame
	require.NoError(t, json.Unmarshal(b, &back))
	assert.Equal(t, fr.Seq, back.Seq)
	assert.JSONEq(t, string(fr.Msg), string(back.Msg))

	// A zero frame is still one line.
	z := RawFrame(Frame{})
	assert.Equal(t, `{"seq":0,"t":0,"from":"","msg":null}`+"\n", string(z))
	assert.Equal(t, 1, bytes.Count(z, []byte("\n")))
}

func TestScanFramesOff(t *testing.T) {
	line := func(seq int64) string {
		return string(RawFrame(Frame{Seq: seq, From: "agent", Msg: json.RawMessage(`{}`)}))
	}
	scan := func(t *testing.T, content string) (seqs, ends []int64, off int64, err error) {
		t.Helper()
		p := filepath.Join(t.TempDir(), "j")
		require.NoError(t, os.WriteFile(p, []byte(content), 0o600))
		f, e := os.Open(p)
		require.NoError(t, e)
		defer func() { _ = f.Close() }()
		off, err = scanFramesOff(f, func(fr Frame, end int64) {
			seqs, ends = append(seqs, fr.Seq), append(ends, end)
		})
		return seqs, ends, off, err
	}

	t.Run("empty", func(t *testing.T) {
		seqs, _, off, err := scan(t, "")
		require.NoError(t, err)
		assert.Empty(t, seqs)
		assert.Zero(t, off)
	})
	t.Run("frames and their end offsets", func(t *testing.T) {
		a, b := line(1), line(2)
		seqs, ends, off, err := scan(t, a+b)
		require.NoError(t, err)
		assert.Equal(t, []int64{1, 2}, seqs)
		assert.Equal(t, []int64{int64(len(a)), int64(len(a) + len(b))}, ends)
		assert.Equal(t, int64(len(a)+len(b)), off)
	})
	t.Run("truncated last frame is not read", func(t *testing.T) {
		a := line(1)
		seqs, _, off, err := scan(t, a+line(2)[:10])
		require.NoError(t, err)
		assert.Equal(t, []int64{1}, seqs)
		assert.Equal(t, int64(len(a)), off, "offset stops before the partial line")
	})
	t.Run("only a partial frame", func(t *testing.T) {
		seqs, _, off, err := scan(t, `{"seq":1`)
		require.NoError(t, err)
		assert.Empty(t, seqs)
		assert.Zero(t, off)
	})
	t.Run("bad line is skipped but counted in the offset", func(t *testing.T) {
		a, bad, c := line(1), "not json\n", line(3)
		seqs, ends, off, err := scan(t, a+bad+c)
		require.NoError(t, err)
		assert.Equal(t, []int64{1, 3}, seqs)
		assert.Equal(t, int64(len(a)+len(bad)+len(c)), ends[1])
		assert.Equal(t, ends[1], off)
	})
	t.Run("blank line", func(t *testing.T) {
		a := line(1)
		seqs, _, off, err := scan(t, a+"\n")
		require.NoError(t, err)
		assert.Equal(t, []int64{1}, seqs)
		assert.Equal(t, int64(len(a)+1), off)
	})
	t.Run("read error", func(t *testing.T) {
		f, err := os.Open(t.TempDir())
		require.NoError(t, err)
		defer func() { _ = f.Close() }()
		// Reading a directory fails with something other than io.EOF.
		off, err := scanFramesOff(f, func(Frame, int64) { t.Fatal("no frame in a directory") })
		assert.Error(t, err)
		assert.Zero(t, off)
	})
}

func TestPreflightNoIsolationSpec(t *testing.T) {
	rep, err := Preflight(Spec{Command: "agent"})
	require.NoError(t, err)
	assert.Empty(t, rep.Checks)
	assert.True(t, rep.OK())
	assert.Empty(t, rep.String())
}

// Preflight reads the real host for the roots, so these specs hold only
// what fails or passes the same way anywhere.
func TestPreflightPublic(t *testing.T) {
	t.Run("sandbox with a binary that exists", func(t *testing.T) {
		bwrap := filepath.Join(t.TempDir(), "bwrap")
		require.NoError(t, os.WriteFile(bwrap, []byte("#!/bin/sh\n"), 0o700))
		rep, err := Preflight(Spec{Sandbox: &sandbox.Sandbox{Bwrap: bwrap}})
		require.NoError(t, err)
		assert.True(t, rep.OK(), rep.String())
		assert.Equal(t, "ok   sandbox.bwrap", rep.String())
	})
	t.Run("sandbox with a binary that is missing", func(t *testing.T) {
		bwrap := filepath.Join(t.TempDir(), "no-bwrap")
		rep, err := Preflight(Spec{Sandbox: &sandbox.Sandbox{Bwrap: bwrap}})
		require.NoError(t, err, "a failed check is in the report, not an error")
		assert.False(t, rep.OK())
		require.Len(t, rep.Checks, 1)
		assert.Equal(t, "sandbox.bwrap", rep.Checks[0].Name)
		assert.Contains(t, rep.Checks[0].Reason, bwrap)
		assert.Contains(t, rep.String(), "FAIL sandbox.bwrap:")
	})
	t.Run("cgroup parent outside the cgroup root", func(t *testing.T) {
		rep, err := Preflight(Spec{Cgroup: &cgroup.Cgroup{Parent: "/nonexistent/acphost"}})
		require.NoError(t, err)
		assert.False(t, rep.OK())
		require.Len(t, rep.Checks, 1, "later cgroup checks need the parent")
		assert.Equal(t, "cgroup.parent", rep.Checks[0].Name)
	})
	t.Run("same as PreflightIsolation", func(t *testing.T) {
		s := Spec{Cgroup: &cgroup.Cgroup{Parent: "relative"}}
		a, err := Preflight(s)
		require.NoError(t, err)
		b, err := PreflightIsolation(Isolated{Cgroup: s.Cgroup})
		require.NoError(t, err)
		assert.Equal(t, a, b)
	})
}
