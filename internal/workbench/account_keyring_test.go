package workbench

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"path/filepath"
	"testing"
)

func TestScopedKeyringSecrets(t *testing.T) {
	a := newTestAccount(t)
	if a.record.Version != scopedAccountVersion {
		t.Fatal("new account uses legacy format")
	}
	mac := hmac.New(sha256.New, a.key)
	mac.Write([]byte(vaultDomain))
	vaultKey := mac.Sum(nil)
	defer clear(vaultKey)
	seen := [][]byte{a.key, vaultKey}
	for _, id := range []string{"default", "account/one", "account/two", "app/one"} {
		key, err := a.keyringKey(id)
		if err != nil {
			t.Fatal(err)
		}
		defer clear(key)
		again, err := a.keyringKey(id)
		if err != nil || !bytes.Equal(key, again) {
			t.Fatal("unstable keyring password")
		}
		clear(again)
		decoded := make([]byte, 32)
		defer clear(decoded)
		n, err := base64.RawStdEncoding.Decode(decoded, key)
		if err != nil || n != 32 {
			t.Fatal("invalid keyring password")
		}
		for _, prior := range seen {
			if bytes.Equal(decoded, prior) {
				t.Fatal("key reuse across security domains")
			}
		}
		seen = append(seen, decoded)
	}
	a.lock()
	if k, err := a.desktopKey(); err == nil || len(k) != 0 {
		t.Fatal("locked account provided a key")
	}
}

func TestScopedKeyringRejectsDowngrade(t *testing.T) {
	a := newTestAccount(t)
	cred, err := a.enrollDevice("biometric")
	if err != nil {
		t.Fatal(err)
	}
	a.lock()
	record := *a.record
	record.Version = 1
	if err := writePrivate(a.path, &record); err != nil {
		t.Fatal(err)
	}
	locked, err := loadLocalAccount(filepath.Dir(a.path))
	if err != nil {
		t.Fatal(err)
	}
	defer locked.lock()
	if locked.unlockDevice("biometric", cred) == nil {
		t.Fatal("downgraded device accepted")
	}
	if _, err := openAccountKey(&record, "initial-test-password"); err == nil {
		t.Fatal("downgraded password accepted")
	}
}

func TestLegacyKeyringRetainsAccess(t *testing.T) {
	profile := t.TempDir()
	root := bytes.Repeat([]byte{0x75}, 32)
	defer clear(root)
	record := accountRecord{Version: 1, Username: "legacy"}
	if err := sealAccountKey(&record, "old-test-password", root); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(record.wrapDomain("Cage local account v1"), []byte("Cage local account v1")) {
		t.Fatal("v1 wrapping domain changed")
	}
	if err := writePrivate(filepath.Join(profile, "account.json"), &record); err != nil {
		t.Fatal(err)
	}
	a, err := loadLocalAccount(profile)
	if err != nil {
		t.Fatal(err)
	}
	defer a.lock()
	if err = a.unlock("old-test-password"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"default", "account/one", "app/one"} {
		k, err := a.keyringKey(id)
		if err != nil || string(k) != base64.RawStdEncoding.EncodeToString(root) {
			t.Fatal("old keyring is no longer accessible")
		}
		clear(k)
	}
}
