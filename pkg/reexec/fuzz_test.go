package reexec

import (
	"math"
	"slices"
	"testing"
)

// FuzzParseInitEnv feeds arbitrary strings to parseInitEnv. Properties are
// in docs/notes/379-fuzz-readers.md.
func FuzzParseInitEnv(f *testing.F) {
	for _, s := range []string{
		"1000:100:",
		"0:0:5",
		"10:20:3,4,5",
		"",
		"1:2",
		"1:2:3:4",
		"x:2:",
		"1:2:3,z",
		"1:2:3,,4",
		"-1:-1:",
		"1:2:-3",
		"4294967296:0:",
		"0:4294967296:",
		"0:0:4294967296",
		"+1:2:3",
		"9223372036854775807:0:",
		"99999999999999999999:0:",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		var u UsernsConfig
		if !parseInitEnv(s, &u) {
			if u.UID != 0 || u.GID != 0 || u.Groups != nil {
				t.Fatalf("%q: false but u is %+v, want it untouched", s, u)
			}
			return
		}
		// An id is a uint32 and not -1 (the "keep" value of setresuid):
		// the syscall wrappers truncate a larger int, so 4294967296
		// would become root.
		for _, id := range append([]int{u.UID, u.GID}, u.Groups...) {
			if id < 0 || id >= math.MaxUint32 {
				t.Fatalf("%q: id %d is not a valid uid or gid", s, id)
			}
		}
		// InitEnv gives the same ids back.
		var v UsernsConfig
		if !parseInitEnv(InitEnv(u.UID, u.GID, u.Groups), &v) {
			t.Fatalf("%q: InitEnv output does not parse", s)
		}
		if v.UID != u.UID || v.GID != u.GID || !slices.Equal(v.Groups, u.Groups) {
			t.Fatalf("%q: round trip gave %+v, want %+v", s, v, u)
		}
	})
}
