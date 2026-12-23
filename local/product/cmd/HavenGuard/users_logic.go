package main

// LG_INCLUDE_INDIRECT asks NetUserGetLocalGroups for indirect local-group
// memberships too. A direct-only answer can hide elevated membership.
const lgIncludeIndirect = 0x1

// userEnumComplete accepts only a fully returned level-20 enumeration.
// MAX_PREFERRED_LENGTH normally returns everything in one call; a short or
// paged answer is treated as unverifiable rather than as a smaller account set.
func userEnumComplete(returned, total, limit uint32) bool {
	return returned > 0 && returned == total && returned <= limit
}
