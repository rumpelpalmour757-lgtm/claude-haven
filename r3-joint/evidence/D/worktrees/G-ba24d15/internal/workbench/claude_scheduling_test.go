package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestEffectiveSwitchPolicyUsesGlobalWhenUnset(t *testing.T) {
	if got := effectiveSwitchPolicy("allow", "wait"); got != "allow" {
		t.Fatal("explicit session policy", got)
	}
	if got := effectiveSwitchPolicy("", "allow"); got != "allow" {
		t.Fatal("empty session policy", got)
	}
	if got := effectiveSwitchPolicy("wait", "allow"); got != "wait" {
		t.Fatal("explicit wait", got)
	}
	if got := effectiveSwitchPolicy("", ""); got != "" {
		t.Fatal("both empty", got)
	}
}

func TestInheritedSwitchPolicyKeepsTerminalAuthorization(t *testing.T) {
	previous := &mobileRecord{mobileSession: mobileSession{SwitchPolicy: "allow", mobileSummary: mobileSummary{ID: "old"}}}
	terminal := newTerminalSession(nil)
	terminal.sharedID = "old"
	sessions := map[string]*mobileRecord{"old": previous}
	if got := inheritedSwitchPolicy(terminal, sessions, "new"); got != "allow" {
		t.Fatal(got)
	}
	if got := inheritedSwitchPolicy(terminal, sessions, "old"); got != "" {
		t.Fatal("current session inherited from itself", got)
	}
	terminal.sharedID = ""
	if got := inheritedSwitchPolicy(terminal, sessions, "new"); got != "" {
		t.Fatal("detached terminal inherited a policy", got)
	}
	terminal.sharedID = "missing"
	if got := inheritedSwitchPolicy(terminal, sessions, "new"); got != "" {
		t.Fatal("missing session inherited a policy", got)
	}
	previous.SwitchPolicy = "nope"
	terminal.sharedID = "old"
	if got := inheritedSwitchPolicy(terminal, sessions, "new"); got != "" {
		t.Fatal("invalid policy was copied", got)
	}
	if got := inheritedSwitchPolicy(nil, sessions, "new"); got != "" {
		t.Fatal("unbound discovery inherited a policy", got)
	}
}

func TestClaudeAutomaticSwitchRequiresQuotaAndConsent(t *testing.T) {
	s, id, _ := metadataFixture(t)
	s.ready = true
	a, b := strings.Repeat("a", 24), strings.Repeat("b", 24)
	list := claudeAccountList{Accounts: []claudeAccount{{ID: a, Label: "A", Email: "a@example.test", Enabled: true, Status: "ready"}}}
	if err := s.saveClaudeAccounts(list); err != nil {
		t.Fatal(err)
	}
	record, err := s.mobileCLI.record(s.profile, id)
	if err != nil {
		t.Fatal(err)
	}
	record.Launcher = "<wsl-user>"
	owner := claudeSelection{a, a, claudeIdentityHash("a@example.test", "")}
	record.Account = owner
	epoch, _ := s.account.access()
	ctx := context.WithValue(context.Background(), accountEpochKey{}, epoch)
	// Old sessions may still carry consent. Even a verified rate limit and an
	// explicit confirmation cannot transfer history to a different account.
	for _, scenario := range []struct {
		policy, failure string
		exhausted       bool
	}{
		{"ask", "rate_limit", false}, {"allow", "overloaded", false}, {"allow", "rate_limit", false}, {"allow", "rate_limit", true},
	} {
		if scenario.exhausted {
			list.Accounts[0].Quota = &claudeQuota{FiveHour: &claudeWindow{UsedPercentage: 100, ResetsAt: time.Now().Add(time.Hour).Unix(), ObservedAt: time.Now().Unix()}}
			if err := s.saveClaudeAccounts(list); err != nil {
				t.Fatal(err)
			}
		}
		record.SwitchPolicy, record.AccountFailure = scenario.policy, scenario.failure
		if err := writePrivate(mobileRecordPath(s.profile, id), record); err != nil {
			t.Fatal(err)
		}
		for _, automatic := range []bool{true, false} {
			err := s.switchClaudeAccount(ctx, id, claudeSwitchInput{SourceID: record.CLIID, Target: b, Confirm: true}, automatic)
			if !errors.Is(err, errEnvironmentShared) {
				t.Fatal(scenario, automatic, err)
			}
			stored, err := s.mobileCLI.record(s.profile, id)
			if err != nil || stored.Switch != nil || stored.Account != owner || stored.CLIID != record.CLIID || len(stored.Executions) > 0 {
				t.Fatal("preflight changed ownership", err)
			}
		}
	}
	for _, policy := range []string{"allow", "ask"} {
		response := request(s, "POST", "/api/cli/sessions/"+id+"/account", s.origin, `{"action":"policy","policy":"`+policy+`"}`, true)
		if response.Code != 409 || !strings.Contains(response.Body.String(), errEnvironmentShared.Error()) {
			t.Fatal("accepted session switch policy", policy, response.Code, response.Body.String())
		}
	}
}

func TestClaudeSchedulingModesAndPersistence(t *testing.T) {
	s := testServer(t)
	a, b := strings.Repeat("a", 24), strings.Repeat("b", 24)
	list := claudeAccountList{Accounts: []claudeAccount{{ID: a, Label: "A", Enabled: true, Status: "ready", Email: "a@example.test"}, {ID: b, Label: "B", Enabled: true, Status: "ready", Email: "b@example.test"}}}
	if err := s.saveClaudeAccounts(list); !errors.Is(err, errEnvironmentShared) {
		t.Fatal("mixed scheduling registry", err)
	}
	// Preserve pure scheduler coverage for legacy lists without authorizing
	// a multi-account registry in a live controller.
	if id := pickClaudeAccount(list, map[string]int{a: 2}, nil, "", "", time.Now()); id != b {
		t.Fatal("balance ignored occupancy", id)
	}
	list.Scheduling.Mode = "sequential"
	list.Accounts[0], list.Accounts[1] = list.Accounts[1], list.Accounts[0]
	if id := pickClaudeAccount(list, map[string]int{b: 3}, nil, "", "", time.Now()); id != b {
		t.Fatal("sequential did not keep priority", id)
	}
	list.Accounts[0].Quota = &claudeQuota{FiveHour: &claudeWindow{UsedPercentage: 100, ResetsAt: time.Now().Add(time.Hour).Unix(), ObservedAt: time.Now().Unix()}}
	if id := pickClaudeAccount(list, nil, nil, "", "", time.Now()); id != a {
		t.Fatal("exhausted account selected", id)
	}
	if err := s.saveClaudeAccounts(claudeAccountList{Accounts: list.Accounts[1:]}); err != nil {
		t.Fatal(err)
	}
	loaded, err := s.loadClaudeAccounts()
	if err != nil || loaded.Scheduling.Mode != "balanced" || loaded.Scheduling.SwitchPolicy != "wait" {
		t.Fatal("unsafe defaults", loaded, err)
	}
	change := func(policy string, order []string, want int) {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"action": "scheduling", "scheduling": claudeScheduling{Mode: "sequential", SwitchPolicy: policy}, "order": order})
		response := request(s, "POST", "/api/<wsl-user>-accounts", s.origin, string(body), true)
		if response.Code != want {
			t.Fatalf("policy=%s order=%v: %d %s", policy, order, response.Code, response.Body.String())
		}
	}
	change("allow", []string{a}, 409)
	change("wait", []string{b, a}, 409)
	change("wait", []string{b}, 409)
	change("wait", []string{a, a}, 409)
	loaded, err = s.loadClaudeAccounts()
	if err != nil || loaded.Scheduling.Mode != "balanced" || loaded.Scheduling.SwitchPolicy != "wait" || len(loaded.Accounts) != 1 || loaded.Accounts[0].ID != a {
		t.Fatal("refused changes altered owner", loaded, err)
	}
	change("wait", []string{a}, 200)
	loaded, err = s.loadClaudeAccounts()
	if err != nil || loaded.Scheduling.Mode != "sequential" || loaded.Scheduling.SwitchPolicy != "wait" || len(loaded.Accounts) != 1 || loaded.Accounts[0].ID != a {
		t.Fatal(loaded, err)
	}
}

func TestClaudeSwitchGroupAndDurableBinding(t *testing.T) {
	a, b := strings.Repeat("a", 24), strings.Repeat("b", 24)
	list := claudeAccountList{Accounts: []claudeAccount{{ID: a, Label: "A", Email: "a@example.test", Enabled: true, Status: "ready"}, {ID: b, Label: "B", Email: "b@example.test", Enabled: true, Status: "ready"}}}
	record := &mobileRecord{Account: claudeSelection{ID: a, GuestID: a, Subject: claudeIdentityHash("a@example.test", "")}}
	if len(switchCandidates(list, record)) != 0 {
		t.Fatal("ungrouped history escaped")
	}
	for i := range list.Accounts {
		list.Accounts[i].HandoffGroup = "personal"
	}
	if got := switchCandidates(list, record); len(got) != 1 || got[0].ID != b {
		t.Fatal(got)
	}
	list.Accounts[1].HandoffGroup = "company"
	if len(switchCandidates(list, record)) != 0 {
		t.Fatal("organization boundary escaped")
	}
	list.Accounts[1].HandoffGroup = "personal"
	record.Account.Subject = "changed"
	if len(switchCandidates(list, record)) != 0 {
		t.Fatal("stale source identity accepted")
	}
	record.Switch = &claudeAccountSwitch{ID: "receipt", Phase: "starting", Source: claudeExecution{Config: "private-config"}, Target: claudeSelection{Subject: "private-subject"}}
	raw, _ := json.Marshal(record.snapshot())
	if strings.Contains(string(raw), "private-") {
		t.Fatal("internal authentication binding exposed", string(raw))
	}
}
