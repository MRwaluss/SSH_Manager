/*
 * Test-only LD_PRELOAD shim for running sshd as an unprivileged user.
 * A non-root sshd cannot chown the session PTY to the "tty" group and
 * aborts the session; this shim ignores that failure for /dev/pts/*.
 * It is used exclusively by the integration test harness, never by
 * ssh-manager itself.
 */
#define _GNU_SOURCE
#include <dlfcn.h>
#include <string.h>
#include <sys/types.h>
#include <unistd.h>

typedef int (*chown_fn)(const char *, uid_t, gid_t);

int chown(const char *path, uid_t uid, gid_t gid) {
	chown_fn real = (chown_fn)dlsym(RTLD_NEXT, "chown");
	int r = real(path, uid, gid);
	if (r != 0 && path && strncmp(path, "/dev/pts/", 9) == 0)
		return 0;
	return r;
}
