package children

import (
	"bytes"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

func gone(pid int) bool {
	_, err := os.Stat("/proc/" + strconv.Itoa(pid))
	return os.IsNotExist(err)
}

// output runs cmd through Run, as the library does, and returns its
// stdout. The reaper leaves tracked pids to their Cmd; a bare
// cmd.Output() is untracked, so a running reaper can collect the child
// before Wait and Wait fails with "waitid: no child processes".
func output(cmd *exec.Cmd) ([]byte, error) {
	var buf bytes.Buffer
	cmd.Stdout = &buf
	err := Run(cmd)
	return buf.Bytes(), err
}

// Reap leaves a child that Start started for its Cmd, and reaps one
// that nothing waits for.
func TestReap(t *testing.T) {
	require.NoError(t, unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0))

	tracked := exec.Command("sh", "-c", "exit 0")
	require.NoError(t, Start(tracked))

	// An orphan: the subshell exits at once, and the sleep reparents to us.
	orphan := exec.Command("sh", "-c", "(sleep 0.1 & echo $!) ")
	out, err := output(orphan)
	require.NoError(t, err)
	opid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	require.NoError(t, err)

	// Both are zombies after a while; the tracked one must survive.
	require.Eventually(t, func() bool {
		Reap()
		return gone(opid)
	}, 5*time.Second, 20*time.Millisecond)
	time.Sleep(50 * time.Millisecond)
	Reap()
	assert.NoError(t, tracked.Wait(), "Wait lost its child to the reaper")
}

// A recorded pid that the kernel gave to another process is not tracked.
func TestTrackedPidReuse(t *testing.T) {
	pid := os.Getpid()
	_, _, started := procState(pid)
	require.NotZero(t, started)
	trackMu.Lock()
	tracked[pid] = started + 1
	trackMu.Unlock()
	assert.False(t, isTracked(pid))
	trackMu.Lock()
	tracked[pid] = started
	trackMu.Unlock()
	assert.True(t, isTracked(pid))
	trackMu.Lock()
	delete(tracked, pid)
	trackMu.Unlock()
}

// scanChildren finds a direct child through /proc, and only a child.
func TestScanChildren(t *testing.T) {
	cmd := exec.Command("sleep", "30")
	require.NoError(t, cmd.Start())
	done := false
	t.Cleanup(func() {
		if !done {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})

	pids := scanChildren()
	assert.Contains(t, pids, cmd.Process.Pid)
	assert.NotContains(t, pids, os.Getpid(), "not the process itself")
	for _, p := range pids {
		_, ppid, _ := procState(p)
		assert.Equal(t, os.Getpid(), ppid, "pid %d", p)
	}

	// A grandchild is not a child.
	gc := exec.Command("sh", "-c", "sleep 30 & echo $!; wait")
	out, err := gc.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, gc.Start())
	t.Cleanup(func() { _ = gc.Process.Kill(); _ = gc.Wait() })
	buf := make([]byte, 32)
	n, err := out.Read(buf)
	require.NoError(t, err)
	grand, err := strconv.Atoi(strings.TrimSpace(string(buf[:n])))
	require.NoError(t, err)
	t.Cleanup(func() { _ = unix.Kill(grand, unix.SIGKILL) })
	pids = scanChildren()
	assert.Contains(t, pids, gc.Process.Pid)
	assert.NotContains(t, pids, grand)

	// Once reaped it is gone from the list.
	require.NoError(t, cmd.Process.Kill())
	_ = cmd.Wait()
	done = true
	assert.NotContains(t, scanChildren(), cmd.Process.Pid)
}

func TestRun(t *testing.T) {
	assert.NoError(t, Run(exec.Command("sh", "-c", "exit 0")))

	err := Run(exec.Command("sh", "-c", "exit 3"))
	var ee *exec.ExitError
	require.ErrorAs(t, err, &ee)
	assert.Equal(t, 3, ee.ExitCode())

	assert.Error(t, Run(exec.Command("/nonexistent/acphost-cmd")), "a command that does not start")
}

func TestProcState(t *testing.T) {
	state, ppid, started := procState(os.Getpid())
	assert.Contains(t, "RS", string(state))
	assert.Equal(t, os.Getppid(), ppid)
	assert.NotZero(t, started)

	// A pid no process has: the documented "cannot be read" result.
	state, ppid, started = procState(1 << 30)
	assert.Zero(t, state)
	assert.Equal(t, -1, ppid)
	assert.Zero(t, started)
}

func TestChildPids(t *testing.T) {
	cmd := exec.Command("sleep", "30")
	require.NoError(t, cmd.Start())
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	pids, ok := childPids()
	if !ok {
		t.Skip("kernel has no /proc/<pid>/task/<tid>/children")
	}
	assert.Contains(t, pids, cmd.Process.Pid)
}

// The reaper collects an orphan without being asked, and stop returns.
func TestStartReaper(t *testing.T) {
	require.NoError(t, unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0))
	stop := StartReaper(slog.New(slog.DiscardHandler))
	stopped := false
	t.Cleanup(func() {
		if !stopped {
			stop()
		}
	})

	orphan := exec.Command("sh", "-c", "(sleep 0.1 & echo $!) ")
	out, err := output(orphan)
	require.NoError(t, err)
	opid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	require.NoError(t, err)
	// SIGCHLD wakes it when the orphan exits; the five second tick backs it up.
	require.Eventually(t, func() bool { return gone(opid) }, 10*time.Second, 20*time.Millisecond)

	stop()
	stopped = true
}

// TestHelperBlockOnStdin is the child of TestProcStateOddName, not a
// test: it skips unless the env var is set.
func TestHelperBlockOnStdin(t *testing.T) {
	if os.Getenv("ACPHOST_CHILDREN_HELPER") != "block" {
		t.Skip("helper for TestProcStateOddName")
	}
	_, _ = io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}

// procState on the stat line of a process whose name has spaces and
// parentheses: the parser must split after the last ')'.
func TestProcStateOddName(t *testing.T) {
	// The child is this test binary, not an external tool: it blocks on
	// stdin until the test ends, so it cannot exit early and show up as
	// a zombie (#475).
	exe, err := os.Executable()
	require.NoError(t, err)
	// The kernel takes the name from the file name exec was given, cut
	// to 15 bytes.
	link := t.TempDir() + "/a b) (c) S 1 2"
	require.NoError(t, os.Symlink(exe, link))
	cmd := exec.Command(link, "-test.run=^TestHelperBlockOnStdin$")
	cmd.Env = append(os.Environ(), "ACPHOST_CHILDREN_HELPER=block")
	stdin, err := cmd.StdinPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	t.Cleanup(func() { _ = stdin.Close(); _ = cmd.Process.Kill(); _ = cmd.Wait() })

	b, err := os.ReadFile("/proc/" + strconv.Itoa(cmd.Process.Pid) + "/stat")
	require.NoError(t, err)
	require.Contains(t, string(b), "(a b) (c) S 1 2)", "the name holds spaces and ')'")

	state, ppid, started := procState(cmd.Process.Pid)
	assert.Contains(t, "RS", string(state))
	assert.Equal(t, os.Getpid(), ppid)
	assert.NotZero(t, started)
}

// A child that exited and was not waited for is a zombie: procState
// reads 'Z' and childPids lists it. Once waited for, the pid is gone.
func TestProcStateZombieAndGone(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not on PATH")
	}
	cmd := exec.Command(sh, "-c", "exit 0")
	require.NoError(t, cmd.Start())
	t.Cleanup(func() { _ = cmd.Wait() })
	pid := cmd.Process.Pid

	require.Eventually(t, func() bool {
		st, _, _ := procState(pid)
		return st == 'Z'
	}, 5*time.Second, 5*time.Millisecond)
	state, ppid, started := procState(pid)
	assert.Equal(t, byte('Z'), state)
	assert.Equal(t, os.Getpid(), ppid)
	assert.NotZero(t, started)

	if pids, ok := childPids(); ok {
		assert.Contains(t, pids, pid, "a zombie is still a child")
	}
	assert.Contains(t, zombieChildren(), pid)

	require.NoError(t, cmd.Wait())
	state, ppid, started = procState(pid)
	assert.Zero(t, state)
	assert.Equal(t, -1, ppid)
	assert.Zero(t, started)
	if pids, ok := childPids(); ok {
		assert.NotContains(t, pids, pid, "a reaped child is not listed")
	}
}
