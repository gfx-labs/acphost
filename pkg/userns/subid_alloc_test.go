package userns

import (
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/gfx-labs/acphost/pkg/xerr"
)

// TestSubIDAllocHelper is a child process: it allocates a block in
// SUBID_ALLOC_DIR, prints it, then holds it until stdin closes.
func TestSubIDAllocHelper(t *testing.T) {
	dir := os.Getenv("SUBID_ALLOC_DIR")
	if dir == "" {
		t.Skip("helper process only")
	}
	a, err := AllocSubIDs(dir, []Range{{100000, 4}}, []Range{{200000, 4}}, 2)
	if err != nil {
		fmt.Println("err", err)
		os.Exit(1)
	}
	fmt.Println(a.UID)
	_, _ = os.Stdin.Read(make([]byte, 1))
	os.Exit(0)
}

func TestAllocSubIDsDistinct(t *testing.T) {
	dir := t.TempDir()
	uids, gids := []Range{{100000, 10}}, []Range{{200000, 10}}
	var mu sync.Mutex
	seen := map[int]bool{}
	var allocs []*Alloc
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			a, err := AllocSubIDs(dir, uids, gids, 2)
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			if seen[a.UID] {
				t.Errorf("uid block %d given twice", a.UID)
			}
			seen[a.UID] = true
			allocs = append(allocs, a)
		})
	}
	wg.Wait()
	if len(allocs) != 5 {
		t.Fatalf("got %d allocs", len(allocs))
	}
	_, err := AllocSubIDs(dir, uids, gids, 2)
	var pe *xerr.PermanentError
	if !errors.As(err, &pe) {
		t.Fatalf("exhausted: got %v, want PermanentError", err)
	}
	if err := allocs[2].Release(); err != nil {
		t.Fatal(err)
	}
	_ = allocs[2].Release()
	a, err := AllocSubIDs(dir, uids, gids, 2)
	if err != nil {
		t.Fatal(err)
	}
	if a.UID != allocs[2].UID || a.GID != allocs[2].GID {
		t.Fatalf("after release got %d/%d, want %d/%d", a.UID, a.GID, allocs[2].UID, allocs[2].GID)
	}
	if u := a.User(0, 0); u.MapUID != a.UID || u.MapGID != a.GID {
		t.Fatalf("User: %+v", u)
	}
}

func TestAllocSubIDsBadInput(t *testing.T) {
	var pe *xerr.PermanentError
	if _, err := AllocSubIDs(t.TempDir(), []Range{{1, 1}}, []Range{{1, 1}}, 2); !errors.As(err, &pe) {
		t.Fatalf("range smaller than size: %v", err)
	}
	if _, err := AllocSubIDs(t.TempDir(), []Range{{1, 1}}, []Range{{1, 1}}, 0); !errors.As(err, &pe) {
		t.Fatalf("zero size: %v", err)
	}
}

func startHolder(t *testing.T, dir string) (*exec.Cmd, func(), int) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestSubIDAllocHelper$")
	cmd.Env = append(os.Environ(), "SUBID_ALLOC_DIR="+dir)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 64)
	n, _ := out.Read(buf)
	var uid int
	if _, err := fmt.Sscan(strings.TrimSpace(string(buf[:n])), &uid); err != nil {
		t.Fatalf("helper said %q", buf[:n])
	}
	return cmd, func() { _ = in.Close() }, uid
}

func TestAllocSubIDsAcrossProcesses(t *testing.T) {
	dir := t.TempDir()
	cmd, stop, child := startHolder(t, dir)
	uids, gids := []Range{{100000, 4}}, []Range{{200000, 4}}
	a, err := AllocSubIDs(dir, uids, gids, 2)
	if err != nil {
		t.Fatal(err)
	}
	if a.UID == child {
		t.Fatalf("parent and child share block %d", child)
	}
	if _, err := AllocSubIDs(dir, uids, gids, 2); err == nil {
		t.Fatal("want exhausted while child holds a block")
	}
	// The child dies without Release: its block is free again.
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	stop()
	b, err := AllocSubIDs(dir, uids, gids, 2)
	if err != nil {
		t.Fatalf("dead holder's block not reused: %v", err)
	}
	if b.UID != child {
		t.Fatalf("got %d, want dead holder's %d", b.UID, child)
	}
}

// A subid line with a huge count must not make AllocSubIDs build a list
// of every block (#382): it took memory in proportion to Count/size.
func TestAllocSubIDsHugeRange(t *testing.T) {
	dir := t.TempDir()
	huge := []Range{{0, math.MaxInt}}
	a, err := AllocSubIDs(dir, huge, huge, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.Release() }()
	b, err := AllocSubIDs(dir, huge, huge, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Release() }()
	if a.UID != 0 || b.UID != 1 {
		t.Fatalf("blocks %d and %d, want 0 and 1", a.UID, b.UID)
	}
}

func TestBlocks(t *testing.T) {
	var got []int
	for s := range blocks([]Range{{100, 5}, {200, 1}, {300, 4}, {math.MaxInt - 1, 5}}, 2) {
		got = append(got, s)
	}
	if want := []int{100, 102, 300, 302}; !slices.Equal(got, want) {
		t.Errorf("blocks: got %v, want %v (a short range and an overflowing one give none)", got, want)
	}
	if n := blockCount([]Range{{100, 5}, {200, 1}, {300, 4}, {math.MaxInt - 1, 5}}, 2); n != 4 {
		t.Errorf("blockCount: got %d, want 4", n)
	}
	if n := blockCount([]Range{{0, math.MaxInt}, {0, math.MaxInt}}, 1); n != math.MaxInt {
		t.Errorf("blockCount of huge ranges: got %d, want MaxInt", n)
	}
	// Stopping early stops the walk.
	for s := range blocks([]Range{{0, math.MaxInt}}, 1) {
		if s == 3 {
			break
		}
	}
}
