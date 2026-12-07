package proc_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gfx-labs/acphost/pkg/cgroup"
	"github.com/gfx-labs/acphost/pkg/proc"
	"github.com/gfx-labs/acphost/pkg/xerr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLimitsDir(t *testing.T) {
	for _, tc := range []struct {
		name string
		c    proc.CgroupApplied
		want string
	}{
		{"cgroupfs has no leaf", proc.CgroupApplied{Dir: "/sys/fs/cgroup/s"}, "/sys/fs/cgroup/s"},
		{"systemd leaf wins", proc.CgroupApplied{Dir: "/sys/fs/cgroup/s.scope", Leaf: "/sys/fs/cgroup/s.scope/cmd"}, "/sys/fs/cgroup/s.scope/cmd"},
		{"empty", proc.CgroupApplied{}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, tc.c.LimitsDir())
		})
	}
}

func TestStartStdin(t *testing.T) {
	var out strings.Builder
	p, err := proc.Start(context.Background(), proc.Spec{Command: "cat", Dir: t.TempDir()},
		proc.Stdin(strings.NewReader("from stdin\n")), proc.Stdout(&out))
	require.NoError(t, err)
	ex, err := p.Wait()
	require.NoError(t, err)
	assert.Equal(t, 0, ex.ExitCode)
	assert.Equal(t, "from stdin\n", out.String())
}

type errReader struct{ err error }

func (r errReader) Read([]byte) (int, error) { return 0, r.err }

// A failing stdin reader ends the copy, which closes the command's stdin
// pipe; Wait reports the read error and the same result again on a
// second call.
func TestStartStdinReadError(t *testing.T) {
	boom := errors.New("boom")
	p, err := proc.Start(context.Background(), proc.Spec{Command: "cat", Dir: t.TempDir()},
		proc.Stdin(errReader{boom}))
	require.NoError(t, err)
	ex, err := p.Wait()
	assert.ErrorIs(t, err, boom)
	assert.Equal(t, 0, ex.ExitCode)
	ex2, err2 := p.Wait()
	assert.Equal(t, ex, ex2)
	assert.Equal(t, err, err2)
}

func TestStartCommandNotFound(t *testing.T) {
	p, err := proc.Start(context.Background(), proc.Spec{Command: "acphost-no-such-command", Dir: t.TempDir()})
	require.Error(t, err)
	assert.Nil(t, p)
}

func TestStartBadWorkingDir(t *testing.T) {
	p, err := proc.Start(context.Background(), proc.Spec{Command: "sh", Args: []string{"-c", "exit 0"}, Dir: filepath.Join(t.TempDir(), "gone")})
	require.Error(t, err)
	assert.Nil(t, p)
}

func TestStartCgroupFailures(t *testing.T) {
	t.Run("bad session name", func(t *testing.T) {
		parent := t.TempDir()
		for _, name := range []string{"", ".", "..", "a/b"} {
			p, err := proc.Start(context.Background(), proc.Spec{
				Command: "sh", Args: []string{"-c", "exit 0"}, Dir: t.TempDir(), Cgroup: &cgroup.Cgroup{Parent: parent}, Name: name,
			})
			var pe *xerr.PermanentError
			require.ErrorAs(t, err, &pe, "name %q", name)
			assert.Nil(t, p)
		}
		ents, err := os.ReadDir(parent)
		require.NoError(t, err)
		assert.Empty(t, ents)
	})

	t.Run("missing parent dir", func(t *testing.T) {
		p, err := proc.Start(context.Background(), proc.Spec{
			Command: "sh", Args: []string{"-c", "exit 0"}, Dir: t.TempDir(),
			Cgroup: &cgroup.Cgroup{Parent: filepath.Join(t.TempDir(), "no", "such")}, Name: "s",
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "cgroup")
		assert.Nil(t, p)
	})

	t.Run("limit file cannot be written", func(t *testing.T) {
		// A directory where the limit file goes makes the write fail
		// after the cgroup dir exists, for root too.
		parent := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(parent, "s", "pids.max"), 0o755))
		p, err := proc.Start(context.Background(), proc.Spec{
			Command: "sh", Args: []string{"-c", "exit 0"}, Dir: t.TempDir(), Cgroup: &cgroup.Cgroup{Parent: parent, PidsMax: 8}, Name: "s",
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "pids.max")
		assert.Nil(t, p)
	})

	t.Run("parent is not a cgroup", func(t *testing.T) {
		// A temp dir has no cgroup.controllers. The cgroup dir is made,
		// but the clone into it fails, and Start removes it again.
		parent := t.TempDir()
		_, err := os.Stat(filepath.Join(parent, "cgroup.controllers"))
		require.True(t, os.IsNotExist(err))
		p, err := proc.Start(context.Background(), proc.Spec{
			Command: "sh", Args: []string{"-c", "exit 0"}, Dir: t.TempDir(), Cgroup: &cgroup.Cgroup{Parent: parent}, Name: "s",
		})
		require.Error(t, err)
		assert.Nil(t, p)
		_, err = os.Stat(filepath.Join(parent, "s"))
		assert.True(t, os.IsNotExist(err), "session dir left behind: %v", err)
	})
}

func TestCgroupDirEmptyWithoutCgroup(t *testing.T) {
	p, err := proc.Start(context.Background(), proc.Spec{Command: "sh", Args: []string{"-c", "exit 0"}, Dir: t.TempDir()})
	require.NoError(t, err)
	_, err = p.Wait()
	require.NoError(t, err)
	assert.Empty(t, p.CgroupDir())
	assert.Nil(t, p.Isolation().Cgroup)
}

func TestCgroupDirIsSessionDir(t *testing.T) {
	parent := needCgroup(t)
	p, err := proc.Start(context.Background(), proc.Spec{
		Command: "sh", Args: []string{"-c", "exit 0"}, Dir: t.TempDir(), Cgroup: &cgroup.Cgroup{Parent: parent, PidsMax: 64}, Name: "dir",
	})
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(parent, "dir"), p.CgroupDir())
	assert.Equal(t, p.CgroupDir(), p.Isolation().Cgroup.LimitsDir())
	_, err = p.Wait()
	require.NoError(t, err)
}
