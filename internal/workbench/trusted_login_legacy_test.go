package workbench

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// A legacy plaintext secret is the only key of a passwordless workspace.
// Resuming must not rebind it to the platform store (DPAPI on Windows) while
// no password or recovery key exists, and a failed upgrade must not block
// the session. The hooks stand in for DPAPI so this runs on every platform.
func TestLegacyTrustedSecretKeptUntilWorkspaceHasRecovery(t *testing.T) {
	realDecode, realUpgrade := decodeTrustedSecret, upgradeTrustedSecret
	t.Cleanup(func() { decodeTrustedSecret, upgradeTrustedSecret = realDecode, realUpgrade })
	decodeTrustedSecret = func(id string, data []byte) (string, bool, error) {
		secret, _, err := realDecode(id, data)
		return secret, true, err
	}
	upgrades := 0
	upgradeTrustedSecret = func(path, id, secret string) error {
		upgrades++
		return realUpgrade(path, id, secret)
	}

	profile, devices := t.TempDir(), t.TempDir()
	a, err := loadLocalAccount(profile)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.trustedLogin("create", "", devices); err != nil {
		t.Fatal(err)
	}
	original := bytes.Clone(a.key)
	a.lock()
	if a, err = loadLocalAccount(profile); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(devices, a.record.TrustedDevice+".json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.trustedLogin("resume", "", devices); err != nil || !bytes.Equal(original, a.key) {
		t.Fatal("legacy passwordless workspace did not open", err)
	}
	if upgrades != 0 {
		t.Fatal("passwordless workspace secret was rebound without a recovery key")
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
		t.Fatal("legacy secret file changed")
	}

	// With a password and recovery key the remember-me secret is no longer the
	// only way in, so the upgrade goes ahead.
	if _, err = a.protectTrustedLocal("first-password", devices); err != nil {
		t.Fatal(err)
	}
	a.lock()
	if err = a.unlock("first-password"); err != nil {
		t.Fatal(err)
	}
	if err = a.trustedLogin("enable", "first-password", devices); err != nil {
		t.Fatal(err)
	}
	a.lock()
	if err = a.trustedLogin("resume", "", devices); err != nil || !bytes.Equal(original, a.key) {
		t.Fatal("remember-me resume failed", err)
	}
	if upgrades != 1 {
		t.Fatalf("legacy remember-me secret upgrades = %d, want 1", upgrades)
	}

	// A failed upgrade is logged and leaves the session usable.
	upgradeTrustedSecret = func(string, string, string) error { return errors.New("protect unavailable") }
	a.lock()
	if err = a.trustedLogin("resume", "", devices); err != nil || !bytes.Equal(original, a.key) {
		t.Fatal("failed upgrade blocked resume", err)
	}
}
