#pragma once
#include <stdbool.h>
#include <stdint.h>
#include <string.h>

// Only unambiguous application identities. No lookup by process name or PID.
typedef struct {
    bool supplied;
    bool decoded;
    uint32_t uid;
    uint32_t real;
} HavenOrigin;

static inline bool havenUser(uint32_t uid) {
    return uid >= 501 && uid < 2147483647u && uid != 65534u;
}
// Enrollment must originate from the current foreground user. Recovery by
// a verified administrator is independent of the original pair and this check.
static inline bool havenConsoleMatch(uint32_t real, uint32_t effective, uint32_t console) {
    return havenUser(real) && real == effective && real == console;
}

// A registration check is necessary before saving, but cannot attest that
// the data provider is running. Do not use this gate to authorize recovery.
static inline bool havenRegistrationReady(bool unique, bool matchingBuild, bool enabled,
                                          bool awaiting, bool uninstalling) {
    return unique && matchingBuild && enabled && !awaiting && !uninstalling;
}

static inline bool havenMatch(uint32_t work, HavenOrigin o) {
    return o.decoded && o.uid == work && o.real == work;
}
static inline bool havenDeny(uint32_t work, uint32_t owner, HavenOrigin app, HavenOrigin process) {
    if (!havenUser(work) || !havenUser(owner) || owner == work) return false;
    if (!app.supplied && !process.supplied) return false;
    if (app.supplied && !havenMatch(work, app)) return false;
    if (process.supplied && !havenMatch(work, process)) return false;
    return true;
}

// A matching socket is only a candidate. The registered directory identities
// must still match, with the target still a standard user. Unknown is allowed.
static inline bool havenBound(bool candidate, bool workOK, bool ownerOK) {
    return candidate && workOK && ownerOK;
}

// A reused numeric UID, missing directory entry, or changed administrator
// membership must not turn another user into the enrolled target.
static inline bool havenSameRecord(const uint8_t *registered, const uint8_t *actual,
                                   int member, bool administrator) {
    const uint8_t zero[16] = {0};
    return registered && actual && member == (administrator ? 1 : 0) &&
           memcmp(registered,zero,16) != 0 && !memcmp(registered,actual,16);
}

#ifdef __APPLE__
#include <sys/types.h>
#include <uuid/uuid.h>
#include <membership.h>

// Host reads GeneratedUID from the local directory node. The provider never
// invokes tools or looks up names, and never caches a UID -> UUID mapping.
static inline bool havenCurrentIdentity(uint32_t uid, const char *expected, bool administrator) {
    uuid_t registered, actual, admins;
    int member = -1;
    if (!havenUser(uid) || !expected || uuid_parse(expected,registered) != 0 ||
        mbr_uid_to_uuid(uid,actual) != 0 ||
        mbr_gid_to_uuid(80,admins) != 0 ||
        mbr_check_membership(actual,admins,&member) != 0) return false;
    return havenSameRecord(registered,actual,member,administrator);
}
#endif
