package trace_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/gfx-labs/acphost/pkg/trace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// record sets Hook for the test and returns the events it saw. Hook is
// process-wide, so these tests do not run in parallel.
func record(t *testing.T) *[]string {
	t.Helper()
	var events []string
	f := func(s string) { events = append(events, s) }
	old := trace.Hook.Load()
	trace.Hook.Store(&f)
	t.Cleanup(func() { trace.Hook.Store(old) })
	return &events
}

// tool writes a file with the given mode into a new dir and returns the dir.
func tool(t *testing.T, name string, mode os.FileMode) string {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"), mode))
	return dir
}

func TestEventWithoutHook(t *testing.T) {
	old := trace.Hook.Load()
	trace.Hook.Store(nil)
	t.Cleanup(func() { trace.Hook.Store(old) })
	trace.Event("nothing listens") // must not panic
}

func TestEvent(t *testing.T) {
	events := record(t)
	trace.Event("a")
	trace.Event("b")
	assert.Equal(t, []string{"a", "b"}, *events)
}

func TestLookPath(t *testing.T) {
	dir := tool(t, "acphost-fake-tool", 0o755)
	t.Setenv("PATH", dir)
	events := record(t)

	got, err := trace.LookPath("acphost-fake-tool")
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(dir, "acphost-fake-tool"), got)

	_, err = trace.LookPath("acphost-no-such-tool")
	assert.ErrorIs(t, err, exec.ErrNotFound)

	// Found or not, the lookup is reported.
	assert.Equal(t, []string{"look:acphost-fake-tool", "look:acphost-no-such-tool"}, *events)
}

func TestLookCommand(t *testing.T) {
	exe := tool(t, "tool", 0o755)
	plain := tool(t, "tool", 0o644)
	other := tool(t, "other", 0o755)
	subdir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(subdir, "tool"), 0o755))

	tests := []struct {
		name string
		cmd  string
		env  []string // nil: use the process PATH
		path string   // the process PATH
		want error    // nil, or what errors.Is must match
		any  bool     // any error matches
	}{
		{name: "found in process PATH", cmd: "tool", path: exe},
		{name: "not found in process PATH", cmd: "tool", path: other, want: exec.ErrNotFound},
		{name: "env PATH wins over process PATH", cmd: "tool", path: other, env: []string{"PATH=" + exe}},
		{name: "env PATH can hide the tool", cmd: "tool", path: exe, env: []string{"PATH=" + other}, want: exec.ErrNotFound},
		{name: "the last PATH in env wins", cmd: "tool", path: other, env: []string{"PATH=" + other, "HOME=/x", "PATH=" + exe}},
		{name: "env without PATH falls back", cmd: "tool", path: exe, env: []string{"HOME=/x"}},
		{name: "second dir of a list", cmd: "tool", path: other + string(os.PathListSeparator) + exe},
		{name: "not executable", cmd: "tool", path: plain, want: exec.ErrNotFound},
		{name: "a directory is not a command", cmd: "tool", path: subdir, want: exec.ErrNotFound},
		{name: "empty PATH", cmd: "tool", path: "", want: exec.ErrNotFound},
		{name: "path to an executable", cmd: filepath.Join(exe, "tool"), path: ""},
		{name: "path to a plain file", cmd: filepath.Join(plain, "tool"), path: "", want: exec.ErrNotFound},
		{name: "path to a directory", cmd: subdir, path: "", want: exec.ErrNotFound},
		{name: "path that is missing", cmd: filepath.Join(exe, "nope"), path: "", any: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("PATH", tt.path)
			events := record(t)
			err := trace.LookCommand(tt.cmd, tt.env)
			switch {
			case tt.any:
				assert.Error(t, err)
			case tt.want != nil:
				assert.ErrorIs(t, err, tt.want)
			default:
				assert.NoError(t, err)
			}
			assert.Equal(t, []string{"look:" + tt.cmd}, *events)
		})
	}
}

// An empty PATH element means the current directory, as in a shell.
func TestLookCommandEmptyElementIsCwd(t *testing.T) {
	dir := tool(t, "local-tool", 0o755)
	t.Chdir(dir)
	t.Setenv("PATH", "")
	assert.NoError(t, trace.LookCommand("local-tool", []string{"PATH=" + string(os.PathListSeparator) + "/nonexistent"}))
	assert.ErrorIs(t, trace.LookCommand("other-tool", nil), exec.ErrNotFound)
}
