package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/gfx-labs/acphost/pkg/acphost"
	"github.com/gfx-labs/acphost/pkg/proc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// startDetachedSh starts agent body as a detached command with the given
// supervisor grace and returns its state dir.
func startDetachedSh(t *testing.T, body, grace string) string {
	t.Helper()
	dir := t.TempDir()
	var errb bytes.Buffer
	require.Equal(t, 0, run([]string{"start", "--dir", dir, "--grace", grace, "--", shAgent(t, body)}, nil, &bytes.Buffer{}, &errb), errb.String())
	return dir
}

func waitForFile(t *testing.T, p string) {
	t.Helper()
	require.Eventually(t, func() bool { _, err := os.Stat(p); return err == nil }, 10*time.Second, 20*time.Millisecond)
}

func TestSignalNumber(t *testing.T) {
	for _, tc := range []struct {
		name string
		want int
	}{
		{"TERM", 15},       // the name without SIG, as unix.SignalNum takes it after the prefix
		{"KILL", 9},        // likewise
		{"terminated", 15}, // what proc.Exit holds: syscall.Signal.String
		{"killed", 9},
		{"hangup", 1},
		{"SIGTERM", 0}, // the prefix is added, never stripped
		{"term", 0},    // names are case-sensitive
		{"", 0},
		{"no such signal", 0},
	} {
		assert.Equal(t, tc.want, signalNumber(tc.name), tc.name)
	}
}

func TestVersionOf(t *testing.T) {
	assert.Equal(t, "dev", versionOf(nil, false), "no build info")
	assert.Equal(t, "dev", versionOf(&debug.BuildInfo{}, true), "no module version")
	assert.Equal(t, "dev", versionOf(&debug.BuildInfo{Main: debug.Module{Version: "(devel)"}}, true))
	assert.Equal(t, "v1.2.3", versionOf(&debug.BuildInfo{Main: debug.Module{Version: "v1.2.3"}}, true))
	assert.NotEmpty(t, version())
}

func TestExitCode(t *testing.T) {
	for _, tc := range []struct {
		name   string
		ex     proc.Exit
		want   int
		stderr string
	}{
		{"exit code", proc.Exit{ExitCode: 7}, 7, ""},
		{"zero", proc.Exit{}, 0, ""},
		{"signal", proc.Exit{ExitCode: -1, Signal: "terminated"}, 143, ""},
		{"killed", proc.Exit{Signal: "killed"}, 137, ""},
		{"unknown signal", proc.Exit{Signal: "bogus"}, 128, ""},
		{"setup error", proc.Exit{ExitCode: 3, SetupError: "bwrap missing"}, 125, "acphost: setup failed: bwrap missing\n"},
	} {
		var errb bytes.Buffer
		assert.Equal(t, tc.want, exitCode(tc.ex, &errb), tc.name)
		assert.Equal(t, tc.stderr, errb.String(), tc.name)
	}
}

func TestArgvBeforeDashes(t *testing.T) {
	// The command began before the "--", so the "--" belongs to it.
	o, err := parse([]string{"run", "echo", "a", "--", "b"}, &bytes.Buffer{})
	require.NoError(t, err)
	assert.Equal(t, []string{"echo", "a", "--", "b"}, o.argv)
}

// stop on a session that already exited prints its exit and returns 0
// without signalling anything.
func TestStopAlreadyExited(t *testing.T) {
	dir := startDetachedSh(t, "exit 5", "5s")
	require.Equal(t, 5, run([]string{"wait", "--dir", dir}, nil, &bytes.Buffer{}, &bytes.Buffer{}))
	var out, errb bytes.Buffer
	assert.Equal(t, 0, run([]string{"stop", "--dir", dir, "--grace", "5s"}, nil, &out, &errb))
	assert.Regexp(t, `"exit_code": 5`, out.String())
	assert.Empty(t, errb.String())
}

// A command that ignores SIGTERM outlasts stop's grace: the supervisor is
// killed, stop says so and returns 1, and no exit.json is left, so wait
// and a second stop report that and status says lost.
func TestStopKillsAfterGrace(t *testing.T) {
	ready := filepath.Join(t.TempDir(), "ready")
	dir := startDetachedSh(t, "trap '' TERM\n: > "+ready+"\nwhile :; do sleep 0.05; done", "1m")
	waitForFile(t, ready)

	var out, errb bytes.Buffer
	start := time.Now()
	assert.Equal(t, 1, run([]string{"stop", "--dir", dir, "--grace", "300ms"}, nil, &out, &errb))
	assert.Less(t, time.Since(start), 20*time.Second)
	assert.Regexp(t, `^acphost: killed supervisor \d+\n$`, errb.String())
	assert.Empty(t, out.String())

	require.Eventually(t, func() bool { return statusOf(t, dir).State == "lost" }, 10*time.Second, 20*time.Millisecond)

	errb.Reset()
	assert.Equal(t, 1, run([]string{"stop", "--dir", dir, "--grace", "5s"}, nil, &out, &errb))
	assert.Contains(t, errb.String(), "acphost: proc: supervisor")
	assert.Contains(t, errb.String(), "exited without "+proc.ExitFile)
	assert.Empty(t, out.String())

	errb.Reset()
	assert.Equal(t, 1, run([]string{"wait", "--dir", dir}, nil, &out, &errb))
	assert.Contains(t, errb.String(), "exited without "+proc.ExitFile)
}

func TestDetachedArgErrors(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		args []string
		msg  string
	}{
		{[]string{"status", "--dir", dir, "extra"}, "status takes no arguments"},
		{[]string{"stop", "--dir", dir, "--", "x"}, "stop takes no arguments"},
		{[]string{"wait"}, "wait needs --dir"},
	} {
		var errb bytes.Buffer
		assert.Equal(t, 2, run(tc.args, nil, &bytes.Buffer{}, &errb), tc.args)
		assert.Contains(t, errb.String(), tc.msg)
	}
	// A dir that holds no session.
	var errb bytes.Buffer
	assert.Equal(t, 1, run([]string{"status", "--dir", filepath.Join(dir, "none")}, nil, &bytes.Buffer{}, &errb))
	assert.True(t, strings.HasPrefix(errb.String(), "acphost: "), errb.String())
}

func TestStartErrors(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{
		{"start", "--dir", dir, "--print", "--", "x"},
		{"start", "--dir", dir, "--check", "--", "x"},
		{"start", "--dir", dir, "-v", "--", "x"},
	} {
		var errb bytes.Buffer
		assert.Equal(t, 2, run(args, nil, &bytes.Buffer{}, &errb), args)
		assert.Contains(t, errb.String(), "start needs --dir and takes no --print, --check or -v")
	}

	// A bad config is a usage error before anything is created.
	var errb bytes.Buffer
	assert.Equal(t, 2, run([]string{"start", "--dir", filepath.Join(dir, "new"), "--config", filepath.Join(dir, "missing.yaml"), "--", "x"}, nil, &bytes.Buffer{}, &errb))
	assert.Contains(t, errb.String(), "missing.yaml")
	_, err := os.Stat(filepath.Join(dir, "new"))
	assert.ErrorIs(t, err, os.ErrNotExist)

	// The state dir cannot be created under a file.
	f := filepath.Join(dir, "file")
	require.NoError(t, os.WriteFile(f, nil, 0o600))
	errb.Reset()
	assert.Equal(t, 1, run([]string{"start", "--dir", filepath.Join(f, "s"), "--", shAgent(t, "exit 0")}, nil, &bytes.Buffer{}, &errb))
	assert.Contains(t, errb.String(), "acphost:")
}

func TestStartHostFailures(t *testing.T) {
	agent := shAgent(t, "exit 0")
	hostOpts := func(dir string) opts {
		return opts{mode: "run", dir: dir, detachHost: true, argv: []string{agent}}
	}

	t.Run("bad config", func(t *testing.T) {
		o := hostOpts(t.TempDir())
		o.config = filepath.Join(t.TempDir(), "missing.yaml")
		var errb bytes.Buffer
		assert.Equal(t, 2, startHost(o, nil, &bytes.Buffer{}, &errb))
		assert.Contains(t, errb.String(), "acphost: ")
		assert.Contains(t, errb.String(), "missing.yaml")
	})
	t.Run("dir under a file", func(t *testing.T) {
		f := filepath.Join(t.TempDir(), "file")
		require.NoError(t, os.WriteFile(f, nil, 0o600))
		var errb bytes.Buffer
		assert.Equal(t, 1, startHost(hostOpts(filepath.Join(f, "s")), nil, &bytes.Buffer{}, &errb))
		assert.Contains(t, errb.String(), "acphost:")
	})
	t.Run("spec cannot be written", func(t *testing.T) {
		dir := t.TempDir()
		// A directory where spec.json goes, so the write fails for root too.
		require.NoError(t, os.Mkdir(filepath.Join(dir, acphost.SpecFile), 0o700))
		var errb bytes.Buffer
		assert.Equal(t, 1, startHost(hostOpts(dir), nil, &bytes.Buffer{}, &errb))
		assert.Contains(t, errb.String(), acphost.SpecFile)
	})
	t.Run("host cannot start", func(t *testing.T) {
		dir := t.TempDir()
		// A directory where the host's log goes, so StartDetached fails
		// before it spawns anything, for root too.
		require.NoError(t, os.Mkdir(filepath.Join(dir, acphost.LogFile), 0o700))
		var out, errb bytes.Buffer
		assert.Equal(t, 125, startHost(hostOpts(dir), nil, &out, &errb))
		assert.Contains(t, errb.String(), acphost.LogFile)
		assert.Empty(t, out.String(), "no pid printed")
		assert.False(t, acphost.Alive(dir))
	})
	t.Run("agent cannot exec", func(t *testing.T) {
		// The file exists and is executable, so the spawn check passes,
		// but its interpreter is missing: the host fails to start it.
		bad := filepath.Join(t.TempDir(), "agent")
		require.NoError(t, os.WriteFile(bad, []byte("#!/nonexistent/interp\n"), 0o700))
		dir := t.TempDir()
		o := hostOpts(dir)
		o.argv = []string{bad}
		var out, errb bytes.Buffer
		assert.Equal(t, 125, startHost(o, nil, &out, &errb))
		assert.Contains(t, errb.String(), "acphost:")
		assert.Empty(t, out.String())
		assert.False(t, acphost.Alive(dir))
	})
}

func TestRunBranches(t *testing.T) {
	t.Run("host command", func(t *testing.T) {
		dir := t.TempDir()
		var out, errb bytes.Buffer
		assert.Equal(t, 0, run([]string{"host", "--dir", dir, "--lease", "1s", "--", shAgent(t, "exit 0")}, nil, &out, &errb), errb.String())
		assert.Contains(t, errb.String(), "acphost: socket "+filepath.Join(dir, acphost.ACPSocket))
		assert.False(t, acphost.Alive(dir))
	})
	t.Run("spawn check fails", func(t *testing.T) {
		var errb bytes.Buffer
		assert.Equal(t, 125, run([]string{"run", "--", "/nonexistent/x"}, nil, &bytes.Buffer{}, &errb))
		assert.Contains(t, errb.String(), "acphost: ")
		assert.Contains(t, errb.String(), "/nonexistent/x")
	})
	t.Run("config from stdin leaves the command no stdin", func(t *testing.T) {
		var out, errb bytes.Buffer
		cfg := strings.NewReader("env: [GREETING=hello]\n")
		agent := shAgent(t, "echo $GREETING\nif read x; then echo got stdin; fi")
		assert.Equal(t, 0, run([]string{"run", "--config", "-", "--", agent}, cfg, &out, &errb), errb.String())
		assert.Equal(t, "hello\n", out.String())
	})
	t.Run("exit code and verbose isolation record", func(t *testing.T) {
		var out, errb bytes.Buffer
		assert.Equal(t, 4, run([]string{"run", "-v", "--", shAgent(t, "exit 4")}, nil, &out, &errb))
		assert.Contains(t, errb.String(), "{", "isolation record as JSON")
	})
	t.Run("signal exit", func(t *testing.T) {
		var errb bytes.Buffer
		assert.Equal(t, 143, run([]string{"run", "--", shAgent(t, "kill -TERM $$")}, nil, &bytes.Buffer{}, &errb), errb.String())
	})
}
