package cgroup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/gfx-labs/acphost/pkg/trace"
	"github.com/gfx-labs/acphost/pkg/xerr"
	"github.com/godbus/dbus/v5"
)

// The systemd driver (#226). With cgroupfs and Delegate=, the caller's
// unit must enable controllers for session cgroups that outlive it, and
// systemd then cannot start the next process of that unit into it
// (clone3 CLONE_INTO_CGROUP EBUSY). With this driver the session cgroup
// is a transient scope the manager owns, in a slice of its own, so the
// caller's unit enables nothing.

const (
	systemdDest    = "org.freedesktop.systemd1"
	systemdPath    = dbus.ObjectPath("/org/freedesktop/systemd1")
	systemdManager = "org.freedesktop.systemd1.Manager"
	// maxUnitName is systemd's UNIT_NAME_MAX.
	maxUnitName = 255
)

// Leaf names under a session scope (StartScope): the command's, which
// carries the limits, and the holder's, which carries none.
const (
	ScopeLeaf  = "cmd"
	HolderLeaf = "holder"
)

// Scope is a transient systemd scope made by StartScope or
// StartHostScope.
type Scope struct {
	// Unit is the scope's unit name.
	Unit string
	// Dir is its cgroup directory under /sys/fs/cgroup.
	Dir string
	// Leaf is Dir/ScopeLeaf, the cgroup the command runs in and the
	// limits are on. Empty for a host scope.
	Leaf string
}

// unitProp is one (name, value) unit property, D-Bus signature (sv).
type unitProp struct {
	Name  string
	Value dbus.Variant
}

// ValidSlice reports whether s is a slice unit name systemd accepts:
// "<name>.slice" with unit name characters only, and no empty dash
// component.
func ValidSlice(s string) bool {
	name, ok := strings.CutSuffix(s, ".slice")
	if !ok || name == "" || len(s) > maxUnitName {
		return false
	}
	for _, part := range strings.Split(name, "-") {
		if part == "" {
			return false
		}
	}
	for _, r := range name {
		if !unitNameChar(r) {
			return false
		}
	}
	return true
}

func unitNameChar(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune(":_.-", r)
}

// ScopeUnit is the unit name StartScope uses for a session and the pid
// it adopts: acphost-<session>-<pid>.scope, the session escaped as
// systemd-escape does. The pid keeps a restarted session from meeting
// its previous scope while systemd still collects it.
func ScopeUnit(session string, pid int) (string, error) {
	return unitName("acphost-", session, pid)
}

// HostScopeUnit is the unit name StartHostScope uses:
// acphost-host-<session>-<pid>.scope, escaped as ScopeUnit does.
func HostScopeUnit(session string, pid int) (string, error) {
	return unitName("acphost-host-", session, pid)
}

func unitName(prefix, session string, pid int) (string, error) {
	var b strings.Builder
	b.WriteString(prefix)
	if session != "" {
		for i := range len(session) {
			c := session[i]
			switch {
			case c == '/':
				b.WriteByte('-')
			case c < 0x80 && unitNameChar(rune(c)) && c != '-' && (c != '.' || i > 0):
				b.WriteByte(c)
			default:
				fmt.Fprintf(&b, `\x%02x`, c)
			}
		}
		b.WriteByte('-')
	}
	b.WriteString(strconv.Itoa(pid))
	b.WriteString(".scope")
	if b.Len() > maxUnitName {
		return "", xerr.Permanentf("cgroup: scope unit name for session %q is %d bytes, over the limit of %d", session, b.Len(), maxUnitName)
	}
	return b.String(), nil
}

// hostScopeProps are the unit properties StartHostScope sets: no
// limits and no delegation, accounting so the host's usage shows in
// systemctl status, and the same OOM and collect behavior as a session
// scope.
func hostScopeProps(slice, session string, pid int) []unitProp {
	p := []unitProp{
		{"Description", dbus.MakeVariant("acphost host " + session)},
		{"PIDs", dbus.MakeVariant([]uint32{uint32(pid)})},
		{"MemoryAccounting", dbus.MakeVariant(true)},
		{"CPUAccounting", dbus.MakeVariant(true)},
		{"TasksAccounting", dbus.MakeVariant(true)},
		// An OOM kill of an agent that shares the scope must not stop
		// the host with it.
		{"OOMPolicy", dbus.MakeVariant("continue")},
		{"CollectMode", dbus.MakeVariant("inactive-or-failed")},
	}
	if slice != "" {
		p = append(p, unitProp{"Slice", dbus.MakeVariant(slice)})
	}
	return p
}

// scopeProps are the unit properties StartScope sets: the accounting the
// stats need and how the scope behaves. No limits: they go on the leaf
// (#339), so the holder is outside them.
func scopeProps(c Cgroup, session string, pid int) []unitProp {
	p := []unitProp{
		{"Description", dbus.MakeVariant("acphost session " + session)},
		{"PIDs", dbus.MakeVariant([]uint32{uint32(pid)})},
		// StartScope makes a leaf for the command, and one for the
		// holder, under the scope.
		{"Delegate", dbus.MakeVariant(true)},
		// The leaf's memory.*, cpu.stat and pids files need the
		// controllers on the scope.
		{"MemoryAccounting", dbus.MakeVariant(true)},
		{"CPUAccounting", dbus.MakeVariant(true)},
		{"TasksAccounting", dbus.MakeVariant(true)},
		// As with cgroupfs: an OOM kill ends one process, and the
		// command decides what happens next. The default, stop, would
		// kill the whole scope.
		{"OOMPolicy", dbus.MakeVariant("continue")},
		// Gone once empty, also when a process in it failed.
		{"CollectMode", dbus.MakeVariant("inactive-or-failed")},
	}
	if c.Parent != "" {
		p = append(p, unitProp{"Slice", dbus.MakeVariant(c.Parent)})
	}
	return p
}

// ManagerSocket is the private socket of the systemd manager this
// process uses: the system manager as root, else the user's own
// manager.
func ManagerSocket() string {
	if os.Geteuid() == 0 {
		return "/run/systemd/private"
	}
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = fmt.Sprintf("/run/user/%d", os.Geteuid())
	}
	return filepath.Join(dir, "systemd", "private")
}

// dialManager connects to ManagerSocket. The private socket needs no
// bus daemon, and the manager sends signals to it directly.
func dialManager() (*dbus.Conn, error) {
	sock := ManagerSocket()
	conn, err := dbus.Dial("unix:path=" + dbus.EscapeBusAddressValue(sock))
	if err != nil {
		return nil, xerr.Permanentf("cgroup: systemd manager at %s: %w", sock, err)
	}
	if err := conn.Auth([]dbus.Auth{dbus.AuthExternal(strconv.Itoa(os.Geteuid()))}); err != nil {
		_ = conn.Close()
		return nil, xerr.Permanentf("cgroup: systemd manager at %s: auth: %w", sock, err)
	}
	return conn, nil
}

// CheckManager connects to the systemd manager and asks for its
// version, without changing anything. Preflight uses it.
func CheckManager() error {
	trace.Event("systemd:check-manager")
	conn, err := dialManager()
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	_, err = conn.Object(systemdDest, systemdPath).GetProperty(systemdManager + ".Version")
	if err != nil {
		return xerr.Permanentf("cgroup: systemd manager at %s: %w", ManagerSocket(), err)
	}
	return nil
}

// StartScope asks the systemd manager (see ManagerSocket) for a
// transient scope in the slice c.Parent that adopts pid, and waits for
// the start job. The scope is delegated and has no limits itself: it
// moves pid, the holder, into Dir/holder, makes the leaf Dir/cmd for the
// command, and writes c's limits there (#339). The holder is then
// outside the limits, so an OOM kill in the leaf cannot take it and
// empty the scope before the stats are read. It returns the scope (its
// Leaf is where the command runs and the limits are) and the limit files
// as the kernel has them in the leaf.
//
// pid must be a process of the caller's uid, and a non-root caller must
// run in its manager's cgroup tree: moving pid needs write access to
// cgroup.procs of the common ancestor. The scope goes away once it is
// empty, which includes the holder having exited; there is no stop call.
// On an error after the scope started it is returned with the error, so
// the caller can end the holder.
func StartScope(ctx context.Context, c Cgroup, session string, pid int) (Scope, []LimitApplied, error) {
	trace.Event("systemd:start-scope")
	unit, err := ScopeUnit(session, pid)
	if err != nil {
		return Scope{}, nil, err
	}
	s, err := startUnit(ctx, unit, scopeProps(c, session, pid))
	if err != nil {
		return Scope{}, nil, err
	}
	s.Leaf = filepath.Join(s.Dir, ScopeLeaf)
	applied, err := placeInLeaf(c, s, pid)
	return s, applied, err
}

// statControllers are enabled on a scope's leaf when the manager
// delegated them, so the stats have their files, even when no limit
// needs them.
var statControllers = []string{"memory", "cpu", "pids"}

// placeInLeaf moves the holder out of the scope's own cgroup (cgroup v2
// allows no processes in a cgroup whose children have controllers
// enabled), enables the controllers, makes the leaf and writes the
// limits to it. A missing controller a limit needs is an error naming
// the file, so no limit is reported that was not set.
func placeInLeaf(c Cgroup, s Scope, pid int) ([]LimitApplied, error) {
	holder := filepath.Join(s.Dir, HolderLeaf)
	if err := mkdirCgroup(holder); err != nil {
		return nil, err
	}
	if err := writeCgroupFile(filepath.Join(holder, "cgroup.procs"), strconv.Itoa(pid)); err != nil {
		return nil, err
	}
	avail := ReadFields(filepath.Join(s.Dir, "cgroup.controllers"))
	for _, x := range c.limits() {
		if !slices.Contains(avail, x.controller) {
			return nil, xerr.Permanentf("cgroup: systemd scope %s: %s not applied: controller %q is not delegated to the manager (not in %s/cgroup.controllers)", s.Unit, x.file, x.controller, s.Dir)
		}
	}
	var enable []string
	for _, ctl := range slices.Concat(c.Controllers(), statControllers) {
		if slices.Contains(avail, ctl) && !slices.Contains(enable, ctl) {
			enable = append(enable, ctl)
		}
	}
	if err := enableControllers(s.Dir, enable); err != nil {
		return nil, err
	}
	if err := mkdirCgroup(s.Leaf); err != nil {
		return nil, err
	}
	// Report what the kernel has, not what was asked: it may differ in
	// form, and a missing file means the limit is not in effect.
	var applied []LimitApplied
	for _, x := range c.limits() {
		if err := writeCgroupFile(filepath.Join(s.Leaf, x.file), x.value); err != nil {
			return applied, err
		}
		b, err := os.ReadFile(filepath.Join(s.Leaf, x.file))
		if err != nil {
			return applied, xerr.Permanentf("cgroup: systemd scope %s: %s not applied: %w", s.Unit, x.file, err)
		}
		applied = append(applied, LimitApplied{File: x.file, Value: strings.TrimSpace(string(b))})
	}
	return applied, nil
}

// StartHostScope asks the systemd manager for a transient scope in
// slice (empty: the manager's default) that adopts pid, for a detached
// host (#240): unit HostScopeUnit, no limits, not delegated. pid and
// the caller have the same requirements as with StartScope. The scope
// goes away once it is empty.
func StartHostScope(ctx context.Context, slice, session string, pid int) (Scope, error) {
	trace.Event("systemd:start-host-scope")
	if slice != "" && !ValidSlice(slice) {
		return Scope{}, xerr.Permanentf("cgroup: host scope slice %q is not a slice name (want <name>.slice)", slice)
	}
	unit, err := HostScopeUnit(session, pid)
	if err != nil {
		return Scope{}, err
	}
	return startUnit(ctx, unit, hostScopeProps(slice, session, pid))
}

// startUnit starts the transient scope unit with props, waits for the
// start job and returns the scope with its cgroup dir.
func startUnit(ctx context.Context, unit string, props []unitProp) (Scope, error) {
	conn, err := dialManager()
	if err != nil {
		return Scope{}, err
	}
	defer func() { _ = conn.Close() }()
	// systemd sends the job's JobRemoved to the connection that queued
	// it, so no Subscribe: that call adds nothing here and subscribes this
	// connection to every manager signal. Registered before the start
	// call, so a job that ends before the call returns is still seen.
	sigs := make(chan *dbus.Signal, 16)
	conn.Signal(sigs)
	mgr := conn.Object(systemdDest, systemdPath)
	var job dbus.ObjectPath
	aux := []struct {
		Name  string
		Props []unitProp
	}{}
	if err := mgr.CallWithContext(ctx, systemdManager+".StartTransientUnit", 0, unit, "fail", props, aux).Store(&job); err != nil {
		return Scope{}, scopeError(unit, err)
	}
	if err := waitJob(ctx, sigs, job, unit); err != nil {
		return Scope{}, err
	}
	var path dbus.ObjectPath
	if err := mgr.CallWithContext(ctx, systemdManager+".GetUnit", 0, unit).Store(&path); err != nil {
		return Scope{}, fmt.Errorf("cgroup: systemd scope %s: %w", unit, err)
	}
	var cg string
	if err := conn.Object(systemdDest, path).StoreProperty("org.freedesktop.systemd1.Scope.ControlGroup", &cg); err != nil {
		return Scope{}, fmt.Errorf("cgroup: systemd scope %s: control group: %w", unit, err)
	}
	if cg == "" {
		return Scope{}, fmt.Errorf("cgroup: systemd scope %s: no control group", unit)
	}
	return Scope{Unit: unit, Dir: filepath.Join("/sys/fs/cgroup", cg)}, nil
}

// waitJob waits for the JobRemoved signal of job.
func waitJob(ctx context.Context, sigs <-chan *dbus.Signal, job dbus.ObjectPath, unit string) error {
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("cgroup: systemd scope %s: waiting for start job: %w", unit, ctx.Err())
		case s, ok := <-sigs:
			if !ok {
				return fmt.Errorf("cgroup: systemd scope %s: manager connection closed", unit)
			}
			// JobRemoved(u id, o job, s unit, s result)
			if s.Name != systemdManager+".JobRemoved" || len(s.Body) < 4 {
				continue
			}
			if p, _ := s.Body[1].(dbus.ObjectPath); p != job {
				continue
			}
			if r, _ := s.Body[3].(string); r != "done" {
				return fmt.Errorf("cgroup: systemd scope %s: start job %s (a non-root caller must run in its manager's cgroup tree to move a process into a scope)", unit, r)
			}
			return nil
		}
	}
}

// scopeError marks errors a retry cannot fix as permanent.
func scopeError(unit string, err error) error {
	var de dbus.Error
	if errors.As(err, &de) {
		switch de.Name {
		case "org.freedesktop.DBus.Error.InvalidArgs", "org.freedesktop.DBus.Error.AccessDenied",
			"org.freedesktop.DBus.Error.PropertyReadOnly", "org.freedesktop.systemd1.NoSuchUnit":
			return xerr.Permanentf("cgroup: systemd scope %s: %s: %w", unit, de.Name, err)
		}
	}
	return fmt.Errorf("cgroup: systemd scope %s: %w", unit, err)
}
