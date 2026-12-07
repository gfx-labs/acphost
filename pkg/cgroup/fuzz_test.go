package cgroup

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode"
)

// FuzzReadFields writes arbitrary bytes as a cgroup file. Properties are
// in docs/notes/379-fuzz-readers.md.
func FuzzReadFields(f *testing.F) {
	for _, s := range []string{
		"cpu memory pids\n",
		"memory pids",
		"1234\n5678\n",
		"+memory -pids\n",
		"max 100000\n",
		"",
		"\n\n \t\n",
		"a\x00b\xff c\u00a0d\u0085e",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		file := filepath.Join(t.TempDir(), "cgroup.controllers")
		if err := os.WriteFile(file, data, 0o600); err != nil {
			t.Fatal(err)
		}
		got := ReadFields(file)
		for _, fld := range got {
			if fld == "" || strings.IndexFunc(fld, unicode.IsSpace) >= 0 {
				t.Fatalf("field %q is empty or holds white space", fld)
			}
		}
		// The fields written back one per line read as the same fields.
		if err := os.WriteFile(file, []byte(strings.Join(got, "\n")), 0o600); err != nil {
			t.Fatal(err)
		}
		if again := ReadFields(file); !slices.Equal(got, again) {
			t.Fatalf("read back %q, want %q", again, got)
		}
	})
}

func TestReadFieldsMissing(t *testing.T) {
	if got := ReadFields(filepath.Join(t.TempDir(), "none")); got != nil {
		t.Fatalf("missing file: got %q, want nil", got)
	}
}
