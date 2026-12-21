package acphost

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gfx-labs/acphost/pkg/cgroup"
	"github.com/gfx-labs/acphost/pkg/hostenv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

// failWriter fails every write.
type failWriter struct{ err error }

func (w failWriter) Write([]byte) (int, error) { return 0, w.err }

// replayJournal writes lines to the host's journal and returns the byte
// offset after each of them.
func replayJournal(t *testing.T, h *Host, lines ...string) []int64 {
	t.Helper()
	var b bytes.Buffer
	var ends []int64
	for _, l := range lines {
		b.WriteString(l)
		ends = append(ends, int64(b.Len()))
	}
	require.NoError(t, os.WriteFile(filepath.Join(h.dir, JournalFile), b.Bytes(), 0o600))
	return ends
}

func notif(seq int64, method string) string {
	return fmt.Sprintf(`{"seq":%d,"t":1,"from":"agent","msg":{"jsonrpc":"2.0","method":%q}}`+"\n", seq, method)
}

func TestReplayRanges(t *testing.T) {
	h := testHost(t)
	// The journal starts at seq 5: older frames were rotated away. Seq 7 is
	// an agent request, 8 a client frame, 9 is not JSON; 10 is a notification
	// with no trailing newline yet, so it is not replayed.
	ends := replayJournal(t, h,
		notif(5, "a"),
		notif(6, "b"),
		`{"seq":7,"t":1,"from":"agent","msg":{"jsonrpc":"2.0","id":1,"method":"session/request_permission"}}`+"\n",
		`{"seq":8,"t":1,"from":"controller","msg":{"jsonrpc":"2.0","method":"session/cancel"}}`+"\n",
		"not json\n",
		notif(10, "c"),
		notif(11, "d")[:30],
	)

	for _, tc := range []struct {
		name         string
		off          int64
		from, to     int64
		want         []string // methods
		wantErr      bool
		writerFailed bool
	}{
		{name: "from before the oldest line", off: 0, from: 0, to: 6, want: []string{"a", "b"}},
		{name: "from just before the oldest", off: 0, from: 4, to: 100, want: []string{"a", "b", "c"}},
		{name: "from one past the newest", off: 0, from: 12, to: 20},
		{name: "from the newest complete frame", off: ends[5], from: 10, to: 20},
		{name: "to equals from", off: 0, from: 5, to: 5},
		{name: "to before from", off: 0, from: 9, to: 3},
		{name: "starts after the first frame", off: ends[0], from: 5, to: 6, want: []string{"b"}},
		{name: "stops at to", off: 0, from: 0, to: 5, want: []string{"a"}},
		{name: "skips requests, client frames and junk", off: ends[1], from: 6, to: 10, want: []string{"c"}},
		{name: "offset past the end", off: 1 << 30, from: 0, to: 20},
		{name: "negative offset", off: -1, from: 0, to: 20, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			err := h.replay(bufio.NewWriter(&out), tc.off, tc.from, tc.to)
			if tc.wantErr {
				require.Error(t, err)
				assert.Empty(t, out.String())
				return
			}
			require.NoError(t, err)
			var got []string
			for l := range strings.SplitSeq(strings.TrimSpace(out.String()), "\n") {
				if l != "" {
					got = append(got, l)
				}
			}
			var want []string
			for _, m := range tc.want {
				want = append(want, fmt.Sprintf(`{"jsonrpc":"2.0","method":%q}`, m))
			}
			assert.Equal(t, want, got)
		})
	}

	t.Run("write error is returned", func(t *testing.T) {
		boom := errors.New("peer gone")
		w := bufio.NewWriterSize(failWriter{boom}, 16) // smaller than one line
		assert.ErrorIs(t, h.replay(w, 0, 0, 20), boom)
	})
	t.Run("flush error is returned", func(t *testing.T) {
		boom := errors.New("peer gone")
		w := bufio.NewWriterSize(failWriter{boom}, 1<<20) // the write only buffers
		assert.ErrorIs(t, h.replay(w, 0, 0, 6), boom)
	})
}

func TestReplayJournalErrors(t *testing.T) {
	t.Run("missing journal", func(t *testing.T) {
		h := testHost(t)
		require.NoError(t, os.Remove(filepath.Join(h.dir, JournalFile)))
		assert.ErrorIs(t, h.replay(bufio.NewWriter(&bytes.Buffer{}), 0, 0, 5), os.ErrNotExist)
	})
	t.Run("journal is a directory", func(t *testing.T) {
		h := testHost(t)
		p := filepath.Join(h.dir, JournalFile)
		require.NoError(t, os.Remove(p))
		require.NoError(t, os.Mkdir(p, 0o700))
		assert.ErrorIs(t, h.replay(bufio.NewWriter(&bytes.Buffer{}), 0, 0, 5), unix.EISDIR)
	})
	t.Run("nothing to replay does not open the journal", func(t *testing.T) {
		h := testHost(t)
		require.NoError(t, os.Remove(filepath.Join(h.dir, JournalFile)))
		assert.NoError(t, h.replay(bufio.NewWriter(&bytes.Buffer{}), 0, 5, 5))
	})
}

func TestCheckNS(t *testing.T) {
	self, err := nsIno("/proc/self/ns/user")
	if err != nil {
		t.Skip("no /proc/self/ns")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "plain")
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	missing := filepath.Join(dir, "gone")
	euid := os.Geteuid()
	// The uid that owns our user namespace: 0 when we run in the initial one.
	ufd, err := unix.Open("/proc/self/ns/user", unix.O_RDONLY|unix.O_CLOEXEC, 0)
	require.NoError(t, err)
	owner, err := unix.IoctlGetUint32(ufd, unix.NS_GET_OWNER_UID)
	_ = unix.Close(ufd)
	if err != nil {
		t.Skipf("no owner uid: %v", err)
	}
	ownerUID := int(owner)

	for _, tc := range []struct {
		name     string
		t, p     string
		joinUser bool
		self     uint64
		euid     int
		want     string // "" is success
		skip     bool
	}{
		{name: "link does not exist", t: "net", p: missing, self: self, euid: euid, want: "join.net " + missing + ": no such file or directory"},
		{name: "directory is not a namespace", t: "net", p: dir, self: self, euid: euid, want: "join.net " + dir + ": not a namespace"},
		{name: "regular file is not a namespace", t: "ipc", p: file, self: self, euid: euid, want: "join.ipc " + file + ": not a namespace"},
		{name: "another type", t: "net", p: "/proc/self/ns/ipc", self: self, euid: euid, want: "join.net /proc/self/ns/ipc: is a ipc namespace"},
		{name: "user link for a pid join", t: "pid", p: "/proc/self/ns/user", self: self, euid: euid, want: "is a user namespace"},
		{name: "root has the caps", t: "net", p: "/proc/self/ns/net", self: self, euid: 0},
		{name: "joining a user namespace covers the rest", t: "net", p: "/proc/self/ns/net", joinUser: true, self: self, euid: 12345},
		{name: "user ns we own, not our own", t: "user", p: "/proc/self/ns/user", self: self + 1, euid: ownerUID, skip: ownerUID == 0},
		{name: "our own user ns", t: "user", p: "/proc/self/ns/user", self: self, euid: euid, want: "needs CAP_SYS_ADMIN in its user namespace", skip: euid == 0},
		{name: "user ns owned by another uid", t: "user", p: "/proc/self/ns/user", self: self + 1, euid: ownerUID + 1, want: "needs CAP_SYS_ADMIN in its user namespace"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.skip {
				t.Skip("needs a user namespace owned by a non-root caller")
			}
			err := checkNS(tc.t, tc.p, tc.joinUser, tc.self, tc.euid)
			if tc.want == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
			assert.True(t, Permanent(err))
			assert.Contains(t, err.Error(), tc.want)
			assert.True(t, Permanent(err))
		})
	}

	t.Run("net namespace without a user namespace join", func(t *testing.T) {
		if euid == 0 {
			t.Skip("root")
		}
		err := checkNS("net", "/proc/self/ns/net", false, self, euid)
		require.Error(t, err)
		// Reading the owning user namespace of our own net namespace works
		// unprivileged, so the failure is the missing CAP_SYS_ADMIN.
		assert.Contains(t, err.Error(), "join.net /proc/self/ns/net: ")
		assert.True(t, strings.Contains(err.Error(), "needs CAP_SYS_ADMIN, which uid") || strings.Contains(err.Error(), "owning user namespace"), err.Error())
		assert.True(t, Permanent(err))
	})
}

func TestNsName(t *testing.T) {
	for typ, flag := range nsFlags {
		assert.Equal(t, typ, nsName(flag))
	}
	assert.Equal(t, "unknown (0x1)", nsName(1))
	assert.Equal(t, "unknown (0x0)", nsName(0))
	assert.Equal(t, "unknown (-0x1)", nsName(-1))
}

func TestNsIno(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "plain")
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	var st unix.Stat_t
	require.NoError(t, unix.Stat(file, &st))

	// Not a namespace link: the inode of whatever is there.
	ino, err := nsIno(file)
	require.NoError(t, err)
	assert.Equal(t, st.Ino, ino)
	ino, err = nsIno(dir)
	require.NoError(t, err)
	assert.NotZero(t, ino)

	_, err = nsIno(filepath.Join(dir, "gone"))
	assert.ErrorIs(t, err, os.ErrNotExist)

	// A namespace link is stable and differs from the file.
	a, err := nsIno("/proc/self/ns/user")
	if err != nil {
		t.Skip("no /proc/self/ns")
	}
	b, err := nsIno("/proc/self/ns/user")
	require.NoError(t, err)
	assert.Equal(t, a, b)
	assert.NotEqual(t, a, ino)
}

func TestCallerHoldsGID(t *testing.T) {
	oldE, oldG := hostenv.Getegid, hostenv.Getgroups
	t.Cleanup(func() { hostenv.Getegid, hostenv.Getgroups = oldE, oldG })
	hostenv.Getegid = func() int { return 4242 }
	hostenv.Getgroups = func() ([]int, error) { return []int{7, 8}, nil }

	assert.True(t, callerHoldsGID(4242), "effective gid")
	assert.True(t, callerHoldsGID(8), "supplementary gid")
	assert.False(t, callerHoldsGID(9), "a gid the caller does not hold")
	assert.False(t, callerHoldsGID(0))
	assert.False(t, callerHoldsGID(-1))

	hostenv.Getgroups = func() ([]int, error) { return []int{9}, errors.New("no groups") }
	assert.False(t, callerHoldsGID(9), "groups unreadable: the listed gid does not count")
	assert.True(t, callerHoldsGID(4242), "effective gid needs no group list")
}

func TestPreflightIsolationOptions(t *testing.T) {
	f := newPreflightFixture(t)
	// The fixture's host stands in for the real one through an option.
	useFixture := func(e *preflightEnv) { *e = f.env }

	t.Run("options are applied", func(t *testing.T) {
		var called int
		rep, err := PreflightIsolation(Isolated{}, func(*preflightEnv) { called++ }, func(*preflightEnv) { called++ })
		require.NoError(t, err)
		assert.Equal(t, 2, called)
		assert.True(t, rep.OK())
		assert.Empty(t, rep.Checks)
	})
	t.Run("all checks on the fixture host", func(t *testing.T) {
		rep, err := PreflightIsolation(f.spec(), useFixture)
		require.NoError(t, err)
		assert.True(t, rep.OK(), rep.String())
		assert.Len(t, rep.Checks, len(allChecks))
	})
	t.Run("a failing check is in the report, not the error", func(t *testing.T) {
		require.NoError(t, os.Remove(filepath.Join(f.env.etc, "subuid")))
		t.Cleanup(func() { write(t, filepath.Join(f.env.etc, "subuid"), "4242:100000:65536\n") })
		rep, err := PreflightIsolation(f.spec(), useFixture)
		require.NoError(t, err)
		assert.False(t, rep.OK())
		var c PreflightCheck
		var ok bool
		for _, x := range rep.Checks {
			if x.Name == "user.subuid" {
				c, ok = x, true
			}
		}
		require.True(t, ok)
		assert.Contains(t, c.Reason, "subuid")
		assert.NotEmpty(t, c.Hint)
	})
	t.Run("defaults read the real host and do not panic", func(t *testing.T) {
		rep, err := PreflightIsolation(Isolated{Cgroup: &cgroup.Cgroup{Parent: "/nonexistent/acphost"}})
		require.NoError(t, err)
		assert.False(t, rep.OK())
	})
}

func TestPreflightCgroupBranches(t *testing.T) {
	t.Run("parent is a file", func(t *testing.T) {
		f := newPreflightFixture(t)
		p := filepath.Join(filepath.Dir(f.parent), "file")
		write(t, p, "")
		_, fl := preflightCgroupParent(cgroup.Cgroup{Parent: p}, f.env)
		require.NotNil(t, fl)
		assert.Contains(t, fl.reason, "is not a directory")
		assert.NotEmpty(t, fl.hint)
	})
	t.Run("no controllers asked for", func(t *testing.T) {
		f := newPreflightFixture(t)
		assert.Nil(t, preflightCgroupControllers(cgroup.Cgroup{Parent: f.parent}, f.parent))
	})
	t.Run("subtree_control missing", func(t *testing.T) {
		f := newPreflightFixture(t)
		require.NoError(t, os.Remove(filepath.Join(f.parent, "cgroup.subtree_control")))
		fl := preflightCgroupControllers(cgroup.Cgroup{Parent: f.parent, MemoryMax: "1G"}, f.parent)
		require.NotNil(t, fl)
		assert.Contains(t, fl.reason, "parent: ")
		assert.Contains(t, fl.reason, "no such file or directory")
	})
}

func TestResolveCommand(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "tool")
	require.NoError(t, os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o700))
	t.Chdir(dir)

	got, err := resolveCommand(bin, "")
	require.NoError(t, err)
	assert.Equal(t, bin, got, "a path is used as it is")
	_, err = resolveCommand(filepath.Join(dir, "gone"), "")
	assert.Error(t, err)

	got, err = resolveCommand("tool", dir)
	require.NoError(t, err)
	assert.Equal(t, bin, got)
	got, err = resolveCommand("tool", "/nonexistent:"+dir)
	require.NoError(t, err)
	assert.Equal(t, bin, got, "later PATH entries are searched")
	// An empty entry becomes ".", but filepath.Join drops it, so the lookup
	// is of the bare name "tool": not the file in the current dir.
	_, err = resolveCommand("tool", ":/nonexistent")
	assert.EqualError(t, err, "not found")
	_, err = resolveCommand("tool", "/nonexistent")
	assert.EqualError(t, err, "not found")
	_, err = resolveCommand("tool", "")
	assert.EqualError(t, err, "not found")
}
