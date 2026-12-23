#pragma once
#include "Decision.h"
#include <bsm/libbsm.h>
#include <string.h>

static inline HavenOrigin havenReadToken(const void *bytes, size_t count) {
    HavenOrigin o = {true, false, 0, 0};
    if (bytes == NULL || count != sizeof(audit_token_t)) return o;
    audit_token_t t;
    memcpy(&t, bytes, sizeof(t));
    o.uid = audit_token_to_euid(t);
    o.real = audit_token_to_ruid(t);
    o.decoded = true;
    return o;
}
