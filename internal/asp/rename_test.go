package asp

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// noFlags makes renameat2 answer as the Echo Dot (2nd gen)'s ext4 /data does: EEXIST for RENAME_NOREPLACE onto
// an existing name (the VFS checks that before the filesystem), EINVAL for every other flagged rename.
func noFlags(t *testing.T) {
	t.Helper()
	old := renameat2
	renameat2 = func(olddirfd int, oldpath string, newdirfd int, newpath string, flags uint) error {
		if flags&unix.RENAME_NOREPLACE != 0 {
			if _, e := os.Lstat(newpath); e == nil {
				return unix.EEXIST
			}
		}
		if flags != 0 {
			return unix.EINVAL
		}
		return unix.Renameat(olddirfd, oldpath, newdirfd, newpath)
	}
	t.Cleanup(func() { renameat2 = old })
}

func write(t *testing.T, p, s string) {
	t.Helper()
	if e := os.WriteFile(p, []byte(s), 0600); e != nil {
		t.Fatal(e)
	}
}

func content(t *testing.T, p string) string {
	t.Helper()
	b, e := os.ReadFile(p)
	if e != nil {
		t.Fatal(e)
	}
	return string(b)
}

func TestRenameNoReplaceWithoutFlags(t *testing.T) {
	noFlags(t)
	d := t.TempDir()
	a, b := filepath.Join(d, "a"), filepath.Join(d, "b")
	write(t, a, "a")
	if e := RenameNoReplace(a, b); e != nil {
		t.Fatalf("free name: %v", e)
	}
	if content(t, b) != "a" {
		t.Fatal("not renamed")
	}
	write(t, a, "new")
	if e := RenameNoReplace(a, b); !errors.Is(e, unix.EEXIST) {
		t.Fatalf("taken name: %v, want EEXIST", e)
	}
	if content(t, b) != "a" || content(t, a) != "new" {
		t.Fatal("a taken name was replaced")
	}
}

func TestRenameNoReplaceDirectoryWithoutFlags(t *testing.T) {
	noFlags(t)
	d := t.TempDir()
	stage, dest := filepath.Join(d, "stage"), filepath.Join(d, "dest")
	if e := os.Mkdir(stage, 0700); e != nil {
		t.Fatal(e)
	}
	write(t, filepath.Join(stage, "f"), "x")
	if e := RenameNoReplace(stage, dest); e != nil {
		t.Fatal(e)
	}
	if content(t, filepath.Join(dest, "f")) != "x" {
		t.Fatal("directory not published")
	}
}

func TestRenameExchangeWithoutFlags(t *testing.T) {
	noFlags(t)
	d := t.TempDir()
	a, b := filepath.Join(d, "stage"), filepath.Join(d, "external-asp")
	for _, p := range []string{a, b} {
		if e := os.Mkdir(p, 0700); e != nil {
			t.Fatal(e)
		}
	}
	write(t, filepath.Join(a, "v"), "new")
	write(t, filepath.Join(b, "v"), "old")
	if e := RenameExchange(a, b); e != nil {
		t.Fatal(e)
	}
	if content(t, filepath.Join(b, "v")) != "new" || content(t, filepath.Join(a, "v")) != "old" {
		t.Fatal("not exchanged")
	}
	left, _ := filepath.Glob(filepath.Join(d, ".*"))
	if len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
}

func TestRenameExchangeMissingSourceRestores(t *testing.T) {
	noFlags(t)
	d := t.TempDir()
	b := filepath.Join(d, "external-asp")
	if e := os.Mkdir(b, 0700); e != nil {
		t.Fatal(e)
	}
	if e := RenameExchange(filepath.Join(d, "missing"), b); e == nil {
		t.Fatal("exchange with a missing source succeeded")
	}
	if _, e := os.Stat(b); e != nil {
		t.Fatalf("b not restored: %v", e)
	}
	left, _ := filepath.Glob(filepath.Join(d, ".*"))
	if len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
}

func TestRenameFlagsUsedWhereSupported(t *testing.T) {
	d := t.TempDir()
	a, b := filepath.Join(d, "a"), filepath.Join(d, "b")
	write(t, a, "a")
	write(t, b, "b")
	if e := RenameNoReplace(a, b); !errors.Is(e, unix.EEXIST) {
		t.Fatalf("taken name: %v, want EEXIST", e)
	}
	if e := RenameExchange(a, b); e != nil {
		t.Skipf("this filesystem has no RENAME_EXCHANGE: %v", e)
	}
	if content(t, a) != "b" || content(t, b) != "a" {
		t.Fatal("not exchanged")
	}
}

func TestLegacyExchangeFailuresPreserveTrees(t *testing.T) {
	for _, tc := range []struct {
		name           string
		failRename     int
		failSync       int
		failRestore    bool
		wantIncomplete bool
		wantCurrent    string
		wantStage      string
		wantParked     string
	}{
		{"detach fails", 1, 0, false, false, "old", "new", ""},
		{"publication fails, restored", 2, 0, false, false, "old", "new", ""},
		{"publication and restore fail", 2, 0, true, true, "", "new", "old"},
		{"parking sync fails", 0, 1, false, true, "", "new", "old"},
		{"publication sync fails", 0, 2, false, true, "new", "", "old"},
		{"retention fails", 3, 0, false, true, "new", "", "old"},
		{"final sync fails", 0, 3, false, true, "new", "old", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			noFlags(t)
			oldRename, oldSync := renameat, syncRenameDir
			t.Cleanup(func() { renameat, syncRenameDir = oldRename, oldSync })
			var renames, syncs int
			renameat = func(afd int, a string, bfd int, b string) error {
				renames++
				if renames == tc.failRename || (tc.failRestore && renames == 3) {
					return unix.EIO
				}
				return oldRename(afd, a, bfd, b)
			}
			syncRenameDir = func(fd int) error {
				syncs++
				if syncs == tc.failSync {
					return unix.EIO
				}
				return oldSync(fd)
			}
			d := t.TempDir()
			a, b := filepath.Join(d, "stage"), filepath.Join(d, "current")
			write(t, a, "new")
			write(t, b, "old")
			err := RenameExchange(a, b)
			if err == nil || errors.Is(err, ErrRenameExchangeIncomplete) != tc.wantIncomplete {
				t.Fatalf("unexpected exchange error: %v", err)
			}
			check := func(p, want string) {
				t.Helper()
				if want == "" {
					if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) {
						t.Fatalf("expected absent %s: %v", p, err)
					}
				} else if got := content(t, p); got != want {
					t.Fatalf("%s = %q, want %q", p, got, want)
				}
			}
			check(a, tc.wantStage)
			check(b, tc.wantCurrent)
			parked, err := filepath.Glob(filepath.Join(d, ExchangeRecoveryPrefix+"*"))
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantParked == "" {
				if len(parked) != 0 {
					t.Fatalf("unexpected parked trees: %v", parked)
				}
			} else {
				if len(parked) != 1 {
					t.Fatalf("missing parked tree: %v", parked)
				}
				check(parked[0], tc.wantParked)
			}
		})
	}
}

func TestLegacyRenameRefusesWritableParent(t *testing.T) {
	noFlags(t)
	d := t.TempDir()
	a, b := filepath.Join(d, "a"), filepath.Join(d, "b")
	write(t, a, "new")
	write(t, b, "old")
	if err := os.Chmod(d, 0777); err != nil {
		t.Fatal(err)
	}
	if err := RenameExchange(a, b); err == nil {
		t.Fatal("unsafe legacy exchange succeeded")
	}
	if err := RenameNoReplace(a, filepath.Join(d, "absent")); err == nil {
		t.Fatal("unsafe legacy publication succeeded")
	}
	if content(t, a) != "new" || content(t, b) != "old" {
		t.Fatal("trees changed")
	}
}

func TestLegacyRenameENOSYS(t *testing.T) {
	old := renameat2
	renameat2 = func(int, string, int, string, uint) error { return unix.ENOSYS }
	t.Cleanup(func() { renameat2 = old })
	d := t.TempDir()
	a, b := filepath.Join(d, "a"), filepath.Join(d, "b")
	write(t, a, "new")
	write(t, b, "old")
	if err := RenameExchange(a, b); err != nil {
		t.Fatal(err)
	}
	if content(t, a) != "old" || content(t, b) != "new" {
		t.Fatal("trees not exchanged")
	}
}

func TestLegacyRenameDoesNotFallbackOnPermissionError(t *testing.T) {
	old := renameat2
	renameat2 = func(int, string, int, string, uint) error { return unix.EACCES }
	t.Cleanup(func() { renameat2 = old })
	d := t.TempDir()
	a, b := filepath.Join(d, "a"), filepath.Join(d, "b")
	write(t, a, "new")
	write(t, b, "old")
	if err := RenameExchange(a, b); !errors.Is(err, unix.EACCES) {
		t.Fatalf("exchange error: %v", err)
	}
	if err := RenameNoReplace(a, filepath.Join(d, "absent")); !errors.Is(err, unix.EACCES) {
		t.Fatalf("publication error: %v", err)
	}
	if content(t, a) != "new" || content(t, b) != "old" {
		t.Fatal("trees changed")
	}
}
