package scripts

import (
	"os/exec"
	"strings"
	"testing"
)

func TestCheckPRType(t *testing.T) {
	needBash(t)
	tests := []struct {
		name     string
		title    string
		files    []string
		wantWarn bool
	}{
		{"test with non-test Go", "test(host): add a model (#413)", []string{"pkg/host/replay_test.go", "pkg/host/write.go"}, true},
		{"test with only test files", "test(host): add a model", []string{"pkg/host/a_test.go", "internal/x/b_test.go"}, false},
		{"unscoped chore", "chore: tidy", []string{"cmd/acphost/main.go"}, true},
		{"breaking refactor", "refactor(host)!: move", []string{"internal/x/x.go"}, true},
		{"build", "build: bump", []string{"pkg/a.go"}, true},
		{"ci touching Go", "ci: x", []string{"internal/a.go"}, true},
		{"fix", "fix(host): x", []string{"pkg/host/write.go"}, false},
		{"feat", "feat: x", []string{"pkg/host/write.go"}, false},
		{"docs", "docs: x", []string{"README.md"}, false},
		{"ci touching only yml", "ci: x", []string{".github/workflows/ci.yml", "scripts/check-pr-type.sh"}, false},
		{"Go outside pkg, internal, cmd", "test: x", []string{"scripts/x.go", "tools/y.go"}, false},
		{"non-Go file in pkg", "chore: x", []string{"pkg/host/testdata/a.txt"}, false},
		{"no files", "test: x", nil, false},
		{"empty title", "", []string{"pkg/a.go"}, false},
	}
	for _, tt := range tests {
		for _, stdin := range []bool{false, true} {
			name := tt.name + "/args"
			args := append([]string{"check-pr-type.sh", tt.title}, tt.files...)
			var in string
			if stdin {
				name = tt.name + "/stdin"
				args = args[:2]
				in = strings.Join(tt.files, "\n") + "\n"
			}
			t.Run(name, func(t *testing.T) {
				cmd := exec.Command("bash", args...)
				cmd.Stdin = strings.NewReader(in)
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("must never fail: %v: %s", err, out)
				}
				if got := strings.Contains(string(out), "::warning"); got != tt.wantWarn {
					t.Fatalf("warning = %v, want %v: %s", got, tt.wantWarn, out)
				}
			})
		}
	}
}
