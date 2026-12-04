// Package scripts tests the shell scripts CI runs (#341).
package scripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const changelog = `# Changelog

## [0.3.1](https://example.test/compare/v0.3.0...v0.3.1) (2026-01-02)

### Bug fixes

* x

## [0.3.0](https://example.test/compare/v0.2.0...v0.3.0) (2026-01-01)
`

func readme(entry, protoEnd string) string {
	return "# x\n\n" +
		"`Protocol` is 1 in every release to date (v0.1.0 to " + protoEnd + "). From v0.3: notes.\n\n" +
		"## Release notes\n\n" + entry +
		"v0.3.0 (2026-01-01): older. `Protocol` stays 1.\n"
}

// needBash skips when bash is not on PATH: the minimal-PATH CI job runs
// every test with a handful of tools and no bash. The readme-releases
// job runs the script itself.
func needBash(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not on PATH")
	}
}

func TestCheckReadmeReleases(t *testing.T) {
	needBash(t)
	tests := []struct {
		name    string
		readme  string
		env     []string
		wantErr string // empty: the script passes
	}{
		{
			name:   "in sync",
			readme: readme("v0.3.1 (2026-01-02): fix. `Protocol` stays 1.\n\n", "v0.3.1"),
		},
		{
			name:    "missing entry",
			readme:  readme("", "v0.3.1"),
			wantErr: "no 'v0.3.1 ('",
		},
		{
			name:    "a prose mention is not an entry",
			readme:  readme("v0.3.1 is mentioned in prose, not as an entry.\n\n", "v0.3.1"),
			wantErr: "no 'v0.3.1 ('",
		},
		{
			name:    "wrong protocol line",
			readme:  readme("v0.3.1 (2026-01-02): fix.\n\n", "v0.3.0"),
			wantErr: "does not name v0.3.1",
		},
		{
			name:    "protocol line version is a prefix",
			readme:  readme("v0.3.1 (2026-01-02): fix.\n\n", "v0.3.10"),
			wantErr: "does not name v0.3.1",
		},
		{
			name:    "both missing",
			readme:  readme("", "v0.3.0"),
			wantErr: "no 'v0.3.1 ('",
		},
		{
			name:   "release PR skipped by title",
			readme: readme("", "v0.3.0"),
			env:    []string{"PR_TITLE=chore(master): release 0.3.1"},
		},
		{
			name:   "release PR skipped by branch",
			readme: readme("", "v0.3.0"),
			env:    []string{"PR_BRANCH=release-please--branches--master"},
		},
		{
			name:    "other PR is checked",
			readme:  readme("", "v0.3.0"),
			env:     []string{"PR_TITLE=docs: add a thing", "PR_BRANCH=issue-1"},
			wantErr: "no 'v0.3.1 ('",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			cl := filepath.Join(dir, "CHANGELOG.md")
			rd := filepath.Join(dir, "README.md")
			if err := os.WriteFile(cl, []byte(changelog), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(rd, []byte(tt.readme), 0o644); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("bash", "check-readme-releases.sh", cl, rd)
			cmd.Env = append(os.Environ(), "PR_TITLE=", "PR_BRANCH=")
			cmd.Env = append(cmd.Env, tt.env...)
			out, err := cmd.CombinedOutput()
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("want pass, got %v: %s", err, out)
				}
				return
			}
			if err == nil {
				t.Fatalf("want failure, passed: %s", out)
			}
			if !strings.Contains(string(out), tt.wantErr) {
				t.Fatalf("output %q lacks %q", out, tt.wantErr)
			}
		})
	}
}

func TestCheckReadmeReleasesNoHeading(t *testing.T) {
	needBash(t)
	dir := t.TempDir()
	cl := filepath.Join(dir, "CHANGELOG.md")
	if err := os.WriteFile(cl, []byte("# Changelog\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("bash", "check-readme-releases.sh", cl, cl).CombinedOutput()
	if err == nil || !strings.Contains(string(out), "no '## [x.y.z]' heading") {
		t.Fatalf("want heading error, got %v: %s", err, out)
	}
}
