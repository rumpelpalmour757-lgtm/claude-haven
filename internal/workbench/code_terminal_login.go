package workbench

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/diagnostics"
)

// A Code terminal can start with the official login flow. Each invocation
// owns a fresh guest directory, even if another terminal is logging in.
func (s *Server) startCodeLogin(input terminalRequest, expectedID string) (*terminalSession, error) {
	epoch, unlocked := s.account.access()
	if !unlocked {
		return nil, errClaudeAccessLost
	}
	var err error
	input.Workspace, err = s.projectWorkspace(input.Workspace)
	if err != nil {
		return nil, err
	}
	ctx, done, err := s.beginActivity(epoch)
	if err != nil {
		return nil, err
	}
	draft := claudeSelection{ID: expectedID, GuestID: randomToken()[:24]}
	existingProfile := false
	if expectedID != "" {
		a, err := s.accountForRoute(expectedID)
		if err != nil {
			done()
			return nil, err
		}
		if a.BrowserProfile || a.Source == "managed" && !a.CodeUnlinked && a.Email != "" {
			draft.GuestID = a.guestID()
			existingProfile = true
		}
	}
	login, err := s.createTerminalLocked(terminalRequest{Kind: "claude-login", Workspace: input.Workspace, loginDraft: &draft, requestContext: input.requestContext})
	if err != nil {
		done()
		return nil, err
	}
	go func() {
		defer done()
		select {
		case <-ctx.Done():
			return
		case <-login.done:
		}
		if !login.replaceable() {
			// Dismissing the tab ends its PTY without starting a replacement.
			if !existingProfile {
				s.discardUnusedClaudeProfile(ctx, draft.GuestID)
			}
			return
		}
		login.mu.Lock()
		if existingProfile && !login.exitOK {
			login.loginNotice = "本次登录未完成。"
			login.mu.Unlock()
			return
		}
		login.loginNotice = "正在确认登录账号…"
		login.mu.Unlock()
		check, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		selected, err := s.verifiedCodeAccount(check, draft.GuestID, expectedID)
		if selected.ID == "" && !existingProfile {
			s.discardUnusedClaudeProfile(ctx, draft.GuestID)
		}
		if err == nil && selected.ID == "" {
			err = errors.New("未完成 Claude 登录")
		}
		if err == nil && expectedID != "" && selected.ID != expectedID {
			err = errors.New("登录身份与所选账号不同，请重新选择启动账号")
		}
		if err == nil {
			// Admission within the same operation and unlock epoch as an
			// ordinary terminal. Replacement reuses the existing tab and slot.
			s.op.Lock()
			input.ClaudeAccountID = selected.ID
			input.afterLogin = login
			input.requestContext = context.WithValue(ctx, accountEpochKey{}, epoch)
			if ctx.Err() != nil || !login.replaceable() {
				s.op.Unlock()
				return
			}
			_, err = s.createTerminalLocked(input)
			s.op.Unlock()
		}
		if err != nil && ctx.Err() == nil {
			login.mu.Lock()
			login.loginNotice = err.Error()
			login.mu.Unlock()
		}
	}()
	return login, nil
}

type codeLoginHint struct {
	Stamp   string `json:"stamp"`
	Subject string `json:"subject"`
	Owner   string `json:"owner"`
}

type codeLoginObservation struct {
	stamp          string
	current        codeLoginHint
	connection     string
	nextTry        time.Time
	pendingBinding codeLoginHint
	// The identity sequence taken before current was read from the guest
	// (claudeAccountManager.identitySeq); 0 when the caller set current
	// itself, and then the check takes one when it starts.
	hintSeq uint64
}

// Terminal links and keyboard /login are the native-browser fallback. Two
// concurrent claims for one physical profile leave ownership unconfirmed.
func (m *terminalManager) ownsLoginRequest(owner *terminalSession, guest string, unbound bool) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	claimed, sibling := false, false
	for _, t := range m.sessions {
		t.mu.Lock()
		physical := t.physicalProfile
		if physical == "" {
			physical = "default"
		}
		sameProfile := t.kind == "claude" && physical == guest && !t.closed && !t.conversationEnded
		if t != owner && sameProfile {
			sibling = true
		}
		recent := sameProfile && !t.loginRequested.IsZero() && time.Since(t.loginRequested) < 15*time.Minute
		t.mu.Unlock()
		if recent {
			if t != owner {
				return false
			}
			claimed = true
		}
	}
	return claimed || unbound && !sibling
}

func (s *Server) acceptLoginHint(ctx context.Context, record *mobileRecord, subject string) (bool, error) {
	query := map[string]any{"connection": record.Connection, "cli_id": record.CLIID, "config": record.GuestConfig, "subject": subject}
	var reply struct {
		OK *bool `json:"ok"`
	}
	if err := s.runCLIChannel(ctx, "account-binding", query, &reply); err != nil {
		return false, err
	}
	if reply.OK == nil {
		return false, errors.New("登录确认结果缺失")
	}
	return *reply.OK, nil
}

// A probe can outlive /clear, a reconnect, or an archive. Seal input while
// discovery is excluded, then let the caller drain the PTY without any
// locks. Caller holds conversationMu.
func (s *Server) markChangedLoginClosedLocked(ctx context.Context, record *mobileRecord, terminal *terminalSession, notice string) bool {
	s.mobileCLI.mu.Lock()
	defer s.mobileCLI.mu.Unlock()
	current, err := s.mobileCLI.record(s.profile, record.ID)
	if err != nil || current.Archived || current.Deleted || current.CLIID != record.CLIID ||
		current.Connection != record.Connection || current.TerminalID != record.TerminalID ||
		current.Account != record.Account || s.recordTerminal(current) != terminal {
		return false
	}
	terminal.mu.Lock()
	defer terminal.mu.Unlock()
	if ctx.Err() != nil || terminal.conversationEnded || terminal.sharedID != record.ID ||
		terminal.connectionID != record.Connection || terminal.claudeAccountID != record.Account.ID {
		return false
	}
	terminal.closed = true
	terminal.loginNotice = notice
	return true
}

// A foreign login replaced the owner's credentials in this environment's
// login directory. Take the owner out of allocation, so the list no longer
// reports it ready; a later reading of the original identity marks it ready
// again. Caller holds conversationMu.
//
// A reading of the same account's own directory that started after the check
// started (since) and confirmed it is newer evidence: the stale conflict must not overwrite it. The check and
// the status change run under one hold of claudeAccounts.mu, the lock every
// confirmation is recorded under, so no confirmation can land between them.
// It reports whether the conflict still applies. An unbound session
// (accountID "") has no account to mark and is never treated as stale.
func (s *Server) markEnvironmentLoginChanged(accountID string, since uint64) bool {
	if accountID == "" {
		return true
	}
	m := &s.claudeAccounts
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.confirmedSince(accountID, since) {
		return false
	}
	list, err := s.loadClaudeAccounts()
	if err != nil {
		return true
	}
	a := list.find(accountID)
	if a == nil {
		return true
	}
	m.withdrawIdentity(a.ID, since)
	if a.Status == "changed" {
		return true
	}
	a.Status, a.CheckedAt = "changed", time.Now().Unix()
	if err = s.saveClaudeAccounts(list); err != nil {
		diagnostics.Log("warn", "accounts", fmt.Sprintf("mark changed login failed err=%v", err))
	}
	return true
}

// Apply an identity conflict found by the auth status check that started at
// since. The decision is made once, under conversationMu and then
// claudeAccounts.mu (the existing order, as in accountForRoute): if the
// owner was confirmed by a reading that started after since, nothing changes
// (stale is true) and the caller leaves the hint pending and reads the
// environment again on the next monitor tick. Otherwise the owner is marked changed in the same critical
// section and the session is sealed before conversationMu is released. A
// confirmation that arrives after that decision is a later event: it may
// mark the owner ready again, but the session it read for already stopped,
// which errs on the side of not running a foreign login. sealed reports
// whether the session was sealed; the caller drains its PTY without locks.
func (s *Server) stopEnvironmentLoginConflict(ctx context.Context, record *mobileRecord, terminal *terminalSession, since uint64) (stale, sealed bool) {
	// Read before conversationMu: the pin and the account list are files.
	notice := "登录账号与此环境不符，会话已停止。" + s.currentPinNote(nil)
	s.conversationMu.Lock()
	defer s.conversationMu.Unlock()
	if !s.markEnvironmentLoginChanged(record.Account.ID, since) {
		return true, false
	}
	return false, s.markChangedLoginClosedLocked(ctx, record, terminal, notice)
}

// A check that did not start the login found another identity in the
// session's directory. The session ran while that identity held its login,
// so it is always sealed (when it is still the session the check read for)
// with the stop notice, plus the pin hint in a pinned profile (coordinator
// ruling 10). Whether the bound account is also withdrawn is a separate
// decision, made only when the session runs in the account's own login
// directory:
//   - That directory is read once more first. A fresh foreign reading, a
//     failed one, or an owner reading that is not newer than a withdrawal
//     (a check that started after the re-read found a foreign login)
//     withdraws the account, as the reading this check started with does.
//   - A fresh reading of the owner keeps it confirmed when the session's
//     terminal, or another Haven terminal of this directory, opened a login
//     since the check started: the owner logged in again, and the re-read
//     records that login.
//   - A fresh reading of the owner that nothing in Haven explains holds the
//     owner for a re-check: it is withdrawn as of the check's start, so the
//     next reading that started later (another conversation's check, a
//     panel refresh, the default login check) confirms it again, and a
//     reading recorded since the check started already did (confirmedSince
//     in markEnvironmentLoginChanged). Sealing removes this session's
//     monitor, so leaving the owner plain ready here would leave nothing to
//     withdraw it if the foreign login came back (coordinator ruling 11).
//
// The withdrawal applies only when the stopped session is still current
// (the check read the login this session runs on now, not one a reconnect or
// a newer terminal has since left behind). started is when the check began
// reading. It reports whether the session was sealed; the caller drains its
// PTY without locks.
func (s *Server) stopForeignLogin(ctx context.Context, record *mobileRecord, terminal *terminalSession, guest string, since uint64, started time.Time) bool {
	own := record.Account.ID != "" && s.accountGuestID(record.Account.ID) == guest
	withdraw, hold := own, false
	if own {
		// No lock is held while the guest answers.
		again := s.claudeAccounts.beginIdentityRead()
		reading, err := s.probeCodeLogin(ctx, guest, record.Account.ID)
		if err == nil && ctx.Err() == nil && reading.subject() != "" {
			switch {
			case s.terminals.loginRequestedSince(terminal, guest, started):
				bound, withdrawn := s.confirmBoundReadingState(record.Account, guest, reading, again)
				if bound && !withdrawn {
					withdraw = false
				} else {
					since = again
				}
			case !s.boundIdentityReading(record.Account, reading):
				since = again
			default:
				hold = true
				diagnostics.Log("warn", "accounts", fmt.Sprintf("foreign login reading followed by an owner reading without a Haven login; owner held for a re-check conversation=%s connection=%s", record.ID, record.Connection))
			}
		}
	}
	notice := "这个账号的登录已在其他终端更改。原会话已停止，历史和账号绑定已保留。" + s.currentPinNote(nil)
	s.conversationMu.Lock()
	defer s.conversationMu.Unlock()
	if !s.markChangedLoginClosedLocked(ctx, record, terminal, notice) {
		return false
	}
	if withdraw && s.markEnvironmentLoginChanged(record.Account.ID, since) && hold {
		s.claudeAccounts.holdForRecheck(record.Account.ID, since)
	}
	return true
}

// Whether the session's own terminal, or another open Claude terminal in
// this login directory, opened a login (/login or a login link) after t.
func (m *terminalManager) loginRequestedSince(own *terminalSession, guest string, t time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, session := range m.sessions {
		session.mu.Lock()
		physical := session.physicalProfile
		if physical == "" {
			physical = "default"
		}
		requested := session.kind == "claude" && (session == own || physical == guest && !session.closed) && session.loginRequested.After(t)
		session.mu.Unlock()
		if requested {
			return true
		}
	}
	return false
}

// Whether reading is the identity of the account sel is bound to, allowed in
// this environment. It records nothing.
func (s *Server) boundIdentityReading(sel claudeSelection, reading claudeGuestSnapshot) bool {
	subject := reading.subject()
	if sel.ID == "" || subject == "" {
		return false
	}
	m := &s.claudeAccounts
	m.mu.Lock()
	defer m.mu.Unlock()
	list, err := s.loadClaudeAccounts()
	if err != nil {
		return false
	}
	a := list.find(sel.ID)
	return a != nil && !a.CodeUnlinked && a.subject() == subject && s.checkEnvironmentSubject(subject, false) == nil
}

// The login directory of a registered account, or "" when it is not
// registered.
func (s *Server) accountGuestID(id string) string {
	m := &s.claudeAccounts
	m.mu.Lock()
	defer m.mu.Unlock()
	list, err := s.loadClaudeAccounts()
	if err != nil {
		return ""
	}
	if a := list.find(id); a != nil {
		return a.guestID()
	}
	return ""
}

// A login hint that shows the identity this session is already bound to is
// accepted without a probe. It is still an observation: record it in the
// identity order (seq was taken before the hint was read), so a check that
// started earlier and returns a conflict later is stale. Only an owner that
// is ready can be accepted this way; one that a conflict withdrew is read
// again, which also restores it when the login is the owner again.
func (s *Server) acceptBoundIdentity(sel claudeSelection, guest string, seq uint64) bool {
	if sel.ID == "" {
		// The pinned owner's login without a registered account (its card
		// was removed): there is no account state to order.
		return true
	}
	m := &s.claudeAccounts
	m.mu.Lock()
	defer m.mu.Unlock()
	list, err := s.loadClaudeAccounts()
	if err != nil {
		return false
	}
	a := list.find(sel.ID)
	if a == nil || a.Status != "ready" || a.CodeUnlinked || a.subject() != sel.Subject {
		return false
	}
	// The hint was read from the session's login directory. Only a reading
	// of the account's own directory confirms it; a session bound to the
	// account in another directory is accepted, but confirms nothing.
	if a.guestID() == guest {
		m.confirmIdentity(a.ID, seq)
	}
	return true
}

// A check that did not start the login reads the session's directory. When
// that reading is the identity of the account the session is bound to, the
// login did not move the session to anyone else: it is the same account,
// verified or not yet. A reading of the account's own directory then counts
// like any verified reading (it restores a withdrawn owner and orders
// against older conflicts). It reports whether the reading is the bound
// account's identity.
func (s *Server) confirmBoundReading(sel claudeSelection, guest string, reading claudeGuestSnapshot, start uint64) bool {
	bound, _ := s.confirmBoundReadingState(sel, guest, reading, start)
	return bound
}

// confirmBoundReading, which also reports whether the reading is older than
// the latest withdrawal of the account's own directory (withdrawn): a login
// check that started at or after this reading found another identity there.
// Such a reading is the bound identity but confirms nothing.
func (s *Server) confirmBoundReadingState(sel claudeSelection, guest string, reading claudeGuestSnapshot, start uint64) (bound, withdrawn bool) {
	subject := reading.subject()
	if sel.ID == "" || subject == "" {
		return false, false
	}
	m := &s.claudeAccounts
	m.mu.Lock()
	defer m.mu.Unlock()
	list, err := s.loadClaudeAccounts()
	if err != nil {
		return false, false
	}
	a := list.find(sel.ID)
	if a == nil || a.CodeUnlinked || a.subject() != subject || s.checkEnvironmentSubject(subject, false) != nil {
		return false, false
	}
	if a.guestID() != guest {
		return true, false
	}
	if a.Status != "ready" {
		if mark := m.identityWithdrawn[a.ID]; mark != 0 && start <= mark {
			return true, true
		}
		if list.observe(a.ID, reading, time.Now()) != nil || a.Status != "ready" {
			return true, false
		}
		if err := s.saveClaudeAccounts(list); err != nil {
			diagnostics.Log("warn", "accounts", fmt.Sprintf("confirm bound login failed err=%v", err))
			return true, false
		}
	}
	m.confirmIdentity(a.ID, start)
	return true, false
}

// One reading of the session's login directory for observeCodeLogin. since
// is the identity sequence taken before it. conflict reports another
// identity: an environment conflict on the owner path, and on the other
// path a reading that is neither the bound account nor the session's
// identity.
func (s *Server) readSessionLogin(ctx context.Context, record *mobileRecord, guest string, owns bool) (result claudeSelection, conflict bool, since uint64, err error) {
	// Taken before the check reads anything, so only readings that start
	// after it can make its conflict stale.
	since = s.claudeAccounts.beginIdentityRead()
	if owns {
		result, err = s.verifiedCodeAccount(ctx, guest, record.Account.ID)
		conflict = errors.Is(err, errEnvironmentIdentity) || errors.Is(err, errEnvironmentShared)
		return result, conflict, since, err
	}
	// A sibling may share this CLI directory. Another process cannot take over this session.
	reading, err := s.probeCodeLogin(ctx, guest, record.Account.ID)
	result.Subject = reading.subject()
	if err != nil || ctx.Err() != nil || result.Subject == "" {
		return result, false, since, err
	}
	if s.confirmBoundReading(record.Account, guest, reading, since) {
		result.ID = record.Account.ID
		return result, false, since, nil
	}
	return result, result.Subject != record.Account.Subject, since, nil
}

// Ordinary monitor ticks compare a file version alongside the existing CLI
// view. Only a different OAuth identity starts an official auth status check.
func (s *Server) observeCodeLogin(ctx context.Context, view mobileSession, state *codeLoginObservation) bool {
	return s.observeCodeLoginWithConfirmation(ctx, view, state, s.acceptLoginHint)
}

func (s *Server) observeCodeLoginWithConfirmation(ctx context.Context, view mobileSession, state *codeLoginObservation, accept func(context.Context, *mobileRecord, string) (bool, error)) bool {
	hint := state.current
	seq := state.hintSeq
	state.hintSeq = 0
	if state.pendingBinding != hint {
		state.pendingBinding = codeLoginHint{}
	}
	if hint.Stamp == "" || hint.Stamp == state.stamp {
		return false
	}
	if hint.Subject == "" {
		state.stamp = hint.Stamp
		return false
	}
	m := &s.mobileCLI
	m.mu.Lock()
	record, err := m.record(s.profile, view.ID)
	if err == nil {
		// An active record can be updated in place while the guest answers.
		snapshot := *record
		record = &snapshot
	}
	m.mu.Unlock()
	if err != nil || record.Launcher != "claude" || record.Connection != state.connection {
		return true
	}
	guest := record.Account.GuestID
	if guest == "" {
		guest = "default"
	}
	if hint.Subject == record.Account.Subject && state.pendingBinding != hint {
		if seq == 0 {
			seq = s.claudeAccounts.beginIdentityRead()
		}
		if s.acceptBoundIdentity(record.Account, guest, seq) {
			state.stamp = hint.Stamp
			return false
		}
	}
	if time.Now().Before(state.nextTry) {
		return true
	}
	state.nextTry = time.Now().Add(time.Minute)
	terminal := s.recordTerminal(record)
	if terminal == nil {
		return true
	}
	owns := record.Connection != "" && hint.Owner == record.Connection || hint.Owner == "" && s.terminals.ownsLoginRequest(terminal, guest, record.Account.ID == "")
	started := time.Now()
	result, conflict, since, err := s.readSessionLogin(ctx, record, guest, owns)
	if conflict && owns {
		// A reading that started after this check may already have
		// confirmed the owner; then nothing changes and the hint stays
		// pending. Read again on the next monitor tick rather than after
		// nextTry, so a foreign login that is still there is stopped
		// without a one-minute window.
		stale, sealed := s.stopEnvironmentLoginConflict(ctx, record, terminal, since)
		if stale {
			state.nextTry = time.Time{}
		}
		if sealed {
			terminal.close()
		}
		return true
	}
	if err != nil || ctx.Err() != nil || result.Subject == "" || result.Subject != hint.Subject {
		return true
	}
	if conflict {
		// Another terminal or program logged a different identity into this
		// session's directory.
		if s.stopForeignLogin(ctx, record, terminal, guest, since, started) {
			terminal.close()
			state.stamp = hint.Stamp
		}
		return true
	}
	sameLogin := result.Subject == record.Account.Subject && (!owns || result.ID == record.Account.ID)
	if !sameLogin {
		if !s.op.TryLock() {
			state.nextTry = time.Time{}
			return true
		}
		defer s.op.Unlock()
	}
	// Discovery can reassign this PTY while the guest is answering. Check the
	// owner again and serialize the resulting writes with discovery.
	s.conversationMu.Lock()
	defer s.conversationMu.Unlock()
	if ctx.Err() != nil || s.recordTerminal(record) != terminal {
		return true
	}
	if sameLogin {
		return s.finishCodeBinding(ctx, record, terminal, state, accept)
	}
	from, err := s.accountForRoute(record.Account.ID)
	if err != nil {
		return true
	}
	to, err := s.accountForRoute(result.ID)
	if err != nil {
		return true
	}
	m.mu.Lock()
	current, err := m.record(s.profile, view.ID)
	if err != nil || current.Connection != record.Connection || current.Account != record.Account || current.Archived || current.Deleted || ctx.Err() != nil {
		m.mu.Unlock()
		return true
	}
	// History and the running CLI stay in the physical login directory;
	// new terminals for this identity use its canonical registry directory.
	result.GuestID = guest
	current.Account, current.AccountLabel = result, to.Label
	current.changed()
	err = writePrivate(mobileRecordPath(s.profile, current.ID), current)
	if err == nil && m.catalog != nil {
		m.catalog[current.ID] = current.summary()
	}
	m.mu.Unlock()
	if err != nil {
		return true
	}
	terminal = s.recordTerminal(current)
	if terminal != nil {
		terminal.mu.Lock()
		matches := terminal.connectionID == record.Connection && terminal.sharedID == record.ID
		if matches {
			terminal.loginRequested = time.Time{}
			terminal.claudeAccountID = result.ID
			terminal.claudeAccountSource = "managed"
			if guest == "default" {
				terminal.claudeAccountSource = "default"
			}
			if from.ProxyNodeID != to.ProxyNodeID {
				terminal.loginNotice = "账号出口已改变，请重新打开会话以使用该账号的出口。"
			}
		}
		terminal.mu.Unlock()
		if matches && from.ProxyNodeID != to.ProxyNodeID {
			terminal.close()
		}
	}
	if from.ProxyNodeID == to.ProxyNodeID {
		s.finishCodeBinding(ctx, current, terminal, state, accept)
	} else {
		state.stamp = hint.Stamp
	}
	return true
}

// The local owner may already be recorded when the reply is lost. Keep
// monitoring that exact hint until the guest gives a definitive answer.
func (s *Server) finishCodeBinding(ctx context.Context, record *mobileRecord, terminal *terminalSession, state *codeLoginObservation, accept func(context.Context, *mobileRecord, string) (bool, error)) bool {
	hint := state.current
	accepted, err := accept(ctx, record, hint.Subject)
	if err != nil || ctx.Err() != nil {
		state.pendingBinding = hint
		return true
	}
	state.pendingBinding = codeLoginHint{}
	if !accepted && terminal != nil && s.recordTerminal(record) == terminal {
		terminal.mu.Lock()
		closeOwner := !terminal.conversationEnded && terminal.connectionID == record.Connection &&
			terminal.sharedID == record.ID && terminal.claudeAccountID == record.Account.ID
		if closeOwner {
			terminal.closed = true
			terminal.loginNotice = "已确认新账号。请重新打开会话以应用登录。"
		}
		terminal.mu.Unlock()
		if closeOwner {
			terminal.close()
		}
	}
	state.stamp = hint.Stamp
	return !accepted
}
