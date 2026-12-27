/*
 * nobinder.so's behaviour. Two builds of this file:
 *   host (make test, sanitizers): nobinder.c linked in, its open/openat/ioctl renamed to nb_*.
 *   ARM32 Bionic (tests/run_nobinder_qemu.sh): the shipped nobinder.so preloaded, nothing renamed.
 * Prints the failed line and exits 1; silent success.
 */
#ifdef ASP_BIONIC
#include "bionic_compat.h"
extern int open(const char *, int, ...);
extern int openat(int, const char *, int, ...);
extern int ioctl(int, int, ...);
extern int fcntl(int, int, ...);
extern int pthread_create(long *, const void *, void *(*)(void *), void *);
extern int pthread_join(long, void **);
extern int unlink(const char *);
extern _Noreturn void _exit(int);
typedef long pthread_t;
#define O_RDONLY 0
#define O_WRONLY 01
#define O_RDWR 02
#define O_CREAT 0100
#define O_EXCL 0200
#define F_DUPFD 0
#define AT_FDCWD (-100)
#define EBADF 9
#define EFAULT 14
#define EINVAL 22
#define ENOTTY 25
#define TMP "/tmp/nobinder-test"
#else
#define _GNU_SOURCE
#include <errno.h>
#include <fcntl.h>
#include <pthread.h>
#include <stdint.h>
#include <string.h>
#include <unistd.h>
int nb_open(const char *, int, ...);
int nb_openat(int, const char *, int, ...);
int nb_ioctl(int, int, ...);
#define open nb_open
#define openat nb_openat
#define ioctl nb_ioctl
#define TMP "build/nobinder-test"
#endif

#define VERSION ((int)0xc0046209u)
#define WRITE_READ ((int)0xc0186201u)
#define SET_MAX_THREADS ((int)0x40046205u)
#define SET_IDLE_TIMEOUT ((int)0x40086203u)
#define SET_CONTEXT_MGR ((int)0x40046207u)
#define THREAD_EXIT ((int)0x40046208u)
#define VERSION_64BIT_SIZE ((int)0xc0086209u)
#define FIONREAD_IOCTL 0x541b

static void fail(const char *line)
{
    (void)!write(2, "test_nobinder.c failed at line ", 31);
    (void)!write(2, line, strlen(line));
    (void)!write(2, "\n", 1);
    _exit(1);
}
#define STR2(x) #x
#define STR(x) STR2(x)
#define CHECK(c) do { if (!(c)) fail(STR(__LINE__)); } while (0)
#define FAILS(call, err) do { errno = 0; CHECK((call) == -1 && errno == (err)); } while (0)

/* A request the shim passes on for a closed descriptor: the kernel says EBADF. qemu-user answers ioctls it does not
 * know (binder's) with ENOTTY without asking the kernel, so under qemu only the failure is checked. */
#ifdef ASP_BIONIC
#define CLOSED(call) CHECK((call) == -1)
#else
#define CLOSED(call) FAILS(call, EBADF)
#endif

static void is_binder_fd(int fd)
{
    int32_t version = 0;
    uint32_t threads = 15;
    unsigned char bwr[24] = {0};
    CHECK(ioctl(fd, VERSION, &version) == 0 && version == 7);
    CHECK(ioctl(fd, SET_MAX_THREADS, &threads) == 0);
    CHECK(ioctl(fd, THREAD_EXIT, 0) == 0);
    FAILS(ioctl(fd, WRITE_READ, bwr), EINVAL);
}

static void unsupported(int fd)
{
    int32_t version = 123;
    uint64_t arg = 0;
    FAILS(ioctl(fd, SET_CONTEXT_MGR, &arg), EINVAL);
    FAILS(ioctl(fd, SET_IDLE_TIMEOUT, &arg), EINVAL);
    FAILS(ioctl(fd, VERSION_64BIT_SIZE, &arg), EINVAL);
    FAILS(ioctl(fd, (int)0x000062ffu, 0), EINVAL);
    FAILS(ioctl(fd, VERSION, 0), EFAULT);
    CHECK(version == 123);
    FAILS(ioctl(fd, FIONREAD_IOCTL, &version), ENOTTY); /* not binder's type: the kernel's answer */
}

/* A binder request on a descriptor that is not /dev/zero must reach the kernel, which refuses it. */
static void not_binder_fd(int fd)
{
    int32_t version = 123;
    errno = 0;
    CHECK(ioctl(fd, VERSION, &version) == -1 && errno != 0 && version == 123);
}

static void *opener(void *unused)
{
    (void)unused;
    for (int i = 0; i < 200; ++i) {
        int fd = open("/dev/binder", O_RDWR);
        CHECK(fd >= 0);
        is_binder_fd(fd);
        CHECK(close(fd) == 0);
    }
    return 0;
}

int main(void)
{
    /* every binder path, by open and openat */
    const char *paths[] = {"/dev/binder", "/dev/vndbinder", "/dev/hwbinder"};
    int fds[6];
    for (int i = 0; i < 3; ++i) {
        fds[2 * i] = open(paths[i], O_RDWR);
        fds[2 * i + 1] = openat(AT_FDCWD, paths[i], O_RDWR);
        CHECK(fds[2 * i] >= 0 && fds[2 * i + 1] >= 0);
    }
    /* several open at once: all of them answer, in any order, and after others are closed */
    for (int i = 0; i < 6; ++i)
        is_binder_fd(fds[i]);
    unsupported(fds[0]);
    CHECK(close(fds[5]) == 0 && close(fds[1]) == 0);
    is_binder_fd(fds[0]);
    is_binder_fd(fds[4]);

    /* duplicates answer, also after the original is closed */
    int d1 = dup(fds[0]), d2 = dup2(fds[0], 100), d3 = fcntl(fds[0], F_DUPFD, 200);
    CHECK(d1 >= 0 && d2 == 100 && d3 >= 200);
    CHECK(close(fds[0]) == 0);
    is_binder_fd(d1);
    is_binder_fd(d2);
    is_binder_fd(d3);

    /* closed descriptors, then their numbers reused for other files */
    FAILS(ioctl(d2, VERSION, 0), EFAULT);
    CHECK(close(d2) == 0);
    CLOSED(ioctl(d2, VERSION, 0));
    int null = open("/dev/null", O_RDWR);
    CHECK(null >= 0 && dup2(null, d2) == d2);
    not_binder_fd(d2);
    CHECK(close(d2) == 0 && close(null) == 0);
    unlink(TMP);
    int file = open(TMP, O_RDWR | O_CREAT | O_EXCL, 0600);
    CHECK(file >= 0 && dup2(file, d3) == d3);
    not_binder_fd(d3);
    /* ordinary files go through, with their mode and contents */
    CHECK(write(file, "ok", 2) == 2 && close(file) == 0 && close(d3) == 0);
    char back[2];
    file = openat(AT_FDCWD, TMP, O_RDONLY);
    CHECK(file >= 0 && read(file, back, 2) == 2 && !memcmp(back, "ok", 2) && close(file) == 0);
    CHECK(unlink(TMP) == 0);
    int pipefd[2];
#ifndef ASP_BIONIC
    int avail = 0;
    CHECK(pipe(pipefd) == 0 && write(pipefd[1], "abc", 3) == 3);
    CHECK(ioctl(pipefd[0], FIONREAD_IOCTL, &avail) == 0 && avail == 3);
    not_binder_fd(pipefd[0]);
#else
    (void)pipefd;
#endif
    CLOSED(ioctl(-1, VERSION, 0));

    /* opens, requests and closes from several threads */
    pthread_t threads[4];
    for (int i = 0; i < 4; ++i)
        CHECK(pthread_create(&threads[i], 0, opener, 0) == 0);
    for (int i = 0; i < 4; ++i)
        CHECK(pthread_join(threads[i], 0) == 0);
    return 0;
}
