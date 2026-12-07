package acphost

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gfx-labs/acphost/pkg/reexec"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// needUnshareUser skips unless a child can unshare a user namespace.
// Pin needs only that: no nsenter, newuidmap or bwrap.
func needUnshareUser(t *testing.T) {
	t.Helper()
	c := exec.Command("true")
	c.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWUSER}
	if err := c.Run(); err != nil {
		t.Skipf("user namespaces do not work here: %v", err)
	}
}

func holderPid(t *testing.T, path string) int {
	t.Helper()
	rest, ok := strings.CutPrefix(path, "/proc/")
	require.True(t, ok, path)
	pid, _, _ := strings.Cut(rest, "/")
	n, err := strconv.Atoi(pid)
	require.NoError(t, err, path)
	return n
}

func TestPinUnknownType(t *testing.T) {
	p, err := Pin("net", "bogus")
	require.Error(t, err)
	assert.Contains(t, err.Error(), `unknown namespace type "bogus"`)
	assert.Nil(t, p)
}

func TestPinNeedsMaybeChild(t *testing.T) {
	old := reexec.SetCalled(false)
	defer reexec.SetCalled(old)
	p, err := Pin("user")
	assert.ErrorIs(t, err, reexec.ErrNotCalled)
	assert.Nil(t, p)
}

func TestPinUserAndClose(t *testing.T) {
	needUnshareUser(t)
	p, err := Pin("user")
	if err != nil {
		t.Skipf("pin: %v", err)
	}
	closed := false
	t.Cleanup(func() {
		if !closed {
			_ = p.Close()
		}
	})

	path := p.Paths["user"]
	pid := holderPid(t, path)
	assert.Equal(t, "/proc/"+strconv.Itoa(pid)+"/ns/user", path)
	assert.Len(t, p.Paths, 1)
	ours, err := os.Readlink("/proc/self/ns/user")
	require.NoError(t, err)
	theirs, err := os.Readlink(path)
	require.NoError(t, err)
	assert.NotEqual(t, ours, theirs, "the holder has its own user namespace")

	// Close ends the holder by closing its stdin, and reaps it.
	require.NoError(t, p.Close())
	closed = true
	_, err = os.Stat("/proc/" + strconv.Itoa(pid))
	assert.True(t, os.IsNotExist(err), "holder %d still there: %v", pid, err)

	// A second Close fails, and does not hang on the dead holder.
	done := make(chan error, 1)
	go func() { done <- p.Close() }()
	select {
	case err := <-done:
		require.Error(t, err)
		assert.Contains(t, err.Error(), "pin:")
	case <-time.After(10 * time.Second):
		t.Fatal("second Close hangs")
	}
}

// Without root Pin adds a user namespace to whatever else is asked for.
func TestPinAddsUserNamespace(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root needs no user namespace")
	}
	needUnshareUser(t)
	p, err := Pin("uts")
	if err != nil {
		t.Skipf("pin: %v", err)
	}
	t.Cleanup(func() { _ = p.Close() })
	assert.Contains(t, p.Paths, "uts")
	assert.Contains(t, p.Paths, "user")
	assert.Len(t, p.Paths, 2)
}

// A holder that died on its own makes Close report it.
func TestPinCloseHolderKilled(t *testing.T) {
	needUnshareUser(t)
	p, err := Pin("user")
	if err != nil {
		t.Skipf("pin: %v", err)
	}
	pid := holderPid(t, p.Paths["user"])
	require.NoError(t, syscall.Kill(pid, syscall.SIGKILL))
	err = p.Close()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "pin:")
}
