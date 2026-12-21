package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// errReader fails every read, like a closed or broken stdin.
type errReader struct{ err error }

func (r errReader) Read([]byte) (int, error) { return 0, r.err }

func TestReadConfig(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(p, []byte(body), 0o600))
		return p
	}
	good := write("good.yaml", "env: [A=b]\nlisten: 127.0.0.1:0\n")
	empty := write("empty.yaml", "")
	null := write("null.yaml", "null\n")
	badKey := write("bad.yaml", "nope: 1\n")
	badMount := write("mount.yaml", "sandbox: {ro: [{dst: /x}]}\n")
	missing := filepath.Join(dir, "missing.yaml")
	boom := errors.New("stdin closed")

	for _, tc := range []struct {
		name  string
		path  string
		stdin io.Reader // nil: no stdin given
		want  Config
		err   string // exact error text; "" means none
	}{
		{name: "no path is an empty config", path: ""},
		{name: "file", path: good, want: Config{Env: []string{"A=b"}, Listen: "127.0.0.1:0"}},
		{name: "empty file", path: empty},
		{name: "null file", path: null},
		{name: "missing file", path: missing, err: "open " + missing + ": no such file or directory"},
		{name: "directory", path: dir, err: "read " + dir + ": is a directory"},
		{name: "unknown key", path: badKey, err: badKey + ": json: unknown field \"nope\""},
		{name: "mount without src", path: badMount, err: badMount + ": mount without src"},
		{name: "stdin", path: "-", stdin: strings.NewReader("env: [X=1]\n"), want: Config{Env: []string{"X=1"}}},
		{name: "empty stdin", path: "-", stdin: strings.NewReader("")},
		{name: "bad stdin", path: "-", stdin: strings.NewReader("nope: 1"), err: "-: json: unknown field \"nope\""},
		{name: "failing stdin", path: "-", stdin: errReader{boom}, err: "stdin closed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := readConfig(tc.path, tc.stdin)
			if tc.err != "" {
				require.Error(t, err)
				assert.Equal(t, tc.err, err.Error())
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, c)
		})
	}
}

func TestReadConfigUnreadable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads any file")
	}
	p := filepath.Join(t.TempDir(), "secret.yaml")
	require.NoError(t, os.WriteFile(p, []byte("env: [A=b]\n"), 0o600))
	require.NoError(t, os.Chmod(p, 0))
	_, err := readConfig(p, nil)
	require.Error(t, err)
	assert.Equal(t, "open "+p+": permission denied", err.Error())
}

// argv is what follows the flags, joined with the text after a "--" the
// way the old flag package split it.
func TestArgv(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want []string
	}{
		{"no dashes", []string{"run", "echo", "a"}, []string{"echo", "a"}},
		{"only after dashes", []string{"run", "--", "echo", "a"}, []string{"echo", "a"}},
		{"flag then dashes", []string{"run", "--lease", "1s", "--", "echo", "a"}, []string{"echo", "a"}},
		{"command before dashes", []string{"run", "echo", "a", "--", "b"}, []string{"echo", "a", "--", "b"}},
		{"dashes in the command", []string{"run", "--", "echo", "--", "b"}, []string{"echo", "--", "b"}},
		{"nothing", []string{"run", "--"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var errb bytes.Buffer
			o, err := parse(tc.args, &errb)
			if tc.want == nil {
				require.Error(t, err)
				assert.Equal(t, "no command (give it after --)", err.Error())
				return
			}
			require.NoError(t, err, errb.String())
			assert.Equal(t, tc.want, o.argv)
		})
	}
}
