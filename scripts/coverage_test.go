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

func TestCoverageFloor(t *testing.T) {
	needBash(t)
	dir := t.TempDir()
	floor := writeFile(t, dir, "floor.txt", "# a comment\n\n90 x/above\n90 x/at # trailing comment\n90 x/under\n90 x/gone\n")
	pkgs := writeFile(t, dir, "pkgs.txt", "89.9 x/under\n90.0 x/at\n95.3 x/above\n50.0 x/nofloor\n")
	allGood := writeFile(t, dir, "good.txt", "90.0 x/above\n90.0 x/at\n91.0 x/under\n90.0 x/gone\n")

	tests := []struct {
		name     string
		args     []string
		wantFail bool
		want     []string
		notWant  []string
	}{
		{
			name:    "warn mode lists problems and exits 0",
			args:    []string{pkgs, floor},
			want:    []string{"- under: `x/under` is 89.9%, minimum 90%", "- missing from the report: `x/gone`", "- no floor line: `x/nofloor`"},
			notWant: []string{"x/above", "x/at`", "No package"},
		},
		{
			name:     "strict exits 1 on a package under",
			args:     []string{"--strict", pkgs, floor},
			wantFail: true,
			want:     []string{"x/under"},
		},
		{
			name:     "strict flag after the files",
			args:     []string{pkgs, floor, "--strict"},
			wantFail: true,
			want:     []string{"x/under"},
		},
		{
			name: "all at or above the floor",
			args: []string{"--strict", allGood, floor},
			want: []string{"No package is under its minimum."},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := exec.Command("bash", append([]string{"coverage-floor.sh"}, tt.args...)...).CombinedOutput()
			if failed := err != nil; failed != tt.wantFail {
				t.Fatalf("err = %v, want failure %v: %s", err, tt.wantFail, res)
			}
			for _, w := range tt.want {
				if !strings.Contains(string(res), w) {
					t.Errorf("output lacks %q:\n%s", w, res)
				}
			}
			for _, w := range tt.notWant {
				if strings.Contains(string(res), w) {
					t.Errorf("output has %q:\n%s", w, res)
				}
			}
		})
	}

	// A missing floor line or package alone never fails strict, except
	// a floored package gone from the report.
	onlyNoFloor := writeFile(t, dir, "nf.txt", "90.0 x/above\n90.0 x/at\n90.0 x/under\n90.0 x/gone\n1.0 x/extra\n")
	if res, err := exec.Command("bash", "coverage-floor.sh", "--strict", onlyNoFloor, floor).CombinedOutput(); err != nil || !strings.Contains(string(res), "no floor line: `x/extra`") {
		t.Fatalf("no floor line under --strict: %v: %s", err, res)
	}
}

func TestCoverageFloorErrors(t *testing.T) {
	needBash(t)
	dir := t.TempDir()
	good := writeFile(t, dir, "good.txt", "90.0 x/a\n")
	bad := writeFile(t, dir, "bad.txt", "ninety x/a\n")
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"no arguments", nil, "usage:"},
		{"unreadable file", []string{good, filepath.Join(dir, "none.txt")}, "cannot read"},
		{"bad floor line", []string{good, bad}, "bad floor line 1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := exec.Command("bash", append([]string{"coverage-floor.sh"}, tt.args...)...).CombinedOutput()
			if err == nil || !strings.Contains(string(res), tt.want) {
				t.Fatalf("got %v: %s, want failure with %q", err, res, tt.want)
			}
		})
	}
}

// The checked-in floor file parses: against an empty report every
// floored package is missing, so --strict fails and lists them.
func TestCoverageFloorFile(t *testing.T) {
	needBash(t)
	empty := writeFile(t, t.TempDir(), "empty.txt", "")
	res, err := exec.Command("bash", "coverage-floor.sh", "--strict", empty, "coverage-floor.txt").CombinedOutput()
	if err == nil || !strings.Contains(string(res), "- missing from the report: `github.com/gfx-labs/acphost/pkg/xerr`") {
		t.Fatalf("got %v: %s", err, res)
	}
}

// The coverage floor gates pull requests only (#425). Both facts live in
// the workflow, so pin them there: the floor step passes --strict only
// when the event is a pull request, runs after the tests passed, and can
// fail the job only on a pull request.
func TestCoverageFloorWorkflowWiring(t *testing.T) {
	b, err := os.ReadFile("../.github/workflows/ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	_, step, ok := strings.Cut(string(b), "      - name: coverage floor\n")
	if !ok {
		t.Fatal("no 'coverage floor' step in ci.yml")
	}
	// The step ends at the next list item or the next job.
	if i := strings.Index(step, "\n      - "); i >= 0 {
		step = step[:i]
	}
	if i := strings.Index(step, "\n  \n"); i >= 0 {
		step = step[:i]
	}
	for _, want := range []string{
		"if: success()",
		"continue-on-error: ${{ github.event_name != 'pull_request' }}",
		`[ "$GITHUB_EVENT_NAME" = pull_request ]; then strict=--strict`,
		"scripts/coverage-floor.sh $strict ",
	} {
		if !strings.Contains(step, want) {
			t.Errorf("coverage floor step lacks %q:\n%s", want, step)
		}
	}
	if n := strings.Count(string(b), "--strict"); n != 2 {
		t.Errorf("ci.yml mentions --strict %d times, want 2 (comment and the pull_request branch)", n)
	}
	// The report step stays non-failing and no longer runs the floor.
	report, _, _ := strings.Cut(string(b), "      - uses: actions/upload-artifact@v7\n        if: success() || failure()\n        with:\n          name: coverage")
	if strings.Contains(report, "coverage-floor.sh") {
		t.Error("the coverage report step still runs coverage-floor.sh")
	}
}
