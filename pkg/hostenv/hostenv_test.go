package hostenv_test

import (
	"os"
	"testing"

	"github.com/gfx-labs/acphost/pkg/hostenv"
	"github.com/stretchr/testify/assert"
)

func TestDefaults(t *testing.T) {
	assert.Equal(t, "/etc/subuid", hostenv.SubUIDPath)
	assert.Equal(t, "/etc/subgid", hostenv.SubGIDPath)
	assert.Equal(t, os.Getegid(), hostenv.Getegid())
	want, err := os.Getgroups()
	assert.NoError(t, err)
	got, err := hostenv.Getgroups()
	assert.NoError(t, err)
	assert.Equal(t, want, got)
}

// swap is how a test points the host lookups elsewhere: set them, and
// restore what was there in t.Cleanup, so later tests in the process see
// the real values.
func swap(t *testing.T) {
	t.Helper()
	oldU, oldG := hostenv.SubUIDPath, hostenv.SubGIDPath
	oldE, oldGroups := hostenv.Getegid, hostenv.Getgroups
	t.Cleanup(func() {
		hostenv.SubUIDPath, hostenv.SubGIDPath = oldU, oldG
		hostenv.Getegid, hostenv.Getgroups = oldE, oldGroups
	})
	hostenv.SubUIDPath, hostenv.SubGIDPath = "/nonexistent/subuid", "/nonexistent/subgid"
	hostenv.Getegid = func() int { return 4242 }
	hostenv.Getgroups = func() ([]int, error) { return []int{4242, 7}, nil }
}

func TestSwapAndRestore(t *testing.T) {
	t.Run("swapped", func(t *testing.T) {
		swap(t)
		assert.Equal(t, "/nonexistent/subuid", hostenv.SubUIDPath)
		assert.Equal(t, "/nonexistent/subgid", hostenv.SubGIDPath)
		assert.Equal(t, 4242, hostenv.Getegid())
		groups, err := hostenv.Getgroups()
		assert.NoError(t, err)
		assert.Equal(t, []int{4242, 7}, groups)
	})
	// The subtest's cleanup has run: the real values are back.
	t.Run("restored", func(t *testing.T) {
		assert.Equal(t, "/etc/subuid", hostenv.SubUIDPath)
		assert.Equal(t, "/etc/subgid", hostenv.SubGIDPath)
		assert.Equal(t, os.Getegid(), hostenv.Getegid())
	})
}
