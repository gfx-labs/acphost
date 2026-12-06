package scripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestMergeCoverage(t *testing.T) {
	needBash(t)
	dir := t.TempDir()
	a := writeFile(t, dir, "a.out", "mode: atomic\nx/p/a.go:1.1,2.2 1 0\nx/p/a.go:3.1,4.2 2 1\n")
	b := writeFile(t, dir, "b.out", "mode: atomic\nx/p/a.go:1.1,2.2 1 2\nx/q/b.go:1.1,2.2 1 0\n")
	out := filepath.Join(dir, "merged.out")

	// A missing input is a step that did not run.
	res, err := exec.Command("bash", "merge-coverage.sh", out, a, filepath.Join(dir, "none.out"), b).CombinedOutput()
	if err != nil {
		t.Fatalf("merge: %v: %s", err, res)
	}
	got, _ := os.ReadFile(out)
	want := "mode: atomic\nx/p/a.go:1.1,2.2 1 2\nx/p/a.go:3.1,4.2 2 1\nx/q/b.go:1.1,2.2 1 0\n"
	if string(got) != want {
		t.Fatalf("merged:\n%s\nwant:\n%s", got, want)
	}

	// p has 3 statements and covers 3; q has 1 and covers 0.
	res, err = exec.Command("bash", "coverage-packages.sh", out).CombinedOutput()
	if err != nil {
		t.Fatalf("packages: %v: %s", err, res)
	}
	if string(res) != "0.0 x/q\n100.0 x/p\n" {
		t.Fatalf("packages: %q", res)
	}
}

func TestMergeCoverageErrors(t *testing.T) {
	needBash(t)
	dir := t.TempDir()
	a := writeFile(t, dir, "a.out", "mode: atomic\nx/a.go:1.1,2.2 1 0\n")
	s := writeFile(t, dir, "s.out", "mode: set\nx/a.go:1.1,2.2 1 0\n")
	out := filepath.Join(dir, "merged.out")
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"mode differs", []string{out, a, s}, "differs from"},
		{"no input", []string{out, filepath.Join(dir, "none.out")}, "no coverage profiles"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := exec.Command("bash", append([]string{"merge-coverage.sh"}, tt.args...)...).CombinedOutput()
			if err == nil || !strings.Contains(string(res), tt.want) {
				t.Fatalf("got %v: %s, want failure with %q", err, res, tt.want)
			}
		})
	}
}
