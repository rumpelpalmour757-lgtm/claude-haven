#include "Identity.h"
#include "Decision.h"
#include <sys/stat.h>
#include <sys/mount.h>
#include <errno.h>
#include <fcntl.h>
#include <limits.h>
#include <membership.h>
#include <pwd.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

static bool standardAccount(uid_t uid) {
    uuid_t who, admins;
    int member = 1, n;
    if (getgid() == 80 || getegid() == 80 || (n = getgroups(0, NULL)) < 0 || n > 2048) return false;
    gid_t groups[2048];
    if (getgroups(n, groups) != n) return false;
    for (int i = 0; i < n; ++i) if (groups[i] == 80) return false;
    return mbr_uid_to_uuid(uid, who) == 0 && mbr_gid_to_uuid(80, admins) == 0 &&
           mbr_check_membership(who, admins, &member) == 0 && member == 0;
}

static bool isOwnDir(const char *path, uid_t uid, bool privateFolder) {
    struct stat st;
    char resolved[PATH_MAX];
    return !lstat(path, &st) && S_ISDIR(st.st_mode) && st.st_uid == uid &&
           (!privateFolder || (st.st_mode & 07777) == 0700) &&
           realpath(path, resolved) && !strcmp(path, resolved);
}
static bool join(char *out, const char *base, const char *leaf) {
    int n = snprintf(out, PATH_MAX, "%s/%s",base,leaf);
    return n > 0 && n < PATH_MAX;
}
static bool conventional(const struct passwd *entry) {
    char path[PATH_MAX];
    return entry && entry->pw_name && entry->pw_dir && !strchr(entry->pw_name,'/') &&
           join(path, "/Users", entry->pw_name) && !strcmp(path,entry->pw_dir) &&
           isOwnDir(path, entry->pw_uid, false);
}
static bool hasRole(uid_t uid, int admin) {
    uuid_t who, admins;
    int member = -1;
    return havenUser(uid) && mbr_uid_to_uuid(uid,who) == 0 &&
           mbr_gid_to_uuid(80,admins) == 0 &&
           mbr_check_membership(who,admins,&member) == 0 && member == admin;
}

// Recovery deliberately does not depend on the original user, UUID or files.
bool havenAdminSession(void) {
    return getuid() == geteuid() && hasRole(getuid(),1);
}

// Query file security on the open descriptor. A missing ACL property is
// acceptable only after successful metadata and property queries. Reject
// even a harmless explicit ACL. Never change ownership or permissions here.
static bool privateObject(int fd, uid_t uid, mode_t type, mode_t mode) {
    struct stat before, after;
    struct statfs volume;
    if (fstat(fd,&before) || before.st_uid != uid || before.st_nlink == 0 ||
        (before.st_mode & S_IFMT) != type || (before.st_mode & 07777) != mode ||
        fstatfs(fd,&volume) || !(volume.f_flags & MNT_LOCAL)) return false;
    filesec_t sec = filesec_init();
    if (!sec) return false;
    int present = 1;
    bool absent = fstatx_np(fd,&after,sec) == 0 &&
                  filesec_query_property(sec,FILESEC_ACL,&present) == 0 && present == 0;
    filesec_free(sec);
    return absent && before.st_dev == after.st_dev && before.st_ino == after.st_ino &&
           after.st_mode == before.st_mode && after.st_uid == uid && after.st_nlink == before.st_nlink;
}

static bool localPair(const char *name, uint32_t *otherId, bool administrator) {
    if (!name || !*name || !otherId || strchr(name, '/') || strchr(name, '#') ||
        !strcmp(name,".") || !strcmp(name,"..") || strlen(name) > 220) return false;
    uid_t uid = getuid();
    if (uid != geteuid() || !havenUser(uid) ||
        !(administrator ? havenAdminSession() : standardAccount(uid))) return false;
    struct passwd me, other, *found = NULL;
    char b1[16384], b2[16384], path[PATH_MAX];
    struct stat st;
    if (getpwuid_r(uid,&me,b1,sizeof b1,&found) || !found || !conventional(&me)) return false;
    // Only examine this user's files. The other home can be private.
    if (!join(path,me.pw_dir,administrator ? "HavenLocal-Work" : "HavenLocal-Private") ||
        lstat(path,&st)==0 || errno!=ENOENT) return false;
    if (!join(path,me.pw_dir,administrator ? "HavenLocal-Private" : "HavenLocal-Work") ||
        !isOwnDir(path,uid,true)) return false;
    int own = open(path,O_RDONLY|O_DIRECTORY|O_NOFOLLOW|O_CLOEXEC);
    if (own < 0) return false;
    bool ok = privateObject(own,uid,S_IFDIR,0700);
    close(own);
    if (!ok) return false;
    if (getpwnam_r(name,&other,b2,sizeof b2,&found) || !found || !other.pw_name ||
        strcmp(name,other.pw_name) || !other.pw_dir || uid==other.pw_uid ||
        !hasRole(other.pw_uid,administrator ? 0 : 1) ||
        !join(path,"/Users",name) || strcmp(path,other.pw_dir)) return false;
    *otherId = other.pw_uid;
    return true;
}

bool havenWorkPair(const char *ownerName, uint32_t *owner) {
    return localPair(ownerName,owner,false);
}

bool havenAdminPair(const char *workName, uint32_t *work) {
    if (!localPair(workName,work,true)) return false;
    struct passwd me, *found = NULL;
    char buf[16384], path[PATH_MAX];
    struct stat st;
    uid_t uid = getuid();
    if (getpwuid_r(uid,&me,buf,sizeof buf,&found) || !found || !conventional(&me) ||
        !join(path,me.pw_dir,"HavenLocal-Private")) return false;
    int dir = open(path,O_RDONLY|O_DIRECTORY|O_NOFOLLOW|O_CLOEXEC);
    if (dir < 0) return false;
    if (!privateObject(dir,uid,S_IFDIR,0700)) {
        close(dir); return false;
    }
    int fd = openat(dir,"Haven-Sample.txt",O_RDONLY|O_NOFOLLOW|O_NONBLOCK|O_CLOEXEC);
    close(dir);
    if (fd<0) return false;
    static const char sample[] = "Haven Local v0.1 / sample only / no personal data\n";
    char data[sizeof sample];
    bool ok = privateObject(fd,uid,S_IFREG,0600) && !fstat(fd,&st) &&
              st.st_nlink==1 && st.st_size==(off_t)(sizeof sample-1) &&
              read(fd,data,sizeof data)==(ssize_t)(sizeof sample-1) &&
              !memcmp(data,sample,sizeof sample-1);
    close(fd);
    return ok;
}
