package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	backupMaxCount       = 50_000
	backupMaxBytes int64 = 8 << 30
	backupMaxPath        = 2048
	backupFolder         = "HavenLocal-Backups"
)

var (
	backupInputErr  = errors.New("未能安全读取工作资料。请确认已退出 Claude，文件没有变动、链接或权限异常。")
	backupLimit     = errors.New("超出本版备份上限（共 8 GiB，最多检查 5 万项，路径最多 2048 字节及 64 层）。")
	backupAuth      = errors.New("口令不正确、快照不完整或格式不受支持，未通过校验。")
	backupOutputErr = errors.New("无法在专用备份目录完成操作，请检查权限、磁盘空间及残留的未完成文件。")
	backupEmpty     = errors.New("没有可备份的 Claude Code 工作文件。")
	backupTop       = map[string]bool{
		"projects": true, "skills": true, "agents": true, "hooks": true, "commands": true,
		"rules": true, "agent-memory": true, "sessions": true, "file-history": true,
		"CLAUDE.md": false, "CLAUDE.local.md": false, "history.jsonl": false,
		"settings.json": false, "settings.local.json": false, ".mcp.json": false,
	}
	backupSecretHint   = regexp.MustCompile(`(?i)(^|[^0-9a-z])(key|auth|pwd|pass|pat)([^0-9a-z]|$)|[a-z][a-z0-9+.\-]*://[^/[:space:]]+@|sk-[0-9a-z_\-]{16,}|(gh[pousr]_+|github_pat_|xox[baprs]-)[0-9a-z_\-]{10,}`)
	backupWindowsNames = regexp.MustCompile(`(?i)^(CON|PRN|AUX|NUL|CONIN\$|CONOUT\$|COM[0-9¹²³]|LPT[0-9¹²³]) *($|\.)`)
)

func backupBlocked(n string) bool {
	l := strings.ToLower(n)
	switch l {
	case ".git", ".hg", ".svn", ".ssh", ".gnupg", ".aws", ".azure", ".config", ".kube", ".docker",
		".npmrc", ".pypirc", ".netrc", "_netrc", "id_rsa", "id_dsa", "id_ed25519", "id_ecdsa", "config.key", "private", "keys",
		"login data", "cookies", "web data", "cache", "keyring", "keychains", "keystore", "passwords", "secrets", "auth", "tokens", "credentials", "oauth":
		return true
	}
	if strings.HasPrefix(l, ".env") || strings.HasPrefix(l, "env.") {
		return true
	}
	for _, prefix := range []string{".claude.json", "id_rsa", "id_dsa", "id_ed25519", "id_ecdsa", "credentials", "secrets.", "secret.", "token.", "tokens.", "auth.", "oauth", "keychain", "password.", "private_key", "service-account", "service_account", "api_key", "apikey", "access_token", "refresh_token"} {
		if strings.HasPrefix(strings.TrimLeft(l, "."), strings.TrimLeft(prefix, ".")) {
			return true
		}
	}
	for _, s := range []string{".pem", ".key", ".p12", ".pfx", ".jks", ".kdbx", ".ppk", ".keystore", ".wallet", ".crt", ".cer", ".der", ".env", ".token", ".secret", ".sqlite", ".db", ".credentials", ".lnk", ".url", ".webloc", ".asc"} {
		if strings.HasSuffix(l, s) {
			return true
		}
	}
	for _, s := range []string{"credentials.", "secrets.json", "auth.json", "token.json", "tokens.json", "access-token", "refresh-token", "settings.json.", "settings.local.json.", ".mcp.json."} {
		if strings.Contains(l, s) {
			return true
		}
	}
	return false
}

func backupComponent(n string) bool {
	if !utf8.ValidString(n) || n == "" || n == "." || n == ".." || strings.TrimSpace(n) != n || strings.HasSuffix(n, ".") || strings.ContainsAny(n, ":/\\<>|?*\"") || backupWindowsNames.MatchString(n) {
		return false
	}
	for _, c := range n {
		if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) {
			return false
		}
	}
	return true
}

// The archive never supplies absolute or platform-specific path names.
func backupAllowed(rel string) bool {
	if len(rel) > backupMaxPath || strings.Count(rel, "/") >= 64 || !fs.ValidPath(rel) {
		return false
	}
	n, _, isChild := strings.Cut(rel, "/")
	isDir, ok := backupTop[n]
	if !ok || isDir != isChild {
		return false
	}
	for _, part := range strings.Split(rel, "/") {
		if !backupComponent(part) || backupBlocked(part) {
			return false
		}
	}
	return true
}

type backupEntry struct {
	name string
	size int64
	info fs.FileInfo
}
type backupIndex struct {
	entries        []backupEntry
	total          int64
	seen, excluded int
}

func backupRoot(home string, create bool) (*os.Root, error) {
	if !filepath.IsAbs(home) || filepath.Clean(home) != home || plainDir(home) != nil {
		return nil, backupInputErr
	}
	folder := filepath.Join(home, backupFolder)
	if err := privateDir(folder, create); err != nil {
		return nil, backupOutputErr
	}
	r, e := os.OpenRoot(folder)
	if e != nil {
		return nil, backupOutputErr
	}
	return r, nil
}

func backupOpen(r *os.Root, name string) (*os.File, fs.FileInfo, error) {
	local := filepath.FromSlash(name)
	if !filepath.IsLocal(local) {
		return nil, nil, backupInputErr
	}
	full := r.Name()
	for _, n := range strings.Split(name, "/") {
		full = filepath.Join(full, n)
		if platformPlain(full) != nil {
			return nil, nil, backupInputErr
		}
	}
	info, e := r.Lstat(local)
	if e != nil || !info.Mode().IsRegular() {
		return nil, nil, backupInputErr
	}
	f, e := r.Open(local)
	if e != nil {
		return nil, nil, backupInputErr
	}
	after, e := f.Stat()
	if e != nil || !os.SameFile(info, after) || !backupSingle(f) {
		f.Close()
		return nil, nil, backupInputErr
	}
	return f, after, nil
}

func backupCheckSettings(name string) bool {
	switch strings.ToLower(path.Base(name)) {
	case "settings.json", "settings.local.json", ".mcp.json":
		return true
	}
	return false
}

// Conservative heuristic only. Chat text, programs and opaque values are not secret-scanned.
// Token iteration also checks duplicate keys that json.Unmarshal into a map would hide.
func backupConfigOK(f *os.File, size int64) bool {
	if size < 2 || size > 2<<20 {
		return false
	}
	dec := json.NewDecoder(io.LimitReader(f, size+1))
	first, e := dec.Token()
	if e != nil || first != json.Delim('{') {
		return false
	}
	depth := 1
	for depth > 0 {
		t, e := dec.Token()
		if e != nil {
			return false
		}
		switch v := t.(type) {
		case json.Delim:
			if v == '{' || v == '[' {
				depth++
			} else {
				depth--
			}
		case string:
			if backupSecretHint.MatchString(v) {
				return false
			}
			s := strings.Map(func(c rune) rune {
				if unicode.IsLetter(c) || unicode.IsNumber(c) {
					return unicode.ToLower(c)
				}
				return -1
			}, v)
			for _, k := range []string{"apikey", "secret", "bearer", "token", "authorization", "password", "passwd", "credential", "privatekey", "accesskey", "skant", "clientkey", "passphrase", "cookie"} {
				if strings.Contains(s, k) {
					return false
				}
			}
		}
	}
	_, e = dec.Token()
	return e == io.EOF
}

func backupScan(home string) (*os.Root, *backupIndex, error) {
	dir := filepath.Join(home, ".claude")
	if !filepath.IsAbs(home) || filepath.Clean(home) != home || plainDir(home) != nil {
		return nil, nil, backupInputErr
	}
	if errors.Is(platformPlain(dir), fs.ErrNotExist) {
		return nil, nil, backupEmpty
	}
	if plainDir(dir) != nil {
		return nil, nil, backupInputErr
	}
	r, e := os.OpenRoot(dir)
	if e != nil {
		return nil, nil, backupInputErr
	}
	idx := new(backupIndex)
	if e = idx.walk(r, ""); e == nil && len(idx.entries) == 0 {
		e = backupEmpty
	}
	if e != nil {
		r.Close()
		return nil, nil, e
	}
	sort.Slice(idx.entries, func(i, j int) bool { return idx.entries[i].name < idx.entries[j].name })
	return r, idx, nil
}

func (idx *backupIndex) walk(r *os.Root, dir string) error {
	local := filepath.FromSlash(dir)
	if local == "" {
		local = "."
	}
	d, e := r.Open(local)
	if e != nil {
		return backupInputErr
	}
	defer d.Close()
	for {
		entries, readErr := d.ReadDir(128)
		if readErr != nil && readErr != io.EOF {
			return backupInputErr
		}
		for _, item := range entries {
			idx.seen++
			if idx.seen > backupMaxCount {
				return backupLimit
			}
			n := item.Name()
			if dir == "" {
				if _, ok := backupTop[n]; !ok {
					idx.excluded++
					continue
				}
			}
			if backupBlocked(n) {
				idx.excluded++
				continue
			}
			if !backupComponent(n) {
				return backupInputErr
			}
			name := path.Join(dir, n)
			if len(name) > backupMaxPath || strings.Count(name, "/") >= 64 {
				return backupLimit
			}
			file := filepath.FromSlash(name)
			info, err := r.Lstat(file)
			if err != nil || platformPlain(filepath.Join(r.Name(), file)) != nil || (dir == "" && backupTop[n] != info.IsDir()) {
				return backupInputErr
			}
			if info.IsDir() {
				if err = idx.walk(r, name); err != nil {
					return err
				}
				continue
			}
			if !backupAllowed(name) {
				return backupInputErr
			}
			f, stat, err := backupOpen(r, name)
			if err != nil {
				return err
			}
			excluded := backupCheckSettings(name) && !backupConfigOK(f, stat.Size())
			f.Close()
			if excluded {
				idx.excluded++
				continue
			}
			if stat.Size() < 0 || stat.Size() > backupMaxBytes-idx.total {
				return backupLimit
			}
			idx.entries = append(idx.entries, backupEntry{name, stat.Size(), stat})
			idx.total += stat.Size()
		}
		if readErr == io.EOF {
			return nil
		}
	}
}

func vaultPreview(home string) (string, error) {
	r, idx, e := backupScan(home)
	if e != nil {
		return "", e
	}
	defer r.Close()
	return fmt.Sprintf("工作资料 %d 个文件，共 %d 字节。另排除 %d 个文件或目录（不展开被排除的目录）。\n仅备份选定的 Claude Code 资料，含会话与脚本，可能包含私密内容。\n不含桌面端、登录凭据专用文件、外部项目或 ~/.claude.json。", len(idx.entries), idx.total, idx.excluded), nil
}
