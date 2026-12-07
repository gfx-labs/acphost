package cgroup

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/gfx-labs/acphost/pkg/xerr"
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

// refUint64 is the grammar of a byte count and of the numbers in cpu.max:
// ASCII digits only, value at most 2^64-1, leading zeros allowed. The
// kernel reads these with kstrtoull and sscanf, which take the same
// digits; strconv.ParseUint(s, 10, 64) is not used so the check does not
// share the code under test.
func refUint64(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	s = strings.TrimLeft(s, "0")
	const top = "18446744073709551615"
	return len(s) < len(top) || len(s) == len(top) && s <= top
}

func refZero(s string) bool { return strings.Trim(s, "0") == "" }

// refBytes: "max" or a byte count. The kernel also takes K, M and G
// suffixes in some files, but the package documents "a byte count or
// max" and writes the string as given, so the reference is narrower than
// the kernel on purpose.
func refBytes(s string) bool { return s == "max" || refUint64(s) }

// refCPUMax: "<quota|max> <period>", both parts required, as the field
// documents. The kernel also accepts a bare quota and checks ranges
// (period 1000 to 1000000 us, quota at least 1000 us); Check leaves the
// ranges to the kernel and only refuses zero. Fields are split at ASCII
// white space, as the kernel's sscanf does.
func refCPUMax(s string) bool {
	f := strings.FieldsFunc(s, func(r rune) bool {
		return r == ' ' || r >= '\t' && r <= '\r'
	})
	if len(f) != 2 {
		return false
	}
	if f[0] != "max" && (!refUint64(f[0]) || refZero(f[0])) {
		return false
	}
	return refUint64(f[1]) && !refZero(f[1])
}

// refSlice: "<name>.slice" where name is up to 255 bytes in all with the
// suffix, of [A-Za-z0-9:_.-], with no empty component between dashes.
// systemd also has "-.slice", the root; Check refuses it on purpose
// because a session is never placed in the root slice.
func refSlice(s string) bool {
	name, ok := strings.CutSuffix(s, ".slice")
	if !ok || name == "" || len(s) > 255 {
		return false
	}
	for _, part := range strings.Split(name, "-") {
		if part == "" {
			return false
		}
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		isName := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte(":_.-", c) >= 0
		if !isName {
			return false
		}
	}
	return true
}

// FuzzCgroupCheck feeds limit strings and a slice name to Check with the
// systemd driver, which checks the values and the slice name and never
// reads the file system, and to the validators directly. Check passes
// exactly when the reference grammar accepts every set field. Properties
// are in docs/notes/420-fuzz-cgroup-check.md.
func FuzzCgroupCheck(f *testing.F) {
	type seed struct {
		cpu, max, high, swap string
		pids                 int64
		slice                string
	}
	for _, s := range []seed{
		{"50000 100000", "1073741824", "max", "0", 512, "acphost.slice"},
		{"max 100000", "max", "max", "max", 0, ""},
		{"", "", "", "", 0, "a-b.slice"},
		{"0 100000", "0", "", "", -1, "-a.slice"},
		{"100000", "1G", "1K", "-1", 1, "a--b.slice"},
		{"100000 0", "+5", "0x10", "1_0", 1, "a/b.slice"},
		{"100\u00a0200", "18446744073709551615", "18446744073709551616", "007", 1, "a\n.slice"},
		{"100\t200\n", "\u0660", "max ", " max", 1, "a\x00b.slice"},
		{" 1  2 ", "1e3", "", "", 0, ".slice"},
		{"max max", "", "", "", 0, "a.slice\n"},
		{"1 2 3", "", "", "", 0, strings.Repeat("a", 249) + ".slice"},
		{"", "", "", "", 0, strings.Repeat("a", 250) + ".slice"},
	} {
		f.Add(s.cpu, s.max, s.high, s.swap, s.pids, s.slice)
	}
	f.Fuzz(func(t *testing.T, cpu, maxMem, high, swap string, pids int64, slice string) {
		c := Cgroup{Driver: DriverSystemd, Parent: slice, CPUMax: cpu, MemoryMax: maxMem, MemoryHigh: high, SwapMax: swap, PidsMax: pids}
		// An empty field is unset, so it always passes.
		want := (cpu == "" || refCPUMax(cpu)) &&
			(maxMem == "" || refBytes(maxMem)) &&
			(high == "" || refBytes(high)) &&
			(swap == "" || refBytes(swap)) &&
			pids >= 0 &&
			(slice == "" || refSlice(slice))
		err := Check(c)
		if (err == nil) != want {
			t.Fatalf("Check(%+v) = %v, reference accepts %v", c, err, want)
		}
		if err != nil {
			var pe *xerr.PermanentError
			if !errors.As(err, &pe) {
				t.Fatalf("Check(%+v) = %v, want a permanent error", c, err)
			}
		}

		// Each validator alone agrees with its reference.
		if got := validCPUMax(cpu); got != refCPUMax(cpu) {
			t.Fatalf("validCPUMax(%q) = %v, reference %v", cpu, got, refCPUMax(cpu))
		}
		if got := validBytes(maxMem); got != refBytes(maxMem) {
			t.Fatalf("validBytes(%q) = %v, reference %v", maxMem, got, refBytes(maxMem))
		}
		ok := ValidSlice(slice)
		if ok != refSlice(slice) {
			t.Fatalf("ValidSlice(%q) = %v, reference %v", slice, ok, refSlice(slice))
		}
		// The properties the callers rely on, stated without the
		// reference: a slice name is one path element, one line, does not
		// start with a dash and ends in .slice.
		if ok && (strings.ContainsAny(slice, "/\x00\n") || strings.HasPrefix(slice, "-") || !strings.HasSuffix(slice, ".slice")) {
			t.Fatalf("ValidSlice(%q) accepted a name with a path separator, NUL, newline, leading dash or no .slice suffix", slice)
		}
	})
}
