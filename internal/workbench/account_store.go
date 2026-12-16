package workbench

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	_ "image/jpeg"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/Lee-xeo/Claude-Cage/internal/host"
	"golang.org/x/crypto/argon2"
)

// Version 1 used the local data key as the guest keyring password. A new
// workspace starts with separate, stable per-keyring keys. Legacy accounts
// must retain their format until the keyrings can be migrated and verified.
const scopedAccountVersion = 2

// Bind the key format and environment salt to every encrypted copy of the root
// key. Rewriting the JSON version or salt must never allow downgrade or raw
// root key export.
func (r *accountRecord) wrapDomain(purpose string) []byte {
	if r.Version == 1 {
		return []byte(purpose)
	}
	if len(r.KeySalt) == 32 {
		return []byte("Claude Haven account v2\x00" + hex.EncodeToString(r.KeySalt) + "\x00" + purpose)
	}
	return []byte("Claude Haven account v2\x00" + purpose)
}

type accountRecord struct {
	Recovery *accountRecovery `json:"recovery,omitempty"`
	// MacLogin is the sealed login of the removed macOS guest. It is carried
	// through every rewrite unread, so an existing record loses nothing.
	MacLogin              json.RawMessage          `json:"mac_login,omitempty"`
	TrustedDevice         string                   `json:"trusted_device,omitempty"`
	TrustedUnlock         *accountDevice           `json:"trusted_unlock,omitempty"`
	Version               int                      `json:"version"`
	KeyGeneration         int                      `json:"key_generation,omitempty"`
	KeySalt               []byte                   `json:"key_salt,omitempty"`
	Username              string                   `json:"username"`
	Avatar                string                   `json:"avatar,omitempty"`
	Salt                  []byte                   `json:"salt"`
	Nonce                 []byte                   `json:"nonce"`
	SealedKey             []byte                   `json:"sealed_key"`
	Devices               map[string]accountDevice `json:"devices,omitempty"`
	RequireAuthentication bool                     `json:"require_authentication,omitempty"`
}

type localAccount struct {
	mu             sync.Mutex
	path           string
	record         *accountRecord
	trustedSession bool
	key            []byte
	vaultLease     string
	epoch          context.Context
	cancel         context.CancelFunc
	nextAttempt    time.Time
	// lockUnsaved or logoutUnsaved when a lock or logout took effect in this
	// process but its saved state could not be written. Reported by every
	// status read until the account is opened again or a later lock is saved.
	lockSaveState string
}

// Codes of accountView.LockSaveState. Every status of an existing account
// carries one, so the UI can tell this controller, whose status decides
// whether a lock save warning still holds, from an older one, and show its
// own translated notice for the code.
const (
	lockSaved     = "ok"
	lockUnsaved   = "lock_unsaved"
	logoutUnsaved = "logout_unsaved"
)

var lockSaveWarnings = map[string]string{
	lockUnsaved:   "当前账户已锁定，但未能保存锁定状态。重启 Cage 后可能需要再锁定一次",
	logoutUnsaved: "当前账户已锁定，但未能保存退出状态。重启后快捷登录可能仍有效，请检查存储后重新登录并退出",
}

type accountView struct {
	RecoveryReady              bool              `json:"recovery_ready"`
	TrustedLocal               bool              `json:"trusted_local,omitempty"`
	TrustedLogin               bool              `json:"trusted_login,omitempty"`
	Exists                     bool              `json:"exists"`
	Unlocked                   bool              `json:"unlocked"`
	Username                   string            `json:"username"`
	Avatar                     string            `json:"avatar,omitempty"`
	BackgroundRunning          bool              `json:"background_running"`
	DeviceBinding              string            `json:"device_binding"`
	Devices                    map[string]string `json:"devices,omitempty"`
	RequireAuthentication      bool              `json:"require_authentication"`
	LegacyKeyMigrationRequired bool              `json:"legacy_key_migration_required,omitempty"`
	LegacyKeyMigrationPending  bool              `json:"legacy_key_migration_pending,omitempty"`
	LegacyKeyWarning           string            `json:"legacy_key_warning,omitempty"`
	LockSaveWarning            string            `json:"lock_save_warning,omitempty"`
	LockSaveState              string            `json:"lock_save_state,omitempty"`
}

func loadLocalAccount(profile string) (*localAccount, error) {
	a := &localAccount{path: filepath.Join(profile, "account.json")}
	if a.migrationPending() {
		return nil, errLegacyKeyMigrationPending
	}
	b, err := os.ReadFile(a.path)
	if os.IsNotExist(err) {
		return a, nil
	}
	if err != nil {
		return nil, errors.New("无法读取本地账户，请检查配置目录")
	}
	if err = host.CheckPrivateFile(a.path); err != nil {
		return nil, errors.New("本地账户文件权限不安全，请恢复私有文件权限")
	}
	var record accountRecord
	if len(b) > 256<<10 || json.Unmarshal(b, &record) != nil || (record.Version != 1 && record.Version != scopedAccountVersion) || (len(record.KeySalt) != 0 && len(record.KeySalt) != 32) || (record.Version == 1 && len(record.KeySalt) != 0) || !validTrustedID(record.TrustedDevice) || len(record.Salt) != 16 || len(record.Nonce) != 12 || len(record.SealedKey) != 48 || validAccountName(record.Username) != nil {
		return nil, errors.New("本地账户文件损坏，请从备份恢复；已有数据未修改")
	}
	if device := record.TrustedUnlock; device != nil && (len(device.ID) != 64 || !validTrustedID(device.ID) || len(device.Nonce) != 12 || len(device.SealedKey) != 48 || record.TrustedDevice != "") {
		return nil, errors.New("本机信任记录损坏，请从备份恢复")
	}
	a.record = &record
	if record.Recovery != nil && (len(record.Recovery.Nonce) != 12 || len(record.Recovery.SealedKey) != 48) {
		return nil, errors.New("账户恢复记录损坏，请从备份恢复；已有数据未修改")
	}
	for kind, device := range record.Devices {
		if !validDeviceKind(kind) || len(device.ID) != 32 || len(device.Nonce) != 12 || len(device.SealedKey) != 48 {
			return nil, errors.New("本地账户快捷登录记录损坏，请从备份恢复")
		}
	}
	return a, nil
}

func validAccountName(name string) error {
	if strings.TrimSpace(name) == "" || utf8.RuneCountInString(name) > 40 || strings.ContainsAny(name, "\x00\r\n") {
		return errors.New("用户名需要 1–40 个字符，不能包含换行")
	}
	return nil
}

func validAccountPassword(password string) error {
	if utf8.RuneCountInString(password) < 8 || len(password) > 1024 || strings.ContainsRune(password, 0) {
		return errors.New("密码至少 8 个字符，最多 1024 字节")
	}
	return nil
}

var accountCleanupPending atomic.Bool

func accountWrappingKey(password string, salt []byte) []byte {
	key := argon2.IDKey([]byte(password), salt, 3, 64*1024, 2, 32)
	// Give the Argon2 workers time to exit before reclaiming their 64 MiB
	// workspace. A password change can derive several keys in one request.
	if accountCleanupPending.CompareAndSwap(false, true) {
		time.AfterFunc(time.Second, func() {
			accountCleanupPending.Store(false)
			debug.FreeOSMemory()
		})
	}
	return key
}

func sealAccountKey(record *accountRecord, password string, key []byte) error {
	record.Salt = make([]byte, 16)
	if _, err := rand.Read(record.Salt); err != nil {
		return err
	}
	derived := accountWrappingKey(password, record.Salt)
	defer clear(derived)
	block, err := aes.NewCipher(derived)
	if err != nil {
		return err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	record.Nonce = make([]byte, aead.NonceSize())
	if _, err = rand.Read(record.Nonce); err != nil {
		return err
	}
	record.SealedKey = aead.Seal(nil, record.Nonce, key, record.wrapDomain("Cage local account v1"))
	return nil
}

func openAccountKey(record *accountRecord, password string) ([]byte, error) {
	if len(password) > 1024 {
		return nil, errors.New("密码不正确")
	}
	derived := accountWrappingKey(password, record.Salt)
	defer clear(derived)
	block, _ := aes.NewCipher(derived)
	aead, _ := cipher.NewGCM(block)
	key, err := aead.Open(nil, record.Nonce, record.SealedKey, record.wrapDomain("Cage local account v1"))
	if err != nil {
		return nil, errors.New("密码不正确")
	}
	return key, nil
}

func (a *localAccount) view() accountView { return a.viewFor(true) }

func (a *localAccount) viewFor(desktop bool) accountView {
	if a == nil {
		return accountView{}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	v := accountView{Exists: a.record != nil, Unlocked: len(a.key) == 32 && (!a.trustedSession || desktop)}
	v.DeviceBinding = fmtAccountBinding(a.path)
	if a.record != nil {
		v.RecoveryReady = a.record.Recovery != nil
		v.TrustedLocal = a.record.TrustedDevice != ""
		v.TrustedLogin = a.record.TrustedUnlock != nil
		v.RequireAuthentication = a.record.RequireAuthentication
		v.LockSaveState = lockSaved
		if !v.Unlocked && a.lockSaveState != "" {
			v.LockSaveState = a.lockSaveState
			v.LockSaveWarning = lockSaveWarnings[a.lockSaveState]
		}
		v.Devices = make(map[string]string)
		for kind, device := range a.record.Devices {
			v.Devices[kind] = device.ID
		}
		// Never expose username, avatar, or migration details while locked.
		if v.Unlocked {
			v.Username = a.record.Username
			v.Avatar = a.record.Avatar
			if a.migrationPending() {
				v.LegacyKeyMigrationPending = true
				v.LegacyKeyMigrationRequired = true
				v.LegacyKeyWarning = pendingMigrationText
			} else if a.record.Version == 1 {
				v.LegacyKeyMigrationRequired = true
				v.LegacyKeyWarning = legacyKeyWarningText
			}
		}
	}
	return v
}

type accountAccessState int

const (
	accountAccessGranted accountAccessState = iota
	accountAccessLocked
	accountAccessDesktopOnly
)

func (a *localAccount) access() (context.Context, bool) { return a.accessFor(true, false) }

func (a *localAccount) accessFor(desktop, pairedPhone bool) (context.Context, bool) {
	epoch, state := a.accessStateFor(desktop, pairedPhone)
	return epoch, state == accountAccessGranted
}

func (a *localAccount) accessStateFor(desktop, pairedPhone bool) (context.Context, accountAccessState) {
	if a == nil {
		return nil, accountAccessLocked
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.key) != 32 {
		return a.epoch, accountAccessLocked
	}
	// Remember me also unlocks the enrolled phone's mobile routes. Legacy
	// passwordless workspaces keep their local desktop-only access.
	rememberedPhone := pairedPhone && a.record != nil && a.record.TrustedUnlock != nil
	if !a.trustedSession || desktop || rememberedPhone {
		return a.epoch, accountAccessGranted
	}
	if pairedPhone && a.trustedSession && a.record != nil && (a.record.TrustedDevice != "" || a.record.TrustedUnlock == nil) {
		return a.epoch, accountAccessDesktopOnly
	}
	return a.epoch, accountAccessLocked
}

func (a *localAccount) exists() bool {
	if a == nil {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.record != nil
}

// markMissingAccount lets a client tell a first run from a locked account:
// both answer 423, but only an existing account can be unlocked.
func (a *localAccount) markMissingAccount(w http.ResponseWriter) {
	if !a.exists() {
		w.Header().Set("X-Cage-Recovery", accountMissingRecovery)
	}
}

func (a *localAccount) desktopOnlyMobileMessage() string {
	if a == nil {
		return "Cage 已锁定，请先登录"
	}
	a.mu.Lock()
	trustedLocal := a.record != nil && a.record.TrustedDevice != ""
	a.mu.Unlock()
	if trustedLocal {
		return "当前电脑处于免密码本机工作区，暂不支持手机访问。请在电脑的「设置 → 账户」设置账户密码（并可开启「记住登录」），然后点击重新读取。"
	}
	return "当前电脑未开启「记住登录」，暂不支持手机访问。请在电脑的「设置 → 账户」开启「记住登录」或用密码重新登录，然后点击重新读取。"
}

func (a *localAccount) setKey(key []byte) {
	if a.cancel != nil {
		a.cancel()
	}
	clear(a.key)
	a.key = key
	a.lockSaveState = ""
	a.trustedSession = false
	a.vaultLease = randomToken()
	a.epoch, a.cancel = context.WithCancel(context.Background())
}

func (a *localAccount) lock() {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.lockHeld()
}

// Caller holds a.mu.
func (a *localAccount) lockHeld() {
	if a.cancel != nil {
		a.cancel()
		a.cancel = nil
	}
	clear(a.key)
	a.key = nil
	a.vaultLease = ""
}

func (a *localAccount) create(name, password, avatar string) error {
	_, err := a.createAccount(name, password, avatar)
	return err
}

func (a *localAccount) createAccount(name, password, avatar string) (string, error) {
	name = strings.TrimSpace(name)
	if err := validAccountName(name); err != nil {
		return "", err
	}
	if err := validAccountPassword(password); err != nil {
		return "", err
	}
	normalized, err := normalizeAccountAvatar(avatar)
	if err != nil {
		return "", err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.migrationPending() {
		return "", errLegacyKeyMigrationPending
	}
	if a.record != nil {
		return "", errors.New("此配置已创建本地账户，请登录")
	}
	key := make([]byte, 32)
	if _, err = rand.Read(key); err != nil {
		return "", err
	}
	defer clear(key)
	keySalt := make([]byte, 32)
	if _, err = rand.Read(keySalt); err != nil {
		return "", err
	}
	record := &accountRecord{Version: scopedAccountVersion, KeyGeneration: 2, KeySalt: keySalt, Username: name, Avatar: normalized}
	if err = sealAccountKey(record, password, key); err != nil {
		return "", err
	}
	recoveryKey, err := newAccountRecovery(record, key)
	if err != nil {
		return "", err
	}
	if err = writePrivate(a.path, record); err != nil {
		return "", errors.New("账户未能保存，请检查磁盘空间与目录权限")
	}
	a.record = record
	a.setKey(append([]byte(nil), key...))
	return recoveryKey, nil
}

func (a *localAccount) unlock(password string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.record == nil {
		return errors.New("请先创建本地账户")
	}
	if time.Now().Before(a.nextAttempt) {
		return errors.New("请稍后再试")
	}
	key, err := openAccountKey(a.record, password)
	if err != nil {
		a.nextAttempt = time.Now().Add(time.Second)
		return err
	}
	a.nextAttempt = time.Time{}
	if err = a.clearAuthenticationRequirement(); err != nil {
		clear(key)
		return err
	}
	a.setKey(key)
	return nil
}

func (a *localAccount) updateProfile(name, avatar string) error {
	name = strings.TrimSpace(name)
	if err := validAccountName(name); err != nil {
		return err
	}
	normalized, err := normalizeAccountAvatar(avatar)
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.migrationPending() {
		return errLegacyKeyMigrationPending
	}
	if len(a.key) != 32 {
		return errors.New("请先解锁 Cage")
	}
	record := *a.record
	record.Username = name
	record.Avatar = normalized
	if err = writePrivate(a.path, record); err != nil {
		return errors.New("资料未能保存，请重试")
	}
	a.record = &record
	return nil
}

func (a *localAccount) changePassword(oldPassword, newPassword string) error {
	return a.changePasswordWithCleanup(oldPassword, newPassword, "")
}

func (a *localAccount) changePasswordWithCleanup(oldPassword, newPassword, trustedDevicesDir string) error {
	if err := validAccountPassword(newPassword); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.migrationPending() {
		return errLegacyKeyMigrationPending
	}
	if len(a.key) != 32 {
		return errors.New("请先解锁 Cage")
	}
	if time.Now().Before(a.nextAttempt) {
		return errors.New("请稍后再试")
	}
	key, err := openAccountKey(a.record, oldPassword)
	if err != nil {
		a.nextAttempt = time.Now().Add(time.Second)
		return err
	}
	defer clear(key)
	var staleTrusted []string
	if a.record.TrustedDevice != "" {
		staleTrusted = append(staleTrusted, a.record.TrustedDevice)
	}
	if a.record.TrustedUnlock != nil && a.record.TrustedUnlock.ID != "" {
		staleTrusted = append(staleTrusted, a.record.TrustedUnlock.ID)
	}
	record, err := a.passwordRecord(key, newPassword)
	if err != nil {
		return err
	}
	// Revoke all enrolled device credentials and trusted-login grants on password change.
	record.Devices = nil
	record.TrustedUnlock = nil
	record.TrustedDevice = ""
	if err = writePrivate(a.path, record); err != nil {
		return errors.New("新密码未能保存，原密码仍然有效")
	}
	if trustedDevicesDir != "" {
		for _, id := range staleTrusted {
			if validTrustedID(id) && id != "" {
				_ = os.Remove(filepath.Join(trustedDevicesDir, id+".json"))
			}
		}
	}
	a.record = record
	// Rotate epoch and vault lease so active connections/streams from prior sessions end.
	a.setKey(bytes.Clone(key))
	a.nextAttempt = time.Time{}
	return nil
}

// Caller holds mu. Recovery supplies the original data key without unlocking
// the workspace.
func (a *localAccount) passwordRecord(key []byte, newPassword string) (*accountRecord, error) {
	record := *a.record
	if err := sealAccountKey(&record, newPassword, key); err != nil {
		return nil, err
	}
	return &record, nil
}

func (a *localAccount) desktopKey() ([]byte, error) {
	return a.keyringKey("default")
}

// Use the persistent keyring identity, never the display name, network,
// local file path or password, all of which can change during normal use.
func (a *localAccount) keyringKey(identity string) ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.key) != 32 || a.record == nil || identity == "" {
		return nil, errors.New("请先登录 Cage，再打开 Claude Desktop")
	}
	if a.migrationPending() {
		return nil, errLegacyKeyMigrationPending
	}
	switch a.record.Version {
	case scopedAccountVersion:
		return deriveScopedKeyringPassword(a.key, a.record.KeySalt, identity)
	case 1:
		// Never continue issuing the raw host master key to guest keyrings.
		return nil, errLegacyKeyMigrationRequired
	default:
		return nil, errors.New("无法识别本地账户密钥版本")
	}
}

func normalizeAccountAvatar(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	const maxBytes = 2 << 20
	if len(value) > maxBytes*4/3+100 {
		return "", errors.New("头像图片不能超过 2 MB")
	}
	_, payload, ok := strings.Cut(value, ",")
	if !ok || (!strings.HasPrefix(value, "data:image/png;base64,") && !strings.HasPrefix(value, "data:image/jpeg;base64,")) {
		return "", errors.New("请选择 PNG 或 JPEG 图片")
	}
	b, err := base64.StdEncoding.DecodeString(payload)
	if err != nil || len(b) > maxBytes {
		return "", errors.New("头像图片无效")
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 4096 || cfg.Height > 4096 || cfg.Width*cfg.Height > 8_000_000 {
		return "", errors.New("头像图片尺寸无效或过大")
	}
	src, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return "", errors.New("无法读取头像图片")
	}
	size := min(cfg.Width, cfg.Height)
	x0, y0 := (cfg.Width-size)/2, (cfg.Height-size)/2
	dst := image.NewRGBA(image.Rect(0, 0, 128, 128))
	for y := 0; y < 128; y++ {
		for x := 0; x < 128; x++ {
			dst.Set(x, y, src.At(x0+x*size/128, y0+y*size/128))
		}
	}
	var out bytes.Buffer
	if err = png.Encode(&out, dst); err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(out.Bytes()), nil
}
