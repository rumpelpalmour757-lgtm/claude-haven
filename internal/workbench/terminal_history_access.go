package workbench

import "strings"

// Guest paths are reported by the CLI, not by the host OS. A directory
// belonging to a removed account must never be treated as the default login.
func normalizedTerminalConfig(config string) string {
	return strings.TrimRight(strings.ReplaceAll(config, "\\", "/"), "/")
}

func terminalConfigProfile(config string) string {
	config = normalizedTerminalConfig(config)
	if _, tail, managed := strings.Cut(config, "/claude-accounts/"); managed {
		id, suffix, ok := strings.Cut(tail, "/")
		if !ok || !validClaudeID(id) || suffix != "config" {
			return "invalid"
		}
		return id
	}
	if strings.HasSuffix(config, "/.claude") {
		return "default"
	}
	return ""
}

// Keep only the binding, not turns or private paths, in the in-memory catalog.
// The registry can change while a cached session is idle or archived.
type terminalHistoryBinding struct {
	owner            claudeSelection
	profile          string
	source           claudeSelection
	pending, invalid bool
}

func (record *mobileRecord) historyBinding() terminalHistoryBinding {
	b := terminalHistoryBinding{owner: record.Account, profile: terminalConfigProfile(record.GuestConfig)}
	if record.ResumeTranscript != "" || record.Switch != nil && record.Switch.Phase != "completed" && record.Switch.Phase != "preparing" {
		b.pending = true
		if !validHandoffReceipt(record) {
			b.invalid = true
		} else {
			b.source = record.Switch.Source.Account
		}
	}
	return b
}

func (list claudeAccountList) checkHistoryOwner(sel claudeSelection) error {
	var a *claudeAccount
	if sel.ID == "" {
		if sel.GuestID != "" && sel.GuestID != "default" {
			return errEnvironmentIdentity
		}
		if sel.Subject == "" {
			return nil
		}
		a = list.bySubject(sel.Subject)
	} else {
		a = list.find(sel.ID)
		if a == nil || sel.GuestID != a.guestID() && sel.GuestID != "default" {
			return errEnvironmentIdentity
		}
	}
	if a == nil || sel.Subject == "" || sel.Subject != a.subject() {
		return errEnvironmentIdentity
	}
	if a.Status == "changed" || a.CodeUnlinked {
		return errCodeRecheck
	}
	return nil
}

func (list claudeAccountList) checkHistoryBinding(b terminalHistoryBinding) error {
	if b.pending {
		if !list.Standard {
			return errEnvironmentShared
		}
		if b.invalid || !list.validHandoffAccounts(b.source, b.owner) {
			return errEnvironmentIdentity
		}
	}
	if b.profile != "" && b.profile != nativeCLIProfile(b.owner) {
		return errEnvironmentIdentity
	}
	return list.checkHistoryOwner(b.owner)
}

func (s *Server) historyRegistry() (claudeAccountList, error) {
	s.claudeAccounts.mu.Lock()
	defer s.claudeAccounts.mu.Unlock()
	return s.loadClaudeAccounts()
}

// Never hold mobileCLI.mu while acquiring the registry lock.
func (s *Server) checkTerminalHistory(b terminalHistoryBinding) error {
	s.claudeAccounts.mu.Lock()
	defer s.claudeAccounts.mu.Unlock()
	list, err := s.loadClaudeAccounts()
	if err != nil {
		return err
	}
	if err := list.checkHistoryBinding(b); err != nil {
		return err
	}
	if b.owner.ID == "" && b.owner.Subject != "" {
		return s.checkEnvironmentSubject(b.owner.Subject, false)
	}
	return nil
}

// Reconnecting to a PTY can replay its previous output before any new
// input. Check the same saved binding for both the modern and legacy streams.
func (s *Server) checkTerminalReplay(terminal *terminalSession) error {
	terminal.mu.Lock()
	id, connection := terminal.sharedID, terminal.connectionID
	kind := terminal.kind
	owner := claudeSelection{ID: terminal.claudeAccountID, GuestID: terminal.physicalProfile, Subject: terminal.launchSubject}
	terminal.mu.Unlock()
	if !mobileID(id) {
		// Custom commands need the same registry check as shared CLI records.
		// A login can still be establishing its identity. For everything
		// else, a saved account binding takes precedence over the kind.
		if kind == "claude-login" || owner == (claudeSelection{}) {
			return nil
		}
		if err := s.checkTerminalHistory(terminalHistoryBinding{owner: owner}); err != nil {
			return err
		}
		terminal.mu.Lock()
		defer terminal.mu.Unlock()
		if terminal.sharedID != id || terminal.connectionID != connection || terminal.claudeAccountID != owner.ID || terminal.physicalProfile != owner.GuestID {
			return errEnvironmentIdentity
		}
		return nil
	}
	m := &s.mobileCLI
	m.mu.Lock()
	record, err := m.record(s.profile, id)
	var binding terminalHistoryBinding
	if err == nil {
		if record.Deleted || record.Archived || record.TerminalID != terminal.id || record.Connection != connection {
			err = errEnvironmentIdentity
		} else {
			binding = record.historyBinding()
		}
	}
	m.mu.Unlock()
	if err != nil {
		return errEnvironmentIdentity
	}
	if err = s.checkTerminalHistory(binding); err != nil {
		return err
	}
	terminal.mu.Lock()
	defer terminal.mu.Unlock()
	if terminal.sharedID != id || terminal.connectionID != connection {
		return errEnvironmentIdentity
	}
	return nil
}
