package workbench

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/Lee-xeo/Claude-Cage/internal/cage"
)

var (
	errEnvironmentIdentity = errors.New("此环境已绑定其他 Claude 身份，请在「独立账号环境」打开对应环境")
	errEnvironmentDamaged  = errors.New("账号环境记录缺失或不匹配，请检查原环境，未切换到其他账号")
	errEnvironmentShared   = errors.New("独立环境只允许一个账号，不能新建第二个账号或跨账号接续")
)

type environmentOwner struct {
	ID      string `json:"id"`
	Subject string `json:"subject"`
}

// Check the manifest on disk rather than trusting names, browser state, or
// shell environment flags. Legacy and explicit custom profiles are untouched.
func environmentManifest(profile string) error {
	if !cage.IsAccountEnvironment(profile) {
		return nil
	}
	if id := filepath.Base(profile); len(id) != 12 || strings.Trim(id, "0123456789abcdef") != "" {
		return errEnvironmentDamaged
	}
	for _, name := range []string{profile, filepath.Dir(profile)} {
		info, err := os.Lstat(name)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errEnvironmentDamaged
		}
	}
	// Reject links to sibling state, disks and transfers before a controller
	// can use them. Missing paths are normal on the first launch.
	files := cage.AccountTransferRoot(filepath.Dir(filepath.Dir(profile)))
	for _, location := range []string{files, filepath.Join(files, filepath.Base(profile)),
		filepath.Join(profile, "config.json"), filepath.Join(profile, "state"),
		filepath.Join(profile, "desktop-entry"), filepath.Join(profile, "webview2"),
		filepath.Join(profile, "environment.json"), filepath.Join(profile, "claude-accounts.json")} {
		info, err := os.Lstat(location)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return errEnvironmentDamaged
		}
	}
	path := filepath.Join(profile, "account-environment.json")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
		return errEnvironmentDamaged
	}
	data, err := os.ReadFile(path)
	var marker struct {
		ID      string `json:"id"`
		Version int    `json:"version"`
	}
	if err != nil || json.Unmarshal(data, &marker) != nil || marker.ID != filepath.Base(profile) || marker.Version != 1 {
		return errEnvironmentDamaged
	}
	return nil
}

// The controller lock and claudeAccounts.mu serialize first enrollment.
// Keep the owner separate from the editable account list, so removing a card
// or cancelling a login never turns a populated VM into a new account's VM.
func (s *Server) checkEnvironmentSubject(subject string, bind bool) error {
	if !cage.IsAccountEnvironment(s.profile) {
		return nil
	}
	if err := environmentManifest(s.profile); err != nil {
		return err
	}
	path := filepath.Join(s.profile, "account-owner.json")
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		if subject == "" {
			return nil
		}
		if !validClaudeSubject(subject) {
			return errEnvironmentIdentity
		}
		if !bind {
			return nil
		}
		return writePrivate(path, environmentOwner{ID: filepath.Base(s.profile), Subject: subject})
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
		return errEnvironmentDamaged
	}
	data, err := os.ReadFile(path)
	var owner environmentOwner
	if err != nil || json.Unmarshal(data, &owner) != nil || owner.ID != filepath.Base(s.profile) || !validClaudeSubject(owner.Subject) {
		return errEnvironmentDamaged
	}
	if subject != "" && owner.Subject != subject {
		return errEnvironmentIdentity
	}
	return nil
}

// Either first-login route reserves the only slot before an account exists.
func singleEnvironmentSlot(accounts int, login, desktop bool) bool {
	return accounts == 0 && !(login && desktop) || accounts == 1 && !login && !desktop
}

func (s *Server) checkEnvironmentAccounts(list *claudeAccountList, save bool) error {
	if !cage.IsAccountEnvironment(s.profile) {
		return nil
	}
	if !singleEnvironmentSlot(len(list.Accounts), list.PendingLogin != "", list.PendingDesktop != "") || list.Scheduling.SwitchPolicy == "allow" {
		return errEnvironmentShared
	}
	list.Scheduling.SwitchPolicy = "wait"
	subject := ""
	if len(list.Accounts) == 1 {
		account := list.Accounts[0]
		if account.HandoffGroup != "" {
			return errEnvironmentShared
		}
		subject = account.subject()
		if subject == "" && !account.browserDraft() {
			return errEnvironmentIdentity
		}
		if !save && subject != "" {
			if _, err := os.Lstat(filepath.Join(s.profile, "account-owner.json")); err != nil {
				return errEnvironmentDamaged
			}
		}
	}
	return s.checkEnvironmentSubject(subject, save)
}
