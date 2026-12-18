#pragma once
#include <stdint.h>
#include <stdbool.h>
#include "Decision.h"

// Read-only checks. No elevation, no credentials or authorization references.
bool havenAdminSession(void);
bool havenWorkPair(const char *ownerName, uint32_t *owner);
bool havenAdminPair(const char *workName, uint32_t *work);
