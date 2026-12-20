package main

import "testing"

func TestPackageVerificationParsing(t *testing.T) {
	if proof, install, ok := packageVerification("VERIFIED:Store\r\nINSTALL:C:\\Program Files\\WindowsApps\\Claude_1.0_x64__pzs8sxrjxfjjc\r\n"); !ok || proof != "Store" || install == "" {
		t.Fatalf("valid output rejected: %q %q %v", proof, install, ok)
	}
	for _, bad := range []string{
		"",
		"VERIFIED:Store",
		"INSTALL:C:\\Windows",
		"VERIFIED:Store\nINSTALL:C:\\Windows\nextra",
		"INSTALL:C:\\Windows\nVERIFIED:Store",
		"VERIFIED:\nINSTALL:C:\\Windows",
		"VERIFIED:Store\nINSTALL:",
		"VERIFIED:Store\nINSTALL:C:\\Windows\r\ninjected",
	} {
		if _, _, ok := packageVerification(bad); ok {
			t.Fatalf("malformed verifier output accepted: %q", bad)
		}
	}
}
