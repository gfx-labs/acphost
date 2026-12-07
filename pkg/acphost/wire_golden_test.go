package acphost

import (
	"bufio"
	"encoding/json"
	"flag"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gfx-labs/acphost/pkg/cgroup"
	"github.com/gfx-labs/acphost/pkg/proc"
	"github.com/gfx-labs/acphost/pkg/sandbox"
	"github.com/gfx-labs/acphost/pkg/userns"
)

// The files in testdata/wire are the bytes the host and client write
// today. A field rename or removal changes them and fails this test, so a
// wire change is a decision (docs/notes/395-wire-golden.md). Regenerate
// with: go test ./pkg/acphost -run TestWireGolden -update
var updateWire = flag.Bool("update", false, "rewrite testdata/wire golden files")

const wireDir = "testdata/wire"

// checkWire compares got with the golden file name, or rewrites it with
// -update.
func checkWire(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join(wireDir, name)
	if *updateWire {
		require.NoError(t, os.MkdirAll(wireDir, 0o755))
		require.NoError(t, os.WriteFile(path, got, 0o644))
		return
	}
	want, err := os.ReadFile(path)
	require.NoError(t, err, "missing golden file, run with -update")
	assert.Equal(t, string(want), string(got), "%s changed: does Protocol need a bump? see docs/notes/395-wire-golden.md", name)
}

// wireCopy puts the golden file name into a fresh dir as as and returns
// the dir, so a reader sees what an older host wrote.
func wireCopy(t *testing.T, name, as string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(wireDir, name))
	require.NoError(t, err)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, as), b, 0o600))
	return dir
}

func goldenSpec() Spec {
	return Spec{
		Protocol:     Protocol,
		Session:      "s-golden",
		Command:      "/usr/bin/agent",
		Args:         []string{"--acp", "--verbose"},
		Env:          []string{"HOME=/home/agent", "LANG=C"},
		EnvHash:      "0123abcd",
		Dir:          "/work/golden",
		LeaseMS:      30000,
		GCRootDir:    "/tmp/gcroots",
		MethodPrefix: "_golden/",
		GCRootPrefix: "golden-host-",
		Sandbox: &sandbox.Sandbox{
			Backend: "bwrap",
			Bwrap:   "/usr/bin/bwrap",
			RO:      []sandbox.Mount{{Src: "/usr"}, {Src: "/etc/ssl", Dst: "/etc/ssl", SkipMissing: true}},
			RW:      []sandbox.Mount{{Src: "/work/golden"}},
			Tmpfs:   []sandbox.Mount{{Src: "/tmp"}},
			Overlay: []sandbox.Overlay{{
				Dst: "/opt", Layers: []string{"/layers/a", "/layers/b"},
				Mode: "persist", Upper: "/overlay/upper", Work: "/overlay/work",
			}},
			Hide:       []string{"/home/other"},
			EnvKeep:    []string{"PATH", "TERM"},
			Network:    "pasta",
			Deny:       []string{"10.0.0.0/8"},
			Pasta:      "/usr/bin/pasta",
			DNS:        &sandbox.DNS{Forward: "9.9.9.9", Host: "10.0.2.3"},
			ResolvConf: "/run/golden/resolv.conf",
			ExtraArgs:  []string{"--unshare-uts"},
		},
		User: &userns.User{UID: 1000, GID: 1000, MapUID: 200000, MapGID: 200000, MapCount: 65536, Groups: []int{1000, 27}},
		Cgroup: &cgroup.Cgroup{
			Driver: cgroup.DriverSystemd, Parent: "acphost.slice",
			CPUMax: "50000 100000", MemoryMax: "2G", MemoryHigh: "1G", SwapMax: "0", PidsMax: 512,
		},
		Join:   map[string]string{"net": "/run/netns/golden", "mnt": "/proc/42/ns/mnt"},
		Listen: "0.0.0.0:0",
		TLS: &ListenTLS{
			Cert: "/etc/golden/host.pem", Key: "/etc/golden/host.key", ClientCA: "/etc/golden/ca.pem",
			Allow: []string{"controller.example", "spiffe://example/controller"},
		},
	}
}

func goldenExit() Exit {
	return Exit{
		Reason: "oom", ExitCode: -1, Signal: "killed", OOMKill: true,
		Cgroup: &cgroup.Stats{
			MemoryCurrent: 2147483648, MemoryPeak: 2147483648, CPUUsageUsec: 123456,
			OOMKills: 1, MemoryMaxEvents: 7,
		},
	}
}

func goldenExitSpawnFailed() Exit {
	return Exit{Reason: ReasonSpawnFailed, ExitCode: -1, Error: "start agent: exec: \"/nope\": no such file"}
}

func goldenIsolation() Isolation {
	return Isolation{
		Cgroup: &CgroupApplied{
			Dir: "/sys/fs/cgroup/acphost.slice/s-golden.scope", Leaf: "/sys/fs/cgroup/acphost.slice/s-golden.scope/agent",
			Driver: "systemd", Unit: "s-golden.scope",
			Limits: []LimitApplied{{File: "memory.max", Value: "2147483648"}, {File: "pids.max", Value: "512"}},
		},
		User: &UserApplied{UIDMap: []string{"1000 200000 65536"}, GIDMap: []string{"1000 200000 65536"}},
		Network: &NetworkApplied{
			Mode: "pasta", Deny: []string{"10.0.0.0/8"}, DNSForward: "9.9.9.9", DNSHost: "10.0.2.3",
			ResolvConf: "/run/golden/resolv.conf", PastaStarted: true,
		},
		Join:         map[string]proc.JoinApplied{"net": {Path: "/run/netns/golden", NS: "net:[4026532000]"}},
		Bwrap:        []string{"pasta", "--", "bwrap", "--die-with-parent", "--", "/usr/bin/agent"},
		PdeathHelper: []string{"/proc/self/exe", "pdeath"},
	}
}

func goldenListen() ListenInfo { return ListenInfo{Addr: "[::]:41234", TLS: true} }

func goldenWelcome() Welcome {
	return Welcome{
		Protocol: Protocol, Pid: 4242, AgentPid: 4243, Busy: true, Seq: 17,
		Initialize:   json.RawMessage(`{"protocolVersion":1,"agentCapabilities":{}}`),
		MethodPrefix: "_golden/",
	}
}

// goldenFrames are journal lines of each kind the host writes: a request
// and a notification from the controller, and a response, a notification
// and a request from the agent.
var goldenFrames = []struct{ from, msg string }{
	{"controller", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1}}`},
	{"agent", `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}`},
	{"controller", `{"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":"s1"}}`},
	{"agent", `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"hi"}}}}`},
	{"agent", `{"jsonrpc":"2.0","id":"r1","method":"session/request_permission","params":{"sessionId":"s1"}}`},
	{"controller", `{"jsonrpc":"2.0","id":"r1","result":{"outcome":{"outcome":"cancelled"}}}`},
}

func TestWireGoldenHello(t *testing.T) {
	// Run hello against a fake host that answers with the golden welcome,
	// and keep the bytes the client wrote.
	wel, err := os.ReadFile(filepath.Join(wireDir, "welcome.json"))
	if *updateWire {
		b, merr := json.Marshal(goldenWelcome())
		require.NoError(t, merr)
		wel, err = slices.Concat(b, []byte("\n")), nil
	}
	require.NoError(t, err)

	cli, srv := net.Pipe()
	got := make(chan []byte, 1)
	go func() {
		defer func() { _ = srv.Close() }()
		line, _ := bufio.NewReader(srv).ReadBytes('\n')
		got <- line
		_, _ = srv.Write(wel)
	}()
	nc, _, w, err := hello(cli, connectOptions{methodPrefix: "_golden/"}, func(err error) error { return err })
	require.NoError(t, err)
	_ = nc.Close()

	checkWire(t, "hello.json", <-got)
	// The host writes the welcome with json.Marshal and a newline.
	b, err := json.Marshal(goldenWelcome())
	require.NoError(t, err)
	checkWire(t, "welcome.json", append(b, '\n'))
	assert.Equal(t, goldenWelcome(), w)

	// Since is only set by controllers outside this package, so the golden
	// is what a client with Since marshals to and what the host reads.
	since := int64(12)
	b, err = json.Marshal(Hello{Protocol: Protocol, Since: &since})
	require.NoError(t, err)
	checkWire(t, "hello-since.json", append(b, '\n'))
	raw, err := os.ReadFile(filepath.Join(wireDir, "hello-since.json"))
	require.NoError(t, err)
	var h Hello
	require.NoError(t, json.Unmarshal(raw, &h))
	require.NotNil(t, h.Since)
	assert.Equal(t, Hello{Protocol: Protocol, Since: &since}, h)
}

func TestWireGoldenSpec(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, WriteSpec(dir, goldenSpec()))
	got, err := os.ReadFile(filepath.Join(dir, SpecFile))
	require.NoError(t, err)
	checkWire(t, "spec.json", got)

	s, err := ReadSpec(wireCopy(t, "spec.json", SpecFile))
	require.NoError(t, err)
	assert.Equal(t, goldenSpec(), s)
}

// wireSupervised is a Host that writes its records into a fresh dir.
func wireSupervised(t *testing.T) *Host {
	t.Helper()
	h := testHost(t)
	sup, err := proc.Supervise(h.dir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sup.Close() })
	h.sup = sup
	return h
}

func TestWireGoldenExit(t *testing.T) {
	for _, c := range []struct {
		file string
		exit Exit
	}{
		{"exit.json", goldenExit()},
		{"exit-spawn-failed.json", goldenExitSpawnFailed()},
	} {
		t.Run(c.file, func(t *testing.T) {
			h := wireSupervised(t)
			h.writeExit(c.exit)
			got, err := os.ReadFile(filepath.Join(h.dir, ExitFile))
			require.NoError(t, err)
			checkWire(t, c.file, got)

			e, ok := ReadExit(wireCopy(t, c.file, ExitFile))
			require.True(t, ok)
			assert.Equal(t, c.exit, e)
		})
	}
}

func TestWireGoldenIsolation(t *testing.T) {
	h := wireSupervised(t)
	h.writeIsolation(goldenIsolation())
	got, err := os.ReadFile(filepath.Join(h.dir, IsolationFile))
	require.NoError(t, err)
	checkWire(t, "isolation.json", got)

	iso, ok, err := ReadIsolation(wireCopy(t, "isolation.json", IsolationFile))
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, goldenIsolation(), iso)
}

func TestWireGoldenListen(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, writeListen(dir, goldenListen()))
	got, err := os.ReadFile(filepath.Join(dir, ListenFile))
	require.NoError(t, err)
	checkWire(t, "listen.json", got)

	l, ok := ReadListen(wireCopy(t, "listen.json", ListenFile))
	require.True(t, ok)
	assert.Equal(t, goldenListen(), l)
}

// The host stamps each journal line with the wall clock, so the time is
// replaced by a fixed one before comparing; everything else is as written.
var journalTime = regexp.MustCompile(`"t":\d+`)

const goldenMS = 1793516305387

func TestWireGoldenJournal(t *testing.T) {
	h := testHost(t)
	before := time.Now().UnixMilli()
	h.mu.Lock()
	for _, f := range goldenFrames {
		h.record(f.from, []byte(f.msg))
	}
	h.mu.Unlock()
	after := time.Now().UnixMilli()

	raw, err := os.ReadFile(filepath.Join(h.dir, JournalFile))
	require.NoError(t, err)
	frames, _, err := ReadJournal(filepath.Join(h.dir, JournalFile), 0)
	require.NoError(t, err)
	require.Len(t, frames, len(goldenFrames))
	for _, fr := range frames {
		assert.GreaterOrEqual(t, fr.T, before)
		assert.LessOrEqual(t, fr.T, after)
	}
	checkWire(t, "journal.ndjson", journalTime.ReplaceAll(raw, []byte(`"t":1793516305387`)))

	got, _, err := ReadJournal(filepath.Join(wireDir, "journal.ndjson"), 0)
	require.NoError(t, err)
	require.Len(t, got, len(goldenFrames))
	for i, fr := range got {
		want := goldenFrames[i]
		assert.Equal(t, Frame{Seq: int64(i + 1), T: goldenMS, From: want.from, Msg: json.RawMessage(want.msg)}, fr)
	}
}
