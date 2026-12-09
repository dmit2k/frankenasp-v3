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
