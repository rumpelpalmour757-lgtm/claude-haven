//go:build windows

package workbench

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestTrustedLoginUsesWindowsDPAPIAndCleansStaleFiles(t *testing.T) {
	profile, devices := t.TempDir(), t.TempDir()
	a, err := loadLocalAccount(profile)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.create("DPAPI Test", "dpapi-test-password", ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.lock)
	originalKey := bytes.Clone(a.key)

	if err := a.trustedLogin("enable", "dpapi-test-password", devices); err != nil {
		t.Fatalf("enable trusted login: %v", err)
	}
	trustID := a.record.TrustedUnlock.ID
	trustFile := filepath.Join(devices, trustID+".json")
	raw, err := os.ReadFile(trustFile)
	if err != nil {
		t.Fatalf("read trusted file: %v", err)
	}
	// On Windows, trusted-local file MUST be a DPAPI v2 envelope, never a plaintext 64-hex JSON string.
	var plain string
	if json.Unmarshal(raw, &plain) == nil && len(plain) == 64 {
		t.Fatal("trusted-local secret stored in plaintext on Windows")
	}
	var env struct {
		V     int    `json:"v"`
		DPAPI string `json:"dpapi"`
	}
	if err := json.Unmarshal(raw, &env); err != nil || env.V != 2 || env.DPAPI == "" {
		t.Fatal("expected DPAPI v2 envelope")
	}

	// Resume unlocks using DPAPI and restores exact workspace key.
	a.lock()
	if err := a.trustedLogin("resume", "", devices); err != nil || !bytes.Equal(a.key, originalKey) {
		t.Fatalf("DPAPI resume failed: %v", err)
	}

	// Tampering with the DPAPI blob must fail to resume.
	if _, _, err := unprotectTrustedSecret("unrelated-device", raw); err == nil {
		t.Fatal("protected credential worked under a different device id")
	}
	altered := byte('A')
	if env.DPAPI[0] == 'A' {
		altered = 'B'
	}
	tampered := bytes.Replace(raw, []byte(env.DPAPI), []byte(string(altered)+env.DPAPI[1:]), 1)
	if err := os.WriteFile(trustFile, tampered, 0600); err != nil {
		t.Fatal(err)
	}
	a.lock()
	if err := a.trustedLogin("resume", "", devices); err == nil {
		t.Fatal("tampered DPAPI blob unexpectedly unlocked account")
	}

	// Restore valid file, unlock, and disable: file must be removed cleanly.
	if err := os.WriteFile(trustFile, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.unlock("dpapi-test-password"); err != nil {
		t.Fatal(err)
	}
	if err := a.trustedLogin("disable", "", devices); err != nil {
		t.Fatalf("disable trusted login: %v", err)
	}
	if _, err := os.Stat(trustFile); !os.IsNotExist(err) {
		t.Fatalf("disable did not remove trusted-local credential file: %v", err)
	}

	// Legacy plaintext trusted-local file is transparently upgraded to DPAPI on resume.
	if err := a.trustedLogin("enable", "dpapi-test-password", devices); err != nil {
		t.Fatal(err)
	}
	trustID2 := a.record.TrustedUnlock.ID
	trustFile2 := filepath.Join(devices, trustID2+".json")
	raw2, err := os.ReadFile(trustFile2)
	if err != nil {
		t.Fatal(err)
	}
	secret, wasLegacy, err := unprotectTrustedSecret(trustID2, raw2)
	if err != nil || wasLegacy || len(secret) != 64 {
		t.Fatalf("unprotectTrustedSecret: err=%v legacy=%v len=%d", err, wasLegacy, len(secret))
	}
	// Overwrite with legacy plaintext format, then resume -> should upgrade back to DPAPI!
	if err := writePrivate(trustFile2, secret); err != nil {
		t.Fatal(err)
	}
	a.lock()
	if err := a.trustedLogin("resume", "", devices); err != nil || !bytes.Equal(a.key, originalKey) {
		t.Fatalf("legacy plaintext resume failed: %v", err)
	}
	upgradedRaw, err := os.ReadFile(trustFile2)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(upgradedRaw, []byte(secret)) {
		t.Fatal("legacy plaintext file was not upgraded to DPAPI on resume")
	}
}
