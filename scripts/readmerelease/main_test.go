package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const changelog = `# Changelog

## [0.3.1](https://example.test/compare/v0.3.0...v0.3.1) (2026-01-02)


### Bug fixes

* **cgroup:** put limits on the leaf, not the holder ([#9](https://example.test/issues/9)) ([#10](https://example.test/pull/10)) ([abc1234](https://example.test/commit/abc1234))


### Documentation

* add a thing ([#11](https://example.test/issues/11)) ([def5678](https://example.test/commit/def5678))

## [0.3.0](https://example.test/compare/v0.2.0...v0.3.0) (2026-01-01)


### Features

* older ([#1](https://example.test/issues/1))
`

const docsChangelog = `# Changelog

## [0.3.1](https://example.test/compare/v0.3.0...v0.3.1) (2026-01-02)


### Documentation

* add v0.3.0 to README release notes ([#5](https://example.test/issues/5)) ([#6](https://example.test/pull/6)) ([def5678](https://example.test/commit/def5678))

## [0.3.0](https://example.test/compare/v0.2.0...v0.3.0) (2026-01-01)
`

const readme = "# x\n\n" +
	"`Protocol` is 1 in every release to date (v0.1.0 to v0.3.0). From v0.3: notes.\n\n" +
	"## Release notes\n\n" +
	"v0.3.0 (2026-01-01): older. `Protocol` stays 1.\n"

func TestUpdate(t *testing.T) {
	got, err := update(changelog, readme)
	if err != nil {
		t.Fatal(err)
	}
	want := "# x\n\n" +
		"`Protocol` is 1 in every release to date (v0.1.0 to v0.3.1). From v0.3: notes.\n\n" +
		"## Release notes\n\n" +
		"v0.3.1 (2026-01-02): `Protocol` stays 1.\n\n" +
		"- cgroup: put limits on the leaf, not the holder (#9, #10).\n" +
		"- Docs: add a thing (#11).\n\n" +
		"v0.3.0 (2026-01-01): older. `Protocol` stays 1.\n"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}

	again, err := update(changelog, got)
	if err != nil {
		t.Fatal(err)
	}
	if again != got {
		t.Fatalf("second run changed the README:\n%s", again)
	}
}

func TestUpdateDocsOnly(t *testing.T) {
	got, err := update(docsChangelog, readme)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "v0.3.1 (2026-01-02): docs only. `Protocol` stays 1.\n\n- Docs: add v0.3.0 to README release notes (#5, #6).\n") {
		t.Fatalf("no docs-only entry:\n%s", got)
	}
}

// An entry written by hand stays as it is; only the Protocol line moves.
func TestUpdateKeepsHandWrittenEntry(t *testing.T) {
	rd := strings.Replace(readme, "## Release notes\n\n", "## Release notes\n\nv0.3.1 (2026-01-02): by hand.\n\n", 1)
	got, err := update(changelog, rd)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(got, "\nv0.3.1 (") != 1 || !strings.Contains(got, "by hand.") {
		t.Fatalf("entry added or changed:\n%s", got)
	}
	if !strings.Contains(got, "(v0.1.0 to v0.3.1)") {
		t.Fatalf("Protocol line not moved:\n%s", got)
	}
}

func TestUpdateWrapsLongItems(t *testing.T) {
	cl := "## [0.3.1](u) (2026-01-02)\n\n### Bug fixes\n\n* " +
		strings.Repeat("word ", 30) + "end ([#1](u))\n"
	got, err := update(cl, readme)
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.SplitSeq(got, "\n") {
		if len(line) > 80 {
			t.Fatalf("line of %d columns: %q", len(line), line)
		}
	}
	if !strings.Contains(got, "\n  word") {
		t.Fatalf("no indented continuation:\n%s", got)
	}
}

func TestUpdateErrors(t *testing.T) {
	tests := []struct {
		name, changelog, readme, want string
	}{
		{"no heading", "# Changelog\n", readme, "no '## [x.y.z]"},
		{"no protocol line", changelog, "## Release notes\n\n", "Protocol"},
		{"protocol bumped by hand", changelog, strings.Replace(readme, "is 1 in every", "is 2 from v0.3.0, 1 in every", 1), "Protocol"},
		{"no release notes section", changelog, "`Protocol` is 1 in every release to date (v0.1.0 to v0.3.0).\n", "Release notes"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := update(tt.changelog, tt.readme)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("got %v, want an error with %q", err, tt.want)
			}
		})
	}
}

// The generator's output passes the CI check (#341).
func TestOutputPassesCheck(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not on PATH")
	}
	dir := t.TempDir()
	cl := filepath.Join(dir, "CHANGELOG.md")
	rd := filepath.Join(dir, "README.md")
	if err := os.WriteFile(cl, []byte(changelog), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rd, []byte(readme), 0o644); err != nil {
		t.Fatal(err)
	}
	check := func(wantPass bool) {
		t.Helper()
		cmd := exec.Command("bash", "../check-readme-releases.sh", cl, rd)
		cmd.Env = append(os.Environ(), "PR_TITLE=", "PR_BRANCH=")
		out, err := cmd.CombinedOutput()
		if wantPass != (err == nil) {
			t.Fatalf("check: err %v, want pass %v: %s", err, wantPass, out)
		}
	}
	check(false)
	if err := run(cl, rd); err != nil {
		t.Fatal(err)
	}
	check(true)
	before, _ := os.ReadFile(rd)
	if err := run(cl, rd); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(rd); string(after) != string(before) {
		t.Fatal("second run changed the README")
	}
}

// The repository's own files stay in a state the generator accepts: its
// output for them passes the check, so the workflow step cannot fail on
// a format change nobody tested.
func TestRepoFilesParse(t *testing.T) {
	cl, err := os.ReadFile("../../CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}
	rd, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := update(string(cl), string(rd)); err != nil {
		t.Fatal(err)
	}
}

// writeInputs writes a changelog and a README into a new dir.
func writeInputs(t *testing.T, cl, rd string) (clPath, rdPath string) {
	t.Helper()
	dir := t.TempDir()
	clPath, rdPath = filepath.Join(dir, "CHANGELOG.md"), filepath.Join(dir, "README.md")
	if err := os.WriteFile(clPath, []byte(cl), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rdPath, []byte(rd), 0o644); err != nil {
		t.Fatal(err)
	}
	return clPath, rdPath
}

func setArgs(t *testing.T, args ...string) {
	t.Helper()
	old := os.Args
	t.Cleanup(func() { os.Args = old })
	os.Args = append([]string{"readmerelease"}, args...)
}

// main runs in this process on the success path (so the coverage profile
// sees it), with the paths from the arguments or, with none, CHANGELOG.md
// and README.md in the working directory.
func TestMainSuccess(t *testing.T) {
	t.Run("paths from arguments", func(t *testing.T) {
		cl, rd := writeInputs(t, changelog, readme)
		setArgs(t, cl, rd)
		main()
		got, _ := os.ReadFile(rd)
		if !strings.Contains(string(got), "\nv0.3.1 (2026-01-02)") {
			t.Fatalf("README not updated:\n%s", got)
		}
	})
	t.Run("default paths", func(t *testing.T) {
		cl, rd := writeInputs(t, changelog, readme)
		t.Chdir(filepath.Dir(cl))
		setArgs(t)
		main()
		got, _ := os.ReadFile(rd)
		if !strings.Contains(string(got), "\nv0.3.1 (2026-01-02)") {
			t.Fatalf("README not updated:\n%s", got)
		}
	})
	t.Run("only the changelog given", func(t *testing.T) {
		cl, rd := writeInputs(t, changelog, readme)
		t.Chdir(filepath.Dir(cl))
		setArgs(t, cl)
		main()
		got, _ := os.ReadFile(rd)
		if !strings.Contains(string(got), "\nv0.3.1 (2026-01-02)") {
			t.Fatalf("README not updated:\n%s", got)
		}
	})
}

// A failure exits 1 with the message on stderr. main calls os.Exit, so
// this runs the test binary again as the command; that child's coverage
// is not in the parent's profile, which the success test above covers.
func TestMainExitsOnError(t *testing.T) {
	if os.Getenv("READMERELEASE_RUN_MAIN") == "1" {
		setArgs(t, os.Getenv("READMERELEASE_CL"), os.Getenv("READMERELEASE_RD"))
		main()
		return // not reached: main exits
	}
	dir := t.TempDir()
	rd := filepath.Join(dir, "README.md")
	if err := os.WriteFile(rd, []byte(readme), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestMainExitsOnError$")
	cmd.Env = append(os.Environ(), "READMERELEASE_RUN_MAIN=1",
		"READMERELEASE_CL="+filepath.Join(dir, "missing.md"), "READMERELEASE_RD="+rd)
	out, err := cmd.CombinedOutput()
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 1 {
		t.Fatalf("err %v, want exit status 1: %s", err, out)
	}
	if !strings.Contains(string(out), "readmerelease: ") || !strings.Contains(string(out), "missing.md") {
		t.Fatalf("stderr %q does not name the error", out)
	}
}
