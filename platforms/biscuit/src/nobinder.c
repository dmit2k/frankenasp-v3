/*
 * nobinder.so: preloaded into the Biscuit child (LD_PRELOAD=/factory/nobinder.so, set by the launcher).
 *
 * Biscuit's libasp.so pulls in libshm.so (through liblipc / libace_osal), whose constructor calls
 * ProcessState::self(). Bionic's libbinder terminates the process when the binder driver cannot be opened, and the
 * launcher's private /dev has no binder node (TECHO5 Dot's kernel has /dev/binder, but nothing serves it). This
 * object hands such a library /dev/zero in place of the driver, so the library loads and the audio code runs
 * without any IPC.
 *
 * Descriptors are not tracked. A binder request is answered here when the kernel says the descriptor it was made on
 * is /dev/zero (character device 1:5), which has no ioctls of its own. So any number of opens, duplicates and
 * threads work, close() and dup() need no hooks, and a descriptor number reused for something else is never
 * mistaken for binder.
 *
 * On such a descriptor: BINDER_VERSION answers protocol 7 (the 32-bit ABI of Fire OS 5.x/6.x), SET_MAX_THREADS and
 * THREAD_EXIT succeed, and everything else of binder's type fails with EINVAL, as the driver answers a request it
 * does not know. That includes BINDER_WRITE_READ: there are no transactions. Other paths, descriptors and ioctls
 * go to the kernel unchanged.
 *
 * Raw system calls rather than RTLD_NEXT, so nothing depends on the linker's lookup order.
 */
#ifdef ASP_BIONIC
#include "bionic_compat.h"
extern long syscall(long number, ...);
#define SYS_openat 322
#define SYS_ioctl 54
#define SYS_fstat64 197
#define O_CREAT 0100
#define O_TMPFILE_BITS 020040000
#define O_RDWR 02
#define O_CLOEXEC 02000000
#define O_LARGEFILE_BITS 0400000
#define AT_FDCWD (-100)
#define EFAULT 14
#define EINVAL 22
#else /* host tests: the same code with the PC's numbers, its functions renamed on the command line */
#define _GNU_SOURCE
#include <errno.h>
#include <fcntl.h>
#include <stdint.h>
#include <string.h>
#include <sys/stat.h>
#include <sys/syscall.h>
#include <unistd.h>
#define O_TMPFILE_BITS O_TMPFILE
#define O_LARGEFILE_BITS 0
#endif

#define BINDER_IOC_TYPE 'b'
#define BINDER_VERSION_32 0xc0046209u
#define BINDER_SET_MAX_THREADS_32 0x40046205u
#define BINDER_THREAD_EXIT_32 0x40046208u
#define BINDER_PROTOCOL_32 7
#define MODE_TYPE_MASK 0170000u
#define MODE_CHARACTER 0020000u
#define DEV_ZERO 0x105u /* major 1, minor 5 */

static int is_binder(const char *path)
{
    return path && (!strcmp(path, "/dev/binder") || !strcmp(path, "/dev/vndbinder") ||
                    !strcmp(path, "/dev/hwbinder"));
}

static int is_dev_zero(int fd)
{
#ifdef ASP_BIONIC
    /* struct stat64 of the ARM EABI: st_mode at byte 16, st_rdev (64 bits) at byte 32, 104 bytes in all. */
    unsigned char st[104];
    uint32_t mode;
    uint64_t rdev;
    if (syscall(SYS_fstat64, fd, st) != 0)
        return 0;
    memcpy(&mode, st + 16, sizeof mode);
    memcpy(&rdev, st + 32, sizeof rdev);
#else
    struct stat st;
    if (fstat(fd, &st) != 0)
        return 0;
    uint32_t mode = st.st_mode;
    uint64_t rdev = st.st_rdev;
#endif
    return (mode & MODE_TYPE_MASK) == MODE_CHARACTER && rdev == DEV_ZERO;
}

static int open_at(int dirfd, const char *path, int flags, int mode)
{
    if (is_binder(path))
        return (int)syscall(SYS_openat, AT_FDCWD, "/dev/zero", O_RDWR | O_CLOEXEC | O_LARGEFILE_BITS, 0);
    return (int)syscall(SYS_openat, dirfd, path, flags | O_LARGEFILE_BITS, mode);
}

/* open() and openat() take a mode only with these flags. */
#define TAKE_MODE(flags, mode)                                                        \
    do {                                                                              \
        if (((flags) & O_CREAT) || ((flags) & O_TMPFILE_BITS) == O_TMPFILE_BITS) {    \
            __builtin_va_list a;                                                      \
            __builtin_va_start(a, flags);                                             \
            (mode) = __builtin_va_arg(a, int);                                        \
            __builtin_va_end(a);                                                      \
        }                                                                             \
    } while (0)

int open(const char *path, int flags, ...)
{
    int mode = 0;
    TAKE_MODE(flags, mode);
    return open_at(AT_FDCWD, path, flags, mode);
}

int openat(int dirfd, const char *path, int flags, ...)
{
    int mode = 0;
    TAKE_MODE(flags, mode);
    return open_at(dirfd, path, flags, mode);
}

int ioctl(int fd, int request, ...)
{
    __builtin_va_list a;
    __builtin_va_start(a, request);
    void *arg = __builtin_va_arg(a, void *);
    __builtin_va_end(a);
    if (((unsigned)request >> 8 & 0xffu) != BINDER_IOC_TYPE || !is_dev_zero(fd))
        return (int)syscall(SYS_ioctl, fd, request, arg);
    switch ((unsigned)request) {
    case BINDER_VERSION_32:
        if (!arg) {
            errno = EFAULT;
            return -1;
        }
        *(int32_t *)arg = BINDER_PROTOCOL_32;
        return 0;
    case BINDER_SET_MAX_THREADS_32:
    case BINDER_THREAD_EXIT_32:
        return 0;
    default:
        errno = EINVAL;
        return -1;
    }
}
