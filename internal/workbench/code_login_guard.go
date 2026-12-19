package workbench

import (
	"context"
	"errors"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/diagnostics"
)

// Revisions belong to a physical login directory, not an email or tab label.
// Callers hold claudeAccounts.mu. Passive quota and polling reads only take
// a snapshot so they cannot cancel a concurrent terminal ownership check.
func (m *claudeAccountManager) nextLoginRevision(guest string) uint64 {
	if m.loginRevisions == nil {
		m.loginRevisions = make(map[string]uint64)
	}
	m.loginRevisions[guest]++
	return m.loginRevisions[guest]
}

var errCodeRecheck = errors.New("登录身份已变化，请在账号管理中检查状态，确认原账号后再打开会话")

// Called with conversationMu and the account lock. A terminal can be
// reassigned without changing the transcript ID, or vice versa.
func (s *Server) checkedLoginTarget(ctx context.Context, r *mobileRecord, tab *terminalSession, notice string) bool {
	m := &s.mobileCLI
	m.mu.Lock()
	defer m.mu.Unlock()
	current, err := m.record(s.profile, r.ID)
	if err != nil || current.Archived || current.Deleted || current.CLIID != r.CLIID ||
		current.Connection != r.Connection || current.TerminalID != r.TerminalID ||
		current.Account != r.Account || s.recordTerminal(current) != tab {
		return false
	}
	tab.mu.Lock()
	defer tab.mu.Unlock()
	if ctx.Err() != nil || tab.conversationEnded || tab.sharedID != r.ID || tab.connectionID != r.Connection ||
		tab.claudeAccountID != r.Account.ID || tab.loginNotice != "" {
		return false
	}
	if notice != "" {
		tab.closed = true
		tab.loginNotice = notice
	}
	return true
}

// The guest probe must not archive a login before all of its owners have
// been checked. A stale result must have zero registry and PTY side effects.
// The returned stop flag tells the caller to drain the PTY after unlocking.
func (s *Server) applyObservedLogin(ctx context.Context, epoch context.Context, record *mobileRecord, tab *terminalSession, guest string, revision uint64, owns bool, reading claudeGuestSnapshot) (claudeSelection, bool, error) {
	var none claudeSelection
	s.conversationMu.Lock()
	defer s.conversationMu.Unlock()
	m := &s.claudeAccounts
	m.mu.Lock()
	defer m.mu.Unlock()
	if ctx.Err() != nil || epoch.Err() != nil || m.loginRevisions[guest] != revision {
		return none, false, errCodeRecheck
	}
	list, err := s.loadClaudeAccounts()
	if err != nil {
		return none, false, err
	}
	a := list.find(record.Account.ID)
	if record.Account.ID != "" && (a == nil || (record.Account.Subject != "" && a.subject() != record.Account.Subject)) {
		return none, false, errCodeRecheck
	}
	subject := reading.subject()
	if subject == "" {
		return none, false, errCodeRecheck
	}
	pinConflict := errors.Is(s.checkEnvironmentSubject(subject, false), errEnvironmentIdentity)
	foreign := pinConflict || (!owns && subject != record.Account.Subject) || (a != nil && a.subject() != "" && subject != a.subject())
	if foreign {
		if a == nil && pinConflict && !list.Standard && len(list.Accounts) == 1 && list.Accounts[0].guestID() == guest {
			a = &list.Accounts[0]
		}
		notice := "这个账号的登录已在其他终端更改。原会话已停止，历史和账号绑定已保留。请先在账号管理中检查状态。"
		if owns {
			notice = "登录账号与此环境不符，会话已停止。请在「独立账号环境」打开对应环境，或在账号管理中检查状态。"
		}
		if !s.checkedLoginTarget(ctx, record, tab, notice) {
			return none, false, errCodeRecheck
		}
		if a != nil && a.guestID() == guest && !a.CodeUnlinked {
			a.Status, a.CheckedAt = "changed", time.Now().Unix()
			m.nextLoginRevision(guest)
			if guest == "default" {
				m.defaultChecked = time.Time{}
			}
			if err = s.saveClaudeAccounts(list); err != nil {
				// A failed disk write still must not leave a ready in-memory owner.
				m.blockedLogin.Store(a.ID, a.subject())
				diagnostics.Log("warn", "accounts", "unable to persist changed login status")
			}
		}
		return none, true, errCodeRecheck
	}
	if (a != nil && a.Status == "changed") || !s.checkedLoginTarget(ctx, record, tab, "") {
		return none, false, errCodeRecheck
	}
	if !owns {
		return claudeSelection{Subject: subject}, false, nil
	}
	selection, err := s.archiveCodeReading(ctx, &list, guest, reading)
	if errors.Is(err, errEnvironmentIdentity) || errors.Is(err, errEnvironmentShared) {
		return none, s.checkedLoginTarget(ctx, record, tab, "登录账号与此环境不符，会话已停止。请在「独立账号环境」打开对应环境。"), err
	}
	return selection, false, err
}

// Only an explicit fresh owner check can release a conflicted account. The
// old terminal stays closed: this grants a new launch, never queued input.
func (s *Server) recheckChangedLogin(parent context.Context, owner claudeAccount) error {
	epoch, ok := s.account.access()
	if !ok {
		return errClaudeAccessLost
	}
	ctx, cancel := context.WithTimeout(parent, claudeAccountProbeTimeout)
	stop := context.AfterFunc(epoch, cancel)
	defer func() { stop(); cancel() }()
	m := &s.claudeAccounts
	guest := owner.guestID()
	m.mu.Lock()
	rev := m.nextLoginRevision(guest)
	m.mu.Unlock()
	reading, err := s.probeCodeLogin(ctx, guest, owner.ID)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if ctx.Err() != nil || epoch.Err() != nil || rev != m.loginRevisions[guest] || reading.subject() == "" || reading.subject() != owner.subject() {
		return errCodeRecheck
	}
	list, err := s.loadClaudeAccounts()
	if err != nil {
		return err
	}
	a := list.find(owner.ID)
	if a == nil || a.Status != "changed" || a.CodeUnlinked || a.guestID() != guest || a.subject() != owner.subject() {
		return errCodeRecheck
	}
	if err = s.checkEnvironmentSubject(reading.subject(), false); err != nil {
		return err
	}
	return s.commitChangedLogin(&list, a, reading)
}

// Called with the registry locked after a fresh user-initiated check. This
// changes availability for new work only. No terminal is reopened.
func (s *Server) commitChangedLogin(list *claudeAccountList, a *claudeAccount, reading claudeGuestSnapshot) error {
	m := &s.claudeAccounts
	guest := a.guestID()
	if err := list.observe(a.ID, reading, time.Now()); err != nil {
		return err
	}
	if a.Status != "ready" {
		return errCodeRecheck
	}
	if a.UsageStatus == "identity_changed" {
		a.UsageStatus = ""
		a.UsageCheckedAt = 0
	}
	if err := s.saveClaudeAccounts(*list); err != nil {
		return err
	}
	delete(m.managedReauth, a.ID)
	m.nextLoginRevision(guest)
	m.blockedLogin.Delete(a.ID)
	if guest == "default" {
		m.defaultChecked = time.Time{}
	}
	return nil
}
