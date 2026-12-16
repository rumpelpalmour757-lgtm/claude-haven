package workbench

// Round-3 historical reproduction tests (group C: account identity binding
// and per-account network). Each test asserts the behaviour the historical
// review expected; a failure means the old finding still reproduces at the
// baseline. All identities, accounts and nodes are fictitious fixtures.

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/managedproxy"
)

// L-11: observeShellLogins reacts to a "changed" line from the guest watcher
// with exactly one call, s.inspectClaudeDefault(ctx, true), and ignores its
// result. The SSH stream itself has no seam, so this drives that same call
// in a pinned account environment with a live ordinary shell, then checks
// what the Code-terminal path does for a foreign identity: stop the session
// and take the owner out of allocation (markEnvironmentLoginChanged).
func TestR3Hist_L11_ShellForeignLoginStopsShell(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	s := environmentFixture(t, home, "a")
	owner := enrollObserved(t, s, observedAccount("owner@example.invalid"))
	shell := startControlledTerminal(t, &s.terminals, nil, false, "shell")
	t.Cleanup(s.terminals.close)
	if !s.terminals.hasLiveShell() {
		t.Fatal("setup: the ordinary shell is not live")
	}
	foreign := observedAccount("intruder@example.invalid")
	var probes []string
	var mu sync.Mutex
	s.claudeAccounts.probe = func(_ context.Context, guest string) (claudeGuestSnapshot, error) {
		mu.Lock()
		probes = append(probes, guest)
		mu.Unlock()
		return foreign, nil
	}
	// What observeShellLogins does on "changed" (shell_login_watch.go).
	_, _, inspectErr := s.inspectClaudeDefault(t.Context(), true)
	s.claudeAccounts.mu.Lock()
	recorded := s.claudeAccounts.defaultError
	s.claudeAccounts.mu.Unlock()
	t.Logf("probed guests=%v inspect err=%v recorded defaultError=%v", probes, inspectErr, recorded)

	stopped := false
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		shell.mu.Lock()
		stopped = shell.dismissed || shell.closed
		shell.mu.Unlock()
		if stopped {
			break
		}
	}
	list, err := s.loadClaudeAccounts()
	if err != nil {
		t.Fatal(err)
	}
	status := ""
	if a := list.find(owner.ID); a != nil {
		status = a.Status
	}
	t.Logf("after foreign login: shell stopped=%t liveShell=%t owner status=%q accounts=%d",
		stopped, s.terminals.hasLiveShell(), status, len(list.Accounts))
	if !errors.Is(inspectErr, errEnvironmentIdentity) {
		t.Fatalf("setup: expected the foreign identity to be rejected by the pin, got %v", inspectErr)
	}
	if !stopped {
		t.Error("REPRODUCED L-11: a foreign login in an ordinary shell is only recorded; the live shell keeps running")
	}
	if status != "changed" {
		t.Errorf("REPRODUCED L-11: the environment owner is not taken out of allocation (status %q, want \"changed\")", status)
	}
}

// L-13: the guest publishes null when it cannot read the Desktop identity,
// and desktop-inspection then omits "identity". reconcileDesktops skips a
// running Desktop whose identity is nil (or has no usable subject) instead of
// blocking it. A known foreign identity is the control: it is refused.
func TestR3Hist_L13_UnknownDesktopIdentityBlocks(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	cases := []struct {
		name     string
		identity *claudeGuestSnapshot
		control  bool
	}{
		{name: "identity_unreadable", identity: nil},
		{name: "identity_without_subject", identity: &claudeGuestSnapshot{LoggedIn: true, Email: "Intruder <intruder@example.invalid>", Organization: "d925ea0c-a17e-42da-88ae-eec3311313d2"}},
		{name: "control_foreign_identity", identity: &claudeGuestSnapshot{LoggedIn: true, Email: "intruder@example.invalid", Organization: "test"}, control: true},
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := environmentFixture(t, home, string("bcd"[i]))
			enrollObserved(t, s, observedAccount("owner@example.invalid"))
			list, err := s.loadClaudeAccounts()
			if err != nil || !list.hasDesktop("default") {
				t.Fatalf("setup: default Desktop is not registered: %v", err)
			}
			observed := map[string]desktopObservation{"default": {Running: true, Identity: c.identity}}
			err = s.reconcileDesktops(t.Context(), observed)
			t.Logf("reconcile err=%v running-after=%t", err, observed["default"].Running)
			if c.control {
				if !errors.Is(err, errEnvironmentIdentity) {
					t.Fatalf("control: a known foreign identity was not refused: %v", err)
				}
				return
			}
			if err == nil {
				t.Errorf("REPRODUCED L-13: a running Desktop whose identity is unknown passes the environment check (%s)", c.name)
			}
		})
	}
}

// L-14: changeAccountDesktop only checks the Code owner when the account's
// guest directory is not "default". In a pinned environment the first
// account is the default slot, so a start never probes who is signed in.
func TestR3Hist_L14_DefaultSlotDesktopStartProbesIdentity(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	s := environmentFixture(t, home, "e")
	owner := enrollObserved(t, s, observedAccount("owner@example.invalid"))
	if owner.guestID() != "default" {
		t.Fatalf("setup: expected the enrolled owner to use the default slot, got %q", owner.guestID())
	}
	var probes []string
	s.claudeAccounts.probe = func(_ context.Context, guest string) (claudeGuestSnapshot, error) {
		probes = append(probes, guest)
		return observedAccount("intruder@example.invalid"), nil
	}
	var actions []string
	s.desktopAction = func(_ context.Context, instance string, _ claudeAccount, action string) error {
		actions = append(actions, instance+":"+action)
		return nil
	}
	err := s.changeAccountDesktop(t.Context(), "default", owner, "start")
	t.Logf("default slot: err=%v probes=%v desktop actions=%v", err, probes, actions)
	if len(probes) == 0 {
		t.Error("REPRODUCED L-14: starting the default-slot Desktop does not probe the Code identity")
	}
	if !errors.Is(err, errEnvironmentIdentity) {
		t.Errorf("REPRODUCED L-14: start succeeded while the default login is a foreign identity (err=%v)", err)
	}

	// Control: the same call for a managed guest directory does probe.
	probes, actions = nil, nil
	managed := owner
	managed.Source, managed.ProfileID = "managed", strings.Repeat("f", 24)
	err = s.changeAccountDesktop(t.Context(), "default", managed, "start")
	t.Logf("control managed slot: err=%v probes=%v desktop actions=%v", err, probes, actions)
	if len(probes) == 0 || !errors.Is(err, errEnvironmentIdentity) {
		t.Fatalf("control: managed slot was not probed or not refused: %v %v", probes, err)
	}
}

func r3HistAccountServer(t *testing.T) (*Server, string, string) {
	t.Helper()
	s := testServer(t)
	store, err := managedproxy.Load(s.profile)
	if err != nil {
		t.Fatal(err)
	}
	node := store.Selected
	if !validClaudeID(node) {
		t.Fatalf("setup: fixture node id is not a valid account node id")
	}
	id := strings.Repeat("a", 24)
	list := claudeAccountList{Accounts: []claudeAccount{{ID: id, Source: "managed", Label: "A", Status: "ready", Enabled: true, Email: "a@example.invalid", Organization: "org-a"}}}
	if err := s.saveClaudeAccounts(list); err != nil {
		t.Fatal(err)
	}
	return s, id, node
}

// L-15: setAccountNode counts terminals and phone (mobile CLI) runs, but not
// a host `claude -p` task registered as a hostCLIUse, which the server itself
// counts as a running task in activeAccountRuns.
func TestR3Hist_L15_EgressSwitchRefusedWhileHostCLITaskRuns(t *testing.T) {
	s, id, node := r3HistAccountServer(t)
	body := `{"action":"update","id":"` + id + `","proxy_node_id":"` + node + `"}`

	// Control: a phone task blocks the switch.
	s.mobileCLI.mu.Lock()
	s.mobileCLI.active = map[string]*mobileRun{"turn-1": {cancel: func() {}, record: &mobileRecord{Account: claudeSelection{ID: id}}}}
	s.mobileCLI.mu.Unlock()
	w := request(s, "POST", "/api/claude-accounts", s.origin, body, true)
	t.Logf("control phone task: %d %s", w.Code, strings.TrimSpace(w.Body.String()))
	if w.Code != 409 {
		t.Fatalf("control: phone task did not block the switch: %d", w.Code)
	}
	s.mobileCLI.mu.Lock()
	s.mobileCLI.active = nil
	s.mobileCLI.mu.Unlock()

	use := &hostCLIUse{account: id, profile: id, cancel: func() {}}
	s.registerCLIUse(use)
	t.Cleanup(func() { s.mu.Lock(); delete(s.hostCLIUses, use); s.mu.Unlock() })
	running := s.activeAccountRuns()[id]
	w = request(s, "POST", "/api/claude-accounts", s.origin, body, true)
	list, _ := s.loadClaudeAccounts()
	saved := ""
	if a := list.find(id); a != nil {
		saved = a.ProxyNodeID
	}
	t.Logf("host CLI task: activeAccountRuns=%d http=%d node-changed=%t", running, w.Code, saved == node)
	if running != 1 {
		t.Fatalf("setup: host CLI task not counted by activeAccountRuns (%d)", running)
	}
	if w.Code != 409 || saved == node {
		t.Errorf("REPRODUCED L-15: egress switched while a host CLI task of the account is running (http %d)", w.Code)
	}
}

// L-16: the legacy desktop_dedicated_network field goes through list.change
// only; none of the running checks in setAccountNode apply to it.
func TestR3Hist_L16_LegacyDedicatedNetworkRefusedWhileRunning(t *testing.T) {
	s, id, node := r3HistAccountServer(t)
	s.terminals.sessions = map[string]*terminalSession{"work": {claudeAccountID: id, kind: "claude"}}
	t.Cleanup(func() { s.terminals.sessions = nil })

	w := request(s, "POST", "/api/claude-accounts", s.origin, `{"action":"update","id":"`+id+`","proxy_node_id":"`+node+`"}`, true)
	t.Logf("control proxy_node_id with live terminal: %d %s", w.Code, strings.TrimSpace(w.Body.String()))
	if w.Code != 409 {
		t.Fatalf("control: live terminal did not block the egress switch: %d", w.Code)
	}

	w = request(s, "POST", "/api/claude-accounts", s.origin, `{"action":"update","id":"`+id+`","desktop_dedicated_network":true}`, true)
	list, _ := s.loadClaudeAccounts()
	changed := false
	if a := list.find(id); a != nil {
		changed = a.DesktopDedicatedNetwork
	}
	t.Logf("legacy desktop_dedicated_network with live terminal: http=%d persisted=%t", w.Code, changed)
	if w.Code != 409 || changed {
		t.Errorf("REPRODUCED L-16: legacy dedicated-network setting changed while the account is running (http %d)", w.Code)
	}
}

// Acceptance-report L11: every setpriv that drops back from root in the
// offline identity probe should also set no-new-privs, as the online
// account namespace wrapper does. Static check of the generated script.
func TestR3Hist_AccL11_OfflineProbeNoNewPrivs(t *testing.T) {
	online := wrapAccountNamespace("ip netns exec net-x unshare -m", "", "true")
	offline := wrapOfflineAccountNamespace("true")
	check := func(script string) (total, missing int) {
		for rest := script; ; {
			i := strings.Index(rest, "setpriv ")
			if i < 0 {
				return
			}
			end := min(len(rest), i+160)
			segment := rest[i:end]
			if j := strings.Index(segment, "/bin/bash"); j > 0 {
				segment = segment[:j]
			} else if j := strings.Index(segment, " true"); j > 0 {
				segment = segment[:j]
			}
			total++
			if !strings.Contains(segment, "--no-new-privs") {
				missing++
			}
			rest = rest[i+len("setpriv "):]
		}
	}
	onTotal, onMissing := check(online)
	offTotal, offMissing := check(offline)
	rootDirect := strings.Contains(offline, "\"$(id -u)\" -eq 0") && strings.Contains(offline, "exec unshare -nm /bin/bash -c")
	t.Logf("online setpriv=%d without no-new-privs=%d; offline setpriv=%d without no-new-privs=%d; root branch runs without setpriv=%t",
		onTotal, onMissing, offTotal, offMissing, rootDirect)
	if onTotal == 0 || onMissing != 0 {
		t.Fatalf("control: online wrapper changed shape (%d/%d)", onMissing, onTotal)
	}
	if offTotal == 0 || offMissing != 0 {
		t.Errorf("CONFIRMED acceptance L11: %d of %d setpriv calls in the offline probe lack --no-new-privs", offMissing, offTotal)
	}
}
