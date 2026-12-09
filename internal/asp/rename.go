package asp

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// renameat2 is unix.Renameat2; a variable for the tests.
var renameat2 = unix.Renameat2

// flagsUnsupported is the answer of a kernel whose filesystem has renameat2 but none of its flags: the
// Echo Dot (2nd gen)'s Fire OS kernel (3.18.19) answers EINVAL to RENAME_NOREPLACE and RENAME_EXCHANGE on
// its ext4 /data, while its tmpfs takes both. ENOSYS is a kernel without renameat2 at all.
func flagsUnsupported(e error) bool {
	return errors.Is(e, unix.EINVAL) || errors.Is(e, unix.ENOSYS)
}

// RenameNoReplace is renameat2(RENAME_NOREPLACE). Where the filesystem has no rename flags it checks that
// newPath is free and renames plainly. Every caller holds the installer's or the cache's exclusive lock in
// root's private directories, so nothing else can take the name in between.
func RenameNoReplace(oldPath, newPath string) error {
	e := renameat2(unix.AT_FDCWD, oldPath, unix.AT_FDCWD, newPath, unix.RENAME_NOREPLACE)
	if !flagsUnsupported(e) {
		return e
	}
	if _, e = os.Lstat(newPath); e == nil {
		return unix.EEXIST
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	}
	return unix.Renameat(unix.AT_FDCWD, oldPath, unix.AT_FDCWD, newPath)
}

// RenameExchange is renameat2(RENAME_EXCHANGE). Where the filesystem has no rename flags the two are
// swapped by three plain renames through a free name beside b, which is not atomic: interrupted, b may be
// missing, and the error names where its previous content is. The callers already require External ASP to
// be off in TECHO5 while they run.
func RenameExchange(a, b string) error {
	e := renameat2(unix.AT_FDCWD, a, unix.AT_FDCWD, b, unix.RENAME_EXCHANGE)
	if !flagsUnsupported(e) {
		return e
	}
	parked := filepath.Join(filepath.Dir(b), "."+filepath.Base(b)+"-exchange-"+nonce())
	if e = RenameNoReplace(b, parked); e != nil {
		return e
	}
	if e = RenameNoReplace(a, b); e != nil {
		if er := RenameNoReplace(parked, b); er != nil {
			return fmt.Errorf("exchange: %w; %s is left at %s: %v", e, b, parked, er)
		}
		return e
	}
	if e = RenameNoReplace(parked, a); e != nil {
		return fmt.Errorf("exchange: %s was published, its previous content is left at %s: %w", b, parked, e)
	}
	return nil
}
