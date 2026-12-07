package acphost

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gfx-labs/acphost/pkg/cgroup"
	"github.com/gfx-labs/acphost/pkg/proc"
	"github.com/gfx-labs/acphost/pkg/sandbox"
	"github.com/gfx-labs/acphost/pkg/userns"
)

// The files in testdata/wire/v0.28.0 are bytes written by the v0.28.0
// release, the version jobshop stays on. These tests read them with
// today's readers. A failure means a change breaks an older client or
// host, so Protocol must bump (docs/notes/406-compat-v0.28.md). Do not
// regenerate the files to make a test pass.
const compatDir = wireDir + "/v0.28.0"

// compatCopy puts the fixtures named in files (dst name -> fixture name)
// into a fresh dir, so a reader that rewrites an index does not touch
// testdata.
func compatCopy(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for dst, src := range files {
		b, err := os.ReadFile(filepath.Join(compatDir, src))
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(dir, dst), b, 0o600))
	}
	return dir
}

func compatFile(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(compatDir, name))
	require.NoError(t, err)
	return b
}

func TestCompatV028Spec(t *testing.T) {
	s, err := ReadSpec(compatCopy(t, map[string]string{SpecFile: "spec.json"}))
	require.NoError(t, err)
	assert.Equal(t, Spec{
		Protocol: 1, Session: "s-compat", Command: "/usr/bin/agent",
		Args: []string{"--acp", "--verbose"}, Env: []string{"HOME=/home/agent", "LANG=C"},
		EnvHash: "0123abcd", Dir: "/work/compat", LeaseMS: 30000, GCRootDir: "/tmp/gcroots",
		MethodPrefix: "_compat/", GCRootPrefix: "compat-host-",
		Sandbox: &sandbox.Sandbox{
			Backend: "bwrap", Bwrap: "/usr/bin/bwrap",
			RO:    []sandbox.Mount{{Src: "/usr"}, {Src: "/etc/ssl", Dst: "/etc/ssl", SkipMissing: true}},
			RW:    []sandbox.Mount{{Src: "/work/compat"}},
			Tmpfs: []sandbox.Mount{{Src: "/tmp"}},
			Overlay: []sandbox.Overlay{{
				Dst: "/opt", Layers: []string{"/layers/a", "/layers/b"},
				Mode: "persist", Upper: "/overlay/upper", Work: "/overlay/work",
			}},
			Hide: []string{"/home/other"}, EnvKeep: []string{"PATH", "TERM"},
			Network: "pasta", Deny: []string{"10.0.0.0/8"}, Pasta: "/usr/bin/pasta",
			DNS: &sandbox.DNS{Forward: "9.9.9.9", Host: "10.0.2.3"}, ResolvConf: "/run/compat/resolv.conf",
			ExtraArgs: []string{"--unshare-uts"},
		},
		User: &userns.User{UID: 1000, GID: 1000, MapUID: 200000, MapGID: 200000, MapCount: 65536, Groups: []int{1000, 27}},
		Cgroup: &cgroup.Cgroup{
			Driver: cgroup.DriverSystemd, Parent: "acphost.slice",
			CPUMax: "50000 100000", MemoryMax: "2G", MemoryHigh: "1G", SwapMax: "0", PidsMax: 512,
		},
		Join:   map[string]string{"net": "/run/netns/compat", "mnt": "/proc/42/ns/mnt"},
		Listen: "0.0.0.0:0",
		TLS: &ListenTLS{
			Cert: "/etc/compat/host.pem", Key: "/etc/compat/host.key", ClientCA: "/etc/compat/ca.pem",
			Allow: []string{"controller.example"},
		},
	}, s)
}

// A spec with only the fields v0.28.0 always writes: every optional field
// reads as its zero value.
func TestCompatV028SpecMinimal(t *testing.T) {
	s, err := ReadSpec(compatCopy(t, map[string]string{SpecFile: "spec-minimal.json"}))
	require.NoError(t, err)
	assert.Equal(t, Spec{Protocol: 1, Session: "s-min", Command: "/bin/agent", Dir: "/work/min", LeaseMS: 1000}, s)
}

func TestCompatV028Exit(t *testing.T) {
	for _, c := range []struct {
		file string
		want Exit
	}{
		{"exit.json", Exit{
			Reason: "oom", ExitCode: -1, Signal: "killed", OOMKill: true,
			Cgroup: &cgroup.Stats{
				MemoryCurrent: 2147483648, MemoryPeak: 2147483648, CPUUsageUsec: 123456,
				OOMKills: 1, MemoryMaxEvents: 7,
			},
		}},
		// setup_error is the key proc's reader uses; Exit has no field for
		// it and ignores it.
		{"exit-spawn-failed.json", Exit{Reason: ReasonSpawnFailed, ExitCode: -1, Error: "start agent: exec: \"/nope\": no such file"}},
		// Optional fields are absent: they read as zero.
		{"exit-clean.json", Exit{Reason: "agent exited"}},
	} {
		t.Run(c.file, func(t *testing.T) {
			e, ok := ReadExit(compatCopy(t, map[string]string{ExitFile: c.file}))
			require.True(t, ok)
			assert.Equal(t, c.want, e)
		})
	}
}

func TestCompatV028Isolation(t *testing.T) {
	iso, ok, err := ReadIsolation(compatCopy(t, map[string]string{IsolationFile: "isolation.json"}))
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, Isolation{
		// No Leaf: v0.28.0 put the systemd limits on Dir (the field's doc
		// in proc says so), and a reader must see the empty default.
		Cgroup: &CgroupApplied{
			Dir: "/sys/fs/cgroup/acphost.slice/s-compat.scope", Driver: "systemd", Unit: "s-compat.scope",
			Limits: []LimitApplied{{File: "memory.max", Value: "2147483648"}, {File: "pids.max", Value: "512"}},
		},
		User: &UserApplied{UIDMap: []string{"1000 200000 65536"}, GIDMap: []string{"1000 200000 65536"}},
		Network: &NetworkApplied{
			Mode: "pasta", Deny: []string{"10.0.0.0/8"}, DNSForward: "9.9.9.9", DNSHost: "10.0.2.3",
			ResolvConf: "/run/compat/resolv.conf", PastaStarted: true,
		},
		Join:         map[string]proc.JoinApplied{"net": {Path: "/run/netns/compat", NS: "net:[4026532000]"}},
		Bwrap:        []string{"pasta", "--", "bwrap", "--die-with-parent", "--", "/usr/bin/agent"},
		PdeathHelper: []string{"/proc/self/exe", "pdeath"},
	}, iso)
	assert.Empty(t, iso.Cgroup.Leaf)

	// A host that applied nothing writes {}: present, every part nil.
	iso, ok, err = ReadIsolation(compatCopy(t, map[string]string{IsolationFile: "isolation-none.json"}))
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, Isolation{}, iso)
}

func TestCompatV028Listen(t *testing.T) {
	l, ok := ReadListen(compatCopy(t, map[string]string{ListenFile: "listen.json"}))
	require.True(t, ok)
	assert.Equal(t, ListenInfo{Addr: "[::]:41234", TLS: true}, l)
}

// The journal is 520 frames and its index has records for seq 1, 257, 513
// and the last frame, 520 (IndexEvery is 256). The first six frames are one
// of each kind the host writes; the rest are agent notifications.
func TestCompatV028Journal(t *testing.T) {
	const (
		last = 520
		ms   = 1793516305387
	)
	idxBefore := compatFile(t, IndexFile)
	read := func(t *testing.T, files map[string]string, since int64) []Frame {
		t.Helper()
		dir := compatCopy(t, files)
		frames, _, err := ReadJournal(filepath.Join(dir, JournalFile), since)
		require.NoError(t, err)
		return frames
	}
	both := map[string]string{JournalFile: "journal.ndjson", IndexFile: "journal.idx"}

	t.Run("all", func(t *testing.T) {
		frames := read(t, both, 0)
		require.Len(t, frames, last)
		for i, fr := range frames {
			assert.Equal(t, int64(i+1), fr.Seq)
			assert.Equal(t, int64(ms), fr.T)
		}
		want := goldenFrames
		for i, w := range want {
			assert.Equal(t, w.from, frames[i].From, "frame %d", i+1)
			assert.JSONEq(t, w.msg, string(frames[i].Msg), "frame %d", i+1)
		}
		assert.JSONEq(t, `{"jsonrpc":"2.0","method":"session/update","params":{"n":520}}`, string(frames[last-1].Msg))
	})

	// since uses the index: seq 300 starts from the record for 257, 513 and
	// 514 from the one for 513, and the tail from the last record.
	for _, c := range []struct {
		name  string
		since int64
		first int64 // seq of the first frame returned
		n     int
	}{
		{"since-1", 1, 2, last - 1},
		{"since-300", 300, 301, last - 300},
		{"since-513", 513, 514, last - 513},
		{"since-last", last, 0, 0},
		{"tail-3", -3, last - 2, 3},
		{"tail-300", -300, last - 299, 300},
	} {
		t.Run(c.name, func(t *testing.T) {
			frames := read(t, both, c.since)
			require.Len(t, frames, c.n)
			if c.n > 0 {
				assert.Equal(t, c.first, frames[0].Seq)
				assert.Equal(t, int64(last), frames[c.n-1].Seq)
			}
		})
	}

	t.Run("no-index", func(t *testing.T) {
		// A reader rebuilds a missing index to the same records v0.28.0's
		// host wrote.
		dir := compatCopy(t, map[string]string{JournalFile: "journal.ndjson"})
		frames, _, err := ReadJournal(filepath.Join(dir, JournalFile), 300)
		require.NoError(t, err)
		require.Len(t, frames, last-300)
		got, err := os.ReadFile(filepath.Join(dir, IndexFile))
		require.NoError(t, err)
		assert.Equal(t, idxBefore, got, "rebuilt journal.idx differs from the one v0.28.0 wrote")
	})

	t.Run("index-kept", func(t *testing.T) {
		// The index is complete and valid, so reading leaves it as it was.
		dir := compatCopy(t, both)
		_, _, err := ReadJournal(filepath.Join(dir, JournalFile), -10)
		require.NoError(t, err)
		got, err := os.ReadFile(filepath.Join(dir, IndexFile))
		require.NoError(t, err)
		assert.Equal(t, idxBefore, got)
	})

	t.Run("tail", func(t *testing.T) {
		dir := compatCopy(t, both)
		seq, at := JournalTail(dir)
		assert.Equal(t, int64(last), seq)
		assert.Equal(t, time.UnixMilli(ms), at)
	})

	t.Run("from-offset", func(t *testing.T) {
		// ReadFrom resumes at an offset ReadJournal returned.
		dir := compatCopy(t, both)
		first, off, err := ReadJournal(filepath.Join(dir, JournalFile), 0)
		require.NoError(t, err)
		require.Len(t, first, last)
		again, off2, err := ReadFrom(filepath.Join(dir, JournalFile), off)
		require.NoError(t, err)
		assert.Empty(t, again)
		assert.Equal(t, off, off2)
	})
}

// A master host accepts the hello a v0.28.0 client sends and answers with
// a welcome that client can read.
func TestCompatV028HostReadsHello(t *testing.T) {
	for _, file := range []string{"hello.json", "hello-since.json"} {
		t.Run(file, func(t *testing.T) {
			h := testHost(t)
			require.NoError(t, h.readAgent(bytes.NewReader(agentOutput(3, 10))))
			hostEnd, ctrl := net.Pipe()
			t.Cleanup(func() { _ = ctrl.Close() })
			served := make(chan struct{})
			go func() { h.serveConn(hostEnd); close(served) }()

			_ = ctrl.SetDeadline(time.Now().Add(5 * time.Second))
			_, err := ctrl.Write(compatFile(t, file))
			require.NoError(t, err)
			line, err := bufio.NewReader(ctrl).ReadBytes('\n')
			require.NoError(t, err, "no welcome for the v0.28.0 %s", file)

			// The v0.28.0 client reads Welcome with these fields.
			var w Welcome
			require.NoError(t, json.Unmarshal(line, &w))
			assert.Equal(t, Protocol, w.Protocol)
			assert.Equal(t, int64(3), w.Seq)
			assert.Equal(t, MethodName("", ""), MethodName(w.MethodPrefix, ""))
			_ = ctrl.Close()
			select {
			case <-served:
			case <-time.After(5 * time.Second):
				t.Fatal("serveConn did not return")
			}
		})
	}
}

// A master client sends the bytes a v0.28.0 host reads as a hello, and
// reads the welcome a v0.28.0 host wrote.
func TestCompatV028ClientReadsWelcome(t *testing.T) {
	cli, srv := net.Pipe()
	got := make(chan []byte, 1)
	go func() {
		defer func() { _ = srv.Close() }()
		line, _ := bufio.NewReader(srv).ReadBytes('\n')
		got <- line
		_, _ = srv.Write(compatFile(t, "welcome.json"))
	}()
	nc, _, w, err := hello(cli, connectOptions{}, func(err error) error { return err })
	require.NoError(t, err)
	_ = nc.Close()

	assert.Equal(t, string(compatFile(t, "hello.json")), string(<-got))
	assert.Equal(t, Welcome{
		Protocol: 1, Pid: 4242, AgentPid: 4243, Busy: true, Seq: 17,
		Initialize:   json.RawMessage(`{"protocolVersion":1,"agentCapabilities":{}}`),
		MethodPrefix: "_jobshop/",
	}, w)
}
