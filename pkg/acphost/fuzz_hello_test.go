package acphost

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// helloDeadline bounds every step of a fuzz iteration. The real
// handshake allows 10s; a hang shows up here first.
const helloDeadline = 3 * time.Second

// helloSeeds are the lines both directions start from.
func helloSeeds(f *testing.F) {
	since := int64(1)
	good, err := json.Marshal(Hello{Protocol: Protocol})
	require.NoError(f, err)
	goodSince, err := json.Marshal(Hello{Protocol: Protocol, Since: &since})
	require.NoError(f, err)
	welcome, err := json.Marshal(Welcome{Protocol: Protocol, Pid: 1, AgentPid: 2, Seq: 3, Initialize: json.RawMessage(`{"a":1}`)})
	require.NoError(f, err)
	for _, s := range []string{
		string(good) + "\n",
		string(goodSince) + "\n",
		string(welcome) + "\n",
		`{"protocol":2}` + "\n",
		`{"protocol":0}` + "\n",
		`{"protocol":1,"since":-5}` + "\n",
		`{"protocol":1,"since":9223372036854775807}` + "\n",
		`{"protocol":1,"since":"x"}` + "\n",
		`{"protocol":1,"pid":"x"}` + "\n",
		`{"protocol":1,"method_prefix":"other"}` + "\n",
		`{"protocol":1}`,                  // no newline
		"\n",                              // empty line
		"",                                // nothing
		"not json\n",                      // non-JSON
		"null\n",                          // valid JSON, zero value
		"[]\n",                            // wrong shape
		string(good) + "\n{\"id\":1}\n",   // hello then a frame
		strings.Repeat("x", 2<<20),        // oversized, no newline
		strings.Repeat("x", 2<<20) + "\n", // oversized line
		`{"protocol":1,"pad":"` + strings.Repeat("x", maxHelloLine) + `"}` + "\n", // hello past the limit
	} {
		f.Add([]byte(s))
	}
}

// helloLine is data up to the first newline, and whether there was one.
func helloLine(data []byte) ([]byte, bool) {
	i := bytes.IndexByte(data, '\n')
	if i < 0 {
		return data, false
	}
	return data[:i+1], true
}

// FuzzHello feeds arbitrary bytes to both ends of the handshake over
// net.Pipe: as the client's hello line to the host (serveConn), and as the
// host's welcome line to the client (hello). Properties are in
// docs/notes/396-fuzz-hello.md.
func FuzzHello(f *testing.F) {
	helloSeeds(f)
	f.Fuzz(func(t *testing.T, data []byte) {
		t.Run("host", func(t *testing.T) { fuzzHostHello(t, data) })
		t.Run("client", func(t *testing.T) { fuzzClientWelcome(t, data) })
	})
}

// fuzzHostHello sends data to a host's accept path.
func fuzzHostHello(t *testing.T, data []byte) {
	h := testHost(t)
	// Frames in the journal, so a hello with since has something to replay.
	require.NoError(t, h.readAgent(bytes.NewReader(agentOutput(3, 10))))

	hostEnd, ctrl := net.Pipe()
	defer func() { _ = ctrl.Close() }()
	served := make(chan struct{})
	go func() { h.serveConn(hostEnd); close(served) }()

	_ = ctrl.SetDeadline(time.Now().Add(helloDeadline))
	go func() {
		_, _ = ctrl.Write(data)
		if !bytes.Contains(data, []byte{'\n'}) {
			// Without a newline the host waits for more, up to its own
			// 10s read deadline: end the stream.
			_ = ctrl.Close()
		}
	}()

	line, hasNL := helloLine(data)
	var hello Hello
	valid := hasNL && len(line) <= maxHelloLine &&
		json.Unmarshal(line, &hello) == nil && hello.Protocol == Protocol

	rd := bufio.NewReader(ctrl)
	got, err := rd.ReadBytes('\n')
	if !valid {
		// A refused hello gets no welcome, only a closed connection.
		require.Empty(t, got, "welcome for a hello that is not valid: %q", line)
		require.Error(t, err)
		require.NotErrorIs(t, err, net.ErrClosed)
		requireTimely(t, served)
		return
	}
	require.NoError(t, err, "no welcome for a valid hello %q", line)
	var w Welcome
	require.NoError(t, json.Unmarshal(got, &w))
	require.Equal(t, Protocol, w.Protocol)
	require.Equal(t, int64(3), w.Seq)
	require.Equal(t, MethodName("", ""), MethodName(w.MethodPrefix, ""))
	// The host is now in its read loop on the rest of data. Closing the
	// controller must end it.
	_ = ctrl.Close()
	requireTimely(t, served)
}

func requireTimely(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(helloDeadline):
		t.Fatal("serveConn did not return")
	}
}

// fuzzClientWelcome gives data to the client's hello as the host's reply.
func fuzzClientWelcome(t *testing.T, data []byte) {
	clientEnd, hostEnd := net.Pipe()
	defer func() { _ = hostEnd.Close() }()
	_ = hostEnd.SetDeadline(time.Now().Add(helloDeadline))

	// The fake host takes the hello line, answers with data and, with no
	// newline to end the welcome, closes.
	var sent []byte
	hostDone := make(chan struct{})
	go func() {
		defer close(hostDone)
		sent, _ = bufio.NewReader(hostEnd).ReadBytes('\n')
		_, _ = hostEnd.Write(data)
		if !bytes.Contains(data, []byte{'\n'}) {
			_ = hostEnd.Close()
		}
	}()

	type result struct {
		nc  net.Conn
		rd  *bufio.Reader
		w   Welcome
		err error
	}
	res := make(chan result, 1)
	go func() {
		nc, rd, w, err := hello(clientEnd, connectOptions{}, func(err error) error { return err })
		res <- result{nc, rd, w, err}
	}()
	var r result
	select {
	case r = <-res:
	case <-time.After(helloDeadline):
		_ = clientEnd.Close()
		t.Fatal("hello did not return")
	}
	defer func() { _ = clientEnd.Close() }()

	var hl Hello
	require.NoError(t, json.Unmarshal(bytes.TrimSpace(sent), &hl), "hello line sent: %q", sent)
	require.Equal(t, Protocol, hl.Protocol)

	line, hasNL := helloLine(data)
	var want Welcome
	valid := hasNL && json.Unmarshal(line, &want) == nil &&
		want.Protocol == Protocol && MethodName(want.MethodPrefix, "") == MethodName("", "")
	if !valid {
		require.Error(t, r.err, "welcome %q accepted", line)
		require.Nil(t, r.nc)
		require.Nil(t, r.rd)
		require.Equal(t, Welcome{}, r.w, "an error comes with the zero welcome")
		return
	}
	require.NoError(t, r.err, "welcome %q refused", line)
	require.NotNil(t, r.nc)
	require.NotNil(t, r.rd)
	require.Equal(t, Protocol, r.w.Protocol)
	require.Equal(t, fmt.Sprint(want), fmt.Sprint(r.w))
}
