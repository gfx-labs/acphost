package reexec

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The helpers re-exec the test binary with argv[0] set to the helper
// name, so TestMain must hand control to MaybeChild first.
func TestMain(m *testing.M) {
	MaybeChild()
	os.Exit(m.Run())
}

// result is how a re-executed child ended.
type result struct {
	out  string
	code int
	sig  syscall.Signal
}

// run re-execs this test binary as argv[0] with args after it. extra
// are passed from fd 3 on. The child never reaches m.Run: every argv[0]
// used here is a helper that ends the process.
func run(t *testing.T, argv0 string, env []string, extra []*os.File, args ...string) result {
	t.Helper()
	exe, err := os.Executable()
	require.NoError(t, err)
	cmd := exec.Command(exe, args...)
	cmd.Args[0] = argv0
	// A child built with -cover writes its counters to GOCOVERDIR when
	// it calls os.Exit, and warns on stderr when the variable is unset.
	// Forward the caller's dir so the data can be collected
	// (docs/notes/366-reexec-coverage.md); else send it to a temp dir.
	covdir := os.Getenv("GOCOVERDIR")
	if covdir == "" {
		covdir = t.TempDir()
	}
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "GOCOVERDIR=" + covdir}, env...)
	cmd.ExtraFiles = extra
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err = cmd.Run()
	res := result{out: buf.String()}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		res.code = ee.ExitCode()
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			res.sig = ws.Signal()
		}
		return res
	}
	require.NoError(t, err)
	return res
}

func needTool(t *testing.T, name string) string {
	t.Helper()
	p, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("%s not on PATH", name)
	}
	return p
}

// pipeWith returns a read end already holding s, closed on the write
// side so the child sees EOF after it.
func pipeWith(t *testing.T, s string) *os.File {
	t.Helper()
	r, w, err := os.Pipe()
	require.NoError(t, err)
	_, err = w.WriteString(s)
	require.NoError(t, err)
	require.NoError(t, w.Close())
	t.Cleanup(func() { _ = r.Close() })
	return r
}

func TestParseInitEnv(t *testing.T) {
	tests := []struct {
		name string
		in   string
		ok   bool
		want UsernsConfig
	}{
		{"ids only", "1000:100:", true, UsernsConfig{UID: 1000, GID: 100}},
		{"one group", "0:0:5", true, UsernsConfig{Groups: []int{5}}},
		{"groups", "10:20:3,4,5", true, UsernsConfig{UID: 10, GID: 20, Groups: []int{3, 4, 5}}},
		{"empty", "", false, UsernsConfig{}},
		{"too few fields", "1:2", false, UsernsConfig{}},
		{"too many fields", "1:2:3:4", false, UsernsConfig{}},
		{"bad uid", "x:2:", false, UsernsConfig{}},
		{"bad gid", "1:y:", false, UsernsConfig{}},
		{"bad group", "1:2:3,z", false, UsernsConfig{UID: 1, GID: 2, Groups: []int{3}}},
		{"empty group in list", "1:2:3,,4", false, UsernsConfig{UID: 1, GID: 2, Groups: []int{3}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var u UsernsConfig
			assert.Equal(t, tt.ok, parseInitEnv(tt.in, &u))
			if tt.ok {
				assert.Equal(t, tt.want, u)
			}
		})
	}
}

func TestInitEnvRoundTrip(t *testing.T) {
	for _, groups := range [][]int{nil, {7}, {1, 2, 3}} {
		s := InitEnv(1001, 1002, groups)
		var u UsernsConfig
		require.True(t, parseInitEnv(s, &u), s)
		assert.Equal(t, 1001, u.UID)
		assert.Equal(t, 1002, u.GID)
		assert.Equal(t, groups, u.Groups)
	}
	assert.Equal(t, "1:2:", InitEnv(1, 2, nil))
	assert.Equal(t, "1:2:3,4", InitEnv(1, 2, []int{3, 4}))
}

func TestCredState(t *testing.T) {
	s := credState()
	for _, want := range []string{"Uid:", "Gid:", "CapEff:", "uid_map:", "gid_map:", "setgroups:"} {
		assert.Contains(t, s, want)
	}
	assert.NotContains(t, s, "\n")
}

func TestCheckAndSetCalled(t *testing.T) {
	old := SetCalled(false)
	t.Cleanup(func() { SetCalled(old) })
	assert.ErrorIs(t, Check(), ErrNotCalled)
	_, _, _, _, err := PdeathWrap([]string{"true"})
	assert.ErrorIs(t, err, ErrNotCalled)
	assert.False(t, SetCalled(true))
	assert.NoError(t, Check())
}

func TestPdeathWrap(t *testing.T) {
	old := SetCalled(true)
	t.Cleanup(func() { SetCalled(old) })
	path, argv, r, w, err := PdeathWrap([]string{"echo", "hi"})
	require.NoError(t, err)
	t.Cleanup(func() { _ = r.Close(); _ = w.Close() })
	assert.Equal(t, "/proc/self/exe", path)
	assert.Equal(t, []string{Pdeath, "echo", "hi"}, argv)
	require.NoError(t, w.Close())
	var cfg PdeathConfig
	ok, err := readConfig(int(r.Fd()), &cfg)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, os.Getpid(), cfg.Parent)
}

func TestConfigPipe(t *testing.T) {
	r, w, err := ConfigPipe(PdeathConfig{Parent: 42})
	require.NoError(t, err)
	require.NoError(t, w.Close())
	// ReadConfig closes the fd it is given, so give it a dup.
	fd, err := syscall.Dup(int(r.Fd()))
	require.NoError(t, err)
	_ = r.Close()
	var cfg PdeathConfig
	ok, err := ReadConfig(fd, &cfg)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, 42, cfg.Parent)

	_, _, err = ConfigPipe(make(chan int))
	assert.Error(t, err, "a value that is not JSON is refused")
}

func openFds(t *testing.T) int {
	t.Helper()
	ents, err := os.ReadDir("/proc/self/fd")
	require.NoError(t, err)
	return len(ents)
}

func TestConfigPipeTable(t *testing.T) {
	type payload struct {
		Name string `json:"name"`
		N    int    `json:"n"`
	}
	for _, tc := range []struct {
		name    string
		in      any
		wantErr string
		want    string
	}{
		{name: "struct", in: payload{Name: "a", N: 2}, want: `{"name":"a","n":2}`},
		{name: "map", in: map[string]int{"x": 1}, want: `{"x":1}`},
		{name: "nil", in: nil, want: `null`},
		{name: "chan", in: make(chan int), wantErr: "unsupported type: chan int"},
		{name: "func", in: func() {}, wantErr: "unsupported type: func()"},
		{name: "nested func", in: struct{ F func() }{}, wantErr: "unsupported type: func()"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := openFds(t)
			r, w, err := ConfigPipe(tc.in)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				assert.Nil(t, r)
				assert.Nil(t, w)
				assert.Equal(t, before, openFds(t), "a refused value leaks no fds")
				return
			}
			require.NoError(t, err)
			t.Cleanup(func() { _ = r.Close() })
			require.NoError(t, w.Close())
			b, err := io.ReadAll(r)
			require.NoError(t, err)
			assert.Equal(t, tc.want, string(b))
		})
	}
}

// With no fd left, os.Pipe fails and ConfigPipe returns its error.
func TestConfigPipeNoFds(t *testing.T) {
	var old syscall.Rlimit
	require.NoError(t, syscall.Getrlimit(syscall.RLIMIT_NOFILE, &old))
	low := old
	low.Cur = uint64(openFds(t) + 4)
	if low.Cur > old.Cur {
		t.Skip("fd limit is already below the open fd count")
	}
	require.NoError(t, syscall.Setrlimit(syscall.RLIMIT_NOFILE, &low))
	var held []*os.File
	t.Cleanup(func() {
		for _, f := range held {
			_ = f.Close()
		}
		require.NoError(t, syscall.Setrlimit(syscall.RLIMIT_NOFILE, &old))
	})
	for {
		f, err := os.Open(os.DevNull)
		if err != nil {
			break
		}
		held = append(held, f)
	}
	r, w, err := ConfigPipe(PdeathConfig{Parent: 1})
	require.Error(t, err)
	assert.Nil(t, r)
	assert.Nil(t, w)
}

func TestExitStatus(t *testing.T) {
	sh := needTool(t, "sh")
	exit := func(script string) error { return exec.Command(sh, "-c", script).Run() }

	code, sig := exitStatus(nil)
	assert.Equal(t, 0, code)
	assert.Zero(t, sig)

	code, sig = exitStatus(exit("exit 3"))
	assert.Equal(t, 3, code)
	assert.Zero(t, sig)

	code, sig = exitStatus(exit("exit 0"))
	assert.Equal(t, 0, code, "an exit status of zero is not an error to report")
	assert.Zero(t, sig)

	_, sig = exitStatus(exit("kill -TERM $$"))
	assert.Equal(t, syscall.SIGTERM, sig)

	_, sig = exitStatus(exit("kill -KILL $$"))
	assert.Equal(t, syscall.SIGKILL, sig)

	// A wrapped exit error still counts as the child's status.
	code, sig = exitStatus(fmt.Errorf("wait: %w", exit("exit 9")))
	assert.Equal(t, 9, code)
	assert.Zero(t, sig)

	// Not an exit status: the command did not start, or Wait failed.
	code, sig = exitStatus(errors.New("boom"))
	assert.Equal(t, 127, code)
	assert.Zero(t, sig)
	code, sig = exitStatus(exec.Command("/nonexistent/acphost-cmd").Run())
	assert.Equal(t, 127, code)
	assert.Zero(t, sig)
}

func TestReadConfig(t *testing.T) {
	read := func(t *testing.T, s string) (PdeathConfig, bool, error) {
		t.Helper()
		r := pipeWith(t, s)
		fd, err := syscall.Dup(int(r.Fd()))
		require.NoError(t, err)
		var cfg PdeathConfig
		ok, err := readConfig(fd, &cfg)
		return cfg, ok, err
	}
	cfg, ok, err := read(t, `{"parent":7}`)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, 7, cfg.Parent)

	_, ok, err = read(t, "")
	require.NoError(t, err, "EOF with nothing written is not an error")
	assert.False(t, ok)

	_, ok, err = read(t, "{not json")
	assert.ErrorContains(t, err, "config:")
	assert.False(t, ok)

	// An fd that is not open reads as EBADF.
	ok, err = readConfig(1<<20, &cfg)
	assert.ErrorContains(t, err, "read fd")
	assert.False(t, ok)
}

func TestSetExtraFile(t *testing.T) {
	a, b := os.Stdin, os.Stdout
	files := SetExtraFile(nil, 5, a)
	require.Len(t, files, 3)
	assert.Nil(t, files[0])
	assert.Nil(t, files[1])
	assert.Same(t, a, files[2])
	files = SetExtraFile(files, 3, b)
	assert.Len(t, files, 3)
	assert.Same(t, b, files[0])
}

func TestMaybeChildPlainArgv(t *testing.T) {
	// A program that is not a helper falls through; the test process
	// itself is the example.
	old := SetCalled(false)
	t.Cleanup(func() { SetCalled(old) })
	MaybeChild()
	assert.NoError(t, Check())
}

// usernsInit

func TestUsernsInitBadEnv(t *testing.T) {
	for _, env := range [][]string{
		nil, // unset
		{UsernsInitEnv + "="},
		{UsernsInitEnv + "=1:2"},
		{UsernsInitEnv + "=a:b:"},
		{UsernsInitEnv + "=1:2:x"},
	} {
		res := run(t, UsernsInit, env, nil, "true")
		assert.Equal(t, 127, res.code, "%v: %s", env, res.out)
		assert.Contains(t, res.out, "acphost userns: bad "+UsernsInitEnv, "%v", env)
	}
}

func TestUsernsInitNoCommand(t *testing.T) {
	env := UsernsInitEnv + "=" + InitEnv(os.Getuid(), os.Getgid(), nil)
	res := run(t, UsernsInit, []string{env}, nil)
	assert.Equal(t, 127, res.code, res.out)
	assert.Contains(t, res.out, "acphost userns: no command")
}

func TestUsernsInitCommandNotFound(t *testing.T) {
	env := UsernsInitEnv + "=" + InitEnv(os.Getuid(), os.Getgid(), nil)
	res := run(t, UsernsInit, []string{env}, nil, "acphost-no-such-command")
	assert.Equal(t, 127, res.code, res.out)
	assert.Contains(t, res.out, "acphost userns:")
	assert.Contains(t, res.out, "acphost-no-such-command")
}

// With the caller's own ids the id switch is a no-op, so this runs the
// whole path to the exec without a user namespace. The init env must not
// reach the command.
func TestUsernsInitExecs(t *testing.T) {
	sh := needTool(t, "sh")
	env := UsernsInitEnv + "=" + InitEnv(os.Getuid(), os.Getgid(), nil)
	res := run(t, UsernsInit, []string{env}, nil, sh, "-c", `echo "init=${`+UsernsInitEnv+`-unset} uid=$(id -u)"`)
	assert.Equal(t, 0, res.code, res.out)
	assert.Equal(t, "init=unset uid="+itoa(os.Getuid())+"\n", res.out)
}

func TestUsernsInitExitCodePassesThrough(t *testing.T) {
	sh := needTool(t, "sh")
	env := UsernsInitEnv + "=" + InitEnv(os.Getuid(), os.Getgid(), nil)
	res := run(t, UsernsInit, []string{env}, nil, sh, "-c", "exit 3")
	assert.Equal(t, 3, res.code, res.out)
}

// A gid the caller may not switch to fails closed, and the message says
// why (credState), since a missing map and a missing cap look alike.
func TestUsernsInitSetresgidFails(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may switch to any gid")
	}
	gid := os.Getgid() + 1
	groups, _ := os.Getgroups()
	for _, g := range groups {
		if g == gid {
			gid++
		}
	}
	env := UsernsInitEnv + "=" + InitEnv(os.Getuid(), gid, nil)
	res := run(t, UsernsInit, []string{env}, nil, "true")
	assert.Equal(t, 127, res.code, res.out)
	assert.Contains(t, res.out, "setresgid "+itoa(gid))
	assert.Contains(t, res.out, "CapEff:")
}

func TestUsernsInitSetresuidFails(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may switch to any uid")
	}
	env := UsernsInitEnv + "=" + InitEnv(os.Getuid()+1, os.Getgid(), nil)
	res := run(t, UsernsInit, []string{env}, nil, "true")
	assert.Equal(t, 127, res.code, res.out)
	assert.Contains(t, res.out, "setresuid "+itoa(os.Getuid()+1))
	assert.Contains(t, res.out, "Uid:")
}

func TestUsernsInitSetgroupsFails(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may set any groups")
	}
	env := UsernsInitEnv + "=" + InitEnv(os.Getuid(), os.Getgid(), []int{os.Getgid()})
	res := run(t, UsernsInit, []string{env}, nil, "true")
	assert.Equal(t, 127, res.code, res.out)
	assert.Contains(t, res.out, "setgroups")
}

// usernsChild

func TestUsernsChildNoConfigFd(t *testing.T) {
	// The nil entry leaves fd 3 closed at exec. On CI runners the child
	// still finds something readable there (a non-JSON file the runtime
	// or the runner opened first, seen as "config: invalid character"),
	// so only the failure itself is asserted, not which read error.
	res := run(t, Userns, nil, []*os.File{nil}, "true")
	assert.Equal(t, 127, res.code, res.out)
	assert.Contains(t, res.out, "acphost userns:")
	assert.Regexp(t, `read fd 3|config:`, res.out)
}

func TestUsernsChildHostGaveUp(t *testing.T) {
	res := run(t, Userns, nil, []*os.File{pipeWith(t, "")}, "true")
	assert.Equal(t, 127, res.code, res.out)
	assert.Empty(t, res.out, "the host already reported why")
}

func TestUsernsChildBadConfig(t *testing.T) {
	res := run(t, Userns, nil, []*os.File{pipeWith(t, "{nope")}, "true")
	assert.Equal(t, 127, res.code, res.out)
	assert.Contains(t, res.out, "acphost userns: config:")
}

func TestUsernsChildWrongParent(t *testing.T) {
	for _, parent := range []int{0, -1, os.Getpid() + 1} {
		cfg := `{"uid":0,"gid":0,"parent":` + itoa(parent) + `}`
		res := run(t, Userns, nil, []*os.File{pipeWith(t, cfg)}, "true")
		assert.Equal(t, 127, res.code, "parent %d: %s", parent, res.out)
		assert.Empty(t, res.out)
	}
}

func TestUsernsChildRootExecsWithPath(t *testing.T) {
	sh := needTool(t, "sh")
	cfg := `{"parent":` + itoa(os.Getpid()) + `,"root":true,"path":"` + sh + `"}`
	res := run(t, Userns, nil, []*os.File{pipeWith(t, cfg)}, "sh", "-c", "echo ran")
	assert.Equal(t, 0, res.code, res.out)
	assert.Equal(t, "ran\n", res.out)
}

func TestUsernsChildRootLooksUpOnPath(t *testing.T) {
	needTool(t, "echo")
	cfg := `{"parent":` + itoa(os.Getpid()) + `,"root":true}`
	res := run(t, Userns, nil, []*os.File{pipeWith(t, cfg)}, "echo", "looked up")
	assert.Equal(t, 0, res.code, res.out)
	assert.Equal(t, "looked up\n", res.out)
}

func TestUsernsChildBecomesUser(t *testing.T) {
	sh := needTool(t, "sh")
	cfg := `{"parent":` + itoa(os.Getpid()) + `,"uid":` + itoa(os.Getuid()) + `,"gid":` + itoa(os.Getgid()) + `,"path":"` + sh + `"}`
	res := run(t, Userns, nil, []*os.File{pipeWith(t, cfg)}, "sh", "-c", "grep CapAmb /proc/self/status")
	assert.Equal(t, 0, res.code, res.out)
	assert.Contains(t, res.out, "0000000000000000", "no ambient caps are left")
}

func TestUsernsChildNoCommand(t *testing.T) {
	cfg := `{"parent":` + itoa(os.Getpid()) + `,"root":true}`
	res := run(t, Userns, nil, []*os.File{pipeWith(t, cfg)})
	assert.Equal(t, 127, res.code, res.out)
	assert.Contains(t, res.out, "acphost userns: no command")
}

func TestUsernsChildExecFails(t *testing.T) {
	cfg := `{"parent":` + itoa(os.Getpid()) + `,"root":true,"path":"/nonexistent/acphost-x"}`
	res := run(t, Userns, nil, []*os.File{pipeWith(t, cfg)}, "x")
	assert.Equal(t, 127, res.code, res.out)
	assert.Contains(t, res.out, "exec /nonexistent/acphost-x")
}

// pdeathChild

func pdeathCfg(t *testing.T) []*os.File {
	t.Helper()
	// The helper's fd is PdeathFd (4), so fd 3 is a closed filler.
	return []*os.File{nil, pipeWith(t, `{"parent":`+itoa(os.Getpid())+`}`)}
}

func TestPdeathNoConfig(t *testing.T) {
	res := run(t, Pdeath, nil, []*os.File{nil, nil}, "true")
	assert.Equal(t, 127, res.code, res.out)
	assert.Contains(t, res.out, "acphost pdeath:")
}

func TestPdeathEmptyConfig(t *testing.T) {
	res := run(t, Pdeath, nil, []*os.File{nil, pipeWith(t, "")}, "true")
	assert.Equal(t, 127, res.code, res.out)
	assert.Contains(t, res.out, "no config on fd 4")
}

func TestPdeathBadParent(t *testing.T) {
	res := run(t, Pdeath, nil, []*os.File{nil, pipeWith(t, `{"parent":0}`)}, "true")
	assert.Equal(t, 127, res.code, res.out)
	assert.Contains(t, res.out, "no config on fd 4")
}

func TestPdeathNoCommand(t *testing.T) {
	res := run(t, Pdeath, nil, pdeathCfg(t))
	assert.Equal(t, 127, res.code, res.out)
	assert.Contains(t, res.out, "no command")
}

func TestPdeathParentChanged(t *testing.T) {
	res := run(t, Pdeath, nil, []*os.File{nil, pipeWith(t, `{"parent":`+itoa(os.Getpid()+1)+`}`)}, "true")
	assert.Equal(t, 127, res.code, res.out)
	assert.Empty(t, res.out)
}

func TestPdeathStartFails(t *testing.T) {
	res := run(t, Pdeath, nil, pdeathCfg(t), "/nonexistent/acphost-x")
	assert.Equal(t, 127, res.code, res.out)
	assert.Contains(t, res.out, "acphost pdeath:")
}

func TestPdeathExitsLikeChild(t *testing.T) {
	sh := needTool(t, "sh")
	res := run(t, Pdeath, nil, pdeathCfg(t), sh, "-c", "echo out; exit 0")
	assert.Equal(t, 0, res.code, res.out)
	assert.Equal(t, "out\n", res.out)

	res = run(t, Pdeath, nil, pdeathCfg(t), sh, "-c", "exit 5")
	assert.Equal(t, 5, res.code, res.out)
}

func TestPdeathExitsBySameSignal(t *testing.T) {
	sh := needTool(t, "sh")
	res := run(t, Pdeath, nil, pdeathCfg(t), sh, "-c", "kill -KILL $$")
	assert.Equal(t, syscall.SIGKILL, res.sig, "code %d: %s", res.code, res.out)
}

// pinChild, dnsCheckChild

func TestPinExitsOnStdinEOF(t *testing.T) {
	exe, err := os.Executable()
	require.NoError(t, err)
	cmd := exec.Command(exe)
	cmd.Args[0] = Pin
	cmd.Stdin = strings.NewReader("held\n")
	require.NoError(t, cmd.Run())
}

func TestDNSCheck(t *testing.T) {
	// A literal address resolves without a query.
	res := run(t, "acphost-test", nil, nil, DNSCheck, "127.0.0.1", "127.0.0.1")
	assert.Equal(t, 0, res.code, res.out)

	// Nothing listens on port 53 of loopback in a test, so the lookup
	// fails fast and the helper exits 1.
	res = run(t, "acphost-test", nil, nil, DNSCheck, "127.0.0.1", "acphost-test.invalid")
	assert.Equal(t, 1, res.code, res.out)
	assert.NotEmpty(t, res.out)
}

func itoa(n int) string { return strconv.Itoa(n) }

// oomChild

func TestOOMSetsScoreBeforeExec(t *testing.T) {
	sh := needTool(t, "sh")
	res := run(t, Oom, nil, nil, "1000", sh, sh, "-c", "cat /proc/self/oom_score_adj")
	assert.Equal(t, 0, res.code, res.out)
	assert.Equal(t, "1000\n", res.out)
}

// The command gets its own args, and the exit code passes
// through exec.
func TestOOMExecsCommand(t *testing.T) {
	sh := needTool(t, "sh")
	res := run(t, Oom, nil, nil, "1000", sh, sh, "-c", `echo "$0 $1"; exit 4`, "a", "b")
	assert.Equal(t, 4, res.code, res.out)
	assert.Equal(t, "a b\n", res.out)
}

func TestOOMBadInput(t *testing.T) {
	sh := needTool(t, "sh")
	for name, args := range map[string][]string{
		"no command":     {"1000"},
		"not a number":   {"x", sh, sh},
		"over the range": {"1001", sh, sh},
		"missing path":   {"1000", "/nonexistent/acphost-cmd", "cmd"},
	} {
		res := run(t, Oom, nil, nil, args...)
		assert.Equal(t, 127, res.code, "%s: %s", name, res.out)
	}
}
