package acphost

import (
	"bytes"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// readOnlyDir is a directory the test cannot create files in. A
// read-only directory does not stop root, so it skips then.
func readOnlyDir(t *testing.T) string {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root writes into a read-only dir")
	}
	dir := t.TempDir()
	require.NoError(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	return dir
}

// underFile is a dir path whose parent is a regular file.
func underFile(t *testing.T) string {
	t.Helper()
	f := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(f, nil, 0o600))
	return filepath.Join(f, "sub")
}

func TestWriteSpecFailures(t *testing.T) {
	s := Spec{Protocol: Protocol, Session: "s", Command: "/bin/true"}

	t.Run("parent is a file", func(t *testing.T) {
		assert.ErrorIs(t, WriteSpec(underFile(t), s), syscall.ENOTDIR)
	})
	t.Run("missing dir", func(t *testing.T) {
		assert.ErrorIs(t, WriteSpec(filepath.Join(t.TempDir(), "none"), s), os.ErrNotExist)
	})
	t.Run("read-only dir", func(t *testing.T) {
		dir := readOnlyDir(t)
		assert.ErrorIs(t, WriteSpec(dir, s), os.ErrPermission)
		_, err := ReadSpec(dir)
		assert.ErrorIs(t, err, os.ErrNotExist)
	})
	t.Run("spec.json is a directory", func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.Mkdir(filepath.Join(dir, SpecFile), 0o700))
		assert.ErrorIs(t, WriteSpec(dir, s), syscall.EISDIR)
	})
}

func TestWriteListenFailures(t *testing.T) {
	l := ListenInfo{Addr: "127.0.0.1:1"}

	t.Run("parent is a file", func(t *testing.T) {
		assert.ErrorIs(t, writeListen(underFile(t), l), syscall.ENOTDIR)
	})
	t.Run("read-only dir", func(t *testing.T) {
		dir := readOnlyDir(t)
		assert.ErrorIs(t, writeListen(dir, l), os.ErrPermission)
		_, ok := ReadListen(dir)
		assert.False(t, ok)
	})
	t.Run("rename fails", func(t *testing.T) {
		dir := t.TempDir()
		// A non-empty directory where listen.json goes: the tmp file is
		// written but cannot replace it, for root too.
		target := filepath.Join(dir, ListenFile)
		require.NoError(t, os.MkdirAll(filepath.Join(target, "x"), 0o700))
		assert.Error(t, writeListen(dir, l))
		_, ok := ReadListen(dir)
		assert.False(t, ok, "a directory is not a listen file")
	})
	t.Run("replaces an old file", func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, writeListen(dir, ListenInfo{Addr: "old"}))
		require.NoError(t, writeListen(dir, l))
		got, ok := ReadListen(dir)
		require.True(t, ok)
		assert.Equal(t, l, got)
	})
}

func TestWriteFileSyncFailures(t *testing.T) {
	t.Run("parent is a file", func(t *testing.T) {
		assert.ErrorIs(t, writeFileSync(filepath.Join(underFile(t), "idx"), []byte("x")), syscall.ENOTDIR)
	})
	t.Run("read-only dir", func(t *testing.T) {
		assert.ErrorIs(t, writeFileSync(filepath.Join(readOnlyDir(t), "idx"), []byte("x")), os.ErrPermission)
	})
	t.Run("write fails and the tmp file is removed", func(t *testing.T) {
		if _, err := os.Stat("/dev/full"); err != nil {
			t.Skip("no /dev/full")
		}
		dir := t.TempDir()
		path := filepath.Join(dir, "idx")
		// The tmp name is a symlink to /dev/full: open works, write is ENOSPC.
		require.NoError(t, os.Symlink("/dev/full", path+".tmp"))
		err := writeFileSync(path, []byte("x"))
		assert.ErrorIs(t, err, syscall.ENOSPC)
		_, err = os.Lstat(path + ".tmp")
		assert.ErrorIs(t, err, os.ErrNotExist, "tmp removed")
		_, err = os.Stat(path)
		assert.ErrorIs(t, err, os.ErrNotExist, "nothing replaced")
	})
	t.Run("rename fails", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "idx")
		require.NoError(t, os.MkdirAll(filepath.Join(path, "x"), 0o700))
		assert.Error(t, writeFileSync(path, []byte("x")))
	})
	t.Run("replaces and leaves no tmp", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "idx")
		require.NoError(t, writeFileSync(path, []byte("old")))
		require.NoError(t, writeFileSync(path, []byte("new")))
		b, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, "new", string(b))
		_, err = os.Stat(path + ".tmp")
		assert.ErrorIs(t, err, os.ErrNotExist)
	})
}

// A failed isolation write is logged at error level, not returned: the
// host runs on without isolation.json.
func TestWriteIsolationFailureIsLogged(t *testing.T) {
	h := wireSupervised(t)
	var logs bytes.Buffer
	h.log = slog.New(slog.NewTextHandler(&logs, nil))

	h.writeIsolation(goldenIsolation())
	assert.Empty(t, logs.String(), "no error while the dir is there")

	// The session dir goes away, so the atomic write cannot create its tmp.
	require.NoError(t, os.RemoveAll(h.dir))
	h.writeIsolation(goldenIsolation())
	assert.Contains(t, logs.String(), "level=ERROR")
	assert.Contains(t, logs.String(), `msg="write isolation"`)
	assert.Contains(t, logs.String(), "no such file or directory")
	_, ok, err := ReadIsolation(h.dir)
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestFirstLine(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   string
		n    int
		want string
	}{
		{"empty", "", 10, ""},
		{"blank", " \n\t\n", 10, ""},
		{"one line", "hello", 10, "hello"},
		{"exactly n", "0123456789", 10, "0123456789"},
		{"one over n", "0123456789a", 10, "0123456789..."},
		{"first of several", "first\nsecond\nthird", 10, "first"},
		{"leading blank lines are trimmed", "\n\n first\nsecond", 10, "first"},
		{"trailing newline", "first\n", 10, "first"},
		{"first line cut", "0123456789abc\nsecond", 10, "0123456789..."},
		{"zero n", "abc", 0, "..."},
		{"carriage return stays", "a\r\nb", 10, "a\r"},
	} {
		assert.Equal(t, tc.want, firstLine(tc.in, tc.n), tc.name)
	}
}

func TestStamp(t *testing.T) {
	for _, tc := range []struct {
		name string
		ms   int64
		want string
	}{
		{"zero is unset", 0, ""},
		{"one ms", 1, "00:00:00"},
		{"seconds", 1_000 * (3600 + 2*60 + 3), "01:02:03"},
		{"truncates the ms", 59_999, "00:00:59"},
		{"a recent time", 1_700_000_000_000, "22:13:20"},
		{"year 9999", 253_402_300_799_000, "23:59:59"},
		{"before 1970", -1_000, "23:59:59"},
		{"max int64 does not panic", math.MaxInt64, time.UnixMilli(math.MaxInt64).UTC().Format("15:04:05")},
	} {
		assert.Equal(t, tc.want, stamp(tc.ms), tc.name)
	}
}

// The renderer puts the stamp and the first line of a prompt in its turn
// line; an unset or huge T and a long or multi-line prompt must not break
// it.
func TestRendererTurnLines(t *testing.T) {
	prompt := func(t int64, text string) Frame {
		return Frame{Seq: 1, T: t, From: "client", Msg: []byte(fmt.Sprintf(`{"method":"session/prompt","params":{"prompt":[{"text":%q}]}}`, text))}
	}
	long := strings.Repeat("a", 150)
	for _, tc := range []struct {
		name string
		fr   Frame
		want string
	}{
		{"no time", prompt(0, "hi"), "=== turn : hi\n"},
		{"multi-line", prompt(1000, "one\ntwo"), "=== turn 00:00:01: one\n"},
		{"long", prompt(1000, long), "=== turn 00:00:01: " + strings.Repeat("a", 100) + "...\n"},
		{"huge time", prompt(253_402_300_799_000, "x"), "=== turn 23:59:59: x\n"},
		{"empty prompt", Frame{T: 1000, Msg: []byte(`{"method":"session/prompt","params":{"prompt":[]}}`)}, "=== turn 00:00:01: \n"},
		{"agent error is cut", Frame{From: "agent", Msg: []byte(`{"error":{"message":"` + strings.Repeat("e", 250) + `\nmore"}}`)}, "=== error: " + strings.Repeat("e", 200) + "...\n"},
	} {
		var b strings.Builder
		(&Renderer{W: &b}).Render(tc.fr)
		assert.Equal(t, tc.want, b.String(), tc.name)
	}
}

func TestNewDirWatchMissingDir(t *testing.T) {
	w, err := newDirWatch(filepath.Join(t.TempDir(), "none"))
	assert.ErrorIs(t, err, os.ErrNotExist)
	assert.Nil(t, w)

	f := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(f, nil, 0o600))
	w, err = newDirWatch(f + "/x")
	assert.Error(t, err)
	assert.Nil(t, w)
}

// With no dir to watch the follower falls back to the plain poll and
// still reads what is appended.
func TestFollowWaiterFallsBackWithoutDir(t *testing.T) {
	wait, wake, stop := followWaiter(filepath.Join(t.TempDir(), "none", JournalFile), defaultFollowOpts())
	defer stop()
	assert.Nil(t, wake, "no inotify wake channel")
	assert.NotNil(t, wait())
}

// A journal's last line may be torn, lack its newline, or the file may
// be empty. A line that is complete but has no newline yet counts as
// torn, as the writer may still be appending to it.
func TestJournalTailTornLines(t *testing.T) {
	line := func(seq int) string {
		return fmt.Sprintf(`{"seq":%d,"t":%d,"from":"agent","msg":{}}`, seq, 1000+seq)
	}
	for _, c := range []struct {
		name string
		body string
		want int64
	}{
		{"zero length", "", 0},
		{"only a newline", "\n", 0},
		{"torn only line", `{"seq":1,"t":`, 0},
		{"complete line without newline", line(1), 0},
		{"two lines, last without newline", line(1) + "\n" + line(2), 1},
		{"torn after a good line", line(1) + "\n" + `{"seq":2,"t"`, 1},
		{"garbage line last", line(1) + "\n" + "not json\n", 1},
		{"seq zero is no frame", line(1) + "\n" + `{"seq":0,"t":5}` + "\n", 1},
		{"blank lines after", line(3) + "\n\n\n", 3},
	} {
		for _, compressed := range []bool{false, true} {
			t.Run(fmt.Sprint(c.name, "/compressed=", compressed), func(t *testing.T) {
				setMaxBlock(t, 1000)
				dir := t.TempDir()
				require.NoError(t, os.WriteFile(filepath.Join(dir, JournalFile), []byte(c.body), 0o600))
				if compressed {
					require.NoError(t, CompressJournal(dir, 3))
					_ = os.Remove(filepath.Join(dir, IndexFile)) // the seek table alone answers
				}
				seq, tm := JournalTail(dir)
				assert.Equal(t, c.want, seq)
				if c.want > 0 {
					assert.Equal(t, time.UnixMilli(1000+c.want), tm)
				} else {
					assert.True(t, tm.IsZero())
				}
			})
		}
	}
}

// compressedSource writes n small frames, compresses them in blocks of
// about 1000 bytes and opens the result.
func compressedSource(t *testing.T, n int) (*journalSource, string) {
	t.Helper()
	setMaxBlock(t, 1000)
	dir := t.TempDir()
	writeJournal(t, dir, n, 0)
	require.NoError(t, CompressJournal(dir, 3))
	p := filepath.Join(dir, JournalFile)
	s, err := openSource(p)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	require.True(t, s.zst)
	require.Greater(t, len(s.seek), 2, "several blocks")
	return s, p + ".zst"
}

func TestTailSeekable(t *testing.T) {
	t.Run("last block", func(t *testing.T) {
		s, _ := compressedSource(t, 60)
		seq, ms := s.tailSeekable()
		assert.Equal(t, int64(60), seq)
		assert.Equal(t, int64(1060), ms)
	})
	t.Run("corrupt last block", func(t *testing.T) {
		s, zp := compressedSource(t, 60)
		// Break the zstd magic of the last block: its read fails, and the
		// answer is 0, not an earlier block's frame.
		f, err := os.OpenFile(zp, os.O_WRONLY, 0)
		require.NoError(t, err)
		_, err = f.WriteAt([]byte{0xde, 0xad, 0xbe, 0xef}, s.seek[len(s.seek)-1].coff)
		require.NoError(t, err)
		require.NoError(t, f.Close())
		seq, ms := s.tailSeekable()
		assert.Zero(t, seq)
		assert.Zero(t, ms)
	})
	t.Run("no block holds a frame", func(t *testing.T) {
		setMaxBlock(t, 1000)
		dir := t.TempDir()
		body := strings.Repeat(`{"note":"no seq here"}`+"\n", 200)
		require.NoError(t, os.WriteFile(filepath.Join(dir, JournalFile), []byte(body), 0o600))
		require.NoError(t, CompressJournal(dir, 3))
		s, err := openSource(filepath.Join(dir, JournalFile))
		require.NoError(t, err)
		defer func() { _ = s.Close() }()
		require.NotEmpty(t, s.seek)
		seq, ms := s.tailSeekable()
		assert.Zero(t, seq)
		assert.Zero(t, ms)
	})
	t.Run("torn last block falls back to the one before", func(t *testing.T) {
		setMaxBlock(t, 1000)
		dir := t.TempDir()
		// The last block holds only a half line, the one before has frames.
		var b strings.Builder
		for i := 1; i <= 30; i++ {
			fmt.Fprintf(&b, `{"seq":%d,"t":%d,"from":"agent","msg":{}}`+"\n", i, 1000+i)
		}
		b.WriteString(`{"seq":31,"t":` + strings.Repeat("9", 1500))
		require.NoError(t, os.WriteFile(filepath.Join(dir, JournalFile), []byte(b.String()), 0o600))
		require.NoError(t, CompressJournal(dir, 3))
		s, err := openSource(filepath.Join(dir, JournalFile))
		require.NoError(t, err)
		defer func() { _ = s.Close() }()
		seq, _ := s.tailSeekable()
		assert.Equal(t, int64(30), seq)
	})
}
