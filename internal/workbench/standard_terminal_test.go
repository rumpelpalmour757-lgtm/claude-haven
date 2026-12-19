package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func standardTerminalAccounts(t *testing.T, s *Server) claudeAccountList {
	t.Helper()
	if err := s.enableStandardDesktops(); err != nil {
		t.Fatal(err)
	}
	list, err := s.loadClaudeAccounts()
	if err != nil || !list.Standard || list.Scheduling.SwitchPolicy != "wait" {
		t.Fatal("enrollment granted an unexpected transfer policy", list, err)
	}
	for _, name := range []string{"a", "b"} {
		list.Accounts = append(list.Accounts, claudeAccount{
			ID: strings.Repeat(name, 24), Label: name, Email: name + "@example.test",
			Source: "managed", Status: "ready", Enabled: true,
		})
	}
	if err := s.saveClaudeAccounts(list); err != nil {
		t.Fatal(err)
	}
	return list
}

func TestStandardTerminalScheduling(t *testing.T) {
	s := testServer(t)
	const path = "/api/claude-accounts"
	if resp := standardRequest(s, "GET", path, ""); resp.Code != 200 || strings.Contains(resp.Body.String(), `"terminal_handoff":true`) {
		t.Fatal("single profile advertised handoff", resp.Code, resp.Body)
	}
	list := standardTerminalAccounts(t, s)
	a, b := list.Accounts[0].ID, list.Accounts[1].ID
	for _, body := range []string{
		`{"action":"update","id":"` + a + `","handoff_group":" project "}`,
		`{"action":"update","id":"` + b + `","handoff_group":"project"}`,
		`{"action":"scheduling","scheduling":{"switch_policy":"allow"}}`,
		`{"action":"scheduling","scheduling":{"mode":"sequential"}}`,
		`{"action":"scheduling","scheduling":{"manual_usage_only":true}}`,
		`{"action":"scheduling","order":["` + b + `","` + a + `"]}`,
	} {
		resp := standardRequest(s, "POST", path, body)
		var panel claudePanel
		if resp.Code != 200 || json.Unmarshal(resp.Body.Bytes(), &panel) != nil || !panel.TerminalHandoff || panel.SingleDesktop {
			t.Fatal(body, resp.Code, resp.Body)
		}
	}
	for _, body := range []string{
		`{"action":"scheduling","order":["` + b + `","` + b + `"]}`,
		`{"action":"scheduling","scheduling":{"switch_policy":""}}`,
		`{"action":"scheduling"}`,
		`{"action":"update","id":"` + b + `","handoff_group":"bad\ngroup"}`,
	} {
		if resp := standardRequest(s, "POST", path, body); resp.Code != 409 {
			t.Fatal("unsafe update", body, resp.Code, resp.Body)
		}
	}
	loaded, err := s.loadClaudeAccounts()
	if err != nil || loaded.Scheduling.Mode != "sequential" || !loaded.Scheduling.ManualUsageOnly || loaded.Scheduling.SwitchPolicy != "allow" ||
		loaded.Accounts[0].ID != b || loaded.find(a).HandoffGroup != "project" || loaded.find(b).HandoffGroup != "project" {
		t.Fatal("partial update lost another setting", loaded, err)
	}
	pick, err := s.allocateClaudeAccount(loaded, "project", func(context.Context, []string) (map[string]claudeGuestQuota, error) { return nil, nil })
	if err != nil || pick.ID != b {
		t.Fatal("did not select first eligible account", pick, err)
	}
}

func TestStandardTerminalConsentAndResume(t *testing.T) {
	s, id, _ := metadataFixture(t)
	list := standardTerminalAccounts(t, s)
	for i := range list.Accounts {
		list.Accounts[i].HandoffGroup = "project"
	}
	if err := s.saveClaudeAccounts(list); err != nil {
		t.Fatal(err)
	}
	a, err := list.explicitCodeAccount(list.Accounts[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	b, err := list.explicitCodeAccount(list.Accounts[1].ID)
	if err != nil {
		t.Fatal(err)
	}
	record, err := s.mobileCLI.record(s.profile, id)
	if err != nil {
		t.Fatal(err)
	}
	record.Launcher, record.Account = "claude", a
	s.ready = true
	epoch, _ := s.account.access()
	ctx := context.WithValue(t.Context(), accountEpochKey{}, epoch)
	for _, tc := range []struct{ policy, failure, want string }{
		{"wait", "rate_limit", "手动确认"}, {"ask", "rate_limit", "手动确认"},
		{"allow", "overloaded", "手动确认"}, {"allow", "rate_limit", "尚未确认"},
	} {
		record.SwitchPolicy, record.AccountFailure = tc.policy, tc.failure
		if err := writePrivate(mobileRecordPath(s.profile, id), record); err != nil {
			t.Fatal(err)
		}
		err := s.switchClaudeAccount(ctx, id, claudeSwitchInput{RequestID: uuid.NewString(), SourceID: record.CLIID, Target: b.ID}, true)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatal("unexpected preflight", tc, err)
		}
	}
	// A verified exhausted account reaches the target probe. A different
	// identity must still leave the source session completely untouched.
	list.Accounts[0].Quota = &claudeQuota{FiveHour: &claudeWindow{UsedPercentage: 100, ResetsAt: time.Now().Add(time.Hour).Unix(), ObservedAt: time.Now().Unix()}}
	if err := s.saveClaudeAccounts(list); err != nil {
		t.Fatal(err)
	}
	s.claudeAccounts.probe = func(context.Context, string) (claudeGuestSnapshot, error) {
		return claudeGuestSnapshot{LoggedIn: true, Email: "another@example.test"}, nil
	}
	err = s.switchClaudeAccount(ctx, id, claudeSwitchInput{RequestID: uuid.NewString(), SourceID: record.CLIID, Target: b.ID}, true)
	if err == nil || !strings.Contains(err.Error(), "无法确认目标") {
		t.Fatal("unexpected target preflight", err)
	}
	stored, err := s.mobileCLI.record(s.profile, id)
	if err != nil || stored.Account != a || stored.Switch != nil || len(stored.Executions) != 0 {
		t.Fatal("preflight changed source", stored, err)
	}

	source := claudeExecution{CLIID: record.CLIID, Account: a, Config: "/guest/a"}
	record.CLIID, record.Account = uuid.NewString(), b
	record.Executions = []claudeExecution{source}
	record.Switch = &claudeAccountSwitch{ID: uuid.NewString(), Phase: "prepared", Source: source, TargetID: record.CLIID, Target: b}
	record.ResumeTranscript = "/guest/cli-account-switches/" + record.Switch.ID + "/history.jsonl"
	if err := s.checkEnvironmentResume(record); err != nil {
		t.Fatal("valid pending handoff blocked", err)
	}
	record.ResumeTranscript += "-stale"
	if err := s.checkEnvironmentResume(record); !errors.Is(err, errEnvironmentIdentity) {
		t.Fatal("stale transcript accepted", err)
	}
	record.ResumeTranscript = strings.TrimSuffix(record.ResumeTranscript, "-stale")
	list.Accounts[0].HandoffGroup = "other"
	if err := s.saveClaudeAccounts(list); err != nil {
		t.Fatal(err)
	}
	if err := s.checkEnvironmentResume(record); !errors.Is(err, errEnvironmentIdentity) {
		t.Fatal("revoked group accepted", err)
	}
}
