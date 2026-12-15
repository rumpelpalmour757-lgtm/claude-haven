package workbench

import (
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
)

const (
	migrationJournalFile = "account-migration.json"
	legacyKeyWarningText = "旧工作区使用旧版密钥。为保护原数据，已暂停需要旧密钥的桌面和应用。请保留并备份原目录，另建独立环境。此版本不会自动迁移。"
	pendingMigrationText = "检测到未完成的密钥迁移。请保留原目录和备份，暂停使用此工作区。"
)

var (
	errLegacyKeyMigrationRequired = errors.New(legacyKeyWarningText)
	errLegacyKeyMigrationPending  = errors.New(pendingMigrationText)
)

// Do not interpret a partial migration from an experimental build as
// a usable profile. Only a verifiably absent journal permits normal writes.
func (a *localAccount) migrationPending() bool {
	if a == nil || a.path == "" {
		return false
	}
	_, err := os.Lstat(filepath.Join(filepath.Dir(a.path), migrationJournalFile))
	return !os.IsNotExist(err)
}

func deriveScopedKeyringPassword(masterKey, keySalt []byte, identity string) ([]byte, error) {
	derived, err := hkdf.Key(sha256.New, masterKey, keySalt, "Claude Haven guest keyring v2\x00"+identity, 32)
	if err != nil {
		return nil, errors.New("无法生成桌面密钥")
	}
	defer clear(derived)
	encoded := make([]byte, base64.RawStdEncoding.EncodedLen(len(derived)))
	base64.RawStdEncoding.Encode(encoded, derived)
	return encoded, nil
}
