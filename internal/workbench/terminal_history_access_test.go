package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestStandardTerminalHistoryChecksOwnerBeforeRead(t *testing.T) {
	for _, scenario := range []string{"changed", "removed", "same-label", "foreign-profile", "missing-binding"} {
		t.Run(scenario, func(t *testing.T) {
			s, id, project := metadataFixture(t)
			list := standardTerminalAccounts(t, s)
			original := list.Accounts[0]
			owner, err := list.explicitCodeAccount(original.ID)
			if err != nil {
				t.Fatal(err)
			}
			record, err := s.mobileCLI.record(s.profile, id)
			if err != nil {
				t.Fatal(err)
			}
			const marker = "synthetic-private-history"
			record.Account, record.Title, record.Launcher = owner, marker, "claude"
			record.Turns = []mobileTurn{{Text: marker}}
			record.GuestConfig = "/home/test/.local/share/workbench/claude-accounts/" + owner.GuestID + "/config"
			switch scenario {
			case "changed":
				list.Accounts[0].Status = "changed"
			case "removed":
				list.Accounts = list.Accounts[1:]
			case "same-label":
				list.Accounts[1].Label = list.Accounts[0].Label
				list.Accounts = list.Accounts[1:]
			case "foreign-profile":
				record.GuestConfig = "/home/test/.local/share/workbench/claude-accounts/" + list.Accounts[1].guestID() + "/config"
			case "missing-binding":
				record.Account = claudeSelection{GuestID: "default"}
			}
			if err := s.saveClaudeAccounts(list); err != nil {
				t.Fatal(err)
			}
			if err := writePrivate(mobileRecordPath(s.profile, id), record); err != nil {
				t.Fatal(err)
			}
			if err := s.checkEnvironmentResume(record); err == nil {
				t.Error("accepted unverified saved terminal")
			}
			for _, path := range []string{"/api/terminals/" + record.TerminalID + "/stream", "/api/terminals/" + record.TerminalID + "/stream?replay=1"} {
				response := request(s, "GET", path, s.origin, "", true)
				if response.Code != http.StatusForbidden {
					t.Errorf("unverified PTY replay allowed on %s: %d", path, response.Code)
				}
			}
			reply := request(s, "GET", "/api/terminals", s.origin, "", true)
			if reply.Code != http.StatusOK || strings.Contains(reply.Body.String(), marker) {
				t.Errorf("stale title exposed on terminal list: %d", reply.Code)
			}
			body, _ := json.Marshal(map[string]string{"id": id, "workspace": project})
			for _, base := range []string{"/api/cli/sessions", "/api/mobile/cli/sessions"} {
				result := request(s, "GET", base, s.origin, "", true)
				if result.Code != http.StatusOK || strings.Contains(result.Body.String(), marker) || strings.Contains(result.Body.String(), id) {
					t.Errorf("unverified session listed in %s: status=%d", base, result.Code)
				}
				for _, route := range []struct{ method, suffix, body string }{
					{"GET", "", ""}, {"POST", "/open", "{}"}, {"POST", "/account", `{"action":"inspect"}`},
					{"POST", "/metadata", `{"pinned":true}`},
				} {
					result := request(s, route.method, base+"/"+id+route.suffix, s.origin, route.body, true)
					if result.Code != http.StatusForbidden || strings.Contains(result.Body.String(), marker) {
						t.Errorf("%s%s was not denied before accessing history: %d", base, route.suffix, result.Code)
					}
				}
			}
			result := request(s, "POST", "/api/mobile/cli/sessions", s.origin, string(body), true)
			if result.Code != http.StatusForbidden || strings.Contains(result.Body.String(), marker) {
				t.Errorf("replayed creation exposed a cached transcript: status=%d", result.Code)
			}
			saved, err := s.mobileCLI.record(s.profile, id)
			if err != nil || saved.Pinned || saved.Title != marker || saved.Account != record.Account || len(saved.Turns) != 1 {
				t.Fatal("refusal altered the original session", err)
			}
			if scenario == "removed" {
				// Restore the verified original registration, even with a new label.
				original.Label = "renamed"
				list.Accounts = append(list.Accounts, original)
			}
			if scenario == "changed" || scenario == "removed" {
				list.find(owner.ID).Status = "ready"
				if err := s.saveClaudeAccounts(list); err != nil {
					t.Fatal(err)
				}
				if err := s.checkEnvironmentResume(record); err != nil {
					t.Fatal("verified owner could not return", err)
				}
				result = request(s, "POST", "/api/mobile/cli/sessions", s.origin, string(body), true)
				if result.Code != http.StatusOK || !strings.Contains(result.Body.String(), marker) {
					t.Errorf("verified owner lost original session: %d", result.Code)
				}
			}
		})
	}
}

func TestStandardTerminalRetryVerifiesFrozenSource(t *testing.T) {
	s, id, _ := metadataFixture(t)
	list := standardTerminalAccounts(t, s)
	for i := range list.Accounts {
		list.Accounts[i].HandoffGroup = "group"
	}
	if err := s.saveClaudeAccounts(list); err != nil {
		t.Fatal(err)
	}
	a, _ := list.explicitCodeAccount(list.Accounts[0].ID)
	b, _ := list.explicitCodeAccount(list.Accounts[1].ID)
	record, err := s.mobileCLI.record(s.profile, id)
	if err != nil {
		t.Fatal(err)
	}
	record.Launcher, record.Account, record.GuestConfig, record.Connection = "claude", a, "/home/test/.local/share/workbench/claude-accounts/"+a.GuestID+"/config", uuid.NewString()
	source := claudeExecution{CLIID: record.CLIID, Account: a, Config: record.GuestConfig}
	record.Switch = &claudeAccountSwitch{ID: uuid.NewString(), Phase: "preparing", Source: source, Target: b, TargetID: uuid.NewString(), Connection: record.Connection}
	if err := writePrivate(mobileRecordPath(s.profile, id), record); err != nil {
		t.Fatal(err)
	}
	s.ready = true
	epoch, _ := s.account.access()
	ctx := context.WithValue(t.Context(), accountEpochKey{}, epoch)
	sawSource := false
	s.claudeAccounts.probe = func(_ context.Context, guest string) (claudeGuestSnapshot, error) {
		if guest == a.GuestID {
			sawSource = true
		}
		return claudeGuestSnapshot{LoggedIn: true, Email: "b@example.test"}, nil
	}
	in := claudeSwitchInput{RequestID: record.Switch.ID, SourceID: source.CLIID, Target: b.ID, Confirm: true}
	err = s.switchClaudeAccount(ctx, id, in, false)
	if !sawSource || !errors.Is(err, errEnvironmentIdentity) {
		t.Fatalf("changed source not rejected before freezing: probed=%v, err=%v", sawSource, err)
	}
	stored, err := s.mobileCLI.record(s.profile, id)
	if err != nil || stored.Account != a || stored.Switch == nil || stored.Switch.Phase != "preparing" || stored.Switch.Error != "" || stored.CLIID != source.CLIID {
		t.Fatal("refused retry changed pending record", err)
	}
}

func TestCustomManagedTerminalRetainsLaunchOwner(t *testing.T) {
	s := testServer(t)
	list := standardTerminalAccounts(t, s)
	owner, err := list.explicitCodeAccount(list.Accounts[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	f := newControlledTerminal()
	close(f.waitRelease)
	defer s.terminals.close()
	session, err := s.terminals.startSessionWithPTY(nil, "/project", "claude", owner, nil, func() (terminalPTY, error) { return f, nil })
	if err != nil {
		t.Fatal(err)
	}
	if err := s.checkTerminalReplay(session); err != nil {
		t.Fatalf("original owner: %v", err)
	}
	list.Accounts[0].Status = "changed"
	if err := s.saveClaudeAccounts(list); err != nil {
		t.Fatal(err)
	}
	if err := s.checkTerminalReplay(session); !errors.Is(err, errCodeRecheck) {
		t.Fatalf("changed identity still in registry: %v", err)
	}
	list.Accounts = list.Accounts[1:]
	if err := s.saveClaudeAccounts(list); err != nil {
		t.Fatal(err)
	}
	if err := s.checkTerminalReplay(&terminalSession{claudeAccountID: owner.ID}); !errors.Is(err, errEnvironmentIdentity) {
		t.Fatalf("legacy terminal still carries its old account ID: %v", err)
	}
	for _, id := range []string{"", "isolated-session"} {
		session.mu.Lock()
		session.sharedID = id
		session.mu.Unlock()
		if err := s.checkTerminalReplay(session); !errors.Is(err, errEnvironmentIdentity) {
			t.Fatalf("expected owner mismatch for %q, got %v", id, err)
		}
	}
	for _, kind := range []string{"shell", "claude-login"} {
		if err := s.checkTerminalReplay(&terminalSession{kind: kind}); err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
	}
}
