#define _GNU_SOURCE
#include "../launcher/fd_policy.h"

#include <assert.h>
#include <fcntl.h>
#include <stdlib.h>
#include <sys/resource.h>
#include <unistd.h>

int main(void)
{
    int original = open("/dev/null", O_RDONLY);
    assert(original >= 3);
    int inherited = fcntl(original, F_DUPFD, 64);
    assert(inherited >= 64);
    struct rlimit limit;
    assert(getrlimit(RLIMIT_NOFILE, &limit) == 0);
    limit.rlim_cur = 64;
    assert(setrlimit(RLIMIT_NOFILE, &limit) == 0);
    assert(asp_mark_proc_fds("/") == -1);
    assert(asp_mark_proc_fds("/proc/self/fd") == 0);
    assert(fcntl(original, F_GETFD) == FD_CLOEXEC);
    assert(fcntl(inherited, F_GETFD) == FD_CLOEXEC);
    assert(fcntl(STDOUT_FILENO, F_GETFD) == 0);
    return 0;
}
