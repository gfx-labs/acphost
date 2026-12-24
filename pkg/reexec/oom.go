package reexec

import (
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

// oomChild raises its own oom_score_adj and execs the command, so the
// command runs with the score from its first instruction (#478).
// argv: Oom, adj, path, then the command's own argv. oom_score_adj is
// inherited over fork and exec, and a process may raise it without
// privilege, so nothing the command forks can have a lower one.
//
// A failed write is not fatal: the command runs as it would have without
// the helper. Exec failures exit 127 like the other helpers.
func oomChild() {
	fail := failer("oom")
	// The parent-death signal the host set is per thread, and exec from
	// another thread would replace it. Stay on the thread we started on.
	runtime.LockOSThread()
	if len(os.Args) < 4 {
		fail("usage: %s adj path argv0 [args...]", Oom)
	}
	adj, err := strconv.Atoi(os.Args[1])
	if err != nil || adj < 0 || adj > 1000 {
		fail("bad oom_score_adj %q", os.Args[1])
	}
	raiseOOMScore("/proc/self/oom_score_adj", adj)
	err = syscall.Exec(os.Args[2], os.Args[3:], os.Environ())
	fail("exec %s: %v", os.Args[2], err)
}

// raiseOOMScore writes adj to path unless the score is already at least
// that. Best effort.
func raiseOOMScore(path string, adj int) {
	if b, err := os.ReadFile(path); err == nil {
		if n, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && n >= adj {
			return
		}
	}
	_ = os.WriteFile(path, []byte(strconv.Itoa(adj)), 0)
}

// OOMWrap prefixes argv (whose program is path) with the helper that sets
// oom_score_adj to adj before it execs path. The returned path is this
// binary, /proc/self/exe, which still works if it was replaced on disk.
func OOMWrap(adj int, path string, argv []string) (string, []string, error) {
	if err := Check(); err != nil {
		return "", nil, err
	}
	out := append([]string{Oom, strconv.Itoa(adj), path}, argv...)
	return "/proc/self/exe", out, nil
}
