package workbench

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/diagnostics"
	"github.com/Lee-xeo/Claude-Cage/internal/durable"
	"github.com/Lee-xeo/Claude-Cage/internal/host"
)

// Only the local launcher possesses the controller token. Its independent
// cookie jar carries this proof; the browser and SSH tickets never receive it.
func trustedViewProof(token string) string {
	digest := sha256.Sum256([]byte("trusted desktop view\x00" + token))
	return hex.EncodeToString(digest[:])
}
func (s *Server) hasTrustedView(r *http.Request) bool {
	c, err := r.Cookie(s.cookieName() + "-desktop")
	return err == nil && equalSecret(c.Value, trustedViewProof(s.token))
}

// remoteDesktopProof authenticates a desktop client that established its
// session via SSH server-entry. Browsers and paired phones never receive it.
func remoteDesktopProof(token string) string {
	digest := sha256.Sum256([]byte("trusted remote desktop\x00" + token))
	return hex.EncodeToString(digest[:])
}

func (s *Server) hasRemoteDesktopView(r *http.Request) bool {
	c, err := r.Cookie(s.cookieName() + "-remote-desktop")
	return err == nil && equalSecret(c.Value, remoteDesktopProof(s.token))
}

// hasPluginControlView reports whether r comes from the local desktop window or
// an SSH-authenticated desktop client gateway.
func (s *Server) hasPluginControlView(r *http.Request) bool {
	return s.hasTrustedView(r) || s.hasRemoteDesktopView(r)
}

func validTrustedID(id string) bool {
	if id == "" {
		return true
	}
	_, err := hex.DecodeString(id)
	return len(id) == 64 && err == nil
}

type trustedLoginRequest struct {
	Action       string `json:"action"`
	ConnectionID string `json:"connection_id,omitempty"`
	Token        string `json:"token,omitempty"`
	InstanceID   string `json:"instance_id,omitempty"`
	Password     string `json:"password,omitempty"`
}

// Domain errors travel as data through the authenticated launcher client, which
// deliberately discards HTTP error bodies. Neither credential reaches the web UI.
type trustedLoginReply struct {
	Error string `json:"error,omitempty"`
}

func (d *desktopGateway) trustedLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "需要 POST 请求", 405)
		return
	}
	var in trustedLoginRequest
	if !readJSON(w, r, &in) {
		return
	}
	d.change.Lock()
	defer d.change.Unlock()
	session, remote, err := d.acquire(in.ConnectionID)
	local, ok := d.local.(*desktopLocal)
	if err != nil || remote || !ok {
		http.Error(w, "请返回当前本机工作台", 409)
		return
	}
	c, err := openController(local.profile)
	if err != nil {
		http.Error(w, "本机后台无法连接", 503)
		return
	}
	defer c.close()
	if c.origin != session.Origin {
		http.Error(w, "本机后台已切换", 409)
		return
	}
	in.Token, in.InstanceID = c.record.Token, session.Manifest.InstanceID
	var reply trustedLoginReply
	status, err := c.callContext(r.Context(), "POST", "/api/desktop-local/trusted-login", in, &reply)
	if err != nil || status != http.StatusOK {
		http.Error(w, "本机后台未接受登录请求，请确认已更新 Cage", 409)
		return
	}
	if reply.Error != "" {
		http.Error(w, reply.Error, 409)
		return
	}
	jsonReply(w, map[string]bool{"ok": true})
}

func trustedDevicesDir() (string, error) {
	base, err := os.UserConfigDir()
	if runtime.GOOS == "windows" {
		base = os.Getenv("LOCALAPPDATA")
		err = nil
	}
	if err != nil || !filepath.IsAbs(base) {
		return "", errors.New("无法确定本机系统用户配置目录")
	}
	return filepath.Join(base, "Cage", "trusted-local"), nil
}

func (s *Server) localTrustedLogin(w http.ResponseWriter, r *http.Request) {
	var in trustedLoginRequest
	if !readJSON(w, r, &in) {
		return
	}
	if s.account == nil || !equalSecret(in.Token, s.token) || in.InstanceID != s.instanceID {
		http.Error(w, "Launcher refused", http.StatusUnauthorized)
		return
	}
	_, finish, err := s.beginActivity(r.Context())
	if err != nil {
		http.Error(w, "后台正在更新", 503)
		return
	}
	defer finish()
	if in.Action == "create" {
		jsonReply(w, trustedLoginReply{Error: "请先注册 Cage 用户名和密码，再开始安装"})
		return
	}
	devices, err := trustedDevicesDir()
	if err == nil {
		err = s.account.trustedLogin(in.Action, in.Password, devices)
	}
	reply := trustedLoginReply{}
	if err != nil {
		reply.Error = err.Error()
	}
	jsonReply(w, reply)
}

func (a *localAccount) trustedLogin(action, password, devices string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.migrationPending() {
		return errLegacyKeyMigrationPending
	}
	switch action {
	case "create":
		if a.record != nil {
			return errors.New("已有账户，请使用原登录方式")
		}
		keySalt := make([]byte, 32)
		if _, err := rand.Read(keySalt); err != nil {
			return err
		}
		record := &accountRecord{Version: scopedAccountVersion, KeyGeneration: 2, KeySalt: keySalt, Username: "本机用户", TrustedDevice: randomToken()}
		secret := randomToken()
		key := make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return err
		}
		defer clear(key)
		if err := sealAccountKey(record, secret, key); err != nil {
			return err
		}
		path := filepath.Join(devices, record.TrustedDevice+".json")
		// Store the wrapping credential first. A crash cannot publish a record
		// whose credential has not been persisted.
		if err := writeProtectedTrustedSecret(path, record.TrustedDevice, secret); err != nil {
			return errors.New("无法保存当前系统用户的信任凭据")
		}
		if err := writePrivate(a.path, record); err != nil {
			_ = os.Remove(path)
			return errors.New("无法保存本机工作区")
		}
		a.record = record
		a.setKey(append([]byte(nil), key...))
		a.trustedSession = true
	case "enable":
		if a.record == nil || a.record.TrustedDevice != "" || len(a.key) != 32 {
			return errors.New("请先用本机账户登录")
		}
		if time.Now().Before(a.nextAttempt) {
			return errors.New("请稍后再试")
		}
		key, err := openAccountKey(a.record, password)
		if err != nil {
			a.nextAttempt = time.Now().Add(time.Second)
			return err
		}
		defer clear(key)
		a.nextAttempt = time.Time{}
		secret := randomToken()
		raw, err := hex.DecodeString(secret)
		if err != nil {
			return err
		}
		defer clear(raw)
		aead, err := deviceAEAD(raw)
		if err != nil {
			return err
		}
		device := accountDevice{ID: randomToken(), Nonce: make([]byte, aead.NonceSize())}
		if _, err = rand.Read(device.Nonce); err != nil {
			return err
		}
		device.SealedKey = aead.Seal(nil, device.Nonce, key, a.record.wrapDomain("trusted:"+device.ID))
		record := *a.record
		record.TrustedUnlock = &device
		// The shared desktop grant replaces the older macOS automatic grant.
		// Keep biometric unlock independent, and revoke both automatic paths
		// when the user turns off Remember me.
		record.Devices = maps.Clone(record.Devices)
		delete(record.Devices, "automatic")
		path := filepath.Join(devices, device.ID+".json")
		if err = writeProtectedTrustedSecret(path, device.ID, secret); err != nil {
			return errors.New("无法保存本机信任凭据")
		}
		if err = writePrivate(a.path, &record); err != nil {
			_ = os.Remove(path)
			return errors.New("本机信任未能保存")
		}
		previous := a.record.TrustedUnlock
		a.record = &record
		if previous != nil {
			_ = os.Remove(filepath.Join(devices, previous.ID+".json"))
		}
	case "disable":
		if a.record == nil || len(a.key) != 32 {
			return errors.New("请先解锁 Cage")
		}
		if a.record.TrustedUnlock == nil && a.record.Devices["automatic"].ID == "" {
			return nil
		}
		previous := a.record.TrustedUnlock
		record := *a.record
		record.TrustedUnlock = nil
		record.Devices = maps.Clone(record.Devices)
		delete(record.Devices, "automatic")
		if err := writePrivate(a.path, &record); err != nil {
			return errors.New("本机信任未能关闭")
		}
		a.record = &record
		if previous != nil && devices != "" {
			_ = os.Remove(filepath.Join(devices, previous.ID+".json"))
		}
	case "resume":
		if a.record == nil || (a.record.TrustedDevice == "" && a.record.TrustedUnlock == nil) || a.record.RequireAuthentication {
			return errors.New("请使用原有账户验证方式")
		}
		if len(a.key) == 32 {
			return nil
		}
		id := a.record.TrustedDevice
		if a.record.TrustedUnlock != nil {
			id = a.record.TrustedUnlock.ID
		}
		path := filepath.Join(devices, id+".json")
		if err := host.CheckPrivateFile(path); err != nil {
			return errors.New("找不到当前系统用户的私有信任凭据，请恢复备份")
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return errors.New("本机信任凭据无法读取，请恢复备份")
		}
		secret, wasLegacy, err := decodeTrustedSecret(id, data)
		if err != nil || len(secret) != 64 {
			return errors.New("本机信任凭据无法读取，请恢复备份")
		}
		var key []byte
		if device := a.record.TrustedUnlock; device != nil {
			raw, decodeErr := hex.DecodeString(secret)
			if decodeErr != nil {
				return errors.New("本机信任凭据无效")
			}
			defer clear(raw)
			aead, cipherErr := deviceAEAD(raw)
			if cipherErr != nil {
				return cipherErr
			}
			key, err = aead.Open(nil, device.Nonce, device.SealedKey, a.record.wrapDomain("trusted:"+device.ID))
		} else {
			key, err = openAccountKey(a.record, secret)
		}
		if err != nil {
			return errors.New("信任凭据与工作区不匹配，请恢复备份")
		}
		if wasLegacy {
			a.upgradeLegacyTrustedSecret(path, id, secret)
		}
		a.setKey(key)
		a.trustedSession = true
	case "protect":
		// This legacy transport cannot display a one-time recovery key.
		return errors.New("请更新桌面应用后再设置密码并保存恢复密钥")
	default:
		return errors.New("未知的信任登录操作")
	}
	return nil
}

// The resume path reads and upgrades the stored secret through these hooks so
// tests can exercise the Windows legacy upgrade on any platform.
var (
	decodeTrustedSecret  = unprotectTrustedSecret
	upgradeTrustedSecret = writeProtectedTrustedSecret
)

// Caller holds mu. A legacy plaintext secret moves to the platform store
// (DPAPI on Windows) only when the workspace has another way back in. In a
// passwordless profile the secret is the only key and there is no recovery
// key, so binding it to this Windows profile would make the workspace
// unrecoverable after a move, a profile rebuild or an admin password reset.
// It stays as it is until the user sets a password and saves a recovery key;
// protectTrustedLocal then retires it.
func (a *localAccount) upgradeLegacyTrustedSecret(path, id, secret string) {
	if a.record.TrustedDevice != "" {
		diagnostics.Log("info", "trusted-login", "legacy trusted secret kept: passwordless workspace has no recovery key")
		return
	}
	if err := upgradeTrustedSecret(path, id, secret); err != nil {
		diagnostics.Log("warn", "trusted-login", fmt.Sprintf("legacy trusted secret upgrade failed err=%v", err))
	}
}

// A passwordless local profile must gain both recovery methods in one write.
// Only the password endpoint returns the recovery key and rotates the session.
func (a *localAccount) protectTrustedLocal(password, devices string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.migrationPending() {
		return "", errLegacyKeyMigrationPending
	}
	if a.record == nil || a.record.TrustedDevice == "" || !a.trustedSession || len(a.key) != 32 {
		return "", errors.New("请先在受信任的本机进入免密码工作区")
	}
	if err := validAccountPassword(password); err != nil {
		return "", err
	}
	previous := a.record.TrustedDevice
	record, err := a.passwordRecord(a.key, password)
	if err != nil {
		return "", err
	}
	record.TrustedDevice, record.TrustedUnlock, record.Devices = "", nil, nil
	recoveryKey, err := newAccountRecovery(record, a.key)
	if err != nil {
		return "", err
	}
	if err = writePrivate(a.path, record); err != nil {
		return "", errors.New("密码未能保存，仍可使用本机登录")
	}
	a.record = record
	a.setKey(bytes.Clone(a.key))
	// Setting a new password is not proof of an existing password. Keep the
	// desktop-only scope until the first explicit password login.
	a.trustedSession = true
	a.nextAttempt = time.Time{}
	// Keep the previous local credential if durability of the rename is
	// uncertain. The committed record no longer grants access with it.
	if durable.SyncDir(filepath.Dir(a.path)) == nil && devices != "" && validTrustedID(previous) {
		_ = os.Remove(filepath.Join(devices, previous+".json"))
	}
	return recoveryKey, nil
}
