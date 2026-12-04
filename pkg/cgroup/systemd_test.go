package cgroup

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidSlice(t *testing.T) {
	for _, s := range []string{"acphost.slice", "acphost-sessions.slice", "a_b:c.d.slice"} {
		assert.True(t, ValidSlice(s), s)
	}
	for _, s := range []string{"", ".slice", "acphost", "acphost.scope", "/sys/fs/cgroup/x", "a--b.slice", "-a.slice", "a-.slice", "a b.slice", "a/b.slice"} {
		assert.False(t, ValidSlice(s), s)
	}
}

func TestScopeUnit(t *testing.T) {
	u, err := ScopeUnit("js-s-0033k", 42)
	require.NoError(t, err)
	// A dash inside the session is escaped, so it is not read as a
	// slice level.
	assert.Equal(t, `acphost-js\x2ds\x2d0033k-42.scope`, u)
	u, err = ScopeUnit("", 7)
	require.NoError(t, err)
	assert.Equal(t, "acphost-7.scope", u)
	u, err = ScopeUnit(".x y", 1)
	require.NoError(t, err)
	assert.Equal(t, `acphost-\x2ex\x20y-1.scope`, u)
	_, err = ScopeUnit(strings.Repeat("a", 250), 1)
	assert.True(t, isPermanent(err), "%v", err)

	u, err = HostScopeUnit("js-s-0033k", 42)
	require.NoError(t, err)
	assert.Equal(t, `acphost-host-js\x2ds\x2d0033k-42.scope`, u)
}

// A host scope has no limits and is not delegated: the host runs in it
// directly (#240).
func TestHostScopeProps(t *testing.T) {
	got := map[string]any{}
	for _, p := range hostScopeProps("acphost-hosts.slice", "s1", 99) {
		got[p.Name] = p.Value.Value()
	}
	assert.Equal(t, []uint32{99}, got["PIDs"])
	assert.Equal(t, "acphost-hosts.slice", got["Slice"])
	assert.Equal(t, "continue", got["OOMPolicy"])
	assert.Equal(t, "inactive-or-failed", got["CollectMode"])
	for _, k := range []string{"Delegate", "MemoryMax", "TasksMax", "CPUQuotaPerSecUSec"} {
		assert.NotContains(t, got, k)
	}
	for _, p := range hostScopeProps("", "s1", 99) {
		assert.NotEqual(t, "Slice", p.Name)
	}
	_, err := StartHostScope(context.Background(), "/sys/fs/cgroup/x", "s1", 1)
	assert.True(t, isPermanent(err), "%v", err)
}

func TestScopeProps(t *testing.T) {
	c := Cgroup{Driver: DriverSystemd, Parent: "acphost.slice", CPUMax: "50000 100000", MemoryMax: "1073741824", MemoryHigh: "max", SwapMax: "0", PidsMax: 512}
	got := map[string]any{}
	for _, p := range scopeProps(c, "s1", 99) {
		got[p.Name] = p.Value.Value()
	}
	assert.Equal(t, []uint32{99}, got["PIDs"])
	assert.Equal(t, "acphost.slice", got["Slice"])
	assert.Equal(t, true, got["Delegate"])
	assert.Equal(t, "continue", got["OOMPolicy"])
	// The limits are on the leaf, never on the scope that holds the
	// holder (#339).
	for _, k := range []string{"MemoryMax", "MemoryHigh", "MemorySwapMax", "TasksMax", "CPUQuotaPerSecUSec", "CPUQuotaPeriodUSec"} {
		assert.NotContains(t, got, k)
	}

	// No slice keeps the manager's default.
	for _, p := range scopeProps(Cgroup{Driver: DriverSystemd, CPUMax: "max 100000"}, "s1", 1) {
		assert.NotEqual(t, "Slice", p.Name)
	}
}

// fakeScope is a directory laid out as the kernel shows a delegated
// scope: cgroup.controllers is what the manager delegated.
func fakeScope(t *testing.T, controllers string) Scope {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "cgroup.controllers"), []byte(controllers), 0o644))
	return Scope{Unit: "u.scope", Dir: dir, Leaf: filepath.Join(dir, ScopeLeaf)}
}

// The holder moves into its own leaf, the controllers are enabled on the
// scope, and the limits go to the command's leaf and are reported from
// there, not from the scope (#339).
func TestPlaceInLeaf(t *testing.T) {
	s := fakeScope(t, "cpu io memory pids\n")
	c := Cgroup{Driver: DriverSystemd, MemoryMax: "33554432", SwapMax: "0", PidsMax: 12}
	applied, err := placeInLeaf(c, s, 4242)
	require.NoError(t, err)
	assert.Equal(t, []LimitApplied{{"memory.max", "33554432"}, {"memory.swap.max", "0"}, {"pids.max", "12"}}, applied)

	procs, err := os.ReadFile(filepath.Join(s.Dir, HolderLeaf, "cgroup.procs"))
	require.NoError(t, err)
	assert.Equal(t, "4242", string(procs))
	for _, f := range []string{"memory.max", "memory.swap.max", "pids.max"} {
		assert.FileExists(t, filepath.Join(s.Leaf, f))
		assert.NoFileExists(t, filepath.Join(s.Dir, f), "limit on the scope")
		assert.NoFileExists(t, filepath.Join(s.Dir, HolderLeaf, f), "limit on the holder")
	}
	// Controllers for the limits, then the ones only the stats need.
	assert.Equal(t, []string{"+memory", "+pids", "+cpu"}, strings.Fields(readFile(t, filepath.Join(s.Dir, "cgroup.subtree_control"))))
}

// A limit whose controller the manager did not delegate is an error
// naming the file, and nothing is reported as applied.
func TestPlaceInLeafMissingController(t *testing.T) {
	s := fakeScope(t, "cpu pids\n")
	applied, err := placeInLeaf(Cgroup{Driver: DriverSystemd, MemoryMax: "1024", PidsMax: 3}, s, 1)
	assert.True(t, isPermanent(err), "%v", err)
	assert.ErrorContains(t, err, "memory.max not applied")
	assert.Empty(t, applied)
	assert.NoFileExists(t, filepath.Join(s.Leaf, "pids.max"))

	// Without a limit that needs it, a missing stat controller is fine.
	s = fakeScope(t, "pids\n")
	applied, err = placeInLeaf(Cgroup{Driver: DriverSystemd, PidsMax: 3}, s, 1)
	require.NoError(t, err)
	assert.Equal(t, []LimitApplied{{"pids.max", "3"}}, applied)
	assert.Equal(t, "+pids", readFile(t, filepath.Join(s.Dir, "cgroup.subtree_control")))
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(b)
}

func TestCheckSystemd(t *testing.T) {
	require.NoError(t, Check(Cgroup{Driver: DriverSystemd}))
	require.NoError(t, Check(Cgroup{Driver: DriverSystemd, Parent: "acphost.slice", MemoryMax: "1024"}))
	for _, c := range []Cgroup{
		{Driver: DriverSystemd, Parent: "/sys/fs/cgroup/x"},
		{Driver: DriverSystemd, MemoryMax: "1G"},
		{Driver: "docker"},
	} {
		err := Check(c)
		assert.True(t, isPermanent(err), "%+v: %v", c, err)
	}
}

func TestScopeErrorPermanent(t *testing.T) {
	err := scopeError("u.scope", dbus.Error{Name: "org.freedesktop.DBus.Error.InvalidArgs", Body: []any{"bad"}})
	assert.True(t, isPermanent(err), "%v", err)
	err = scopeError("u.scope", dbus.Error{Name: "org.freedesktop.systemd1.UnitExists"})
	assert.False(t, isPermanent(err), "%v", err)
}

func TestWaitJob(t *testing.T) {
	sigs := make(chan *Signal, 4)
	job := dbus.ObjectPath("/org/freedesktop/systemd1/job/7")
	sigs <- &Signal{Name: systemdManager + ".JobRemoved", Body: []any{uint32(6), dbus.ObjectPath("/org/freedesktop/systemd1/job/6"), "other.scope", "failed"}}
	sigs <- &Signal{Name: systemdManager + ".JobRemoved", Body: []any{uint32(7), job, "u.scope", "done"}}
	require.NoError(t, waitJob(context.Background(), sigs, job, "u.scope"))

	sigs <- &Signal{Name: systemdManager + ".JobRemoved", Body: []any{uint32(7), job, "u.scope", "failed"}}
	assert.ErrorContains(t, waitJob(context.Background(), sigs, job, "u.scope"), "start job failed")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	assert.ErrorIs(t, waitJob(ctx, sigs, job, "u.scope"), context.DeadlineExceeded)
}

// Signal is dbus.Signal, short for the test above.
type Signal = dbus.Signal

func TestManagerSocket(t *testing.T) {
	if os.Geteuid() == 0 {
		assert.Equal(t, "/run/systemd/private", ManagerSocket())
		return
	}
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/77")
	assert.Equal(t, "/run/user/77/systemd/private", ManagerSocket())
}
