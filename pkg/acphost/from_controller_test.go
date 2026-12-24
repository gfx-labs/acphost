package acphost

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// failingAgentIn fails every write, as a pipe to an agent that exited does.
type failingAgentIn struct{}

func (failingAgentIn) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }
func (failingAgentIn) Close() error              { return nil }

// fromControllerHost is a test host that logs to a buffer and writes
// agent input to a buffer.
func fromControllerHost(t *testing.T) (h *Host, logs, agentIn *bytes.Buffer) {
	t.Helper()
	h = testHost(t)
	logs, agentIn = &bytes.Buffer{}, &bytes.Buffer{}
	h.log = slog.New(slog.NewTextHandler(logs, nil))
	h.agentIn = nopWriteCloser{agentIn}
	return h, logs, agentIn
}

func journalBytes(t *testing.T, h *Host) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(h.dir, JournalFile))
	require.NoError(t, err)
	return b
}

func TestFromControllerNonJSON(t *testing.T) {
	h, logs, agentIn := fromControllerHost(t)
	c := newConn(1, nil, 0, 0)
	h.fromController(c, []byte("not json"))
	assert.Contains(t, logs.String(), "controller wrote non-JSON")
	assert.Contains(t, logs.String(), "not json")
	assert.Empty(t, agentIn.Bytes(), "junk is not forwarded")
	assert.Empty(t, journalBytes(t, h), "junk is not journaled")
}

// The SDK's cancel carries an id the agent never saw: it is dropped, not
// forwarded or journaled.
func TestFromControllerCancelRequestDropped(t *testing.T) {
	h, _, agentIn := fromControllerHost(t)
	c := newConn(1, nil, 0, 0)
	h.fromController(c, []byte(`{"jsonrpc":"2.0","method":"$/cancel_request","params":{"requestId":7}}`))
	assert.Empty(t, agentIn.Bytes())
	assert.Empty(t, journalBytes(t, h))
	assert.Empty(t, h.calls)
}

// A second initialize is answered from the cached result and never
// reaches the agent.
func TestFromControllerInitializeReplay(t *testing.T) {
	h, _, agentIn := fromControllerHost(t)
	h.initResult = json.RawMessage(`{"protocolVersion":1}`)
	c := newConn(1, nil, 0, 0)
	h.fromController(c, []byte(`{"jsonrpc":"2.0","id":5,"method":"initialize","params":{}}`))

	assert.Empty(t, agentIn.Bytes(), "the agent is not asked again")
	assert.Empty(t, h.calls, "no call is pending")
	c.mu.Lock()
	defer c.mu.Unlock()
	require.Len(t, c.q, 1)
	assert.JSONEq(t, `{"jsonrpc":"2.0","id":5,"result":{"protocolVersion":1}}`, string(c.q[0].line))
	assert.NotEmpty(t, journalBytes(t, h), "the controller's request is journaled")
}

// A request gets a host id, so two controllers cannot clash, and the
// original id is kept for the reply.
func TestFromControllerRequestRenumbered(t *testing.T) {
	h, _, agentIn := fromControllerHost(t)
	c := newConn(3, nil, 0, 0)
	h.fromController(c, []byte(`{"jsonrpc":"2.0","id":9,"method":"session/prompt","params":{}}`))

	var got map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(bytes.TrimSpace(agentIn.Bytes()), &got))
	assert.JSONEq(t, `"h1"`, string(got["id"]))
	require.Contains(t, h.calls, `"h1"`)
	assert.Equal(t, pendingCall{gen: 3, origID: json.RawMessage("9"), method: "session/prompt"}, h.calls[`"h1"`])
	assert.Equal(t, 1, h.prompts)
}

// A response answers an agent request, which is then no longer pending.
func TestFromControllerResponseClearsAgentRequest(t *testing.T) {
	h, _, agentIn := fromControllerHost(t)
	h.agentReqs[`7`] = json.RawMessage(`{"id":7}`)
	c := newConn(1, nil, 0, 0)
	h.fromController(c, []byte(`{"jsonrpc":"2.0","id":7,"result":{}}`))
	assert.Empty(t, h.agentReqs)
	assert.Contains(t, agentIn.String(), `"id":7`)
}

func TestFromControllerStop(t *testing.T) {
	h, _, agentIn := fromControllerHost(t)
	c := newConn(1, nil, 0, 0)
	h.fromController(c, []byte(`{"jsonrpc":"2.0","method":"`+MethodStop+`"}`))
	select {
	case <-h.stopping:
	default:
		t.Fatal("stop was not requested")
	}
	assert.Equal(t, "controller requested stop", h.stopReason)
	assert.Empty(t, agentIn.Bytes())
}

// A write to a dead agent is logged; the controller connection stays up.
func TestFromControllerAgentWriteFails(t *testing.T) {
	h, logs, _ := fromControllerHost(t)
	h.agentIn = failingAgentIn{}
	c := newConn(1, nil, 0, 0)
	h.fromController(c, []byte(`{"jsonrpc":"2.0","method":"session/cancel"}`))
	assert.Contains(t, logs.String(), "write to agent")
	assert.Contains(t, logs.String(), "broken pipe")
	c.mu.Lock()
	defer c.mu.Unlock()
	assert.False(t, c.closed)
}

// listenAcp serves one connection on dir's acp.sock with handle.
func listenAcp(t *testing.T, dir string, handle func(net.Conn)) {
	t.Helper()
	ln, err := net.Listen("unix", filepath.Join(dir, ACPSocket))
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		nc, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = nc.Close() }()
		handle(nc)
	}()
}

// writeSpawnFailed leaves an exit.json newer than spec.json with no host
// holding the lock, which is what spawnFailure reports.
func writeSpawnFailed(t *testing.T, dir, msg string) {
	t.Helper()
	require.NoError(t, WriteSpec(dir, Spec{Protocol: Protocol}))
	b, err := json.Marshal(Exit{Reason: ReasonSpawnFailed, ExitCode: -1, Error: msg})
	require.NoError(t, err)
	p := filepath.Join(dir, ExitFile)
	require.NoError(t, os.WriteFile(p, b, 0o600))
	later := time.Now().Add(time.Minute)
	require.NoError(t, os.Chtimes(p, later, later))
}

// The socket is up before the agent starts: a host that failed to spawn
// closes it without a welcome, and Connect reports the spawn error.
func TestConnectClosedWithoutWelcomeSpawnFailed(t *testing.T) {
	dir := t.TempDir()
	writeSpawnFailed(t, dir, "no such agent")
	listenAcp(t, dir, readHelloThenClose)

	nc, rd, w, err := Connect(context.Background(), dir)
	require.Error(t, err)
	var se *SpawnError
	require.ErrorAs(t, err, &se)
	assert.Equal(t, "no such agent", se.Err.Error())
	assert.Nil(t, nc)
	assert.Nil(t, rd)
	assert.Equal(t, Welcome{}, w)
}

// Without a spawn failure on disk the read error is returned as it is.
func TestConnectClosedWithoutWelcome(t *testing.T) {
	dir := t.TempDir()
	listenAcp(t, dir, readHelloThenClose)

	nc, rd, w, err := Connect(context.Background(), dir)
	require.Error(t, err)
	var se *SpawnError
	assert.False(t, errors.As(err, &se), "%v", err)
	assert.ErrorContains(t, err, "host welcome")
	assert.Nil(t, nc)
	assert.Nil(t, rd)
	assert.Equal(t, Welcome{}, w)
}

// A stale exit.json (older than the spec) is not this run's failure.
func TestConnectClosedWithoutWelcomeStaleExit(t *testing.T) {
	dir := t.TempDir()
	writeSpawnFailed(t, dir, "old")
	old := time.Now().Add(-time.Hour)
	require.NoError(t, os.Chtimes(filepath.Join(dir, ExitFile), old, old))
	listenAcp(t, dir, readHelloThenClose)

	_, _, _, err := Connect(context.Background(), dir)
	require.Error(t, err)
	var se *SpawnError
	assert.False(t, errors.As(err, &se), "%v", err)
}

// With no socket at all and a spawn failure on disk, the dial error is
// replaced by the spawn error; without one it is the dial error.
func TestConnectDialError(t *testing.T) {
	dir := t.TempDir()
	_, _, _, err := Connect(context.Background(), dir)
	require.Error(t, err)
	assert.ErrorIs(t, err, os.ErrNotExist)

	writeSpawnFailed(t, dir, "boom")
	_, _, _, err = Connect(context.Background(), dir)
	var se *SpawnError
	require.ErrorAs(t, err, &se)
	assert.Equal(t, "boom", se.Err.Error())
}

func TestWriteSpecRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s := Spec{Protocol: Protocol, Session: "s1", Command: "/bin/agent", Args: []string{"-x"}, Dir: dir, LeaseMS: 5}
	require.NoError(t, WriteSpec(dir, s))

	fi, err := os.Stat(filepath.Join(dir, SpecFile))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), fi.Mode().Perm(), "the spec may hold env secrets")
	b, err := os.ReadFile(filepath.Join(dir, SpecFile))
	require.NoError(t, err)
	assert.Contains(t, string(b), "\n  \"session\": \"s1\"", "indented")

	got, err := ReadSpec(dir)
	require.NoError(t, err)
	assert.Equal(t, s, got)
}

// A second write replaces the first, and a shorter spec leaves no tail.
func TestWriteSpecOverwrites(t *testing.T) {
	dir := t.TempDir()
	long := Spec{Protocol: Protocol, Session: "s1", Env: []string{"A=" + string(bytes.Repeat([]byte("x"), 500))}}
	require.NoError(t, WriteSpec(dir, long))
	short := Spec{Protocol: Protocol, Session: "s2"}
	require.NoError(t, WriteSpec(dir, short))
	got, err := ReadSpec(dir)
	require.NoError(t, err)
	assert.Equal(t, short, got)
}

func TestWriteSpecWriteFails(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "missing")
	err := WriteSpec(dir, Spec{Protocol: Protocol})
	require.Error(t, err)
	assert.ErrorIs(t, err, os.ErrNotExist)
}

// readHelloThenClose reads the client's hello and hangs up without a
// welcome. Reading first keeps the client's write from racing the close.
func readHelloThenClose(nc net.Conn) {
	_, _ = bufio.NewReader(nc).ReadBytes('\n')
}
