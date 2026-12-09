#define _GNU_SOURCE
#include "fd_policy.h"

#include <dirent.h>
#include <errno.h>
#include <fcntl.h>
#include <limits.h>
#include <linux/close_range.h>
#include <linux/magic.h>
#include <stdlib.h>
#include <sys/statfs.h>
#include <sys/syscall.h>
#include <unistd.h>

int asp_mark_proc_fds(const char *path)
{
    int fd = open(path, O_RDONLY | O_DIRECTORY | O_CLOEXEC);
    if (fd < 0)
        return -1;
    struct statfs fs;
    int stat_result = fstatfs(fd, &fs);
    if (stat_result < 0 || (unsigned long)fs.f_type != PROC_SUPER_MAGIC) {
        int saved = stat_result < 0 ? errno : ENODEV;
        close(fd);
        errno = saved;
        return -1;
    }

    DIR *fds = fdopendir(fd);
    if (!fds) {
        int saved = errno;
        close(fd);
        errno = saved;
        return -1;
    }
    int error = 0;
    for (;;) {
        errno = 0;
        struct dirent *entry = readdir(fds);
        if (!entry) {
            error = errno;
            break;
        }
        if (entry->d_name[0] == '.')
            continue;
        char *end;
        long number = strtol(entry->d_name, &end, 10);
        if (*end || number < 0 || number > INT_MAX || errno) {
            error = EINVAL;
            break;
        }
        if (number >= 3 && fcntl((int)number, F_SETFD, FD_CLOEXEC) < 0) {
            error = errno;
            break;
        }
    }
    int closed = closedir(fds);
    if (error) {
        errno = error;
        return -1;
    }
    return closed;
}

int asp_mark_child_fds(void)
{
    if (syscall(SYS_close_range, 3u, UINT_MAX, CLOSE_RANGE_CLOEXEC) == 0)
        return 0;
    if (errno != ENOSYS && errno != EINVAL)
        return -1;
    return asp_mark_proc_fds("/.realproc/self/fd");
}
