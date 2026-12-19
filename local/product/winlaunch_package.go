package main

import "strings"

// packageVerification parses the verifier's two-line answer. Any extra,
// missing, reordered or malformed line is rejected: a valid signature line
// without an install path cannot be used to attribute a process.
func packageVerification(out string) (proof, install string, ok bool) {
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(out, "\r\n", "\n")), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "VERIFIED:") || !strings.HasPrefix(lines[1], "INSTALL:") {
		return "", "", false
	}
	proof = strings.TrimPrefix(lines[0], "VERIFIED:")
	install = strings.TrimPrefix(lines[1], "INSTALL:")
	if proof == "" || install == "" || strings.ContainsAny(proof+install, "\r\n\x00") {
		return "", "", false
	}
	return proof, install, true
}
