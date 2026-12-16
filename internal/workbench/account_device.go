package workbench

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"time"
)

type accountDevice struct {
	ID        string `json:"id"`
	Nonce     []byte `json:"nonce"`
	SealedKey []byte `json:"sealed_key"`
}
type deviceCredential struct {
	ID     string `json:"id"`
	Secret string `json:"secret"`
}

func validDeviceKind(kind string) bool { return kind == "automatic" || kind == "biometric" }
func fmtAccountBinding(path string) string {
	sum := sha256.Sum256([]byte(path))
	return hex.EncodeToString(sum[:])
}
func deviceAEAD(secret []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(secret)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
func (a *localAccount) enrollDevice(kind, password string) (deviceCredential, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.migrationPending() {
		return deviceCredential{}, errLegacyKeyMigrationPending
	}
	if !validDeviceKind(kind) || len(a.key) != 32 || a.record == nil {
		return deviceCredential{}, errors.New("请先解锁 Cage，再设置快捷登录")
	}
	if time.Now().Before(a.nextAttempt) {
		return deviceCredential{}, errors.New("请稍后再试")
	}
	verifiedKey, err := openAccountKey(a.record, password)
	if err != nil {
		a.nextAttempt = time.Now().Add(time.Second)
		return deviceCredential{}, err
	}
	defer clear(verifiedKey)
	a.nextAttempt = time.Time{}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return deviceCredential{}, err
	}
	defer clear(secret)
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return deviceCredential{}, err
	}
	device := accountDevice{ID: hex.EncodeToString(id), Nonce: make([]byte, 12)}
	if _, err := rand.Read(device.Nonce); err != nil {
		return deviceCredential{}, err
	}
	aead, _ := deviceAEAD(secret)
	device.SealedKey = aead.Seal(nil, device.Nonce, verifiedKey, a.record.wrapDomain(kind+":"+device.ID))
	record := *a.record
	record.Devices = maps.Clone(record.Devices)
	if record.Devices == nil {
		record.Devices = map[string]accountDevice{}
	}
	record.Devices[kind] = device
	if err := writePrivate(a.path, record); err != nil {
		return deviceCredential{}, errors.New("快捷登录未能保存，请重试")
	}
	a.record = &record
	return deviceCredential{ID: device.ID, Secret: base64.RawStdEncoding.EncodeToString(secret)}, nil
}
func (a *localAccount) revokeDevice(kind string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.migrationPending() {
		return errLegacyKeyMigrationPending
	}
	if !validDeviceKind(kind) || len(a.key) != 32 {
		return errors.New("请先解锁 Cage")
	}
	record := *a.record
	record.Devices = maps.Clone(record.Devices)
	delete(record.Devices, kind)
	if err := writePrivate(a.path, record); err != nil {
		return errors.New("快捷登录未能关闭，请重试")
	}
	a.record = &record
	// Invalidate outstanding work without upgrading a desktop-only grant.
	desktopOnly := a.trustedSession
	a.setKey(bytes.Clone(a.key))
	a.trustedSession = desktopOnly
	return nil
}

// Called with a.mu held. The disk flag prevents reopening the app or restarting
// the controller from turning an explicit lock into automatic login.
func (a *localAccount) clearAuthenticationRequirement() error {
	if !a.record.RequireAuthentication {
		return nil
	}
	record := *a.record
	record.RequireAuthentication = false
	if err := writePrivate(a.path, record); err != nil {
		return errors.New("无法保存解锁状态，请重试")
	}
	a.record = &record
	return nil
}
func (a *localAccount) unlockDevice(kind string, credential deviceCredential) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.record == nil || !validDeviceKind(kind) {
		return errors.New("快捷登录不可用，请使用密码")
	}
	if kind == "automatic" && a.record.RequireAuthentication {
		return errors.New("Cage 已手动锁定，请使用指纹或密码")
	}
	device, ok := a.record.Devices[kind]
	if !ok || device.ID != credential.ID {
		return errors.New("快捷登录授权已失效，请使用密码")
	}
	secret, err := base64.RawStdEncoding.DecodeString(credential.Secret)
	if err != nil || len(secret) != 32 {
		return errors.New("快捷登录凭据无效")
	}
	defer clear(secret)
	aead, _ := deviceAEAD(secret)
	key, err := aead.Open(nil, device.Nonce, device.SealedKey, a.record.wrapDomain(kind+":"+device.ID))
	if err != nil {
		return errors.New("快捷登录凭据无效")
	}
	if err = a.clearAuthenticationRequirement(); err != nil {
		clear(key)
		return err
	}
	a.setKey(key)
	return nil
}
func (a *localAccount) lockAccess(logout bool) error {
	return a.lockAccessWithCleanup(logout, "")
}

func (a *localAccount) lockAccessWithCleanup(logout bool, trustedDevicesDir string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.record == nil {
		return nil
	}
	var staleTrusted []string
	if logout {
		if a.record.TrustedDevice != "" {
			staleTrusted = append(staleTrusted, a.record.TrustedDevice)
		}
		if a.record.TrustedUnlock != nil && a.record.TrustedUnlock.ID != "" {
			staleTrusted = append(staleTrusted, a.record.TrustedUnlock.ID)
		}
	}
	record := *a.record
	record.RequireAuthentication = true
	if logout {
		record.Devices = nil
		record.TrustedUnlock = nil
	}
	// Keep this process locked even if saving the lock or durable revocation
	// fails. Never delete the old secret file before its replacement record
	// is durable.
	a.record = &record
	a.lockHeld()
	if err := writePrivate(a.path, record); err != nil {
		a.lockSaveWarning = "当前账户已锁定，但未能保存锁定状态。重启 Cage 后可能需要再锁定一次"
		if logout {
			a.lockSaveWarning = "当前账户已锁定，但未能保存退出状态。重启后快捷登录可能仍有效，请检查存储后重新登录并退出"
		}
		return errors.New(a.lockSaveWarning)
	}
	a.lockSaveWarning = ""
	if logout && trustedDevicesDir != "" {
		for _, id := range staleTrusted {
			if validTrustedID(id) && id != "" {
				_ = os.Remove(filepath.Join(trustedDevicesDir, id+".json"))
			}
		}
	}
	return nil
}
