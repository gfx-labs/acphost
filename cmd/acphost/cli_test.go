package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"

	"github.com/gfx-labs/acphost/pkg/acphost"
	"github.com/gfx-labs/acphost/pkg/hostenv"
	"github.com/gfx-labs/acphost/pkg/sandbox"
	"github.com/gfx-labs/acphost/pkg/userns"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeBin writes an executable file that is only looked up, never run,
// so the tests do not depend on bwrap being installed.
func fakeBin(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "bwrap")
	require.NoError(t, os.WriteFile(p, []byte("#!/bin/sh\n"), 0o700))
	return p
}

// selfExe is a command that is always on the host, by absolute path: the
// minimal-path CI job has no true on PATH to look up.
func selfExe(t *testing.T) string {
	t.Helper()
	p, err := os.Executable()
	require.NoError(t, err)
	return p
}

// subIDs points the subuid and subgid paths at files holding lines, for
// the length of the test. Tests that use it must not run in parallel.
func subIDs(t *testing.T, uidLines, gidLines string) {
	t.Helper()
	dir := t.TempDir()
	u, g := filepath.Join(dir, "subuid"), filepath.Join(dir, "subgid")
	require.NoError(t, os.WriteFile(u, []byte(uidLines), 0o600))
	require.NoError(t, os.WriteFile(g, []byte(gidLines), 0o600))
	oldU, oldG := hostenv.SubUIDPath, hostenv.SubGIDPath
	t.Cleanup(func() { hostenv.SubUIDPath, hostenv.SubGIDPath = oldU, oldG })
	hostenv.SubUIDPath, hostenv.SubGIDPath = u, g
}

func ownRange(start, count int) string {
	return strconv.Itoa(os.Geteuid()) + ":" + strconv.Itoa(start) + ":" + strconv.Itoa(count) + "\n"
}

func TestSayAndSayf(t *testing.T) {
	var b bytes.Buffer
	say(&b, "a", 1, "b")
	sayf(&b, "%s=%d\n", "x", 2)
	assert.Equal(t, "a 1 b\nx=2\n", b.String())
}

func TestUsageErrorReturnsErr(t *testing.T) {
	want := assert.AnError
	assert.Same(t, want, usageError(t.Context(), nil, want, false))
}

// A bad command line exits 2 with one line on stderr, not the help.
func TestBadUsage(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		msg  string
	}{
		{"no command", nil, "no command (see acphost --help)"},
		{"unknown command", []string{"frobnicate"}, `unknown command "frobnicate"`},
		{"unknown flag", []string{"run", "--bogus", "--", "true"}, "flag provided but not defined: -bogus"},
		{"flag without value", []string{"run", "--network"}, "flag needs an argument"},
		{"bad duration", []string{"run", "--lease", "soon", "--", "true"}, "lease"},
		{"run without command", []string{"run", "--dir", "/"}, "no command (give it after --)"},
		{"host without dir", []string{"host", "--", "true"}, "host needs --dir"},
		{"host without command", []string{"host", "--dir", "/x"}, "no command (give it after --)"},
		{"run --host", []string{"run", "--host", "--", "true"}, "--host is only for start"},
		{"bad join", []string{"run", "--join", "net", "--", "true"}, `--join "net": want TYPE=PATH`},
		{"listen on run", []string{"run", "--listen", "127.0.0.1:0", "--", "true"}, "listen and tls are for a host"},
		{"status without dir", []string{"status"}, "dir"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, errb bytes.Buffer
			code := run(tc.args, nil, &out, &errb)
			assert.Equal(t, 2, code, errb.String())
			assert.Contains(t, errb.String(), tc.msg)
			assert.True(t, bytes.HasPrefix(errb.Bytes(), []byte("acphost:")), errb.String())
			assert.Equal(t, 1, bytes.Count(errb.Bytes(), []byte("\n")), "one line, not the help")
			assert.Empty(t, out.String())
		})
	}
}

func TestHostFailures(t *testing.T) {
	spec := func() acphost.Spec {
		return acphost.Spec{Protocol: acphost.Protocol, Session: "t", Command: selfExe(t), Dir: t.TempDir()}
	}
	t.Run("dir under a file", func(t *testing.T) {
		f := filepath.Join(t.TempDir(), "file")
		require.NoError(t, os.WriteFile(f, nil, 0o600))
		dir := filepath.Join(f, "session")
		var errb bytes.Buffer
		assert.Equal(t, 1, host(opts{dir: dir}, spec(), &errb))
		assert.Contains(t, errb.String(), "acphost:")
	})
	t.Run("spawn check fails", func(t *testing.T) {
		dir := t.TempDir()
		s := spec()
		s.Session = "a/b"
		var errb bytes.Buffer
		assert.Equal(t, 125, host(opts{dir: dir}, s, &errb))
		assert.Contains(t, errb.String(), "bad session name")
		_, err := os.Stat(filepath.Join(dir, acphost.SpecFile))
		assert.ErrorIs(t, err, os.ErrNotExist, "spec.json is written after the check")
	})
	t.Run("spec cannot be written", func(t *testing.T) {
		dir := t.TempDir()
		// A directory where spec.json goes, so the write fails for root too.
		require.NoError(t, os.Mkdir(filepath.Join(dir, acphost.SpecFile), 0o700))
		var errb bytes.Buffer
		assert.Equal(t, 1, host(opts{dir: dir}, spec(), &errb))
		assert.Contains(t, errb.String(), acphost.SpecFile)
	})
}

func TestDescribePaths(t *testing.T) {
	f := filepath.Join(t.TempDir(), "key.pem")
	require.NoError(t, os.WriteFile(f, nil, 0o640))
	require.NoError(t, os.Chmod(f, 0o640))
	missing := filepath.Join(t.TempDir(), "gone")

	var b bytes.Buffer
	describePaths(&b, `open "`+f+`": permission denied, (also `+missing+`:) relative/path not/a/path`)
	out := b.String()
	assert.Contains(t, out, "     "+f+": mode -rw-r----- owner ")
	assert.Contains(t, out, "     "+missing+": lstat "+missing+": no such file or directory\n")
	assert.NotContains(t, out, "relative")
	assert.NotContains(t, out, "not/a/path")

	b.Reset()
	describePaths(&b, "nothing absolute here")
	assert.Empty(t, b.String())
}

func TestCheck(t *testing.T) {
	dir := t.TempDir()
	good := acphost.Spec{Protocol: acphost.Protocol, Session: "t", Command: selfExe(t), Dir: dir}

	t.Run("plain spec", func(t *testing.T) {
		var out, errb bytes.Buffer
		assert.Equal(t, 0, check(good, &out, &errb))
		assert.Equal(t, "ok   spawn\n", out.String())
		assert.Empty(t, errb.String())
	})
	t.Run("sandbox with a bwrap that exists", func(t *testing.T) {
		s := good
		s.Sandbox = &sandbox.Sandbox{Bwrap: fakeBin(t), RW: []sandbox.Mount{{Src: dir}}}
		var out, errb bytes.Buffer
		assert.Equal(t, 0, check(s, &out, &errb), out.String())
		assert.Equal(t, "ok   spawn\nok   sandbox.bwrap\n", out.String())
	})
	t.Run("spawn fails and names the file", func(t *testing.T) {
		s := good
		s.Dir = filepath.Join(dir, "missing")
		var out, errb bytes.Buffer
		assert.Equal(t, 1, check(s, &out, &errb))
		assert.Contains(t, out.String(), "FAIL spawn: session dir "+s.Dir)
		assert.Contains(t, out.String(), "     "+s.Dir+": lstat "+s.Dir+": no such file or directory")
	})
	t.Run("preflight fails", func(t *testing.T) {
		bwrap := filepath.Join(dir, "no-bwrap")
		s := good
		s.Sandbox = &sandbox.Sandbox{Bwrap: bwrap}
		var out, errb bytes.Buffer
		assert.Equal(t, 1, check(s, &out, &errb))
		assert.Contains(t, out.String(), "FAIL spawn:")
		assert.Contains(t, out.String(), "FAIL sandbox.bwrap:")
		assert.Contains(t, out.String(), "fix: install bubblewrap")
	})
}

// --check and --print through the command line, with the output free of
// anything that depends on the host but the temp paths the test passes.
func TestCheckAndPrintCommands(t *testing.T) {
	dir := t.TempDir()
	t.Run("check", func(t *testing.T) {
		var out, errb bytes.Buffer
		assert.Equal(t, 0, run([]string{"run", "--check", "--dir", dir, "--", selfExe(t)}, nil, &out, &errb), errb.String())
		assert.Equal(t, "ok   spawn\n", out.String())
	})
	t.Run("check fails", func(t *testing.T) {
		var out, errb bytes.Buffer
		assert.Equal(t, 1, run([]string{"run", "--check", "--dir", dir, "--", "no-such-command-acphost"}, nil, &out, &errb))
		assert.Contains(t, out.String(), `FAIL spawn: agent command "no-such-command-acphost"`)
	})
	t.Run("print", func(t *testing.T) {
		var out, errb bytes.Buffer
		assert.Equal(t, 0, run([]string{"run", "--print", "--dir", dir, "--join", "net=/proc/1/ns/net", "--", "echo", "hi"}, nil, &out, &errb), errb.String())
		var plan struct {
			Argv []string `json:"argv"`
			Join []string `json:"join"`
		}
		require.NoError(t, json.Unmarshal(out.Bytes(), &plan), out.String())
		assert.Equal(t, []string{"echo", "hi"}, plan.Argv)
		assert.Equal(t, []string{"net=/proc/1/ns/net"}, plan.Join)
	})
}

func TestPrintPlan(t *testing.T) {
	dir := t.TempDir()
	base := acphost.Spec{Protocol: acphost.Protocol, Session: "t", Command: "agent", Args: []string{"-x", "y"}, Dir: dir}

	decode := func(t *testing.T, b []byte) map[string]any {
		t.Helper()
		var m map[string]any
		require.NoError(t, json.Unmarshal(b, &m), string(b))
		return m
	}

	t.Run("plain", func(t *testing.T) {
		var out, errb bytes.Buffer
		require.Equal(t, 0, printPlan(base, &out, &errb))
		assert.Equal(t, "{\n  \"argv\": [\n    \"agent\",\n    \"-x\",\n    \"y\"\n  ]\n}\n", out.String())
		assert.Empty(t, errb.String())
	})
	t.Run("sandbox argv ends with the command", func(t *testing.T) {
		s := base
		s.Sandbox = &sandbox.Sandbox{Bwrap: fakeBin(t), Network: "none", RW: []sandbox.Mount{{Src: dir}}}
		var out, errb bytes.Buffer
		require.Equal(t, 0, printPlan(s, &out, &errb), errb.String())
		argv := decode(t, out.Bytes())["argv"].([]any)
		require.Greater(t, len(argv), 3)
		assert.Equal(t, "agent", argv[len(argv)-3])
		assert.Contains(t, argv, "--unshare-net")
	})
	t.Run("sandbox error", func(t *testing.T) {
		s := base
		s.Sandbox = &sandbox.Sandbox{Bwrap: fakeBin(t), Network: "bogus"}
		var out, errb bytes.Buffer
		assert.Equal(t, 1, printPlan(s, &out, &errb))
		assert.Contains(t, errb.String(), "acphost:")
		assert.Empty(t, out.String())
	})
	t.Run("user maps", func(t *testing.T) {
		subIDs(t, ownRange(200000, 65536), ownRange(200000, 65536))
		s := base
		s.User = &userns.User{UID: 1000, GID: 1000, MapUID: 200000, MapGID: 200000}
		var out, errb bytes.Buffer
		require.Equal(t, 0, printPlan(s, &out, &errb), errb.String())
		m := decode(t, out.Bytes())
		assert.Equal(t, map[string]any{
			"uid_map": []any{"1000 200000 1"},
			"gid_map": []any{"1000 200000 1"},
		}, m["user_maps"])
		assert.Contains(t, m, "user")
	})
	t.Run("user map error", func(t *testing.T) {
		subIDs(t, "", "")
		s := base
		s.User = &userns.User{UID: 1000, GID: 1000, MapUID: 200000, MapGID: 200000}
		var out, errb bytes.Buffer
		assert.Equal(t, 1, printPlan(s, &out, &errb))
		assert.Contains(t, errb.String(), "map_uid 200000")
		assert.Empty(t, out.String())
	})
	t.Run("join", func(t *testing.T) {
		s := base
		s.Join = map[string]string{"net": "/proc/1/ns/net", "user": "/proc/1/ns/user"}
		var out, errb bytes.Buffer
		require.Equal(t, 0, printPlan(s, &out, &errb))
		assert.Equal(t, []any{"user=/proc/1/ns/user", "net=/proc/1/ns/net"}, decode(t, out.Bytes())["join"])
	})
}

func TestUserMaps(t *testing.T) {
	u := userns.User{UID: 1000, GID: 1000, MapUID: 200000, MapGID: 200000}

	t.Run("valid", func(t *testing.T) {
		subIDs(t, "# comment\n\n"+ownRange(200000, 65536), ownRange(200000, 65536))
		m, err := userMaps(u)
		require.NoError(t, err)
		assert.Equal(t, &acphost.UserApplied{UIDMap: []string{"1000 200000 1"}, GIDMap: []string{"1000 200000 1"}}, m)
	})
	t.Run("groups map to themselves", func(t *testing.T) {
		subIDs(t, ownRange(200000, 65536), ownRange(200000, 65536))
		v := u
		v.Groups = []int{200001}
		m, err := userMaps(v)
		require.NoError(t, err)
		assert.Equal(t, []string{"1000 200000 1", "200001 200001 1"}, m.GIDMap)
	})
	t.Run("span inside one entry", func(t *testing.T) {
		subIDs(t, ownRange(200000, 100), ownRange(200000, 100))
		v := u
		v.MapCount = 100
		_, err := userMaps(v)
		assert.NoError(t, err)
		v.MapCount = 101
		_, err = userMaps(v)
		assert.ErrorContains(t, err, "not inside one")
	})
	t.Run("zero length range", func(t *testing.T) {
		subIDs(t, ownRange(200000, 0), ownRange(200000, 65536))
		_, err := userMaps(u)
		assert.ErrorContains(t, err, "map_uid 200000")
	})
	t.Run("negative id", func(t *testing.T) {
		subIDs(t, ownRange(200000, 10), ownRange(200000, 10))
		v := u
		v.MapUID = -1
		_, err := userMaps(v)
		assert.ErrorContains(t, err, "negative id")
	})
	t.Run("no entries", func(t *testing.T) {
		subIDs(t, "", "")
		_, err := userMaps(u)
		assert.ErrorContains(t, err, "map_uid 200000")
	})
	t.Run("malformed subuid", func(t *testing.T) {
		own := strconv.Itoa(os.Geteuid())
		for _, tc := range []struct{ name, line, msg string }{
			{"too few fields", own + ":200000\n", "want owner:start:count"},
			{"too many fields", own + ":200000:10:1\n", "want owner:start:count"},
			{"non-numeric start", own + ":abc:10\n", "bad start or count"},
			{"non-numeric count", own + ":200000:ten\n", "bad start or count"},
			{"negative count", own + ":200000:-1\n", "bad start or count"},
			{"overflow", own + ":200000:99999999999999999999\n", "bad start or count"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				subIDs(t, tc.line, ownRange(200000, 10))
				_, err := userMaps(u)
				require.ErrorContains(t, err, tc.msg)
				assert.ErrorContains(t, err, "user: "+hostenv.SubUIDPath+": line 1")
			})
			t.Run(tc.name+" in subgid", func(t *testing.T) {
				subIDs(t, ownRange(200000, 10), tc.line)
				_, err := userMaps(u)
				require.ErrorContains(t, err, tc.msg)
				assert.ErrorContains(t, err, "user: "+hostenv.SubGIDPath+": line 1")
			})
		}
	})
	t.Run("unreadable subuid", func(t *testing.T) {
		subIDs(t, "", "")
		// A directory opens but does not read.
		hostenv.SubUIDPath = t.TempDir()
		_, err := userMaps(u)
		assert.ErrorContains(t, err, "user: "+hostenv.SubUIDPath)
	})
}

func TestTriples(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   []string
		want []string
	}{
		{"nil", nil, nil},
		{"short", []string{"0", "1"}, nil},
		{"one", []string{"0", "1000", "1"}, []string{"0 1000 1"}},
		{"two", []string{"0", "1000", "1", "5", "6", "7"}, []string{"0 1000 1", "5 6 7"}},
		{"trailing partial group is dropped", []string{"0", "1000", "1", "5"}, []string{"0 1000 1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, triples(tc.in))
		})
	}
}

// statInfo is a FileInfo whose Sys is chosen by the test.
type statInfo struct {
	os.FileInfo
	sys any
}

func (s statInfo) Sys() any { return s.sys }

func TestOwner(t *testing.T) {
	f := filepath.Join(t.TempDir(), "f")
	require.NoError(t, os.WriteFile(f, nil, 0o600))
	st, err := os.Lstat(f)
	require.NoError(t, err)

	assert.Regexp(t, `^[^:]+:[^:]+$`, owner(st))
	assert.Equal(t, "?", owner(statInfo{st, nil}), "no Stat_t")
	// Ids no account has print as numbers.
	assert.Equal(t, "4294967290:4294967291", owner(statInfo{st, &syscall.Stat_t{Uid: 4294967290, Gid: 4294967291}}))
}
