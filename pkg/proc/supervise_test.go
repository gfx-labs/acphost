package proc

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// noLeftovers fails if a writeAtomic temp file stays in dir.
func noLeftovers(t *testing.T, dir string) {
	t.Helper()
	tmps, err := filepath.Glob(filepath.Join(dir, "*.tmp*"))
	require.NoError(t, err)
	assert.Empty(t, tmps, "temp files left in %s", dir)
}

func TestSuperviseWritesPidFile(t *testing.T) {
	dir := t.TempDir()
	s, err := Supervise(dir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })

	b, err := os.ReadFile(filepath.Join(dir, SupervisorPidFile))
	require.NoError(t, err)
	assert.Equal(t, strconv.Itoa(os.Getpid()), string(b), "decimal pid, no newline")
	info, err := os.Stat(filepath.Join(dir, SupervisorPidFile))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	info, err = os.Stat(filepath.Join(dir, LockFile))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestSuperviseLockedDir(t *testing.T) {
	dir := t.TempDir()
	first, err := Supervise(dir)
	require.NoError(t, err)

	// flock locks conflict between open file descriptions, so a second
	// Supervise in this process stands in for another process.
	require.NoError(t, os.WriteFile(filepath.Join(dir, SupervisorPidFile), []byte("424242"), 0o600))
	second, err := Supervise(dir)
	require.Error(t, err)
	assert.Nil(t, second)
	assert.ErrorContains(t, err, "locked by another supervisor")
	assert.ErrorContains(t, err, dir)
	b, err := os.ReadFile(filepath.Join(dir, SupervisorPidFile))
	require.NoError(t, err)
	assert.Equal(t, "424242", string(b), "the loser leaves the holder's pid file alone")

	// Close releases the lock, and the next supervisor takes the dir.
	require.NoError(t, first.Close())
	third, err := Supervise(dir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = third.Close() })
	b, err = os.ReadFile(filepath.Join(dir, SupervisorPidFile))
	require.NoError(t, err)
	assert.Equal(t, strconv.Itoa(os.Getpid()), string(b))
}

func TestSuperviseCloseKeepsFiles(t *testing.T) {
	dir := t.TempDir()
	s, err := Supervise(dir)
	require.NoError(t, err)
	require.NoError(t, s.Close())
	for _, f := range []string{LockFile, SupervisorPidFile} {
		assert.FileExists(t, filepath.Join(dir, f), "Close leaves it for Open")
	}
}

func TestSuperviseErrors(t *testing.T) {
	t.Run("missing dir", func(t *testing.T) {
		s, err := Supervise(filepath.Join(t.TempDir(), "gone"))
		require.ErrorIs(t, err, os.ErrNotExist)
		assert.Nil(t, s)
	})
	t.Run("dir is a file", func(t *testing.T) {
		f := filepath.Join(t.TempDir(), "file")
		require.NoError(t, os.WriteFile(f, nil, 0o600))
		s, err := Supervise(f)
		require.Error(t, err)
		assert.Nil(t, s)
	})
	t.Run("unwritable dir", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root writes to any dir")
		}
		dir := t.TempDir()
		require.NoError(t, os.Chmod(dir, 0o500))
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
		s, err := Supervise(dir)
		require.ErrorIs(t, err, os.ErrPermission)
		assert.Nil(t, s)
		assert.NoFileExists(t, filepath.Join(dir, SupervisorPidFile))
	})
	t.Run("lock file is a directory", func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.Mkdir(filepath.Join(dir, LockFile), 0o700))
		s, err := Supervise(dir)
		require.Error(t, err)
		assert.Nil(t, s)
	})
	t.Run("pid file cannot be written", func(t *testing.T) {
		dir := t.TempDir()
		// A directory in the pid file's place fails for root too.
		require.NoError(t, os.Mkdir(filepath.Join(dir, SupervisorPidFile), 0o700))
		s, err := Supervise(dir)
		require.Error(t, err)
		assert.Nil(t, s)
		// The failed attempt dropped the lock: the dir is usable once the
		// obstacle is gone.
		require.NoError(t, os.Remove(filepath.Join(dir, SupervisorPidFile)))
		s, err = Supervise(dir)
		require.NoError(t, err)
		require.NoError(t, s.Close())
	})
}

func TestWriteAtomic(t *testing.T) {
	t.Run("creates the file", func(t *testing.T) {
		dir := t.TempDir()
		p := filepath.Join(dir, "x.json")
		require.NoError(t, writeAtomic(p, []byte(`{"a":1}`)))
		b, err := os.ReadFile(p)
		require.NoError(t, err)
		assert.Equal(t, `{"a":1}`, string(b))
		info, err := os.Stat(p)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
		noLeftovers(t, dir)
	})
	t.Run("replaces a longer file whole", func(t *testing.T) {
		dir := t.TempDir()
		p := filepath.Join(dir, "x.json")
		require.NoError(t, os.WriteFile(p, []byte("a much longer old content"), 0o600))
		require.NoError(t, writeAtomic(p, []byte("new")))
		b, err := os.ReadFile(p)
		require.NoError(t, err)
		assert.Equal(t, "new", string(b))
		noLeftovers(t, dir)
	})
	t.Run("empty content", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "x")
		require.NoError(t, writeAtomic(p, nil))
		b, err := os.ReadFile(p)
		require.NoError(t, err)
		assert.Empty(t, b)
	})
	t.Run("missing dir", func(t *testing.T) {
		dir := t.TempDir()
		err := writeAtomic(filepath.Join(dir, "gone", "x.json"), []byte("x"))
		require.ErrorIs(t, err, os.ErrNotExist)
	})
	t.Run("unwritable dir keeps the old file", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root writes to any dir")
		}
		dir := t.TempDir()
		p := filepath.Join(dir, "x.json")
		require.NoError(t, os.WriteFile(p, []byte("old"), 0o600))
		require.NoError(t, os.Chmod(dir, 0o500))
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
		require.ErrorIs(t, writeAtomic(p, []byte("new")), os.ErrPermission)
		b, err := os.ReadFile(p)
		require.NoError(t, err)
		assert.Equal(t, "old", string(b))
	})
	t.Run("rename fails when the target is a directory", func(t *testing.T) {
		dir := t.TempDir()
		p := filepath.Join(dir, "x.json")
		require.NoError(t, os.Mkdir(p, 0o700))
		// A non-empty directory: rename cannot replace it.
		require.NoError(t, os.WriteFile(filepath.Join(p, "keep"), nil, 0o600))
		require.Error(t, writeAtomic(p, []byte("new")))
		assert.DirExists(t, p)
		assert.FileExists(t, filepath.Join(p, "keep"))
		noLeftovers(t, dir)
	})
	t.Run("temp path taken by a directory", func(t *testing.T) {
		dir := t.TempDir()
		p := filepath.Join(dir, "x.json")
		tmp := p + ".tmp" + strconv.Itoa(os.Getpid())
		require.NoError(t, os.Mkdir(tmp, 0o700))
		require.Error(t, writeAtomic(p, []byte("new")))
		assert.NoFileExists(t, p)
		assert.DirExists(t, tmp, "not ours to remove")
	})
}

func TestSupervisorWriteRecords(t *testing.T) {
	dir := t.TempDir()
	s, err := Supervise(dir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })

	require.NoError(t, s.WriteIsolation(Isolation{}))
	assert.FileExists(t, filepath.Join(dir, IsolationFile))

	require.NoError(t, s.WriteExit(Exit{ExitCode: 3, Signal: "SIGTERM"}))
	b, err := os.ReadFile(filepath.Join(dir, ExitFile))
	require.NoError(t, err)
	assert.JSONEq(t, `{"exit_code":3,"signal":"SIGTERM"}`, string(b))
	noLeftovers(t, dir)

	// A second write replaces the first.
	require.NoError(t, s.WriteExit(map[string]any{"exit_code": 0, "extra": true}))
	b, err = os.ReadFile(filepath.Join(dir, ExitFile))
	require.NoError(t, err)
	assert.JSONEq(t, `{"exit_code":0,"extra":true}`, string(b))
}

func TestSupervisorWriteRecordErrors(t *testing.T) {
	dir := t.TempDir()
	s, err := Supervise(dir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })

	// A value JSON cannot encode.
	require.Error(t, s.WriteExit(make(chan int)))
	assert.NoFileExists(t, filepath.Join(dir, ExitFile))

	// The dir vanished under the supervisor.
	require.NoError(t, os.RemoveAll(dir))
	require.ErrorIs(t, s.WriteExit(Exit{}), os.ErrNotExist)
	require.ErrorIs(t, s.WriteIsolation(Isolation{}), os.ErrNotExist)
}
