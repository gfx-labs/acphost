package main

import (
	"io"
	"strings"
	"testing"
)

// FuzzParseConfig feeds parseConfig and parseMount arbitrary bytes.
// Properties are in docs/notes/397-fuzz-config-names.md.
func FuzzParseConfig(f *testing.F) {
	for _, s := range []string{
		"",
		"null",
		"{}",
		"sandbox:\n  network: none\n  ro: [/usr, {src: /etc, dst: /etc}]\n  rw: [/work]\n",
		`{"sandbox":{"ro":["/a:/b"],"rw":[{"src":"/w"}]},"env":["A=b"],"join":{"net":"/proc/1/ns/net"}}`,
		"sandbox:\n  ro: [{dst: /x}]\n",
		"sandbox:\n  rw: ['']\n",
		"sandbox:\n  ro: [{src: ''}]\n",
		"sandbox:\n  ro: [{sorce: /x}]\n",
		"user: {uid: 1, gid: 2, groups: [3]}\ncgroup: {memory_max: 1G}\nlisten: 0.0.0.0:0\n",
		"bogus: 1",
		"[]",
		"a: &a [*a]",
		"/src",
		"/src:/dst",
		":/dst",
		"/src:",
		"::",
		"a:b:c",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		var c Config
		if err := parseConfig(data, &c); err == nil && c.Sandbox != nil {
			for _, ms := range [][]string{mountSrcs(c, "ro"), mountSrcs(c, "rw")} {
				for _, src := range ms {
					if src == "" {
						t.Fatalf("config %q parsed with a mount without src", data)
					}
				}
			}
		}

		// A --ro or --rw value, as a string.
		s := string(data)
		m, err := parseMount(s)
		if err != nil {
			if m.Src != "" || m.Dst != "" {
				t.Fatalf("parseMount(%q) failed with a non-zero mount %+v", s, m)
			}
			return
		}
		if m.Src == "" {
			t.Fatalf("parseMount(%q) returned a mount without src", s)
		}
		want := m.Src
		if m.Dst != "" {
			want += ":" + m.Dst
		}
		if s != want && s != want+":" {
			t.Fatalf("parseMount(%q) = %+v, which does not give the input back", s, m)
		}
		if strings.Contains(m.Src, ":") {
			t.Fatalf("parseMount(%q): src %q holds the separator", s, m.Src)
		}
	})
}

// mountSrcs lists the sources of the ro or rw mounts of c.
func mountSrcs(c Config, kind string) []string {
	ms := c.Sandbox.RO
	if kind == "rw" {
		ms = c.Sandbox.RW
	}
	var out []string
	for _, m := range ms {
		out = append(out, m.Src)
	}
	return out
}

// A --ro or --rw value with no source was accepted, and failed later as
// a stat of "" when the sandbox was built (#397).
func TestParseMountNoSource(t *testing.T) {
	for _, flag := range []string{"--ro", "--rw"} {
		for _, v := range []string{"", ":/dst", ":"} {
			o, err := parse([]string{"run", flag, v, "--", "true"}, io.Discard)
			if err == nil {
				_, err = build(o, nil)
			}
			if err == nil || !strings.Contains(err.Error(), flag) {
				t.Errorf("%s %q: error %v, want one naming the flag", flag, v, err)
			}
		}
	}
	if m, err := parseMount("/a:/b:/c"); err != nil || m.Src != "/a" || m.Dst != "/b:/c" {
		t.Errorf("parseMount keeps the rest after the first colon as dst: %+v, %v", m, err)
	}
}
