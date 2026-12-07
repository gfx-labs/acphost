package acphost

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// writeFile puts data in dir/name for a fuzz iteration.
func writeFile(t *testing.T, dir, name string, data []byte) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(dir, name), data, 0o600))
}

// canon marshals v. A value read from a file, written and read again
// must give the same bytes: comparing bytes ignores nil against empty
// slices, which JSON does not keep apart.
func canon(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return b
}

// FuzzReadSpec writes arbitrary bytes as spec.json. Properties are in
// docs/notes/379-fuzz-readers.md.
func FuzzReadSpec(f *testing.F) {
	good, err := json.Marshal(Spec{Protocol: Protocol, Session: "s", Command: "agent", Args: []string{"-x"}, Env: []string{"A=b"}, Dir: "/tmp", LeaseMS: 5000, Listen: "0.0.0.0:0"})
	require.NoError(f, err)
	for _, s := range []string{
		string(good),
		`{"protocol":1,"session":"s","command":"c","dir":"/","lease_ms":1,"sandbox":{},"user":{"uid":1,"gid":2,"groups":[3]},"cgroup":{},"join":{"net":"/proc/1/ns/net"},"tls":{"cert":"c","key":"k","client_ca":"ca","allow":["a"]}}`,
		`{"protocol":2}`,
		`{"protocol":1`,
		`{}`,
		`[]`,
		`null`,
		``,
		`{"protocol":1,"args":null,"env":[],"join":null}`,
		`{"protocol":1,"lease_ms":1e400}`,
		`{"protocol":1,"session":"\ud800"}`,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		dir := t.TempDir()
		writeFile(t, dir, SpecFile, data)
		s, err := ReadSpec(dir)
		if err != nil {
			require.Equal(t, Spec{}, s, "an error comes with the zero value")
			return
		}
		require.Equal(t, Protocol, s.Protocol)
		// Written and read again, it is the same spec.
		require.NoError(t, WriteSpec(dir, s))
		s2, err := ReadSpec(dir)
		require.NoError(t, err)
		require.Equal(t, canon(t, s), canon(t, s2))
	})
}

// FuzzReadExit writes arbitrary bytes as exit.json.
func FuzzReadExit(f *testing.F) {
	for _, s := range []string{
		`{"reason":"agent exited","exit_code":0}`,
		`{"reason":"spawn failed","exit_code":-1,"signal":"killed","oom_kill":true,"cgroup":{"memory_current":1,"memory_peak":2,"cpu_usage_usec":3,"oom_kills":4,"memory_max_events":5},"error":"x"}`,
		`{"exit_code":"x"}`,
		`{"reason":"a","exit_code":1,`,
		`{"cgroup":null}`,
		`{}`,
		`null`,
		``,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		dir := t.TempDir()
		writeFile(t, dir, ExitFile, data)
		e, ok := ReadExit(dir)
		if !ok {
			require.Equal(t, Exit{}, e, "false comes with the zero value")
			return
		}
		writeFile(t, dir, ExitFile, canon(t, e))
		e2, ok := ReadExit(dir)
		require.True(t, ok)
		require.Equal(t, canon(t, e), canon(t, e2))
	})
}

// FuzzReadListen writes arbitrary bytes as listen.json.
func FuzzReadListen(f *testing.F) {
	for _, s := range []string{
		`{"addr":"127.0.0.1:4000","tls":true}`,
		`{"addr":"[::]:0","tls":false}`,
		`{"addr":1}`,
		`{"addr":"x"`,
		`{}`,
		`null`,
		``,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		dir := t.TempDir()
		writeFile(t, dir, ListenFile, data)
		l, ok := ReadListen(dir)
		if !ok {
			require.Equal(t, ListenInfo{}, l, "false comes with the zero value")
			return
		}
		require.NoError(t, writeListen(dir, l))
		l2, ok := ReadListen(dir)
		require.True(t, ok)
		require.Equal(t, l, l2)
	})
}

// FuzzReadIsolation writes arbitrary bytes as isolation.json.
func FuzzReadIsolation(f *testing.F) {
	for _, s := range []string{
		`{}`,
		`{"bwrap":["bwrap","--unshare-net"],"pdeath_helper":["h"]}`,
		`{"cgroup":{"dir":"/sys/fs/cgroup/x","leaf":"l","limits":[{"file":"memory.max","value":"1"}]},"user":{"uid_map":"0 1 1","gid_map":"0 1 1"},"network":{},"join":{"net":{"path":"/p"}}}`,
		`{"cgroup":null}`,
		`{"bwrap":"x"}`,
		`{"join":[]`,
		`null`,
		``,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		dir := t.TempDir()
		writeFile(t, dir, IsolationFile, data)
		iso, ok, err := ReadIsolation(dir)
		if err != nil || !ok {
			require.Equal(t, Isolation{}, iso, "an error or false comes with the zero value")
			if err == nil {
				t.Fatal("a file that exists is ok or an error")
			}
			return
		}
		writeFile(t, dir, IsolationFile, canon(t, iso))
		iso2, ok, err := ReadIsolation(dir)
		require.NoError(t, err)
		require.True(t, ok)
		require.Equal(t, canon(t, iso), canon(t, iso2))
	})
}
