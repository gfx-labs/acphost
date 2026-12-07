package acphost

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A seeded model of replay (#407). Each iteration drives a Host with no
// agent process through random agent output, controller calls, stalled and
// dropped controllers, and reconnects with random since values, and checks
// what every controller connection received against a model:
//
//   - agent notifications with seq > since arrive exactly once, in seq
//     order, with no gap (replay, live frames and queue overflow);
//   - an agent request still unanswered at connect arrives once;
//   - a controller call is answered once on the connection that made it, or,
//     for a prompt whose connection is gone, as one turn_end on the next;
//   - the welcome's seq and busy flag match.
//
// The agent is the test itself: it writes into readAgent through a pipe and
// reads the host's lines from a channel, so nothing waits on a clock.
// ACPHOST_REPLAY_SEED=<n> replays a seed the run logged;
// -run 'TestReplayModel/iter17' one iteration of it.

const replaySeedEnv = "ACPHOST_REPLAY_SEED"

func TestReplayModel(t *testing.T) {
	seed := rand.Uint64()
	if s := os.Getenv(replaySeedEnv); s != "" {
		v, err := strconv.ParseUint(s, 10, 64)
		require.NoError(t, err, replaySeedEnv)
		seed = v
	}
	t.Logf("seed %d (set %s to repeat)", seed, replaySeedEnv)
	iters := 200
	if testing.Short() {
		iters = 40
	}
	oldFrames := queueFrames
	t.Cleanup(func() { queueFrames = oldFrames })
	for i := range iters {
		t.Run(fmt.Sprintf("iter%d", i), func(t *testing.T) {
			// Compressing syncs to disk, so only some iterations do it.
			runReplayModel(t, rand.New(rand.NewPCG(seed, uint64(i))), i%50 == 0)
		})
		if t.Failed() {
			t.Logf("failed at iteration %d: %s=%d", i, replaySeedEnv, seed)
			return
		}
	}
}

// replayWait bounds every wait on an event, so a lost frame fails the test
// instead of hanging it.
const replayWait = 20 * time.Second

// agentSink is the host's view of the agent's stdin: one channel item per
// line the host writes.
type agentSink struct{ ch chan []byte }

func (s agentSink) Write(p []byte) (int, error) {
	s.ch <- bytes.Clone(bytes.TrimSpace(p))
	return len(p), nil
}
func (agentSink) Close() error { return nil }

// rconn is the controller side of one connection.
type rconn struct {
	id      int
	nc      net.Conn
	rd      *bufio.Reader
	since   int64 // the seq after which its notifications are expected
	welcome Welcome
	served  chan struct{} // closed when the host's serveConn returned
	done    chan struct{} // closed when the reader goroutine ended

	// Expected non-notification deliveries.
	expReqs, expResps, expTE map[string]bool
	barriered                bool

	mu      sync.Mutex
	gate    chan struct{} // non-nil: the reader is stalled
	notifs  []int
	reqs    []string
	resps   []string
	ends    []string
	other   []string
	waiters map[int]chan struct{}
	asked   map[string]bool // agent requests this side answered
}

func (c *rconn) readLoop(turnEnd string) {
	defer close(c.done)
	for {
		c.mu.Lock()
		g := c.gate
		c.mu.Unlock()
		if g != nil {
			<-g
		}
		line, err := c.rd.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			c.record(line, turnEnd)
		}
		if err != nil {
			return
		}
	}
}

func (c *rconn) record(line []byte, turnEnd string) {
	var m struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			N      int `json:"n"`
			Result struct {
				K int `json:"k"`
			} `json:"result"`
		} `json:"params"`
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := json.Unmarshal(line, &m); err != nil {
		c.other = append(c.other, string(line))
		return
	}
	switch {
	case m.Method == "session/update":
		c.notifs = append(c.notifs, m.Params.N)
		if w, ok := c.waiters[m.Params.N]; ok {
			close(w)
			delete(c.waiters, m.Params.N)
		}
	case m.Method == turnEnd:
		c.ends = append(c.ends, strconv.Itoa(m.Params.Result.K))
	case m.Method != "" && len(m.ID) > 0:
		c.reqs = append(c.reqs, unquote(m.ID))
	case m.Method == "" && len(m.ID) > 0:
		c.resps = append(c.resps, unquote(m.ID))
	default:
		c.other = append(c.other, string(line))
	}
}

func unquote(id json.RawMessage) string {
	var s string
	if json.Unmarshal(id, &s) != nil {
		return string(id)
	}
	return s
}

// waitNotif returns a channel closed once notification n arrived.
func (c *rconn) waitNotif(n int) <-chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := make(chan struct{})
	if slices.Contains(c.notifs, n) {
		close(ch)
		return ch
	}
	c.waiters[n] = ch
	return ch
}

func (c *rconn) stall() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gate == nil {
		c.gate = make(chan struct{})
	}
}

func (c *rconn) unstall() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gate != nil {
		close(c.gate)
		c.gate = nil
	}
}

// rcall is a controller call the host forwarded to the agent.
type rcall struct {
	k        int
	hid      json.RawMessage
	prompt   bool
	conn     *rconn
	answered bool
}

type replayModel struct {
	t    *testing.T
	rng  *rand.Rand
	h    *Host
	w    *io.PipeWriter // the agent's stdout
	sink chan []byte    // the agent's stdin
	end  chan error     // readAgent's result

	turnEnd string
	seq     int64
	nextN   int
	nextK   int
	nextReq int
	notifs  []int // numbers, in seq order
	nseq    map[int]int64
	pending map[string]bool // agent requests no controller answered yet
	calls   []*rcall
	prompts int
	cur     *rconn
	teWait  []int // turn_ends for the next connection
	dirty   bool  // something was emitted since the last barrier
	conns   []*rconn
}

func runReplayModel(t *testing.T, rng *rand.Rand, compress bool) {
	// Small bounds so the overflow-and-replay path runs in most iterations.
	queueFrames = 2 + rng.IntN(6)
	h := testHost(t)
	sink := make(chan []byte, 4096)
	h.agentIn = agentSink{sink}
	pr, pw := io.Pipe()
	m := &replayModel{
		t: t, rng: rng, h: h, w: pw, sink: sink, end: make(chan error, 1),
		turnEnd: h.spec.method("turn_end"),
		nseq:    map[int]int64{}, pending: map[string]bool{},
	}
	go func() { m.end <- h.readAgent(pr) }()
	t.Cleanup(func() { m.shutdown() })

	steps := 10 + rng.IntN(40)
	for range steps {
		m.step()
		if t.Failed() {
			return
		}
	}
	if m.cur == nil {
		m.connect()
	}
	m.barrier(m.cur)
	m.check(m.cur, true)
	m.cur = nil
	m.verifyJournal(compress)
}

func (m *replayModel) fatalf(format string, args ...any) {
	m.t.Helper()
	m.t.Fatalf(format, args...)
}

func (m *replayModel) shutdown() {
	for _, c := range m.conns {
		c.unstall()
		_ = c.nc.Close()
		<-c.served
		<-c.done
	}
	_ = m.w.Close()
	if err := <-m.end; err != nil {
		m.t.Errorf("readAgent: %v", err)
	}
}

// agentWrite sends one line from the agent and returns once the host has
// journaled and routed it: a later blank line is read only after the
// scanner finished the previous frame.
func (m *replayModel) agentWrite(line string) {
	m.t.Helper()
	m.seq++
	m.dirty = true
	if _, err := io.WriteString(m.w, line+"\n"); err != nil {
		m.fatalf("agent write: %v", err)
	}
	m.syncAgent()
}

func (m *replayModel) syncAgent() {
	if _, err := io.WriteString(m.w, "\n"); err != nil {
		m.fatalf("agent sync: %v", err)
	}
}

// ctrlSend sends one line from the controller and returns the line the
// host forwarded to the agent, which also tells that the host handled it.
func (m *replayModel) ctrlSend(c *rconn, line string) []byte {
	m.t.Helper()
	m.seq++
	if _, err := io.WriteString(c.nc, line+"\n"); err != nil {
		m.fatalf("controller write: %v", err)
	}
	select {
	case b := <-m.sink:
		return b
	case <-time.After(replayWait):
		m.fatalf("host did not forward %s", line)
		return nil
	}
}

func (m *replayModel) step() {
	t := m.t
	t.Helper()
	switch r := m.rng.IntN(100); {
	case r < 30:
		for range 1 + m.rng.IntN(12) {
			m.notify()
		}
	case r < 38:
		if len(m.pending) < 100 {
			m.nextReq++
			id := fmt.Sprintf("a%d", m.nextReq)
			m.pending[id] = true
			if m.cur != nil {
				m.cur.expReqs[id] = true
			}
			m.agentWrite(fmt.Sprintf(`{"jsonrpc":"2.0","id":%q,"method":"fs/read_text_file","params":{}}`, id))
		}
	case r < 48:
		if m.cur != nil {
			m.call()
		}
	case r < 58:
		m.answerCall()
	case r < 66:
		m.answerRequest()
	case r < 72:
		if m.cur != nil {
			if m.rng.IntN(2) == 0 {
				m.cur.stall()
			} else {
				m.cur.unstall()
			}
		}
	case r < 78:
		if m.cur != nil {
			m.disconnect()
		}
	case r < 92:
		m.connect()
	default:
		if m.cur != nil {
			m.barrier(m.cur)
			m.check(m.cur, true)
		}
	}
}

func (m *replayModel) notify() {
	m.nextN++
	n := m.nextN
	m.notifs = append(m.notifs, n)
	m.agentWrite(fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/update","params":{"n":%d}}`, n))
	m.nseq[n] = m.seq
}

// call has the current controller send a request; the agent answers it
// later, in answerCall.
func (m *replayModel) call() {
	m.nextK++
	c := &rcall{k: m.nextK, conn: m.cur, prompt: m.rng.IntN(3) > 0}
	method := "session/set_mode"
	if c.prompt {
		method = "session/prompt"
	}
	fwd := m.ctrlSend(m.cur, fmt.Sprintf(`{"jsonrpc":"2.0","id":"c%d","method":%q,"params":{}}`, c.k, method))
	var f struct {
		ID json.RawMessage `json:"id"`
	}
	require.NoError(m.t, json.Unmarshal(fwd, &f))
	c.hid = f.ID
	if c.prompt {
		m.prompts++
	}
	m.calls = append(m.calls, c)
}

// answerCall has the agent answer a random open call, and records where
// the answer must go.
func (m *replayModel) answerCall() {
	var open []*rcall
	for _, c := range m.calls {
		if !c.answered {
			open = append(open, c)
		}
	}
	if len(open) == 0 {
		return
	}
	c := open[m.rng.IntN(len(open))]
	c.answered = true
	if c.prompt {
		m.prompts--
	}
	switch {
	case c.conn == m.cur:
		c.conn.expResps[fmt.Sprintf("c%d", c.k)] = true
	case c.prompt && m.cur != nil:
		m.cur.expTE[strconv.Itoa(c.k)] = true
	case c.prompt:
		m.teWait = append(m.teWait, c.k)
	}
	m.agentWrite(fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"k":%d}}`, c.hid, c.k))
}

// answerRequest has the current controller answer an agent request it was
// given and has not answered.
func (m *replayModel) answerRequest() {
	c := m.cur
	if c == nil {
		return
	}
	c.mu.Lock()
	var open []string
	for _, id := range c.reqs {
		if !c.asked[id] && m.pending[id] {
			open = append(open, id)
		}
	}
	c.mu.Unlock()
	if len(open) == 0 {
		return
	}
	id := open[m.rng.IntN(len(open))]
	c.mu.Lock()
	c.asked[id] = true
	c.mu.Unlock()
	delete(m.pending, id)
	m.ctrlSend(c, fmt.Sprintf(`{"jsonrpc":"2.0","id":%q,"result":{}}`, id))
}

// barrier makes the agent emit a marker notification and waits for c to
// get it. Everything the host queued for c before then is ahead of it.
func (m *replayModel) barrier(c *rconn) {
	m.t.Helper()
	c.unstall()
	m.notify()
	select {
	case <-c.waitNotif(m.nextN):
	case <-time.After(replayWait):
		m.fatalf("conn %d (since %d) never got notification %d (seq %d)", c.id, c.since, m.nextN, m.nseq[m.nextN])
	}
	c.barriered = true
	m.dirty = false
}

// connect opens a connection with a random since, replacing the current one
// if there is one.
func (m *replayModel) connect() {
	t := m.t
	t.Helper()
	prev := m.cur
	if prev != nil && prev.barriered && !m.dirty {
		m.check(prev, true)
	}
	hostEnd, ctrlEnd := net.Pipe()
	c := &rconn{
		id: len(m.conns) + 1, nc: ctrlEnd, rd: bufio.NewReaderSize(ctrlEnd, 1<<16),
		served: make(chan struct{}), done: make(chan struct{}),
		waiters: map[int]chan struct{}{}, asked: map[string]bool{},
		expReqs: map[string]bool{}, expResps: map[string]bool{}, expTE: map[string]bool{},
	}
	go func() { m.h.serveConn(hostEnd); close(c.served) }()

	// Agent output racing with the connect: the welcome's seq may be
	// anywhere in the burst.
	seq0 := m.seq
	var burst chan struct{}
	if m.rng.IntN(3) == 0 {
		burst = m.startBurst(1 + m.rng.IntN(20))
	}

	hello := Hello{Protocol: Protocol}
	// eff is what the host replays after, once the welcome gave its seq.
	eff := int64(-1)
	switch k := m.rng.IntN(6); k {
	case 0:
	case 1:
		hello.Since, eff = new(int64), 0
	case 2:
		v := m.rng.Int64N(m.seq + 1)
		hello.Since, eff = &v, v
	case 3:
		// What a client that kept count would ask for: the last
		// notification it saw.
		var v int64
		if prev != nil {
			prev.mu.Lock()
			if n := len(prev.notifs); n > 0 {
				v = m.nseq[prev.notifs[n-1]]
			}
			prev.mu.Unlock()
		}
		hello.Since, eff = &v, v
	case 4:
		v := m.seq + m.rng.Int64N(3) // at or past the tail
		hello.Since = &v
	default:
		v := -1 - m.rng.Int64N(3)
		hello.Since, eff = &v, 0
	}
	hb, err := json.Marshal(hello)
	require.NoError(t, err)
	m.writeHello(c, hb)
	if eff < 0 || eff > c.welcome.Seq {
		eff = c.welcome.Seq // no since, or at or past the tail: live frames only
	}
	c.since = eff
	for id := range m.pending {
		c.expReqs[id] = true
	}
	for _, k := range m.teWait {
		c.expTE[strconv.Itoa(k)] = true
	}
	m.teWait = nil
	m.conns = append(m.conns, c)
	m.cur = c
	if burst == nil {
		assert.Equal(t, m.seq, c.welcome.Seq, "welcome seq, conn %d", c.id)
	} else {
		assert.GreaterOrEqual(t, c.welcome.Seq, seq0, "welcome seq, conn %d", c.id)
		assert.LessOrEqual(t, c.welcome.Seq, m.seq, "welcome seq, conn %d", c.id)
	}
	assert.Equal(t, m.prompts > 0, c.welcome.Busy, "welcome busy, conn %d", c.id)
	go c.readLoop(m.turnEnd)
	if burst != nil {
		<-burst
		m.syncAgent()
	}

	if prev != nil {
		// The host closes the replaced connection once the new one is in.
		prev.unstall()
		<-prev.served
		<-prev.done
		m.check(prev, false)
	}
}

// startBurst has the agent write n notifications without waiting for the
// host. The model is told up front what their seqs will be: nothing else
// emits until the returned channel closes.
func (m *replayModel) startBurst(n int) chan struct{} {
	var b bytes.Buffer
	for range n {
		m.nextN++
		m.seq++
		m.notifs = append(m.notifs, m.nextN)
		m.nseq[m.nextN] = m.seq
		fmt.Fprintf(&b, `{"jsonrpc":"2.0","method":"session/update","params":{"n":%d}}`+"\n", m.nextN)
	}
	m.dirty = true
	done := make(chan struct{})
	go func() {
		defer close(done)
		// One line per write, so the host can interleave between them.
		for _, ln := range bytes.SplitAfter(b.Bytes(), []byte("\n")) {
			if len(ln) > 0 {
				_, _ = m.w.Write(ln)
			}
		}
	}()
	return done
}

func (m *replayModel) writeHello(c *rconn, hb []byte) {
	m.t.Helper()
	werr := make(chan error, 1)
	go func() { _, err := c.nc.Write(append(hb, '\n')); werr <- err }()
	line, err := c.rd.ReadBytes('\n')
	if err != nil {
		m.fatalf("conn %d: no welcome: %v", c.id, err)
	}
	require.NoError(m.t, <-werr)
	require.NoError(m.t, json.Unmarshal(line, &c.welcome))
}

// disconnect drops the current controller without a barrier, as a crashed
// client does.
func (m *replayModel) disconnect() {
	c := m.cur
	c.unstall()
	_ = c.nc.Close()
	<-c.served
	<-c.done
	m.cur = nil
	// The stream is complete only if nothing was emitted after its last
	// barrier.
	m.check(c, c.barriered && !m.dirty)
}

// check compares what c received with the model. With exact, everything
// emitted so far must have arrived; otherwise what arrived must be an
// exact-once, in-order prefix.
func (m *replayModel) check(c *rconn, exact bool) {
	t := m.t
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	want, got := []int{}, append([]int{}, c.notifs...)
	for _, n := range m.notifs {
		if m.nseq[n] > c.since {
			want = append(want, n)
		}
	}
	if exact {
		assert.Equal(t, want, got, "conn %d since %d: notifications", c.id, c.since)
	} else {
		if len(got) > len(want) {
			t.Errorf("conn %d since %d: %d notifications, at most %d expected: %v", c.id, c.since, len(got), len(want), got)
		} else {
			assert.Equal(t, want[:len(got)], got, "conn %d since %d: notification prefix", c.id, c.since)
		}
	}
	checkSet(t, c, "agent requests", c.reqs, c.expReqs, exact)
	checkSet(t, c, "responses", c.resps, c.expResps, exact)
	checkSet(t, c, "turn_end", c.ends, c.expTE, exact)
	assert.Empty(t, c.other, "conn %d: unexpected lines", c.id)
}

func checkSet(t *testing.T, c *rconn, what string, got []string, want map[string]bool, exact bool) {
	t.Helper()
	seen := map[string]bool{}
	for _, g := range got {
		if seen[g] {
			t.Errorf("conn %d: %s %s delivered twice (%v)", c.id, what, g, got)
		}
		seen[g] = true
		if !want[g] {
			t.Errorf("conn %d: unexpected %s %s (%v)", c.id, what, g, got)
		}
	}
	if exact {
		for w := range want {
			if !seen[w] {
				t.Errorf("conn %d: %s %s never delivered (%v)", c.id, what, w, got)
			}
		}
	}
}

// verifyJournal checks the model's seq against the journal, then that the
// compressed journal reads the same as the plain one from any since.
func (m *replayModel) verifyJournal(compress bool) {
	t := m.t
	t.Helper()
	path := filepath.Join(m.h.dir, JournalFile)
	frames, _, err := ReadJournal(path, 0)
	require.NoError(t, err)
	require.Len(t, frames, int(m.seq))
	for i, f := range frames {
		require.Equal(t, int64(i+1), f.Seq)
	}
	if !compress {
		return
	}
	since := m.rng.Int64N(m.seq + 1)
	plain, _, err := ReadJournal(path, since)
	require.NoError(t, err)
	// The test host has no supervisor lock; compress needs the file closed
	// for writing only by convention.
	require.NoError(t, CompressJournal(m.h.dir, 1))
	packed, _, err := ReadJournal(path, since)
	require.NoError(t, err)
	assert.Equal(t, plain, packed, "compressed journal from since %d", since)
}

// An agent request is held in agentReqs and sent to every controller that
// connects. Its line has spare capacity, and the writer used to append the
// newline into it: two writers stored into the same array (found by
// TestReplayModel under -race). Deterministic here: the spare byte stays
// untouched.
func TestWriteLoopLeavesSharedLineAlone(t *testing.T) {
	h := testHost(t)
	const body = `{"jsonrpc":"2.0","id":"a1","method":"fs/read_text_file"}`
	backing := make([]byte, len(body)+8)
	line := backing[:copy(backing, body)]
	for range 2 {
		hostEnd, ctrlEnd := net.Pipe()
		c := newConn(1, hostEnd, 0, 0)
		go h.writeLoop(c)
		c.send(outItem{line: line})
		got, err := bufio.NewReader(ctrlEnd).ReadString('\n')
		require.NoError(t, err)
		assert.Equal(t, body+"\n", got)
		c.close()
		_ = ctrlEnd.Close()
	}
	assert.Equal(t, make([]byte, 8), backing[len(body):], "spare capacity was written")
}
