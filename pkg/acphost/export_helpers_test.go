package acphost

import (
	"log/slog"
	"net"
	"time"
)

// Test-only exports for the external acphost_test package (#465).

// NewTLSReloaderForTest is newTLSReloader's error.
func NewTLSReloaderForTest(t ListenTLS, log *slog.Logger) error {
	_, err := newTLSReloader(t, log)
	return err
}

// SetUserTimeoutForTest is setUserTimeout.
func SetUserTimeoutForTest(tc *net.TCPConn, d time.Duration) error { return setUserTimeout(tc, d) }
