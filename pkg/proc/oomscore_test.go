package proc

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/gfx-labs/acphost/pkg/reexec"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOOMWrap(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not on PATH")
	}
	cmd := exec.Command(sh, "-c", "true")
	require.NoError(t, oomWrap(cmd))
	assert.Equal(t, "/proc/self/exe", cmd.Path)
	assert.Equal(t, []string{reexec.Oom, "1000", sh, sh, "-c", "true"}, cmd.Args)
}

// A command that cannot start is left alone, so Start reports its own
// error and not an exit 127 from the helper.
func TestOOMWrapLeavesBrokenCommand(t *testing.T) {
	plain := filepath.Join(t.TempDir(), "plain")
	require.NoError(t, os.WriteFile(plain, nil, 0o600))
	for name, cmd := range map[string]*exec.Cmd{
		"lookup failed": exec.Command("acphost-no-such-command"),
		"missing path":  exec.Command("/nonexistent/acphost-cmd"),
		"not exec":      exec.Command(plain),
	} {
		path, args := cmd.Path, append([]string(nil), cmd.Args...)
		require.NoError(t, oomWrap(cmd), name)
		assert.Equal(t, path, cmd.Path, name)
		assert.Equal(t, args, cmd.Args, name)
	}
}

func TestOOMWrapNeedsMaybeChild(t *testing.T) {
	old := reexec.SetCalled(false)
	t.Cleanup(func() { reexec.SetCalled(old) })
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not on PATH")
	}
	assert.ErrorIs(t, oomWrap(exec.Command(sh)), ErrNoMaybeChild)
}
