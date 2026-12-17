package workbench

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/host"
)

const vaultDomain = "Cage password vault v1"
const vaultDomainV2 = "Claude Haven password vault v2"
const vaultLimit = 4 << 20

type vaultEntry struct {
	ID       string `json:"id"`
	Origin   string `json:"origin"`
	Username string `json:"username"`
	Password string `json:"password,omitempty"`
	Updated  string `json:"updated"`
}
type vaultData struct {
	Entries        []vaultEntry      `json:"entries"`
	Blocked        []string          `json:"blocked"`
	GuestPasswords map[string]string `json:"guest_passwords,omitempty"`
}
type vaultEnvelope struct {
	Version int    `json:"version"`
	Nonce   []byte `json:"nonce"`
	Data    []byte `json:"data"`
}

func vaultOrigin(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(raw, "\x00\r\n") || len(raw) > 4096 {
		return "", errors.New("密码保险箱只支持 HTTPS 网站地址")
	}
	host := strings.ToLower(u.Host)
	if u.Port() == "443" {
		host = strings.TrimSuffix(host, ":443")
	}
	return "https://" + host, nil
}

func vaultAEAD(masterKey, keySalt []byte, accountVersion int) (cipher.AEAD, int, []byte, error) {
	if accountVersion >= scopedAccountVersion && len(keySalt) == 32 {
		derived, err := hkdf.Key(sha256.New, masterKey, keySalt, vaultDomainV2, 32)
		if err != nil {
			return nil, 0, nil, err
		}
		defer clear(derived)
		block, err := aes.NewCipher(derived)
		if err != nil {
			return nil, 0, nil, err
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			return nil, 0, nil, err
		}
		return aead, 2, []byte(vaultDomainV2), nil
	}
	mac := hmac.New(sha256.New, masterKey)
	mac.Write([]byte(vaultDomain))
	key := mac.Sum(nil)
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, 0, nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, 0, nil, err
	}
	return aead, 1, []byte(vaultDomain), nil
}

func openVaultBytes(masterKey, keySalt []byte, accountVersion int, raw []byte) (vaultData, error) {
	db := vaultData{Entries: []vaultEntry{}, Blocked: []string{}}
	aead, wantVersion, aad, err := vaultAEAD(masterKey, keySalt, accountVersion)
	if err != nil {
		return db, err
	}
	var sealed vaultEnvelope
	if len(raw) > vaultLimit*2 || json.Unmarshal(raw, &sealed) != nil || sealed.Version != wantVersion || len(sealed.Nonce) != aead.NonceSize() {
		return db, errors.New("密码保险箱损坏，请从备份恢复；现有文件未修改")
	}
	plain, err := aead.Open(nil, sealed.Nonce, sealed.Data, aad)
	if err != nil {
		return db, errors.New("密码保险箱无法解密；现有文件未修改")
	}
	defer clear(plain)
	if len(plain) > vaultLimit || json.Unmarshal(plain, &db) != nil {
		return db, errors.New("密码保险箱内容无效；现有文件未修改")
	}
	if db.Entries == nil {
		db.Entries = []vaultEntry{}
	}
	if db.Blocked == nil {
		db.Blocked = []string{}
	}
	return db, nil
}

func sealVaultBytes(masterKey, keySalt []byte, accountVersion int, db vaultData) ([]byte, error) {
	aead, envVersion, aad, err := vaultAEAD(masterKey, keySalt, accountVersion)
	if err != nil {
		return nil, err
	}
	plain, err := json.Marshal(db)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	if len(plain) > vaultLimit {
		return nil, errors.New("密码保险箱已满，请删除不再使用的记录")
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return nil, err
	}
	return json.Marshal(vaultEnvelope{envVersion, nonce, aead.Seal(nil, nonce, plain, aad)})
}

// The account mutex serializes vault transactions with lock/password changes.
// No decrypted database or derived key is retained between requests.
func (a *localAccount) withVault(ctx context.Context, mutate bool, fn func(*vaultData) error) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.key) != 32 || ctx.Err() != nil {
		return errors.New("请先解锁 Cage")
	}
	if a.migrationPending() {
		return errLegacyKeyMigrationPending
	}
	accountVersion := 1
	var keySalt []byte
	if a.record != nil {
		accountVersion = a.record.Version
		keySalt = a.record.KeySalt
	}
	path := filepath.Join(filepath.Dir(a.path), "password-vault.json")
	db := vaultData{Entries: []vaultEntry{}, Blocked: []string{}}
	raw, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return errors.New("无法读取密码保险箱")
	}
	if err == nil {
		if host.CheckPrivateFile(path) != nil {
			return errors.New("密码保险箱文件权限不安全")
		}
		db, err = openVaultBytes(a.key, keySalt, accountVersion, raw)
		if err != nil {
			return err
		}
	}
	if err = fn(&db); err != nil {
		return err
	}
	if !mutate {
		return nil
	}
	if ctx.Err() != nil {
		return errors.New("操作已取消")
	}
	sealed, err := sealVaultBytes(a.key, keySalt, accountVersion, db)
	if err != nil {
		return err
	}
	if err = writePrivate(path, json.RawMessage(sealed)); err != nil {
		return errors.New("密码保险箱未能保存，请检查磁盘空间与权限")
	}
	return nil
}

func (db *vaultData) save(entry vaultEntry) error {
	origin, err := vaultOrigin(entry.Origin)
	if err != nil {
		return err
	}
	entry.Origin = origin
	if len(entry.Username) > 1024 || len(entry.Password) > 8192 || strings.ContainsAny(entry.Username, "\x00\r\n") {
		return errors.New("账号或密码过长或无效")
	}
	index := -1
	for i, old := range db.Entries {
		if old.ID == entry.ID && entry.ID != "" {
			index = i
		}
		if old.Origin == origin && old.Username == entry.Username && old.ID != entry.ID {
			return errors.New("此网站已有同名账号，请编辑已有记录")
		}
	}
	if entry.ID != "" && index < 0 {
		return errors.New("密码记录不存在，请刷新后重试")
	}
	if index >= 0 && entry.Password == "" {
		entry.Password = db.Entries[index].Password
	}
	if entry.Password == "" {
		return errors.New("请输入密码")
	}
	entry.Updated = time.Now().UTC().Format(time.RFC3339)
	if index >= 0 {
		db.Entries[index] = entry
	} else {
		entry.ID = randomToken()
		db.Entries = append(db.Entries, entry)
	}
	db.Blocked = slices.DeleteFunc(db.Blocked, func(s string) bool { return s == origin })
	return nil
}

// Reauthentication does not rotate the access epoch or enable automatic login.
func (a *localAccount) verifyVaultPassword(password string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.record != nil && a.record.TrustedDevice != "" {
		return errors.New("查看或复制密码前，请在本机的「设置 → 账户」设置密码")
	}
	if len(a.key) != 32 {
		return errors.New("请先解锁 Cage")
	}
	if time.Now().Before(a.nextAttempt) {
		return errors.New("请稍后再试")
	}
	key, err := openAccountKey(a.record, password)
	defer clear(key)
	if err != nil {
		a.nextAttempt = time.Now().Add(time.Second)
		return err
	}
	a.nextAttempt = time.Time{}
	return nil
}
