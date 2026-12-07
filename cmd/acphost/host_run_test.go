package main

import (
	"bytes"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/gfx-labs/acphost/pkg/acphost"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// shAgent writes a shell script agent. The minimal-path CI job has sh
// but the script is run through its #! line, so skip without /bin/sh.
func shAgent(t *testing.T, body string) string {
	t.Helper()
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh on PATH")
	}
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("no /bin/sh for the agent's #! line")
	}
	p := filepath.Join(t.TempDir(), "agent")
	require.NoError(t, os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o700))
	return p
}

// hostDone runs host and fails the test, instead of hanging it, if the
// host does not return.
func hostDone(t *testing.T, o opts, s acphost.Spec, errb *bytes.Buffer) int {
	t.Helper()
	code := make(chan int, 1)
	go func() { code <- host(o, s, errb) }()
	select {
	case c := <-code:
		return c
	case <-time.After(30 * time.Second):
		t.Fatal("host did not return")
		return -1
	}
}

func TestExitStatus(t *testing.T) {
	assert.Equal(t, "exit status 3", exitStatus(3).Error())
	assert.NoError(t, exit(0))
	err := exit(3)
	require.Error(t, err)
	var st exitStatus
	require.True(t, errors.As(err, &st))
	assert.Equal(t, exitStatus(3), st)
}

func TestSayListen(t *testing.T) {
	var b bytes.Buffer
	sayListen(&b, acphost.ListenInfo{Addr: "127.0.0.1:9", TLS: true})
	assert.Equal(t, "acphost: listening 127.0.0.1:9 (mutual tls)\n", b.String())
	b.Reset()
	sayListen(&b, acphost.ListenInfo{Addr: "127.0.0.1:9"})
	assert.Equal(t, "acphost: listening 127.0.0.1:9 (no tls, no authentication)\n", b.String())
}

// host in this process, with an agent that exits at once: it writes the
// spec, says where the socket is and returns 0.
func TestHostRunsToCompletion(t *testing.T) {
	dir := t.TempDir()
	s := acphost.Spec{Protocol: acphost.Protocol, Session: "t", Command: shAgent(t, "exit 0"), Dir: t.TempDir(), LeaseMS: 1000, GCRootDir: t.TempDir()}
	var errb bytes.Buffer
	require.Equal(t, 0, hostDone(t, opts{dir: dir}, s, &errb), errb.String())
	assert.Contains(t, errb.String(), "acphost: socket "+filepath.Join(dir, acphost.ACPSocket))
	assert.NotContains(t, errb.String(), "listening")
	got, err := acphost.ReadSpec(dir)
	require.NoError(t, err)
	assert.Equal(t, "t", got.Session)
	assert.False(t, acphost.Alive(dir), "no host left running")
}

// With Listen set the host prints the bound address, resolved from port
// 0, and with --verbose the isolation record.
func TestHostListenAndVerbose(t *testing.T) {
	dir := t.TempDir()
	s := acphost.Spec{Protocol: acphost.Protocol, Session: "t", Command: shAgent(t, "exit 0"), Dir: t.TempDir(), LeaseMS: 1000, GCRootDir: t.TempDir(), Listen: "127.0.0.1:0"}
	var errb bytes.Buffer
	require.Equal(t, 0, hostDone(t, opts{dir: dir, verbose: true}, s, &errb), errb.String())
	assert.Regexp(t, `acphost: listening 127\.0\.0\.1:[1-9][0-9]* \(no tls, no authentication\)`, errb.String())
	assert.NotContains(t, errb.String(), "127.0.0.1:0 ", "the port is resolved")
	_, ok, err := acphost.ReadIsolation(dir)
	require.NoError(t, err)
	require.True(t, ok, "the host wrote isolation.json")
	assert.Contains(t, errb.String(), "{", "isolation record as JSON")
	assert.False(t, acphost.Alive(dir), "no host left running")
}

// Main failing (here: the listen address is taken) is status 1 with the
// error on stderr, after the socket line.
func TestHostMainFails(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = taken.Close() })
	dir := t.TempDir()
	s := acphost.Spec{Protocol: acphost.Protocol, Session: "t", Command: shAgent(t, "exit 0"), Dir: t.TempDir(), LeaseMS: 1000, GCRootDir: t.TempDir(), Listen: taken.Addr().String()}
	var errb bytes.Buffer
	assert.Equal(t, 1, hostDone(t, opts{dir: dir}, s, &errb))
	assert.Contains(t, errb.String(), "acphost: socket")
	assert.Contains(t, errb.String(), "address already in use")
	assert.False(t, acphost.Alive(dir), "no host left running")
}
