package userns

import (
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gfx-labs/acphost/pkg/hostenv"
	"github.com/gfx-labs/acphost/pkg/xerr"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReadSubIDs(t *testing.T) {
	dir := t.TempDir()
	const uid = 4242

	t.Run("missing file means no ranges", func(t *testing.T) {
		got, err := ReadSubIDs(filepath.Join(dir, "absent"), uid)
		if err != nil || len(got) != 0 {
			t.Fatalf("got %v, %v", got, err)
		}
	})

	t.Run("by number", func(t *testing.T) {
		p := filepath.Join(dir, "bynum")
		writeFile(t, p, "# c\n4242:100000:10\n4243:200000:10\n4242:300000:5\n")
		got, err := ReadSubIDs(p, uid)
		if err != nil {
			t.Fatal(err)
		}
		if want := []Range{{100000, 10}, {300000, 5}}; !slices.Equal(got, want) {
			t.Fatalf("got %v want %v", got, want)
		}
	})

	t.Run("by name", func(t *testing.T) {
		// The name comes from the user database, so use the real caller.
		u, err := user.Current()
		if err != nil || u.Username == "" {
			t.Skipf("no user name for the caller: %v", err)
		}
		if _, err := strconv.Atoi(u.Username); err == nil {
			t.Skipf("user name %q is numeric", u.Username)
		}
		self, err := strconv.Atoi(u.Uid)
		if err != nil {
			t.Skipf("non-numeric uid %q", u.Uid)
		}
		p := filepath.Join(dir, "byname")
		writeFile(t, p, u.Username+":100000:10\nsomeone-else-entirely:200000:10\n")
		got, err := ReadSubIDs(p, self)
		if err != nil {
			t.Fatal(err)
		}
		if want := []Range{{100000, 10}}; !slices.Equal(got, want) {
			t.Fatalf("got %v want %v", got, want)
		}
	})

	t.Run("malformed line", func(t *testing.T) {
		p := filepath.Join(dir, "bad")
		writeFile(t, p, "4242:100000:10\nnot a line\n")
		got, err := ReadSubIDs(p, uid)
		if err == nil || !strings.Contains(err.Error(), "line 2") {
			t.Fatalf("got %v, %v; want a line 2 error", got, err)
		}
	})

	t.Run("directory is a read error", func(t *testing.T) {
		// Open succeeds on a directory and the read fails; this works as root.
		if _, err := ReadSubIDs(dir, uid); err == nil {
			t.Fatal("want error")
		}
	})

	t.Run("unreadable file", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root reads any file")
		}
		p := filepath.Join(dir, "noperm")
		writeFile(t, p, "4242:100000:10\n")
		if err := os.Chmod(p, 0); err != nil {
			t.Fatal(err)
		}
		got, err := ReadSubIDs(p, uid)
		if err == nil || errors.Is(err, os.ErrNotExist) {
			t.Fatalf("got %v, %v; want a permission error", got, err)
		}
	})
}

// setCheckEnv points Check at subuid and subgid files in a temp dir and
// at a PATH that holds the named helper programs (empty files with the
// executable bit; Check only looks them up).
func setCheckEnv(t *testing.T, subuid, subgid string, helpers ...string) (uidFile, gidFile string) {
	t.Helper()
	dir := t.TempDir()
	uidFile, gidFile = filepath.Join(dir, "subuid"), filepath.Join(dir, "subgid")
	if subuid != "" {
		writeFile(t, uidFile, subuid)
	}
	if subgid != "" {
		writeFile(t, gidFile, subgid)
	}
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, h := range helpers {
		if err := os.WriteFile(filepath.Join(bin, h), nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	oldU, oldG, oldE, oldGr := hostenv.SubUIDPath, hostenv.SubGIDPath, hostenv.Getegid, hostenv.Getgroups
	t.Cleanup(func() {
		hostenv.SubUIDPath, hostenv.SubGIDPath, hostenv.Getegid, hostenv.Getgroups = oldU, oldG, oldE, oldGr
	})
	hostenv.SubUIDPath, hostenv.SubGIDPath = uidFile, gidFile
	hostenv.Getegid = func() int { return 1000 }
	hostenv.Getgroups = func() ([]int, error) { return []int{1000}, nil }
	t.Setenv("PATH", bin)
	return uidFile, gidFile
}

func wantPermanent(t *testing.T, err error, contains ...string) {
	t.Helper()
	var pe *xerr.PermanentError
	if !errors.As(err, &pe) {
		t.Fatalf("want PermanentError, got %v", err)
	}
	for _, c := range contains {
		if !strings.Contains(err.Error(), c) {
			t.Fatalf("error %q does not contain %q", err, c)
		}
	}
}

func TestCheck(t *testing.T) {
	self := os.Geteuid()
	own := User{UID: 1000, GID: 1000, MapUID: self, MapGID: 1000}

	t.Run("ok with no subid files", func(t *testing.T) {
		setCheckEnv(t, "", "", "newuidmap", "newgidmap")
		if err := Check(own); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("ok with ranges", func(t *testing.T) {
		setCheckEnv(t, strconv.Itoa(self)+":100000:100\n", strconv.Itoa(self)+":100000:100\n", "newuidmap", "newgidmap")
		u := User{UID: 1000, GID: 1000, MapUID: 100010, MapGID: 100010, MapCount: 5}
		if err := Check(u); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("malformed subuid names the file", func(t *testing.T) {
		uf, _ := setCheckEnv(t, "bad\n", "", "newuidmap", "newgidmap")
		wantPermanent(t, Check(own), uf, "line 1")
	})

	t.Run("malformed subgid names the file", func(t *testing.T) {
		_, gf := setCheckEnv(t, "", "1000:x:1\n", "newuidmap", "newgidmap")
		wantPermanent(t, Check(own), gf, "line 1")
	})

	t.Run("unreadable subuid", func(t *testing.T) {
		// A directory in place of the file fails the read for root too.
		uf, _ := setCheckEnv(t, "", "", "newuidmap", "newgidmap")
		if err := os.Mkdir(uf, 0o755); err != nil {
			t.Fatal(err)
		}
		wantPermanent(t, Check(own), uf)
	})

	t.Run("unreadable subgid", func(t *testing.T) {
		_, gf := setCheckEnv(t, "", "", "newuidmap", "newgidmap")
		if err := os.Mkdir(gf, 0o755); err != nil {
			t.Fatal(err)
		}
		wantPermanent(t, Check(own), gf)
	})

	t.Run("span does not fit the ranges", func(t *testing.T) {
		uf, _ := setCheckEnv(t, strconv.Itoa(self)+":100000:3\n", strconv.Itoa(self)+":100000:100\n", "newuidmap", "newgidmap")
		u := User{UID: 1000, GID: 1000, MapUID: 100000, MapGID: 100000, MapCount: 5}
		wantPermanent(t, Check(u), uf, "100000..100004")
	})

	t.Run("span with no subuid file", func(t *testing.T) {
		uf, _ := setCheckEnv(t, "", "", "newuidmap", "newgidmap")
		u := User{UID: 1000, GID: 1000, MapUID: 100000, MapGID: 100000, MapCount: 5}
		wantPermanent(t, Check(u), uf, "none")
	})

	t.Run("map_uid outside own uid and range", func(t *testing.T) {
		setCheckEnv(t, strconv.Itoa(self)+":100000:10\n", "", "newuidmap", "newgidmap")
		u := User{UID: 1000, GID: 1000, MapUID: 500000, MapGID: 1000}
		wantPermanent(t, Check(u), "map_uid 500000")
	})

	for _, tt := range []struct {
		name    string
		helpers []string
		missing string
	}{
		{"newuidmap missing", []string{"newgidmap"}, "newuidmap"},
		{"newgidmap missing", []string{"newuidmap"}, "newgidmap"},
		{"both missing", nil, "newuidmap"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			setCheckEnv(t, "", "", tt.helpers...)
			wantPermanent(t, Check(own), tt.missing)
		})
	}
}
