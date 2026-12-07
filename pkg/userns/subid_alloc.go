package userns

import (
	"errors"
	"fmt"
	"iter"
	"math"
	"os"
	"path/filepath"

	"github.com/gfx-labs/acphost/pkg/xerr"
	"golang.org/x/sys/unix"
)

// Alloc is a block of Size outside uids starting at UID and Size outside
// gids starting at GID, held by a lock file until Release. Use User to
// map a session to it.
type Alloc struct {
	UID, GID, Size int

	f *os.File
}

// User returns a User that runs as uid:gid inside and maps to the first
// id of the block outside. MapCount is the block size, so spawn checks
// the whole block lies in one subid entry.
func (a *Alloc) User(uid, gid int) User {
	return User{UID: uid, GID: gid, MapUID: a.UID, MapGID: a.GID, MapCount: a.Size}
}

// Release frees the block. The lock file stays, so a later allocation
// cannot race with its removal. Safe to call more than once.
func (a *Alloc) Release() error {
	if a == nil || a.f == nil {
		return nil
	}
	f := a.f
	a.f = nil
	_ = unix.Flock(int(f.Fd()), unix.LOCK_UN)
	return f.Close()
}

// usable reports whether r can hold blocks of size: at least one fits and
// its end does not overflow int (ParseSubIDs rejects such a range, but a
// caller may build one).
func (r Range) usable(size int) bool {
	return r.Start >= 0 && r.Count >= size && r.Start <= math.MaxInt-r.Count
}

// blocks yields the first id of each whole block of size in rs, in order.
// It does not build a list: a range of 2^40 ids is cut into blocks only as
// far as the caller reads (#382).
func blocks(rs []Range, size int) iter.Seq[int] {
	return func(yield func(int) bool) {
		for _, r := range rs {
			if !r.usable(size) {
				continue
			}
			// off <= Count-size, so off+size cannot overflow.
			for off := 0; off <= r.Count-size; off += size {
				if !yield(r.Start + off) {
					return
				}
			}
		}
	}
}

// blockCount is the number of blocks of size in rs, saturating at MaxInt.
func blockCount(rs []Range, size int) int {
	n := 0
	for _, r := range rs {
		if !r.usable(size) {
			continue
		}
		k := r.Count / size
		if n > math.MaxInt-k {
			return math.MaxInt
		}
		n += k
	}
	return n
}

// AllocSubIDs picks a block of size uids inside uids and size gids
// inside gids (ranges as from ParseSubIDs) that no other live holder has.
// Block i of the uid ranges pairs with block i of the gid ranges. Each
// block is held by an flock on a file in lockDir, so holders in any
// process never share one, and a block whose holder died is free again.
// No free block is a PermanentError.
func AllocSubIDs(lockDir string, uids, gids []Range, size int) (*Alloc, error) {
	if size <= 0 {
		return nil, xerr.Permanentf("subid alloc: size %d must be positive", size)
	}
	n := min(blockCount(uids, size), blockCount(gids, size))
	if n == 0 {
		return nil, xerr.Permanentf("subid alloc: ranges hold no block of %d ids", size)
	}
	if err := os.MkdirAll(lockDir, 0o700); err != nil {
		return nil, fmt.Errorf("subid alloc: %w", err)
	}
	// Block i of the uid ranges pairs with block i of the gid ranges.
	nextU, stopU := iter.Pull(blocks(uids, size))
	defer stopU()
	nextG, stopG := iter.Pull(blocks(gids, size))
	defer stopG()
	for {
		u, ok1 := nextU()
		g, ok2 := nextG()
		if !ok1 || !ok2 {
			break
		}
		name := filepath.Join(lockDir, fmt.Sprintf("subid-%d-%d-%d.lock", u, g, size))
		f, err := os.OpenFile(name, os.O_RDWR|os.O_CREATE, 0o600)
		if err != nil {
			return nil, fmt.Errorf("subid alloc: %w", err)
		}
		// flock is per open file, so this also excludes other goroutines
		// of this process.
		err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return &Alloc{UID: u, GID: g, Size: size, f: f}, nil
		}
		_ = f.Close()
		if !errors.Is(err, unix.EWOULDBLOCK) {
			return nil, fmt.Errorf("subid alloc: lock %s: %w", name, err)
		}
	}
	return nil, xerr.Permanentf("subid alloc: all %d blocks of %d ids are in use", n, size)
}
