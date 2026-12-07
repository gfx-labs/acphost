package acphost

import (
	"path/filepath"
	"strings"
	"testing"
)

// FuzzCheckSession feeds checkSession and CheckSocketPath arbitrary
// strings. Properties are in docs/notes/397-fuzz-config-names.md.
func FuzzCheckSession(f *testing.F) {
	for _, s := range [][2]string{
		{"js-s-00338vc4km002", ""},
		{"", ""},
		{".", ""},
		{"..", ""},
		{"...", ""},
		{"a/b", ""},
		{"../x", ""},
		{"a\x00b", ""},
		{strings.Repeat("a", maxNameLen), ""},
		{strings.Repeat("a", maxNameLen-len(DefaultGCRootPrefix)), ""},
		{"s", strings.Repeat("p", maxNameLen)},
		{"s", "pre-"},
	} {
		f.Add(s[0], s[1])
	}
	f.Fuzz(func(t *testing.T, session, prefix string) {
		if err := checkSession(Spec{Session: session, GCRootPrefix: prefix}); err == nil && session != "" {
			// The name is one path element under any session dir.
			const base = "/base"
			p := filepath.Join(base, session)
			rel, err := filepath.Rel(base, p)
			if err != nil || rel != session {
				t.Fatalf("session %q joins to %q, not directly under %s (rel %q, err %v)", session, p, base, rel, err)
			}
			if !strings.HasPrefix(p, base+"/") {
				t.Fatalf("session %q joins to %q, outside %s", session, p, base)
			}
			if strings.ContainsAny(session, "/\x00") {
				t.Fatalf("session %q has a separator or NUL and passed", session)
			}
			if session == "." || session == ".." {
				t.Fatalf("session %q passed", session)
			}
			link := prefix
			if link == "" {
				link = DefaultGCRootPrefix
			}
			if len(link+session) > maxNameLen {
				t.Fatalf("link name %q is over %d bytes and passed", link+session, maxNameLen)
			}
		}

		// The session field doubles as a dir name here: any string.
		err := CheckSocketPath(session)
		if over := len(SocketPath(session)) > MaxSocketPath; over != (err != nil) {
			t.Fatalf("dir %q: socket path length %d, error %v", session, len(SocketPath(session)), err)
		}
		if err != nil && !Permanent(err) {
			t.Fatalf("dir %q: error is not permanent: %v", session, err)
		}
	})
}
