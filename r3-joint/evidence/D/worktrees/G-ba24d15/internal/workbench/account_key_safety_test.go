package workbench

import (
	"bytes"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestRevocationNeverExpandsDesktopOnlyGrant(t *testing.T) {
	a := newTestAccount(t)
	defer a.lock()
	credential, err := a.enrollDevice("biometric", "initial-test-password")
	if err != nil {
		t.Fatal(err)
	}
	a.trustedSession = true
	epoch, ok := a.accessFor(true, false)
	lease := a.vaultLease
	if !ok {
		t.Fatal("desktop unavailable")
	}
	if err := a.revokeDevice("biometric"); err != nil {
		t.Fatal(err)
	}
	if epoch.Err() == nil || lease == a.vaultLease {
		t.Fatal("stale device lease")
	}
	if _, ok := a.accessFor(false, false); ok {
		t.Fatal("revocation expanded access")
	}
	if _, ok := a.accessFor(true, false); !ok {
		t.Fatal("current desktop grant lost")
	}
	a.lock()
	if a.unlockDevice("biometric", credential) == nil {
		t.Fatal("revoked device unlocked")
	}
}

func TestIncompleteMigrationDoesNotMutateAccount(t *testing.T) {
	a := newTestAccount(t)
	defer a.lock()
	dir := filepath.Dir(a.path)
	before, err := os.ReadFile(a.path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, migrationJournalFile), []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = loadLocalAccount(dir); !errors.Is(err, errLegacyKeyMigrationPending) {
		t.Fatal("admitted partial record", err)
	}
	if err = a.changePassword("initial-test-password", "another-test-password"); !errors.Is(err, errLegacyKeyMigrationPending) {
		t.Fatal("password mutation", err)
	}
	if _, err = a.resetPassword("invalid", "another-test-password"); !errors.Is(err, errLegacyKeyMigrationPending) {
		t.Fatal("reset", err)
	}
	if _, err = a.enrollDevice("biometric", "initial-test-password"); !errors.Is(err, errLegacyKeyMigrationPending) {
		t.Fatal("enrollment", err)
	}
	if err = a.trustedLogin("enable", "initial-test-password", t.TempDir()); !errors.Is(err, errLegacyKeyMigrationPending) {
		t.Fatal("trust", err)
	}
	if key, err := a.desktopKey(); len(key) != 0 || !errors.Is(err, errLegacyKeyMigrationPending) {
		t.Fatal("partial key export", err)
	}
	if after, err := os.ReadFile(a.path); err != nil || !bytes.Equal(before, after) {
		t.Fatal("changed account file", err)
	}
}

func TestLegacyMigrationEndpointNotExposed(t *testing.T) {
	s := testServer(t)
	w := request(s, "POST", "/api/account/migrate-legacy-key", s.origin, "{}", true)
	if w.Code != http.StatusNotFound {
		t.Fatal(w.Code)
	}
	if _, err := os.Lstat(filepath.Join(s.profile, migrationJournalFile)); !os.IsNotExist(err) {
		t.Fatal("created a journal", err)
	}
}

func TestExistingV2WithoutSaltPreservesKeyringAndVault(t *testing.T) {
	dir := t.TempDir()
	master := bytes.Repeat([]byte{0x41}, 32)
	defer clear(master)
	record := &accountRecord{Version: 2, Username: "legacy-v2"}
	if err := sealAccountKey(record, "initial-test-password", master); err != nil {
		t.Fatal(err)
	}
	if err := writePrivate(filepath.Join(dir, "account.json"), record); err != nil {
		t.Fatal(err)
	}
	a, err := loadLocalAccount(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.lock()
	if err = a.unlock("initial-test-password"); err != nil {
		t.Fatal(err)
	}
	key, err := hkdf.Key(sha256.New, master, nil, "Claude Haven guest keyring v2\x00default", 32)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(key)
	actual, err := a.desktopKey()
	if err != nil || string(actual) != base64.RawStdEncoding.EncodeToString(key) {
		t.Fatal("existing keyring changed", err)
	}
	if err = a.withVault(t.Context(), true, func(db *vaultData) error { db.Blocked = []string{"https://example.invalid"}; return nil }); err != nil {
		t.Fatal(err)
	}
	if err = a.changePassword("initial-test-password", "another-test-password"); err != nil {
		t.Fatal(err)
	}
	a.lock()
	if err = a.unlock("another-test-password"); err != nil {
		t.Fatal(err)
	}
	if err = a.withVault(t.Context(), false, func(db *vaultData) error {
		if len(db.Blocked) != 1 || db.Blocked[0] != "https://example.invalid" {
			t.Fatal("existing vault changed")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
