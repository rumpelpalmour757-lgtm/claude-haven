package workbench

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"

	"github.com/Lee-xeo/Claude-Cage/internal/cage"
)

// Only an explicit local enrollment can change the scope of the main profile.
// An independent VM or a previously pinned profile can never opt in. Keep the
// subject pins outside the editable account registry, including retired IDs.
type standardManifest struct {
	Recovery *standardWrite    `json:"recovery,omitempty"`
	Version  int               `json:"version"`
	Profile  string            `json:"profile"`
	Desktops map[string]string `json:"desktops"`
	Accounts map[string]string `json:"accounts"`
}

const standardFile = "standard-desktops.json"

var errStandardConflict = errors.New("标准模式仅适用于未绑定账号的主环境，已有账号和独立环境会保留原设置")
var errStandardIdentity = errors.New("登录身份与原桌面不符，已阻止切换。请回到该账号原来的桌面登录")

func (s *Server) noSinglePin() bool {
	_, err := os.Lstat(filepath.Join(s.profile, "account-owner.json"))
	return os.IsNotExist(err)
}

func (s *Server) readStandardManifest() (*standardManifest, error) {
	path := filepath.Join(s.profile, standardFile)
	fi, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > 4<<20 || cage.IsAccountEnvironment(s.profile) || !s.localVMStorage() || !s.noSinglePin() {
		return nil, errEnvironmentDamaged
	}
	data, err := os.ReadFile(path)
	var m standardManifest
	if err != nil || json.Unmarshal(data, &m) != nil || m.Version != 1 || m.Profile != filepath.Base(s.profile) || m.Desktops == nil || m.Accounts == nil {
		return nil, errEnvironmentDamaged
	}
	for id, subject := range m.Desktops {
		if !validDesktopInstance(id) || !validClaudeSubject(subject) {
			return nil, errEnvironmentDamaged
		}
	}
	for id, subject := range m.Accounts {
		if !validClaudeID(id) || !validClaudeSubject(subject) {
			return nil, errEnvironmentDamaged
		}
	}
	return &m, nil
}

func (s *Server) standardDesktops() bool {
	m, err := s.readStandardManifest()
	return err == nil && m != nil
}

func (s *Server) canEnableStandard() bool {
	if !s.localVMStorage() || cage.IsAccountEnvironment(s.profile) || !s.noSinglePin() {
		return false
	}
	if _, err := os.Lstat(filepath.Join(s.profile, standardFile)); !os.IsNotExist(err) {
		return false
	}
	path := filepath.Join(s.profile, "claude-accounts.json")
	fi, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return true
	}
	if err != nil || !fi.Mode().IsRegular() {
		return false
	}
	var l claudeAccountList
	data, err := os.ReadFile(path)
	return err == nil && json.Unmarshal(data, &l) == nil && l.Accounts != nil && !l.OwnerPinned && !l.Standard &&
		len(l.Accounts) == 0 && l.LastNumber == 0 && l.PendingDesktop == "" && l.PendingLogin == "" && l.PendingProxyNode == "" &&
		!l.DefaultDesktopRemoved && l.RestoredDefault == nil && len(l.DesktopRedirects)+len(l.DesktopLabels)+len(l.DismissedDefaults)+len(l.DesktopPreferences) == 0 &&
		l.Scheduling.defaults().valid() && l.Scheduling.SwitchPolicy != "allow"
}

func (s *Server) enableStandardDesktops() error {
	if !s.op.TryLock() {
		return errors.New("环境正在处理其他操作，请稍后重试")
	}
	defer s.op.Unlock()
	s.claudeAccounts.mu.Lock()
	defer s.claudeAccounts.mu.Unlock()
	if !s.canEnableStandard() {
		return errStandardConflict
	}
	m := standardManifest{Version: 1, Profile: filepath.Base(s.profile), Desktops: map[string]string{}, Accounts: map[string]string{}}
	if err := writePrivate(filepath.Join(s.profile, standardFile), m); err != nil {
		return err
	}
	s.desktopCatalogRevision.Add(1)
	return nil
}

func (s *Server) standardAccess(r *http.Request) bool {
	conn := requestConnection(r)
	return s.hasTrustedView(r) && (conn == "" || conn == "local") && requestInitiator(r) != jobInitiatorAgent && s.localVMStorage()
}

func (s *Server) activateStandard(w http.ResponseWriter, r *http.Request) {
	if !s.standardAccess(r) {
		http.Error(w, "请从本机主窗口启用标准模式", http.StatusForbidden)
		return
	}
	var input struct {
		Confirm bool `json:"confirm"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	if !input.Confirm {
		http.Error(w, "请先确认共用工作环境", http.StatusBadRequest)
		return
	}
	if err := s.enableStandardDesktops(); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	s.stopStandardClipboard()
	jsonReply(w, map[string]bool{"standard_desktops": true})
}

func (s *Server) checkStandardAccounts(m *standardManifest, l *claudeAccountList, save bool) error {
	if l.OwnerPinned || !l.Scheduling.defaults().valid() || len(l.DesktopRedirects) != 0 || l.RestoredDefault != nil {
		return errStandardConflict
	}
	if !l.Standard && !save && (len(l.Accounts) != 0 || len(m.Accounts) != 0 || len(m.Desktops) != 0 || l.PendingLogin != "" || l.PendingDesktop != "") {
		return errEnvironmentDamaged
	}
	// Upgrading an empty workspace never grants consent for history transfer.
	if !l.Standard || l.Scheduling.SwitchPolicy == "" {
		l.Scheduling.SwitchPolicy = "wait"
	}
	l.Standard = true
	l.Scheduling = l.Scheduling.defaults()
	if err := l.validateDesktopBindings(); err != nil {
		return err
	}
	if l.PendingDesktop != "" && m.Desktops[l.PendingDesktop] != "" {
		return errStandardIdentity
	}
	if l.PendingLogin != "" && m.Accounts[l.PendingLogin] != "" {
		return errStandardIdentity
	}
	seen := map[string]bool{}
	changed := false
	pin := func(record map[string]string, id, subject string) error {
		if id == "" {
			return nil
		}
		if prev := record[id]; prev != "" {
			if prev != subject {
				return errStandardIdentity
			}
		} else if subject != "" {
			if !save {
				return errEnvironmentDamaged
			}
			record[id] = subject
			changed = true
		}
		return nil
	}
	for _, a := range l.Accounts {
		if !validClaudeID(a.ID) || !validHandoffGroup(a.HandoffGroup) {
			return errStandardConflict
		}
		subject := a.subject()
		if (subject == "" && !a.browserDraft()) || (subject != "" && seen[subject]) {
			return errStandardIdentity
		}
		seen[subject] = true
		if err := pin(m.Accounts, a.ID, subject); err != nil {
			return err
		}
		if err := pin(m.Desktops, a.DesktopInstanceID, subject); err != nil {
			return err
		}
	}
	for id, p := range l.DesktopPreferences {
		if save && !l.hasDesktop(id) {
			delete(l.DesktopPreferences, id)
			continue
		}
		if !validClaudeID(id) || !l.hasDesktop(id) || !p.valid() {
			return errEnvironmentDamaged
		}
	}
	// The marker and the registry are separate private files. Leave a
	// recoverable intent in the first write, never a pin without a binding.
	if changed {
		before, err := s.registryHash()
		if err != nil {
			return err
		}
		after, err := standardListHash(l)
		if err != nil {
			return err
		}
		m.Recovery = &standardWrite{Before: before, After: after, Next: *l}
		return writePrivate(filepath.Join(s.profile, standardFile), m)
	}
	return nil
}

func (s *Server) checkDesktopEnvironment() error {
	s.claudeAccounts.mu.Lock()
	defer s.claudeAccounts.mu.Unlock()
	l, err := s.loadClaudeAccounts()
	if err == nil && (l.desktopCount() == 0 || (!l.Standard && l.desktopCount() != 1)) {
		return errEnvironmentShared
	}
	return err
}

// Only the registered instance can acquire its first login. Never let
// bindDesktop redirect a second window into another account's live display.
func (s *Server) checkDesktopIdentity(list *claudeAccountList, id string, identity claudeGuestSnapshot) error {
	if !list.Standard {
		return s.checkEnvironmentSubject(identity.subject(), false)
	}
	if !list.hasDesktop(id) {
		return errEnvironmentShared
	}
	if !identity.LoggedIn {
		return nil
	}
	subject := identity.subject()
	if subject == "" || identity.Organization == "" {
		return errStandardIdentity
	}
	m, err := s.readStandardManifest()
	if err != nil || m == nil {
		return errEnvironmentDamaged
	}
	if old := m.Desktops[id]; old != "" && old != subject {
		return errStandardIdentity
	}
	if a := list.desktopOwner(id); a != nil && a.subject() != "" && a.subject() != subject {
		return errStandardIdentity
	}
	if a := list.bySubject(subject); a != nil && a.DesktopInstanceID != "" && a.DesktopInstanceID != id {
		return errStandardIdentity
	}
	return nil
}

// Recovery contains only the public account metadata from claude-accounts.json.
// It is removed immediately after a successful commit. Caller holds the registry lock.
type standardWrite struct {
	Before string            `json:"before"`
	After  string            `json:"after"`
	Next   claudeAccountList `json:"next"`
}

func standardHash(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

func standardListHash(l *claudeAccountList) (string, error) {
	data, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return "", err
	}
	return standardHash(append(data, '\n')), nil
}

func (s *Server) registryHash() (string, error) {
	path := filepath.Join(s.profile, "claude-accounts.json")
	fi, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return "absent", nil
	}
	if err != nil || !fi.Mode().IsRegular() {
		return "", errEnvironmentDamaged
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return standardHash(data), nil
}

func (s *Server) finishStandardWrite() error {
	m, err := s.readStandardManifest()
	if err != nil || m == nil || m.Recovery == nil {
		return err
	}
	tx := m.Recovery
	expected, err := standardListHash(&tx.Next)
	if err != nil || !tx.Next.Standard || expected != tx.After || tx.Next.Accounts == nil {
		return errEnvironmentDamaged
	}
	if err = s.checkStandardAccounts(m, &tx.Next, false); err != nil {
		return err
	}
	hash, err := s.registryHash()
	if err != nil {
		return err
	}
	switch hash {
	case tx.After: // only the cleanup was interrupted
	case tx.Before:
		if err = writePrivate(filepath.Join(s.profile, "claude-accounts.json"), tx.Next); err != nil {
			return err
		}
	default:
		return errEnvironmentDamaged
	}
	m.Recovery = nil
	return writePrivate(filepath.Join(s.profile, standardFile), m)
}
