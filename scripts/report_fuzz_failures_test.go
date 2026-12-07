package scripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fakeGH stands in for gh (#427). It appends each call, one line of
// arguments joined by "|", to calls, copies any --body-file to
// body-<n>.md, and answers "issue list" and "label list" from the files
// open and labels.
const fakeGH = `#!/usr/bin/env bash
d=$FAKE_DIR
n=$(wc -l < "$d/calls" 2>/dev/null || echo 0)
n=$((n + 1))
args=("$@")
printf '%s\n' "$(IFS='|'; echo "$*")" >> "$d/calls"
case "$1 $2" in
"issue list") cat "$d/open" ;;
"label list") cat "$d/labels" ;;
"issue create") echo https://example.test/issues/99 ;;
esac
for i in "${!args[@]}"; do
	if [ "${args[$i]}" = --body-file ]; then cp "${args[$((i + 1))]}" "$d/body-$n.md"; fi
done
`

const failLog = `fuzz: elapsed: 0s, gathering baseline coverage: 0/9 completed
fuzz: elapsed: 3s, execs: 10 (3/sec), new interesting: 1 (total: 9)
--- FAIL: FuzzThing (3.01s)
    --- FAIL: FuzzThing (0.00s)
        fuzz_test.go:10: boom
    Failing input written to testdata/fuzz/FuzzThing/abc123
    To re-run:
    go test -run=FuzzThing/abc123
FAIL
`

func runReport(t *testing.T, logs map[string]string, open, labels string) (calls string, bodies map[string]string, out string, err error) {
	t.Helper()
	needBash(t)
	dir := t.TempDir()
	logDir := filepath.Join(dir, "logs")
	if err := os.Mkdir(logDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range logs {
		writeFile(t, logDir, name, content)
	}
	fake := writeFile(t, dir, "fakegh", fakeGH)
	if err := os.Chmod(fake, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "open", open)
	writeFile(t, dir, "labels", labels)
	cmd := exec.Command("bash", "report-fuzz-failures.sh", logDir)
	cmd.Env = append(os.Environ(), "GH="+fake, "FAKE_DIR="+dir, "RUN_URL=https://example.test/run/7")
	res, err := cmd.CombinedOutput()
	b, _ := os.ReadFile(filepath.Join(dir, "calls"))
	bodies = map[string]string{}
	files, _ := filepath.Glob(filepath.Join(dir, "body-*.md"))
	for _, f := range files {
		c, _ := os.ReadFile(f)
		bodies[filepath.Base(f)] = string(c)
	}
	return string(b), bodies, string(res), err
}

func TestReportFuzzFailuresCreate(t *testing.T) {
	calls, bodies, out, err := runReport(t,
		map[string]string{"github.com_gfx-labs_acphost_pkg_cgroup-FuzzThing.log": failLog},
		"7\tfuzz: github.com/gfx-labs/acphost/pkg/other FuzzOther\n8\tunrelated\n", "bug\ndocs\n")
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if !strings.Contains(calls, "issue|create|--title|fuzz: github.com/gfx-labs/acphost/pkg/cgroup FuzzThing|--body-file|") || !strings.Contains(calls, "|--label|bug") {
		t.Fatalf("calls:\n%s", calls)
	}
	if strings.Contains(calls, "issue|comment") {
		t.Fatalf("commented on an unrelated issue:\n%s", calls)
	}
	var body string
	for _, b := range bodies {
		body = b
	}
	for _, want := range []string{
		"https://example.test/run/7",
		"`testdata/fuzz/FuzzThing/abc123`",
		"--- FAIL: FuzzThing",
		"fuzz_test.go:10: boom",
		"go test <pkg> -run",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "fuzz: elapsed") {
		t.Errorf("body has progress lines:\n%s", body)
	}
}

func TestReportFuzzFailuresDedupe(t *testing.T) {
	title := "fuzz: github.com/gfx-labs/acphost/pkg/cgroup FuzzThing"
	calls, bodies, out, err := runReport(t,
		map[string]string{"github.com_gfx-labs_acphost_pkg_cgroup-FuzzThing.log": failLog},
		"5\t"+title+" extra\n6\t"+title+"\n", "bug\n")
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if strings.Contains(calls, "issue|create") {
		t.Fatalf("created a second issue:\n%s", calls)
	}
	if !strings.Contains(calls, "issue|comment|6|--body-file|") {
		t.Fatalf("no comment on #6:\n%s", calls)
	}
	for _, b := range bodies {
		if !strings.Contains(b, "https://example.test/run/7") || !strings.Contains(b, "testdata/fuzz/FuzzThing/abc123") {
			t.Errorf("comment lacks the run URL or input:\n%s", b)
		}
	}
}

func TestReportFuzzFailuresBuildAndNoLabel(t *testing.T) {
	calls, _, out, err := runReport(t,
		map[string]string{"github.com_gfx-labs_acphost_pkg_x-build.log": "# pkg/x\nx.go:1: syntax error\n"},
		"", "docs\n")
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if !strings.Contains(calls, "issue|create|--title|fuzz: github.com/gfx-labs/acphost/pkg/x build|") {
		t.Fatalf("calls:\n%s", calls)
	}
	if strings.Contains(calls, "--label") {
		t.Fatalf("labeled with a label that does not exist:\n%s", calls)
	}
}

func TestReportFuzzFailuresTwoTargets(t *testing.T) {
	calls, _, out, err := runReport(t, map[string]string{
		"a_b-FuzzOne.log": failLog,
		"a_c-FuzzTwo.log": failLog,
		"ignored.txt":     "not a log",
	}, "", "bug\n")
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for _, want := range []string{"--title|fuzz: a/b FuzzOne|", "--title|fuzz: a/c FuzzTwo|"} {
		if !strings.Contains(calls, want) {
			t.Errorf("calls lack %q:\n%s", want, calls)
		}
	}
	if n := strings.Count(calls, "issue|create"); n != 2 {
		t.Errorf("%d issues created, want 2:\n%s", n, calls)
	}
}

func TestReportFuzzFailuresNoLogs(t *testing.T) {
	calls, _, out, err := runReport(t, map[string]string{"notes.txt": "x"}, "", "bug\n")
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if calls != "" {
		t.Fatalf("gh was called with no logs:\n%s", calls)
	}
}

func TestReportFuzzFailuresGHFails(t *testing.T) {
	needBash(t)
	dir := t.TempDir()
	writeFile(t, dir, "x-FuzzA.log", failLog)
	writeFile(t, dir, "x-FuzzB.log", failLog)
	fake := writeFile(t, dir, "fakegh", "#!/usr/bin/env bash\n[ \"$1 $2\" = 'issue create' ] && exit 1\nexit 0\n")
	if err := os.Chmod(fake, 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "report-fuzz-failures.sh", dir)
	cmd.Env = append(os.Environ(), "GH="+fake)
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("want failure when gh fails: %s", out)
	}
}
