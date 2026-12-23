package asp

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// Filesystem operations are variables for fault-injection tests.
var renameat2 = unix.Renameat2
var renameat = unix.Renameat
var syncRenameDir = unix.Fsync

// ExchangeRecoveryPrefix identifies the parked previous tree of an interrupted
// legacy exchange. Never automatically delete these trees.
const ExchangeRecoveryPrefix = ".rename-exchange-"

// ErrRenameExchangeIncomplete indicates that publication or restoration may
// have changed the filesystem. The caller must preserve all remaining trees.
var ErrRenameExchangeIncomplete = errors.New("incomplete legacy exchange")

func flagsUnsupported(e error) bool {
	return errors.Is(e, unix.EINVAL) || errors.Is(e, unix.ENOSYS)
}

// A check followed by plain rename cannot implement NOREPLACE in a directory
// where an unrelated writer can claim the checked name. This restriction is
// ONLY for the legacy fallback; native flagged renames keep their existing
// policy. Pin the directory so the check and rename address the same inode.
func legacyRenameDir(path string) (int, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	var st unix.Stat_t
	if err = unix.Fstat(fd, &st); err == nil &&
		(st.Uid != uint32(os.Geteuid()) || st.Mode&0022 != 0) {
		err = fmt.Errorf("legacy rename requires an invoking-user-owned directory without group/other write permission: %s", path)
	}
	if err != nil {
		unix.Close(fd)
		return -1, err
	}
	return fd, nil
}

func legacyNoReplace(srcFD int, src string, dstFD int, dst string) error {
	var st unix.Stat_t
	err := unix.Fstatat(dstFD, dst, &st, unix.AT_SYMLINK_NOFOLLOW)
	if err == nil {
		return unix.EEXIST
	}
	if !errors.Is(err, unix.ENOENT) {
		return err
	}
	return renameat(srcFD, src, dstFD, dst)
}

// RenameNoReplace preserves the flagged path where supported. The fallback is
// serialized by the caller's lock and requires non-writable trusted parents.
func RenameNoReplace(oldPath, newPath string) error {
	err := renameat2(unix.AT_FDCWD, oldPath, unix.AT_FDCWD, newPath, unix.RENAME_NOREPLACE)
	if !flagsUnsupported(err) {
		return err
	}
	srcDir, dstDir := filepath.Dir(oldPath), filepath.Dir(newPath)
	src, err := legacyRenameDir(srcDir)
	if err != nil {
		return err
	}
	defer unix.Close(src)
	dst := src
	if srcDir != dstDir {
		dst, err = legacyRenameDir(dstDir)
		if err != nil {
			return err
		}
		defer unix.Close(dst)
	}
	return legacyNoReplace(src, filepath.Base(oldPath), dst, filepath.Base(newPath))
}

// RenameExchange uses atomic exchange wherever available. The old-kernel
// fallback is intentionally limited to sibling paths. Each successful rename
// is synced before the next; a failure to restore leaves the previous tree at
// a recognizable recovery name. Callers must hold their exclusive lock and
// (for runtimes) have disabled External ASP before invoking this operation.
func RenameExchange(a, b string) error {
	err := renameat2(unix.AT_FDCWD, a, unix.AT_FDCWD, b, unix.RENAME_EXCHANGE)
	if !flagsUnsupported(err) {
		return err
	}
	if filepath.Dir(a) != filepath.Dir(b) || filepath.Base(a) == filepath.Base(b) {
		return fmt.Errorf("legacy exchange requires distinct sibling paths: %w", err)
	}
	parent := filepath.Dir(b)
	fd, err := legacyRenameDir(parent)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	an, bn := filepath.Base(a), filepath.Base(b)
	// Check both paths before detaching anything. Do not follow symlinks.
	for _, name := range []string{an, bn} {
		var st unix.Stat_t
		if err = unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return err
		}
		if st.Mode&unix.S_IFMT != unix.S_IFDIR && st.Mode&unix.S_IFMT != unix.S_IFREG {
			return fmt.Errorf("legacy exchange refuses unexpected node type: %s", name)
		}
	}
	parked := ExchangeRecoveryPrefix + bn + "-" + nonce()
	incomplete := func(step string, cause error) error {
		return fmt.Errorf("%w: %s; preserve %s, %s and %s if present: %v",
			ErrRenameExchangeIncomplete, step, a, b, filepath.Join(parent, parked), cause)
	}
	if err = legacyNoReplace(fd, bn, fd, parked); err != nil {
		return err
	}
	if err = syncRenameDir(fd); err != nil {
		return incomplete("previous tree parked; directory sync failed", err)
	}
	if err = legacyNoReplace(fd, an, fd, bn); err != nil {
		if restore := legacyNoReplace(fd, parked, fd, bn); restore != nil {
			return incomplete("publication and restoration failed", errors.Join(err, restore))
		}
		if restore := syncRenameDir(fd); restore != nil {
			return incomplete("previous tree restored; directory sync failed", errors.Join(err, restore))
		}
		return err
	}
	if err = syncRenameDir(fd); err != nil {
		return incomplete("new tree published; directory sync failed", err)
	}
	if err = legacyNoReplace(fd, parked, fd, an); err != nil {
		return incomplete("new tree published; previous tree still parked", err)
	}
	if err = syncRenameDir(fd); err != nil {
		return incomplete("trees exchanged; directory sync failed", err)
	}
	return nil
}
