package acphosttest_test

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gfx-labs/acphost/pkg/acphost"
	"github.com/gfx-labs/acphost/pkg/acphosttest"
	"github.com/gfx-labs/acphost/pkg/proc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeTB records what Start and Stop report to a testing.TB, so a test can
// check the failure paths without failing itself. Fatalf ends the calling
// goroutine like the real one.
type fakeTB struct {
	testing.TB // unset: a call to a method not overridden panics

	mu       sync.Mutex
	errors   []string
	fatal    string
	cleanups []func()
}

func (f *fakeTB) Helper() {}

func (f *fakeTB) Cleanup(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cleanups = append(f.cleanups, fn)
}

func (f *fakeTB) Errorf(format string, args ...any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.errors = append(f.errors, fmt.Sprintf(format, args...))
}

func (f *fakeTB) Fatalf(format string, args ...any) {
	f.mu.Lock()
	f.fatal = fmt.Sprintf(format, args...)
	f.mu.Unlock()
	runtime.Goexit()
}

// run calls fn on its own goroutine, which a Fatalf may end, and waits.
func (f *fakeTB) run(fn func(tb testing.TB)) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn(f)
	}()
	<-done
}

// cleanup runs the registered cleanups, last first, as testing does.
func (f *fakeTB) cleanup() {
	f.mu.Lock()
	fns := slices.Clone(f.cleanups)
	f.cleanups = nil
	f.mu.Unlock()
	for _, fn := range slices.Backward(fns) {
		fn()
	}
}

func TestStartWriteSpecFails(t *testing.T) {
	noLeak(t)
	f := &fakeTB{}
	f.run(func(tb testing.TB) {
		acphosttest.Start(tb, filepath.Join(t.TempDir(), "missing"), acphost.Spec{Session: "s1"})
	})
	assert.Contains(t, f.fatal, "write spec")
	assert.Empty(t, f.cleanups, "no host was started")
}

func TestStartDirReadSpecFails(t *testing.T) {
	noLeak(t)
	f := &fakeTB{}
	f.run(func(tb testing.TB) { acphosttest.StartDir(tb, t.TempDir()) })
	assert.Contains(t, f.fatal, "read spec")
	assert.Empty(t, f.cleanups, "no host was started")
}

// An agent that cannot be started fails the test with the setup error.
func TestStartSpawnFailure(t *testing.T) {
	noLeak(t)
	dir := t.TempDir()
	f := &fakeTB{}
	f.run(func(tb testing.TB) {
		acphosttest.Start(tb, dir, acphost.Spec{
			Session: "s1", Command: filepath.Join(dir, "no-such-agent"), Dir: dir, GCRootDir: dir,
		})
	})
	f.cleanup()
	assert.Contains(t, f.fatal, "spawn failed")
	assert.Empty(t, f.errors)
}

// A host whose Main fails before it listens fails the test with Main's
// error, instead of waiting out StopTimeout.
func TestStartMainFails(t *testing.T) {
	noLeak(t)
	dir := t.TempDir()
	f := &fakeTB{}
	f.run(func(tb testing.TB) {
		// A listen address with no port is refused before anything starts.
		acphosttest.Start(tb, dir, acphost.Spec{
			Session: "s1", Command: agent(t, dir, "exec sleep 600"), Dir: dir, GCRootDir: dir, Listen: "not-an-address",
		})
	})
	f.cleanup()
	assert.Contains(t, f.fatal, "host:")
	assert.Empty(t, f.errors)
}

// An agent that exits at once may be gone before the first connect. Start
// returns either way, and the host's exit is recorded.
func TestStartAgentExitsAtOnce(t *testing.T) {
	noLeak(t)
	dir := t.TempDir()
	h := acphosttest.Start(t, dir, acphost.Spec{
		Session: "s1", Command: agent(t, dir, "exit 4"), Dir: dir, GCRootDir: dir,
	})
	ex, ok := h.Exit()
	require.True(t, ok)
	assert.Equal(t, 4, ex.ExitCode)
	require.NoError(t, h.Err())
}

// Stop reports a pid file it cannot remove.
func TestStopRemovePidFileFails(t *testing.T) {
	noLeak(t)
	dir := t.TempDir()
	f := &fakeTB{}
	f.run(func(tb testing.TB) {
		h := acphosttest.Start(tb, dir, acphost.Spec{
			Session: "s1", Command: agent(t, dir, "exec sleep 600"), Dir: dir, GCRootDir: dir, LeaseMS: 60_000,
		})
		h.Stop()
		// Stop removed the pid file. Put a directory with a file in it in
		// its place: removing that fails with something other than
		// "not exist".
		pid := filepath.Join(dir, proc.SupervisorPidFile)
		require.NoError(t, os.Mkdir(pid, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(pid, "x"), nil, 0o600))
		h.Stop()
	})
	f.cleanup()
	require.Len(t, f.errors, 2, "second Stop and the cleanup Stop")
	for _, e := range f.errors {
		assert.True(t, strings.Contains(e, "remove pid file"), e)
	}
}

// A host that does not stop within StopTimeout is reported. The agent
// ignores SIGTERM, so the host waits out its kill grace.
func TestStopTimeout(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for the host's kill grace")
	}
	noLeak(t)
	dir := t.TempDir()
	f := &fakeTB{}
	var h *acphosttest.Host
	f.run(func(tb testing.TB) {
		h = acphosttest.Start(tb, dir, acphost.Spec{
			Session: "s1", Command: agent(t, dir, "trap '' TERM; while :; do sleep 1; done"), Dir: dir, GCRootDir: dir, LeaseMS: 60_000,
		})
	})
	require.Empty(t, f.fatal)

	old := acphosttest.StopTimeout
	acphosttest.StopTimeout = 50 * time.Millisecond
	f.run(func(testing.TB) { h.Stop() })
	acphosttest.StopTimeout = old
	require.Len(t, f.errors, 1)
	assert.Contains(t, f.errors[0], "did not exit within")

	// The host goes down once the agent is killed after the grace period.
	<-h.Done()
	f.cleanup()
	assert.Len(t, f.errors, 1)
}
