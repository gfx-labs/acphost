package cgroup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// setEvents replaces dir/cgroup.events by rename, so a concurrent reader
// never sees a truncated file.
func setEvents(t *testing.T, dir, content string) {
	t.Helper()
	tmp := filepath.Join(dir, ".events.tmp")
	require.NoError(t, os.WriteFile(tmp, []byte(content), 0o600))
	require.NoError(t, os.Rename(tmp, filepath.Join(dir, "cgroup.events")))
}

func TestKill(t *testing.T) {
	t.Run("writes 1 to cgroup.kill", func(t *testing.T) {
		dir := writeFiles(t, map[string]string{"cgroup.kill": ""})
		assert.True(t, Kill(dir))
		b, err := os.ReadFile(filepath.Join(dir, "cgroup.kill"))
		require.NoError(t, err)
		assert.Equal(t, "1", string(b))
	})
	t.Run("vanished dir", func(t *testing.T) {
		assert.False(t, Kill(filepath.Join(t.TempDir(), "gone")))
	})
	t.Run("read-only cgroup.kill", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root writes a read-only file")
		}
		dir := writeFiles(t, map[string]string{"cgroup.kill": ""})
		require.NoError(t, os.Chmod(filepath.Join(dir, "cgroup.kill"), 0o400))
		assert.False(t, Kill(dir))
	})
}

func TestPopulated(t *testing.T) {
	for _, tc := range []struct {
		name   string
		files  map[string]string
		wantOn bool
	}{
		{"populated", map[string]string{"cgroup.events": "populated 1\nfrozen 0\n"}, true},
		{"empty", map[string]string{"cgroup.events": "populated 0\nfrozen 0\n"}, false},
		{"no events file", nil, false},
		{"no populated key", map[string]string{"cgroup.events": "frozen 0\n"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.wantOn, Populated(writeFiles(t, tc.files)))
		})
	}
	t.Run("vanished dir", func(t *testing.T) {
		assert.False(t, Populated(filepath.Join(t.TempDir(), "gone")))
	})
}

func TestWaitEmpty(t *testing.T) {
	t.Run("already empty", func(t *testing.T) {
		dir := writeFiles(t, map[string]string{"cgroup.events": "populated 0\n"})
		assert.True(t, WaitEmpty(dir, time.Second))
	})
	t.Run("vanished dir counts as empty", func(t *testing.T) {
		assert.True(t, WaitEmpty(filepath.Join(t.TempDir(), "gone"), time.Second))
	})
	t.Run("becomes empty while polling", func(t *testing.T) {
		dir := writeFiles(t, map[string]string{"cgroup.events": "populated 1\n"})
		done := make(chan struct{})
		go func() {
			defer close(done)
			time.Sleep(50 * time.Millisecond)
			setEvents(t, dir, "populated 0\n")
		}()
		assert.True(t, WaitEmpty(dir, 10*time.Second))
		<-done
	})
	t.Run("timeout", func(t *testing.T) {
		dir := writeFiles(t, map[string]string{"cgroup.events": "populated 1\n"})
		start := time.Now()
		assert.False(t, WaitEmpty(dir, 50*time.Millisecond))
		assert.GreaterOrEqual(t, time.Since(start), 50*time.Millisecond)
	})
}

// TestDelegatedSmoke runs the wrapper against the real /proc and cgroupfs.
// The injectable delegated is tested in cgroup_test.go.
func TestDelegatedSmoke(t *testing.T) {
	b, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		t.Skipf("no /proc/self/cgroup: %v", err)
	}
	if !strings.Contains("\n"+string(b), "\n0::") {
		t.Skip("/proc/self/cgroup has no 0:: line (not cgroup v2)")
	}
	info, err := Delegated()
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(info.Path, "/sys/fs/cgroup"), info.Path)
}
