package proc

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/gfx-labs/acphost/pkg/hostenv"
	"github.com/gfx-labs/acphost/pkg/reexec"
	"github.com/gfx-labs/acphost/pkg/sandbox"
	"github.com/gfx-labs/acphost/pkg/userns"
	"github.com/gfx-labs/acphost/pkg/xerr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

func TestSandboxWithEnv(t *testing.T) {
	for _, tc := range []struct {
		name  string
		env   []string
		extra []string
		want  []string
	}{
		{"no env keeps the args", nil, []string{"--unshare-net"}, []string{"--unshare-net"}},
		{"no env, no args", nil, nil, []string{}},
		{"one pair", []string{"A=1"}, nil, []string{"--setenv", "A", "1"}},
		{
			"env comes before the existing args",
			[]string{"A=1", "B=2"},
			[]string{"--unshare-net"},
			[]string{"--setenv", "A", "1", "--setenv", "B", "2", "--unshare-net"},
		},
		{"empty value", []string{"A="}, nil, []string{"--setenv", "A", ""}},
		{"value holds =", []string{"A=b=c"}, nil, []string{"--setenv", "A", "b=c"}},
		{"entry without = is dropped", []string{"NOEQ", "A=1"}, nil, []string{"--setenv", "A", "1"}},
		{"empty key is kept", []string{"=v"}, nil, []string{"--setenv", "", "v"}},
		// bwrap applies --setenv in order, so the last one wins.
		{
			"duplicate keys keep their order",
			[]string{"A=1", "A=2"},
			nil,
			[]string{"--setenv", "A", "1", "--setenv", "A", "2"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := sandbox.Sandbox{Network: "none", ExtraArgs: append([]string(nil), tc.extra...)}
			orig := append([]string(nil), in.ExtraArgs...)
			got := sandboxWithEnv(in, tc.env)
			assert.Equal(t, tc.want, append([]string{}, got.ExtraArgs...))
			assert.Equal(t, "none", got.Network, "other fields are unchanged")
			assert.Equal(t, orig, in.ExtraArgs, "the caller's args are not modified")
		})
	}
}

// fakeNsenter puts an executable named nsenter alone on PATH. joinPrefix
// only looks it up, so the file need not run.
func fakeNsenter(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "nsenter")
	require.NoError(t, os.WriteFile(p, []byte("#!/bin/false\n"), 0o755)) //nolint:gosec // the fake must be executable
	t.Setenv("PATH", dir)
	return p
}

func TestJoinPrefix(t *testing.T) {
	nsenter := fakeNsenter(t)
	dir := t.TempDir()
	// Regular files stand in for /proc/<pid>/ns/*: joinPrefix only stats them.
	file := func(name string) (string, string) {
		p := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(p, nil, 0o600))
		var st syscall.Stat_t
		require.NoError(t, syscall.Stat(p, &st))
		return p, fmt.Sprintf("%s:[%d]", name, st.Ino)
	}
	net, netNS := file("net")
	user, userNS := file("user")
	mnt, mntNS := file("mnt")
	pid, _ := file("pid")

	t.Run("empty join", func(t *testing.T) {
		argv, applied, err := joinPrefix(nil, "")
		require.NoError(t, err)
		assert.Equal(t, []string{nsenter, "--"}, argv)
		assert.Empty(t, applied)
	})
	t.Run("one namespace", func(t *testing.T) {
		argv, applied, err := joinPrefix(map[string]string{"net": net}, "")
		require.NoError(t, err)
		assert.Equal(t, []string{nsenter, "--net=" + net, "--"}, argv)
		assert.Equal(t, map[string]JoinApplied{"net": {Path: net, NS: netNS}}, applied)
	})
	t.Run("joined in JoinTypes order, not map order", func(t *testing.T) {
		j := map[string]string{"mnt": mnt, "net": net, "user": user}
		argv, applied, err := joinPrefix(j, "")
		require.NoError(t, err)
		assert.Equal(t, []string{nsenter, "--user=" + user, "--net=" + net, "--mount=" + mnt, "--preserve-credentials", "--"}, argv)
		assert.Equal(t, map[string]JoinApplied{
			"user": {Path: user, NS: userNS}, "net": {Path: net, NS: netNS}, "mnt": {Path: mnt, NS: mntNS},
		}, applied)
	})
	t.Run("credentials kept only with user", func(t *testing.T) {
		argv, _, err := joinPrefix(map[string]string{"net": net, "mnt": mnt}, "")
		require.NoError(t, err)
		assert.NotContains(t, argv, "--preserve-credentials")
	})
	t.Run("pid uses the pid flag", func(t *testing.T) {
		argv, _, err := joinPrefix(map[string]string{"pid": pid}, "")
		require.NoError(t, err)
		assert.Equal(t, []string{nsenter, "--pid=" + pid, "--"}, argv)
	})
	t.Run("wdns goes last before the separator", func(t *testing.T) {
		argv, _, err := joinPrefix(map[string]string{"user": user, "mnt": mnt}, "/work")
		require.NoError(t, err)
		assert.Equal(t, []string{nsenter, "--user=" + user, "--mount=" + mnt, "--preserve-credentials", "--wdns=/work", "--"}, argv)
	})
	t.Run("unknown type is ignored", func(t *testing.T) {
		argv, applied, err := joinPrefix(map[string]string{"time": net, "net": net}, "")
		require.NoError(t, err)
		assert.Equal(t, []string{nsenter, "--net=" + net, "--"}, argv)
		assert.Len(t, applied, 1)
	})
	t.Run("missing path", func(t *testing.T) {
		gone := filepath.Join(dir, "gone")
		argv, applied, err := joinPrefix(map[string]string{"net": net, "ipc": gone}, "")
		require.ErrorIs(t, err, os.ErrNotExist)
		assert.ErrorContains(t, err, "join.ipc")
		var perm *xerr.PermanentError
		assert.ErrorAs(t, err, &perm)
		assert.Nil(t, argv)
		assert.Nil(t, applied)
	})
	t.Run("empty path", func(t *testing.T) {
		_, _, err := joinPrefix(map[string]string{"uts": ""}, "")
		require.ErrorContains(t, err, "join.uts")
	})
	t.Run("no nsenter", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		argv, applied, err := joinPrefix(map[string]string{"net": net}, "")
		require.Error(t, err)
		assert.ErrorContains(t, err, "join:")
		var perm *xerr.PermanentError
		assert.ErrorAs(t, err, &perm)
		assert.Nil(t, argv)
		assert.Nil(t, applied)
	})
}

func TestRootModeArgs(t *testing.T) {
	exe, err := os.Readlink("/proc/self/exe")
	require.NoError(t, err)
	u := userns.User{UID: 1000, GID: 100, Groups: []int{5, 27}}
	got, err := rootModeArgs(u)
	require.NoError(t, err)
	assert.Equal(t, []string{
		"--cap-drop", "ALL", "--cap-add", "CAP_SETUID", "--cap-add", "CAP_SETGID",
		"--ro-bind", exe, reexec.UsernsInit,
		"--setenv", reexec.UsernsInitEnv, "1000:100:5,27",
	}, got)

	got, err = rootModeArgs(userns.User{UID: 7, GID: 8})
	require.NoError(t, err)
	assert.Equal(t, "7:8:", got[len(got)-1], "no groups")
	assert.Equal(t, reexec.UsernsInitEnv, got[len(got)-2])
}

// subIDs points the subuid and subgid paths at files holding the given
// text.
func subIDs(t *testing.T, subuid, subgid string) {
	t.Helper()
	dir := t.TempDir()
	oldU, oldG := hostenv.SubUIDPath, hostenv.SubGIDPath
	t.Cleanup(func() { hostenv.SubUIDPath, hostenv.SubGIDPath = oldU, oldG })
	hostenv.SubUIDPath, hostenv.SubGIDPath = filepath.Join(dir, "subuid"), filepath.Join(dir, "subgid")
	require.NoError(t, os.WriteFile(hostenv.SubUIDPath, []byte(subuid), 0o600))
	require.NoError(t, os.WriteFile(hostenv.SubGIDPath, []byte(subgid), 0o600))
}

func newCmd(path string, args ...string) *exec.Cmd {
	cmd := exec.Command(path, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{}
	return cmd
}

// selfUser is the caller's own ids: Maps accepts them with no subid
// ranges.
func selfUser() userns.User {
	return userns.User{UID: 0, GID: 0, MapUID: os.Geteuid(), MapGID: os.Getegid()}
}

func TestUsernsCommandErrors(t *testing.T) {
	t.Run("host binary without MaybeChild", func(t *testing.T) {
		old := reexec.SetCalled(false)
		t.Cleanup(func() { reexec.SetCalled(old) })
		cmd := newCmd("true")
		start, applied, err := usernsCommand(cmd, selfUser(), false)
		require.ErrorIs(t, err, reexec.ErrNotCalled)
		assert.Nil(t, start)
		assert.Nil(t, applied)
		assert.Equal(t, "true", cmd.Args[0], "cmd is untouched")
	})
	t.Run("subuid unreadable", func(t *testing.T) {
		subIDs(t, "", "")
		// A directory opens but does not read.
		hostenv.SubUIDPath = t.TempDir()
		_, _, err := usernsCommand(newCmd("true"), selfUser(), false)
		require.Error(t, err)
		assert.ErrorContains(t, err, "user: "+hostenv.SubUIDPath)
		var perm *xerr.PermanentError
		assert.ErrorAs(t, err, &perm)
	})
	t.Run("subgid unreadable", func(t *testing.T) {
		subIDs(t, "", "")
		hostenv.SubGIDPath = t.TempDir()
		_, _, err := usernsCommand(newCmd("true"), selfUser(), false)
		require.Error(t, err)
		assert.ErrorContains(t, err, "user: "+hostenv.SubGIDPath)
	})
	t.Run("malformed subuid", func(t *testing.T) {
		subIDs(t, "garbage\n", "")
		_, _, err := usernsCommand(newCmd("true"), selfUser(), false)
		require.ErrorContains(t, err, "want owner:start:count")
	})
	t.Run("map_uid the caller cannot map", func(t *testing.T) {
		subIDs(t, "", "")
		u := selfUser()
		u.MapUID = os.Geteuid() + 12345
		cmd := newCmd("true")
		_, applied, err := usernsCommand(cmd, u, false)
		require.ErrorContains(t, err, "map_uid")
		var perm *xerr.PermanentError
		assert.ErrorAs(t, err, &perm)
		assert.Nil(t, applied)
		assert.Equal(t, "true", cmd.Args[0], "cmd is untouched")
	})
	t.Run("negative id", func(t *testing.T) {
		subIDs(t, "", "")
		u := selfUser()
		u.UID = -1
		_, _, err := usernsCommand(newCmd("true"), u, false)
		require.ErrorContains(t, err, "negative id")
	})
	t.Run("root mode does not apply", func(t *testing.T) {
		subIDs(t, "", "")
		// The agent is already root inside: RootMaps reports false.
		cmd := newCmd("true")
		start, applied, err := usernsCommand(cmd, selfUser(), true)
		require.ErrorContains(t, err, "root mode does not apply")
		assert.Nil(t, start)
		assert.Nil(t, applied)
		assert.Equal(t, "true", cmd.Args[0], "cmd is untouched")
	})
}

func TestUsernsCommandRewritesCmd(t *testing.T) {
	subIDs(t, "", "")
	truePath, err := exec.LookPath("true")
	if err != nil {
		t.Skip("no true on PATH")
	}
	t.Run("resolved command", func(t *testing.T) {
		cmd := newCmd(truePath, "a", "b")
		cmd.SysProcAttr.Cloneflags = syscall.CLONE_NEWNS
		start, applied, err := usernsCommand(cmd, selfUser(), false)
		require.NoError(t, err)
		require.NotNil(t, start)
		assert.NotNil(t, applied)
		assert.Equal(t, "/proc/self/exe", cmd.Path)
		assert.Equal(t, []string{reexec.Userns, truePath, "a", "b"}, cmd.Args)
		assert.NoError(t, cmd.Err)
		assert.Equal(t, uintptr(syscall.CLONE_NEWNS|syscall.CLONE_NEWUSER), cmd.SysProcAttr.Cloneflags, "existing flags stay")
		assert.Equal(t, []uintptr{unix.CAP_SETUID, unix.CAP_SETGID}, cmd.SysProcAttr.AmbientCaps, "the helper keeps the caps to switch ids")
	})
	t.Run("ambient caps are appended", func(t *testing.T) {
		cmd := newCmd(truePath)
		cmd.SysProcAttr.AmbientCaps = []uintptr{unix.CAP_NET_RAW}
		_, _, err := usernsCommand(cmd, selfUser(), false)
		require.NoError(t, err)
		assert.Equal(t, []uintptr{unix.CAP_NET_RAW, unix.CAP_SETUID, unix.CAP_SETGID}, cmd.SysProcAttr.AmbientCaps)
	})
	t.Run("command that does not resolve", func(t *testing.T) {
		cmd := newCmd("no-such-command-435")
		require.Error(t, cmd.Err)
		_, _, err := usernsCommand(cmd, selfUser(), false)
		require.NoError(t, err, "the helper looks it up again and reports it")
		assert.NoError(t, cmd.Err, "the lookup error is cleared")
		assert.Equal(t, []string{reexec.Userns, "no-such-command-435"}, cmd.Args)
	})
	t.Run("root mode", func(t *testing.T) {
		self := os.Geteuid()
		// A mapped uid from the caller's subuid range: root mode maps
		// the caller as root next to it.
		subIDs(t, fmt.Sprintf("%d:200000:65536\n", self), "")
		u := userns.User{UID: 1000, GID: 0, MapUID: 200000, MapGID: os.Getegid()}
		cmd := newCmd(truePath)
		_, applied, err := usernsCommand(cmd, u, true)
		require.NoError(t, err)
		assert.Equal(t, []string{fmt.Sprintf("0 %d 1", self), "1000 200000 1"}, applied.UIDMap)
		assert.NotEmpty(t, applied.GIDMap)
		assert.Equal(t, uintptr(syscall.CLONE_NEWUSER), cmd.SysProcAttr.Cloneflags)
		assert.Empty(t, cmd.SysProcAttr.AmbientCaps, "root mode keeps full caps without ambient ones")
	})
}

// fakeMapTools puts newuidmap and newgidmap on PATH as links to this test
// binary, which TestMain makes exit with code.
func fakeMapTools(t *testing.T, code int) {
	t.Helper()
	exe, err := os.Executable()
	require.NoError(t, err)
	dir := t.TempDir()
	for _, n := range []string{"newuidmap", "newgidmap"} {
		require.NoError(t, os.Symlink(exe, filepath.Join(dir, n)))
	}
	t.Setenv("PATH", dir)
	t.Setenv("PROC_TEST_MAPTOOL_EXIT", fmt.Sprint(code))
}

// startable makes cmd runnable without a new user namespace: no clone
// flag and no ambient caps, so the helper runs as the caller and its id
// switch is a no-op.
func startable(cmd *exec.Cmd) {
	cmd.SysProcAttr.Cloneflags = 0
	cmd.SysProcAttr.AmbientCaps = nil
}

func TestUsernsCommandStart(t *testing.T) {
	subIDs(t, "", "")
	truePath, err := exec.LookPath("true")
	if err != nil {
		t.Skip("no true on PATH")
	}
	u := userns.User{UID: os.Geteuid(), GID: os.Getegid(), MapUID: os.Geteuid(), MapGID: os.Getegid()}

	t.Run("maps, then releases the helper to exec the command", func(t *testing.T) {
		cmd := newCmd(truePath)
		start, _, err := usernsCommand(cmd, u, false)
		require.NoError(t, err)
		startable(cmd)
		fakeMapTools(t, 0)
		require.NoError(t, start())
		require.NoError(t, cmd.Wait(), "the helper execs true")
	})
	t.Run("map tool missing", func(t *testing.T) {
		cmd := newCmd(truePath)
		start, _, err := usernsCommand(cmd, u, false)
		require.NoError(t, err)
		startable(cmd)
		t.Setenv("PATH", t.TempDir())
		err = start()
		require.ErrorContains(t, err, "user: newuidmap")
		var perm *xerr.PermanentError
		assert.ErrorAs(t, err, &perm)
		// start already waited for the helper, which exited on EOF.
		assert.NotNil(t, cmd.ProcessState)
	})
	t.Run("map tool fails", func(t *testing.T) {
		cmd := newCmd(truePath)
		start, _, err := usernsCommand(cmd, u, false)
		require.NoError(t, err)
		startable(cmd)
		fakeMapTools(t, 1)
		err = start()
		require.ErrorContains(t, err, "user: newuidmap")
		assert.NotNil(t, cmd.ProcessState)
	})
	t.Run("helper gone before the release", func(t *testing.T) {
		cmd := newCmd(truePath)
		start, _, err := usernsCommand(cmd, u, false)
		require.NoError(t, err)
		startable(cmd)
		// Run true itself, which never reads the config. The fake
		// newuidmap returns once it has exited, so the write finds the
		// pipe closed.
		cmd.Path, cmd.Args = truePath, []string{"true"}
		fakeMapTools(t, 0)
		t.Setenv("PROC_TEST_MAPTOOL_WAIT_ZOMBIE", "1")
		err = start()
		require.ErrorContains(t, err, "release agent")
		assert.NotNil(t, cmd.ProcessState, "start waited for the helper")
	})
	t.Run("helper does not start", func(t *testing.T) {
		cmd := newCmd(truePath)
		start, _, err := usernsCommand(cmd, u, false)
		require.NoError(t, err)
		startable(cmd)
		cmd.Path = filepath.Join(t.TempDir(), "gone")
		err = start()
		require.Error(t, err)
		assert.True(t, errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOENT), "%v", err)
	})
}
