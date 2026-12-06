package proc

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gfx-labs/acphost/pkg/trace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// feed writes input to a new tap, closes the write end like an exited
// sandbox, and returns what the tap saw and what it copied to dst. wait
// returns when stderr is closed, so d never runs out.
func feed(t *testing.T, input string) (tapResult, string) {
	t.Helper()
	var dst bytes.Buffer
	tap, w, err := newStderrTap(&dst)
	require.NoError(t, err)
	_, err = w.WriteString(input)
	require.NoError(t, err)
	require.NoError(t, w.Close())
	res := tap.wait(time.Minute)
	// wait returned after done closed, so the copier no longer uses dst.
	return res, dst.String()
}

func TestStderrTap(t *testing.T) {
	long := strings.Repeat("x", 600)
	tests := []struct {
		name  string
		input string
		want  tapResult
		// setup is the setup error for a sandboxed agent that exited 1.
		setup string
	}{
		{
			name:  "no output",
			input: "",
			want:  tapResult{},
			setup: "sandbox exited 1 before the agent ran",
		},
		{
			name:  "plain error line before the agent ran",
			input: "bwrap: Can't mount proc on /newroot/proc: Operation not permitted\n",
			want:  tapResult{last: "bwrap: Can't mount proc on /newroot/proc: Operation not permitted"},
			setup: "bwrap: Can't mount proc on /newroot/proc: Operation not permitted",
		},
		{
			name:  "the last plain line is the setup error",
			input: "first\nsecond\n",
			want:  tapResult{last: "second"},
			setup: "second",
		},
		{
			name:  "exit-code line means the agent ran",
			input: "agent said hi\n{\"exit-code\": 1}\n",
			want:  tapResult{ranAgent: true, last: "agent said hi"},
			setup: "",
		},
		{
			name:  "exit-code zero still means the agent ran",
			input: "{\"exit-code\": 0}\n",
			want:  tapResult{ranAgent: true},
			setup: "",
		},
		{
			name:  "child-pid status line is not an exit",
			input: "{\"child-pid\": 4242}\nbwrap: execvp nope: No such file or directory\n",
			want:  tapResult{last: "bwrap: execvp nope: No such file or directory"},
			setup: "bwrap: execvp nope: No such file or directory",
		},
		{
			name:  "child-pid alone leaves the generic message",
			input: "{\"child-pid\": 4242}\n",
			want:  tapResult{},
			setup: "sandbox exited 1 before the agent ran",
		},
		{
			name:  "userns helper fail line",
			input: "acphost userns: newuidmap: Operation not permitted\n",
			want: tapResult{
				helperFail: "acphost userns: newuidmap: Operation not permitted",
				last:       "acphost userns: newuidmap: Operation not permitted",
			},
			setup: "acphost userns: newuidmap: Operation not permitted",
		},
		{
			name:  "pdeath helper fail line wins over a later plain line",
			input: "acphost pdeath: prctl: invalid argument\nbwrap: gave up\n",
			want: tapResult{
				helperFail: "acphost pdeath: prctl: invalid argument",
				last:       "bwrap: gave up",
			},
			setup: "acphost pdeath: prctl: invalid argument",
		},
		{
			name:  "nsenter fail line",
			input: "nsenter: cannot open /proc/1/ns/user: Permission denied\n",
			want: tapResult{
				helperFail: "nsenter: cannot open /proc/1/ns/user: Permission denied",
				last:       "nsenter: cannot open /proc/1/ns/user: Permission denied",
			},
			setup: "nsenter: cannot open /proc/1/ns/user: Permission denied",
		},
		{
			name:  "a helper line the agent ran past is not a setup error",
			input: "acphost userns: warning\n{\"exit-code\": 2}\n",
			want:  tapResult{ranAgent: true, helperFail: "acphost userns: warning", last: "acphost userns: warning"},
			// The helper fail line is reported whatever ranAgent says: the
			// helper only prints it on failure.
			setup: "acphost userns: warning",
		},
		{
			name:  "truncated plain line at EOF is kept",
			input: "bwrap: setting up uid map: Permiss",
			want:  tapResult{last: "bwrap: setting up uid map: Permiss"},
			setup: "bwrap: setting up uid map: Permiss",
		},
		{
			name:  "truncated status line is plain text, not an exit",
			input: "{\"exit-code\": 1",
			want:  tapResult{last: "{\"exit-code\": 1"},
			setup: "{\"exit-code\": 1",
		},
		{
			name:  "truncated status line after a complete one keeps ranAgent",
			input: "{\"exit-code\": 1}\n{\"exit-co",
			want:  tapResult{ranAgent: true, last: "{\"exit-co"},
			setup: "",
		},
		{
			name:  "other json is ignored",
			input: "{\"hello\": \"world\"}\nplain\n",
			want:  tapResult{last: "plain"},
			setup: "plain",
		},
		{
			name:  "blank lines are ignored",
			input: "keep\n\n   \n\t\n",
			want:  tapResult{last: "keep"},
			setup: "keep",
		},
		{
			name:  "surrounding whitespace is trimmed",
			input: "  padded \r\n",
			want:  tapResult{last: "padded"},
			setup: "padded",
		},
		{
			name:  "a long line is cut at 500 bytes",
			input: long + "\n",
			want:  tapResult{last: long[:500]},
			setup: long[:500],
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, dst := feed(t, tt.input)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.setup, got.setupError(true, 1))
			// Everything the sandbox wrote reaches the host log unchanged.
			assert.Equal(t, tt.input, dst)
		})
	}
}

// A process that keeps stderr open must not hold the host: wait gives
// up after d with what it has.
func TestStderrTapWaitGivesUp(t *testing.T) {
	var dst bytes.Buffer
	tap, w, err := newStderrTap(&dst)
	require.NoError(t, err)
	// w stays open, so done never closes and a zero wait times out.
	assert.Equal(t, tapResult{}, tap.wait(0))
	require.NoError(t, w.Close())
	assert.Equal(t, tapResult{}, tap.wait(time.Minute))
}

func TestStatusWrap(t *testing.T) {
	sh, err := trace.LookPath("sh")
	if err != nil {
		t.Skip("sh not on PATH")
	}
	argv := []string{"pasta", "--quiet", "--", "bwrap", "--die-with-parent", "--unshare-pid", "--", "agent"}
	orig := append([]string(nil), argv...)
	got, err := statusWrap(argv)
	require.NoError(t, err)
	assert.Equal(t, []string{
		"pasta", "--quiet", "--",
		sh, "-c", `exec "$@" 3>&2`, "acphost-status",
		"bwrap", "--die-with-parent", "--unshare-pid", "--", "agent",
	}, got)
	assert.Equal(t, orig, argv, "the caller's argv is not changed")

	t.Run("bwrap first", func(t *testing.T) {
		got, err := statusWrap([]string{"bwrap", "--die-with-parent"})
		require.NoError(t, err)
		assert.Equal(t, []string{sh, "-c", `exec "$@" 3>&2`, "acphost-status", "bwrap", "--die-with-parent"}, got)
	})
	t.Run("no die-with-parent", func(t *testing.T) {
		_, err := statusWrap([]string{"bwrap", "--unshare-pid"})
		assert.ErrorContains(t, err, "bwrap not found in argv")
	})
	t.Run("die-with-parent is first", func(t *testing.T) {
		_, err := statusWrap([]string{"--die-with-parent", "bwrap"})
		assert.ErrorContains(t, err, "bwrap not found in argv")
	})
	t.Run("empty", func(t *testing.T) {
		_, err := statusWrap(nil)
		assert.Error(t, err)
	})
}

// A stand-in for bwrap, run through statusWrap and the tap: fd 3 is a
// copy of stderr, so the status line reaches the tap while the program's
// own stderr and stdout stay apart. No bwrap or isolation binary needed.
func TestStatusWrapFd3ReachesTap(t *testing.T) {
	if _, err := trace.LookPath("sh"); err != nil {
		t.Skip("sh not on PATH")
	}
	tests := []struct {
		name   string
		script string
		want   tapResult
	}{
		{
			name:   "agent ran",
			script: "echo '{\"exit-code\": 3}' >&3\necho agent noise >&2\n",
			want:   tapResult{ranAgent: true, last: "agent noise"},
		},
		{
			name:   "setup failed",
			script: "echo 'bwrap: no such thing' >&2\nexit 1\n",
			want:   tapResult{last: "bwrap: no such thing"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			fake := filepath.Join(dir, "bwrap")
			require.NoError(t, os.WriteFile(fake, []byte("#!/bin/sh\n"+tt.script), 0o755))
			argv, err := statusWrap([]string{fake, "--die-with-parent"})
			require.NoError(t, err)

			var dst bytes.Buffer
			tap, w, err := newStderrTap(&dst)
			require.NoError(t, err)
			cmd := exec.Command(argv[0], argv[1:]...)
			cmd.Stderr = w
			runErr := cmd.Run()
			require.NoError(t, w.Close())
			_ = runErr // the exit status is not what is under test
			assert.Equal(t, tt.want, tap.wait(time.Minute))
		})
	}
}
