package cgroup

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// writeFiles fills a temp dir standing in for a cgroup dir. A nil value
// leaves the file out.
func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
	}
	return dir
}

func TestSingleValue(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content *string
		want    int64
	}{
		{"missing file", nil, 0},
		{"empty file", ptr(""), 0},
		{"plain", ptr("4096"), 4096},
		{"trailing newline", ptr("4096\n"), 4096},
		{"surrounding space", ptr(" 4096 \n"), 4096},
		{"max", ptr("max\n"), 0},
		{"negative", ptr("-1\n"), 0},
		{"overflow", ptr("99999999999999999999\n"), 0},
		{"negative overflow", ptr("-99999999999999999999\n"), 0},
		{"largest int64", ptr("9223372036854775807\n"), math.MaxInt64},
		{"junk", ptr("abc\n"), 0},
		{"first line only is not parsed", ptr("1\n2\n"), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "memory.current")
			if tc.content != nil {
				require.NoError(t, os.WriteFile(path, []byte(*tc.content), 0o600))
			}
			assert.Equal(t, tc.want, singleValue(path))
		})
	}
}

func TestEventsValue(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content *string
		want    int64
	}{
		{"missing file", nil, 0},
		{"empty file", ptr(""), 0},
		{"key present", ptr("low 0\nhigh 0\nmax 7\noom 1\noom_kill 3\n"), 3},
		{"trailing newline absent", ptr("oom_kill 3"), 3},
		{"key absent", ptr("low 0\nmax 7\n"), 0},
		{"prefix of another key", ptr("oom_kill_extra 9\n"), 0},
		{"max value", ptr("oom_kill max\n"), 0},
		{"negative", ptr("oom_kill -4\n"), 0},
		{"overflow", ptr("oom_kill 99999999999999999999\n"), 0},
		{"repeated key, first wins", ptr("oom_kill 2\noom_kill 5\n"), 2},
		{"repeated key, first junk", ptr("oom_kill x\noom_kill 5\n"), 0},
		{"no value", ptr("oom_kill \n"), 0},
		{"no space after key", ptr("oom_kill\n"), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "memory.events")
			if tc.content != nil {
				require.NoError(t, os.WriteFile(path, []byte(*tc.content), 0o600))
			}
			assert.Equal(t, tc.want, eventsValue(path, "oom_kill"))
		})
	}
}

func TestReadStats(t *testing.T) {
	t.Run("all files", func(t *testing.T) {
		dir := writeFiles(t, map[string]string{
			"memory.current": "1000\n",
			"memory.peak":    "2000\n",
			"cpu.stat":       "usage_usec 300\nuser_usec 200\nsystem_usec 100\n",
			"memory.events":  "low 0\nhigh 0\nmax 4\noom 2\noom_kill 1\n",
		})
		assert.Equal(t, Stats{MemoryCurrent: 1000, MemoryPeak: 2000, CPUUsageUsec: 300, OOMKills: 1, MemoryMaxEvents: 4}, ReadStats(dir))
	})
	t.Run("missing dir", func(t *testing.T) {
		assert.Equal(t, Stats{}, ReadStats(filepath.Join(t.TempDir(), "gone")))
	})
	t.Run("missing memory.peak", func(t *testing.T) {
		dir := writeFiles(t, map[string]string{"memory.current": "5"})
		assert.Equal(t, Stats{MemoryCurrent: 5}, ReadStats(dir))
	})
	t.Run("max and negative values", func(t *testing.T) {
		dir := writeFiles(t, map[string]string{
			"memory.current": "max\n",
			"memory.peak":    "-5\n",
			"cpu.stat":       "usage_usec -1\n",
			"memory.events":  "max 99999999999999999999\noom_kill -2\n",
		})
		assert.Equal(t, Stats{}, ReadStats(dir))
	})
	t.Run("empty files", func(t *testing.T) {
		dir := writeFiles(t, map[string]string{
			"memory.current": "", "memory.peak": "", "cpu.stat": "", "memory.events": "",
		})
		assert.Equal(t, Stats{}, ReadStats(dir))
	})
}

func TestOOMKills(t *testing.T) {
	assert.Equal(t, int64(0), OOMKills(filepath.Join(t.TempDir(), "gone")))
	assert.Equal(t, int64(0), OOMKills(writeFiles(t, map[string]string{"memory.events": ""})))
	assert.Equal(t, int64(6), OOMKills(writeFiles(t, map[string]string{"memory.events": "max 1\noom_kill 6\n"})))
	assert.Equal(t, int64(0), OOMKills(writeFiles(t, map[string]string{"memory.events": "oom_kill -6\n"})))
	assert.Equal(t, int64(2), OOMKills(writeFiles(t, map[string]string{"memory.events": "oom_kill 2\noom_kill 9\n"})))
}

func TestOOMReason(t *testing.T) {
	for _, tc := range []struct {
		name       string
		reason     string
		start, end int64
		want       string
	}{
		{"rose", "exit", 0, 1, ReasonOOM},
		{"rose from nonzero", "", 2, 5, ReasonOOM},
		{"same", "exit", 3, 3, "exit"},
		{"fell", "signal", 3, 0, "signal"},
		{"empty reason kept", "", 0, 0, ""},
		{"oom replaces any reason", "killed", 0, 1, ReasonOOM},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, OOMReason(tc.reason, tc.start, tc.end))
		})
	}
}

func ptr(s string) *string { return &s }

// FuzzReadStats writes arbitrary bytes into every file ReadStats reads.
// It must not panic and no field may be negative. Properties are in
// docs/notes/435-cgroup-stats-tests.md.
func FuzzReadStats(f *testing.F) {
	for _, s := range []string{
		"",
		"0\n",
		"4096\n",
		"max\n",
		"-1\n",
		"99999999999999999999\n",
		"-99999999999999999999",
		"usage_usec 5\noom_kill 1\nmax 2\n",
		"oom_kill 1\noom_kill 2\n",
		"oom_kill -3\nmax -4\nusage_usec -5\n",
		"usage_usec\x00 7\xff\n",
		"\n\n \t\n",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		dir := t.TempDir()
		for _, name := range []string{"memory.current", "memory.peak", "cpu.stat", "memory.events"} {
			if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		s := ReadStats(dir)
		for name, v := range map[string]int64{
			"MemoryCurrent":   s.MemoryCurrent,
			"MemoryPeak":      s.MemoryPeak,
			"CPUUsageUsec":    s.CPUUsageUsec,
			"OOMKills":        s.OOMKills,
			"MemoryMaxEvents": s.MemoryMaxEvents,
		} {
			if v < 0 {
				t.Fatalf("%s = %d for %q", name, v, data)
			}
		}
		if got := OOMKills(dir); got != s.OOMKills || got < 0 {
			t.Fatalf("OOMKills = %d, ReadStats.OOMKills = %d", got, s.OOMKills)
		}
	})
}
