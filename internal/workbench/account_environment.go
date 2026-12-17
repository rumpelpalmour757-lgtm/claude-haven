package workbench

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Lee-xeo/Claude-Cage/internal/cage"
)

var (
	// The plain mismatch hint. A pinned environment whose owner's account
	// card is gone gives environmentOwnerRemoved instead (coordinator
	// ruling 10.5).
	errEnvironmentIdentity = errors.New("此环境已绑定其他 Claude 身份，请在「独立账号环境」打开对应环境")
	errEnvironmentDamaged  = errors.New("账号环境记录缺失或不匹配，请检查原环境，未切换到其他账号")
	errEnvironmentShared   = errors.New("每个环境只能使用一个账号和一个 Desktop。请从本机主窗口打开「独立账号环境」，原数据已保留。")
	// A launch in a pinned environment that cannot carry the pinned
	// identity. They are returned through pinnedRefusal, which adds the
	// recovery hint for the profile's current state.
	errEnvironmentOwnerLogin = errors.New("此环境固定给原账号，当前登录不是该账号，未启动。")
	errEnvironmentOwnerCheck = errors.New("无法确认此环境固定账号的登录，未启动。请确认环境已启动后重试。")
	// CCS runs its own provider profiles; the guest cannot compare them
	// with the pinned identity.
	errEnvironmentCCS = errors.New("此环境固定给一个 Claude 账号。CCS 使用自己的配置，无法核对登录身份，未启动。请把 Claude 启动命令改回 claude 后重试；CCS 请在未固定账号的环境中使用。")
)

// How a pinned environment recovers, for every refusal and stop notice that
// names the pin (coordinator ruling 5). The product has no control that
// unpins an environment: the pin survives deleting the account (a removed
// account must not open the environment to another identity), so the owner
// recovers by logging in again or being re-added, and another account uses
// an environment of its own. environmentPinHint, with the deletion text, is
// given only when the pinned owner's account card is gone;
// environmentOwnerPinHint otherwise (coordinator rulings 10.5 and 13.2).
const (
	environmentPinHint      = "删除账号不会解除此环境的固定：请在此环境重新登录原账号，或在账号面板重新加入它；其他账号请在「独立账号环境」新建或打开自己的环境。"
	environmentOwnerPinHint = "此环境固定给原账号：请在此环境重新登录原账号；其他账号请在「独立账号环境」新建或打开自己的环境。"
)

// The identity refusal in a pinned environment whose owner's account card was
// deleted: deleting the account did not release the pin, and the owner
// recovers by logging in again or being re-added.
type environmentOwnerRemoved struct{}

func (environmentOwnerRemoved) Error() string {
	return errEnvironmentIdentity.Error() + "。" + environmentPinHint
}

func (environmentOwnerRemoved) Unwrap() error { return errEnvironmentIdentity }

// The identity refusal for this profile: environmentOwnerRemoved when
// ownerCardRemoved, errEnvironmentIdentity otherwise. It only chooses the
// message: both are errEnvironmentIdentity to errors.Is.
func (s *Server) environmentIdentityRefusal(pin string, list *claudeAccountList) error {
	if s.ownerCardRemoved(pin, list) {
		return environmentOwnerRemoved{}
	}
	return errEnvironmentIdentity
}

// Whether the profile is pinned (pin) and no account card in list (read
// from disk when list is nil) has the pinned identity. An unreadable list is
// not taken as a removal. It takes no lock and does not go through
// loadClaudeAccounts, so it is safe with claudeAccounts.mu held and while the
// list is being read or saved.
func (s *Server) ownerCardRemoved(pin string, list *claudeAccountList) bool {
	if pin == "" {
		return false
	}
	if list == nil {
		data, err := os.ReadFile(filepath.Join(s.profile, "claude-accounts.json"))
		var stored claudeAccountList
		switch {
		case errors.Is(err, os.ErrNotExist):
		case err != nil || json.Unmarshal(data, &stored) != nil:
			return false
		}
		list = &stored
	}
	return list.bySubject(pin) == nil
}

// The recovery hint for a refusal or stop notice in a profile pinned to pin
// (list as for ownerCardRemoved): environmentPinHint when the owner's card is
// gone, environmentOwnerPinHint otherwise, "" when the profile is not pinned.
func (s *Server) environmentPinNote(pin string, list *claudeAccountList) string {
	switch {
	case pin == "":
		return ""
	case s.ownerCardRemoved(pin, list):
		return environmentPinHint
	}
	return environmentOwnerPinHint
}

// The same note when the caller has not read the pin (list as for
// ownerCardRemoved). A damaged pin record still gives the owner's hint: it
// does not unpin the profile.
func (s *Server) currentPinNote(list *claudeAccountList) string {
	pin, err := s.environmentPin()
	if err != nil {
		return environmentOwnerPinHint
	}
	return s.environmentPinNote(pin, list)
}

// A refusal in a pinned profile: reason (errors.Is still matches it) with
// the recovery hint for the profile's current state.
type environmentPinnedRefusal struct {
	reason error
	hint   string
}

func (e environmentPinnedRefusal) Error() string { return e.reason.Error() + e.hint }

func (e environmentPinnedRefusal) Unwrap() error { return e.reason }

// Never call with claudeAccounts.mu held unless list is the list read under it.
func (s *Server) pinnedRefusal(reason error, pin string, list *claudeAccountList) error {
	return environmentPinnedRefusal{reason: reason, hint: s.environmentPinNote(pin, list)}
}

// A panel login that signed in to another identity than the pinned one. It
// is refused like any other foreign identity (errors.Is errEnvironmentIdentity)
// and tells the user what happened to the login. A panel login is admitted
// in a pinned environment only while it has no account card
// (singleEnvironmentSlot), so the owner's card is gone and the hint names the
// deletion.
type environmentLoginRefused struct{}

func (environmentLoginRefused) Error() string {
	return "这次登录的是其他 Claude 身份，此环境固定给原账号，已丢弃这次登录。" + environmentPinHint
}

func (environmentLoginRefused) Unwrap() error { return errEnvironmentIdentity }

// The same refusal while the slot cannot be released yet: the environment is
// busy with another operation, or the login terminal is still running. The
// next check of the login (or cancel) releases it.
type environmentLoginRefusedPending struct{}

func (environmentLoginRefusedPending) Error() string {
	return "这次登录的是其他 Claude 身份，此环境固定给原账号，不会加入。这次登录会在环境空闲或登录结束后丢弃，也可以现在撤销它。" + environmentPinHint
}

func (environmentLoginRefusedPending) Unwrap() error { return errEnvironmentIdentity }

// CCS launches in a pinned independent account environment are refused:
// nothing would compare the identity CCS runs on with the pin. The main
// profile is the shared account pool, where CCS keeps its own configuration
// as before (TestCCSTerminalKeepsItsOwnIdentityWhenPoolExists), and an
// unpinned profile keeps CCS.
func (s *Server) checkCCSLaunch() error {
	if !cage.IsAccountEnvironment(s.profile) {
		return nil
	}
	pin, err := s.environmentPin()
	if err != nil {
		return err
	}
	if pin != "" {
		return s.pinnedRefusal(errEnvironmentCCS, pin, nil)
	}
	return nil
}

type environmentOwner struct {
	ID      string `json:"id"`
	Subject string `json:"subject"`
}

// Check the manifest on disk rather than trusting names, browser state, or
// shell environment flags. Ordinary profiles have no launcher manifest.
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
	pin, err := s.environmentPin()
	if err != nil {
		return err
	}
	if pin == "" {
		if subject == "" {
			return nil
		}
		if !validClaudeSubject(subject) {
			return errEnvironmentIdentity
		}
		if !bind {
			return nil
		}
		return writePrivate(filepath.Join(s.profile, "account-owner.json"), environmentOwner{ID: filepath.Base(s.profile), Subject: subject})
	}
	if subject != "" && pin != subject {
		return s.environmentIdentityRefusal(pin, nil)
	}
	return nil
}

// environmentPin returns the identity this profile is pinned to, or "" when
// no account-owner.json exists yet (a profile before its first login). A
// damaged or foreign record is an error, never an unpinned profile.
func (s *Server) environmentPin() (string, error) {
	if err := environmentManifest(s.profile); err != nil {
		return "", err
	}
	path := filepath.Join(s.profile, "account-owner.json")
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
		return "", errEnvironmentDamaged
	}
	data, err := os.ReadFile(path)
	var owner environmentOwner
	if err != nil || json.Unmarshal(data, &owner) != nil || owner.ID != filepath.Base(s.profile) || !validClaudeSubject(owner.Subject) {
		return "", errEnvironmentDamaged
	}
	return owner.Subject, nil
}

// pinnedLaunch is the one identity rule for every Claude launch: a new task,
// a new or reopened terminal, a resumed or adopted conversation, an account
// handoff and a host CLI run. A profile that is not pinned keeps its
// selection, including the plain official CLI before the first login. In a
// pinned profile a launch either carries the pinned identity, so the guest
// launcher compares it with the login it runs on (ACCOUNT_SUBJECT), or it is
// refused. A selection without an identity (the pinned account was removed,
// or a conversation predates the pin) is resolved only by a fresh check of
// the environment's login that returns the pinned identity itself; any other
// identity, a signed-out login or a failed check refuses the launch. It never
// falls back to the plain CLI. Never call with claudeAccounts.mu held.
func (s *Server) pinnedLaunch(selection claudeSelection) (claudeSelection, error) {
	pin, err := s.environmentPin()
	if err != nil {
		return claudeSelection{}, err
	}
	if pin == "" {
		return selection, nil
	}
	if selection.Subject != "" {
		if selection.Subject != pin {
			return claudeSelection{}, s.pinnedRefusal(errEnvironmentOwnerLogin, pin, nil)
		}
		return selection, nil
	}
	if selection.ID != "" || selection.GuestID != "" && selection.GuestID != "default" {
		// An account binding without its verified identity.
		return claudeSelection{}, s.pinnedRefusal(errEnvironmentOwnerLogin, pin, nil)
	}
	s.mu.Lock()
	update := s.guestUpdateRequired
	s.mu.Unlock()
	if update {
		return claudeSelection{}, errGuestUpdateRequired
	}
	epoch, unlocked := s.account.access()
	if !unlocked {
		return claudeSelection{}, errClaudeAccessLost
	}
	reading, _, err := s.inspectClaudeDefault(epoch, true)
	switch {
	case errors.Is(err, errEnvironmentIdentity):
		return claudeSelection{}, s.pinnedRefusal(errEnvironmentOwnerLogin, pin, nil)
	case err != nil:
		return claudeSelection{}, s.pinnedRefusal(fmt.Errorf("%w（%w）", errEnvironmentOwnerCheck, err), pin, nil)
	case reading.subject() != pin:
		return claudeSelection{}, s.pinnedRefusal(errEnvironmentOwnerLogin, pin, nil)
	}
	return claudeSelection{GuestID: "default", Subject: pin}, nil
}

// Either first-login route reserves the only slot before an account exists.
func singleEnvironmentSlot(accounts int, login, desktop bool) bool {
	return accounts == 0 && !(login && desktop) || accounts == 1 && !login && !desktop
}

func (s *Server) checkEnvironmentAccounts(list *claudeAccountList, save bool) error {
	// Count the implicit default too. A blank pending account is still a
	// second desktop when the default is present, even before anyone logs in.
	if list.desktopCount() > 1 || !singleEnvironmentSlot(len(list.Accounts), list.PendingLogin != "", list.PendingDesktop != "") || list.Scheduling.SwitchPolicy == "allow" {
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
	}
	// A removed account must not make an old profile available to a new
	// identity. Do not guess between conflicting historical records.
	for _, previous := range list.DismissedDefaults {
		if subject != "" && subject != previous {
			return errEnvironmentShared
		}
		subject = previous
	}
	// Only a pre-policy main profile with one unambiguous identity can
	// acquire its initial pin. Never recreate a missing independent pin.
	if list.OwnerPinned || !save && subject != "" {
		if _, err := os.Lstat(filepath.Join(s.profile, "account-owner.json")); err != nil {
			if !os.IsNotExist(err) || list.OwnerPinned || cage.IsAccountEnvironment(s.profile) {
				return errEnvironmentDamaged
			}
			return s.checkEnvironmentSubject(subject, true)
		}
	}
	if err := s.checkEnvironmentSubject(subject, save); err != nil {
		return err
	}
	if save && subject != "" {
		list.OwnerPinned = true
	}
	return nil
}

// May be called before boot or without a running guest. No caller-supplied
// desktop ID can widen this selection. Never call with claudeAccounts.mu held.
func (s *Server) soleEnvironmentDesktop() (string, error) {
	s.claudeAccounts.mu.Lock()
	defer s.claudeAccounts.mu.Unlock()
	list, err := s.loadClaudeAccounts()
	if err != nil {
		return "", err
	}
	if list.hasDefaultDesktop() {
		return "default", nil
	}
	if list.PendingDesktop != "" {
		return list.PendingDesktop, nil
	}
	if len(list.Accounts) == 1 && validClaudeID(list.Accounts[0].DesktopInstanceID) {
		return list.Accounts[0].DesktopInstanceID, nil
	}
	return "", errEnvironmentShared
}

func (s *Server) allowEnvironmentDesktop(id string) error {
	allowed, err := s.soleEnvironmentDesktop()
	if err != nil {
		return err
	}
	if id != allowed {
		return errEnvironmentShared
	}
	return nil
}

// A saved terminal may have been created before this profile was pinned.
// Check it before returning a live PTY, mounting a project or importing history.
func (s *Server) checkEnvironmentResume(record *mobileRecord) error {
	if record.ResumeTranscript != "" || record.Switch != nil && record.Switch.Phase != "completed" {
		return errEnvironmentShared
	}
	return s.checkResumeIdentity(record.Account)
}

// The identity part of checkEnvironmentResume: a saved binding may predate
// the pin. Never call with claudeAccounts.mu held.
func (s *Server) checkResumeIdentity(sel claudeSelection) error {
	m := &s.claudeAccounts
	m.mu.Lock()
	defer m.mu.Unlock()
	list, err := s.loadClaudeAccounts()
	if err != nil {
		return err
	}
	refuse := func() error {
		pin, err := s.environmentPin()
		if err != nil {
			return errEnvironmentIdentity
		}
		return s.environmentIdentityRefusal(pin, &list)
	}
	if sel.ID == "" {
		if sel.GuestID != "" && sel.GuestID != "default" {
			return refuse()
		}
		if sel.Subject == "" {
			return nil
		}
		if a := list.bySubject(sel.Subject); a == nil {
			// The pinned owner's own login after its account card was
			// removed: the launch still carries that identity.
			if pin, err := s.environmentPin(); err != nil || pin != sel.Subject {
				return refuse()
			}
		}
		return s.checkEnvironmentSubject(sel.Subject, false)
	}
	a := list.find(sel.ID)
	if a == nil || sel.Subject == "" || sel.Subject != a.subject() || sel.GuestID != a.guestID() && sel.GuestID != "default" {
		return refuse()
	}
	return nil
}
