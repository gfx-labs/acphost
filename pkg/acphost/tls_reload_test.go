package acphost_test

import (
	"log/slog"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/gfx-labs/acphost/pkg/acphost"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

func TestNewTLSReloader(t *testing.T) {
	dir := t.TempDir()
	ca := newCA(t, "ca")
	srvCert, srvKey := ca.issue(t, leaf{dns: []string{"localhost"}, ips: loopback, server: true})
	_, otherKey := ca.issue(t, leaf{dns: []string{"localhost"}, ips: loopback, server: true})
	good := writePKI(t, dir, "good", srvCert, srvKey, ca.pem)
	mismatch := writePKI(t, dir, "mismatch", srvCert, otherKey, ca.pem)
	garbage := writePKI(t, dir, "garbage", []byte("not a cert\n"), []byte("not a key\n"), ca.pem)
	noCA := writePKI(t, dir, "noca", srvCert, srvKey, []byte("no pem here\n"))
	missing := func(name string) string { return filepath.Join(dir, "missing-"+name) }

	spec := func(p pki) acphost.ListenTLS {
		return acphost.ListenTLS{Cert: p.cert, Key: p.key, ClientCA: p.ca}
	}
	for _, tc := range []struct {
		name string
		tls  acphost.ListenTLS
		want string // "" is success
	}{
		{"good pair", spec(good), ""},
		{"missing cert", acphost.ListenTLS{Cert: missing("crt"), Key: good.key, ClientCA: good.ca}, "server certificate: open " + missing("crt")},
		{"missing key", acphost.ListenTLS{Cert: good.cert, Key: missing("key"), ClientCA: good.ca}, "server certificate: open " + missing("key")},
		{"invalid pair", spec(garbage), "server certificate: tls: failed to find any PEM data"},
		{"mismatched pair", spec(mismatch), "server certificate: tls: private key does not match public key"},
		{"missing client ca", acphost.ListenTLS{Cert: good.cert, Key: good.key, ClientCA: missing("ca")}, "client_ca: open " + missing("ca")},
		{"client ca without PEM", spec(noCA), "client_ca " + noCA.ca + ": no PEM certificate"},
		{"empty spec", acphost.ListenTLS{}, "server certificate:"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := acphost.NewTLSReloaderForTest(tc.tls, slog.New(slog.DiscardHandler))
			if tc.want == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}

// tcpPair returns both ends of a loopback TCP connection.
func tcpPair(t *testing.T) (client, server *net.TCPConn) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = l.Close() })
	acc := make(chan *net.TCPConn, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			close(acc)
			return
		}
		acc <- c.(*net.TCPConn)
	}()
	c, err := net.Dial("tcp", l.Addr().String())
	require.NoError(t, err)
	client = c.(*net.TCPConn)
	server = <-acc
	require.NotNil(t, server)
	t.Cleanup(func() { _ = client.Close(); _ = server.Close() })
	return client, server
}

func TestSetUserTimeout(t *testing.T) {
	t.Run("sets the option", func(t *testing.T) {
		c, _ := tcpPair(t)
		require.NoError(t, acphost.SetUserTimeoutForTest(c, 5*time.Second))
		rc, err := c.SyscallConn()
		require.NoError(t, err)
		var got int
		var gerr error
		require.NoError(t, rc.Control(func(fd uintptr) {
			got, gerr = unix.GetsockoptInt(int(fd), unix.IPPROTO_TCP, unix.TCP_USER_TIMEOUT)
		}))
		require.NoError(t, gerr)
		assert.Equal(t, 5000, got)
	})
	t.Run("closed conn", func(t *testing.T) {
		c, _ := tcpPair(t)
		require.NoError(t, c.Close())
		assert.ErrorIs(t, acphost.SetUserTimeoutForTest(c, time.Second), net.ErrClosed)
	})
	t.Run("zero conn", func(t *testing.T) {
		assert.ErrorIs(t, acphost.SetUserTimeoutForTest(&net.TCPConn{}, time.Second), unix.EINVAL)
	})
	t.Run("kernel refuses a negative timeout", func(t *testing.T) {
		c, _ := tcpPair(t)
		assert.ErrorIs(t, acphost.SetUserTimeoutForTest(c, -time.Second), unix.EINVAL)
	})
}
