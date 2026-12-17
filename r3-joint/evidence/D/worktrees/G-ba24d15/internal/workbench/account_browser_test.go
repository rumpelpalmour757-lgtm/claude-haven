package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestAccountBrowserCanOnlyReuseSoleProfileBeforeLogin(t *testing.T) {
	s := testServer(t)
	const endpoint = "/api/<wsl-user>-account-browsers"
	if response := request(s, "POST", endpoint, "https://example.org", `{"label":"待核验"}`, true); response.Code != http.StatusForbidden {
		t.Fatalf("cross-origin browser profile creation: %d", response.Code)
	}
	// Neither an implicit default nor a pre-existing browser may gain a
	// second desktop via the browser endpoint.
	newBrowser := func() {
		t.Helper()
		w := request(s, "POST", endpoint, s.origin, `{"label":"个人"}`, true)
		if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), errEnvironmentShared.Error()) {
			t.Fatalf("created an additional browser: %d %s", w.Code, w.Body)
		}
	}
	newBrowser()
	if list, err := s.loadClaudeAccounts(); err != nil || len(list.Accounts) != 0 || !list.hasDefaultDesktop() {
		t.Fatal("unbound browser request changed the default", err)
	}
	// An existing, unverified browser can be reopened by its account ID.
	id := strings.Repeat("a", 24)
	draft := claudeAccount{ID: id, Source: "managed", Label: "工作", Number: 3, BrowserProfile: true, DesktopInstanceID: id}
	if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{draft}, DefaultDesktopRemoved: true}); err != nil {
		t.Fatal(err)
	}
	newBrowser()
	response := request(s, "POST", endpoint, s.origin, `{"account_id":"`+id+`"}`, true)
	var entry desktopEntry
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &entry) != nil ||
		!entry.BrowserProfile || entry.AccountBound || entry.Label != draft.Label || entry.Number != draft.Number || entry.AccountID != id || entry.ID != id {
		t.Fatalf("cannot reopen the stored browser: %d %s", response.Code, response.Body)
	}
	list, err := s.loadClaudeAccounts()
	if err != nil || len(list.Accounts) != 1 || list.PendingLogin != "" || list.desktopCount() != 1 || list.hasDefaultDesktop() {
		t.Fatal("the browser draft lost its exclusive slot", err)
	}
	selection, err := s.selectClaudeAccount("auto", false, "")
	if err != nil || selection.ID != "" {
		t.Fatal("unbound browser drafts changed the default Code launch")
	}
	account := list.find(id)
	if account == nil || account.Enabled || account.guestID() != id {
		t.Fatal("an unverified account became eligible for scheduling or lost its guest profile")
	}
	command, err := s.routeAccountCommand(context.Background(), account.ID, "true")
	if err != nil || !strings.Contains(command, "ACCOUNT_BROWSER="+accountBrowserOpener) ||
		!strings.Contains(command, "LOGIN_OWNER="+id) {
		t.Fatal("unbound Code authentication did not select the permanent browser")
	}
}

func TestAccountBrowserBindingPreservesExitAndProfile(t *testing.T) {
	s := testServer(t)
	id, node, otherID := strings.Repeat("a", 24), strings.Repeat("b", 24), strings.Repeat("c", 24)
	browser := claudeAccount{ID: id, Source: "managed", BrowserProfile: true, DesktopInstanceID: id, ProxyNodeID: node, Label: "工作"}
	other := claudeAccount{ID: otherID, Source: "managed", Email: "other@example.org", Organization: "example"}
	list := claudeAccountList{Accounts: []claudeAccount{browser, other}}
	duplicate := claudeGuestSnapshot{LoggedIn: true, Email: other.Email, Organization: other.Organization}
	if _, err := s.archiveCodeReading(context.Background(), &list, id, duplicate); !errors.Is(err, errAccountBrowserIdentity) {
		t.Fatal("Code accepted another account's identity in this browser")
	}
	if changed, dest, restart := list.bindDesktop(id, duplicate); !changed || dest != id || restart || list.Accounts[0].DesktopStatus != "identity_conflict" {
		t.Fatal("Desktop login conflict moved or restarted the account browser")
	}
	if err := s.saveClaudeAccounts(list); !errors.Is(err, errEnvironmentShared) {
		t.Fatalf("mixed browser registry persisted: %v", err)
	}
	list = claudeAccountList{DefaultDesktopRemoved: true, Accounts: []claudeAccount{browser}}
	snapshot := claudeGuestSnapshot{LoggedIn: true, Email: "work@example.org", Organization: "example"}
	if changed, dest, restart := list.bindDesktop(id, snapshot); !changed || dest != id || restart {
		t.Fatal("Desktop login did not bind the existing profile in place")
	}
	if err := s.archiveDefaultIfAvailable(t.Context(), &list, snapshot, time.Now(), true); err != nil {
		t.Fatal(err)
	}
	if err := s.saveClaudeAccounts(list); err != nil {
		t.Fatal(err)
	}
	list, err := s.loadClaudeAccounts()
	if err != nil || list.find(id) == nil || !list.find(id).CodeUnlinked || list.find(id).guestID() != id {
		t.Fatalf("default login discovery displaced the independent Code profile: %v", err)
	}
	if _, err := s.archiveCodeReading(t.Context(), &list, id, duplicate); !errors.Is(err, errEnvironmentIdentity) {
		t.Fatal("pinned browser accepted a different login", err)
	}
	if _, err := s.archiveCodeReading(t.Context(), &list, otherID, snapshot); err == nil {
		t.Fatal("another guest's Code login took over the independent profile")
	}
	selected, err := s.archiveCodeReading(context.Background(), &list, id, snapshot)
	if err != nil || selected.ID != id || selected.GuestID != id {
		t.Fatal("Code login did not use the account already bound by Desktop")
	}
	saved, err := s.loadClaudeAccounts()
	if err != nil {
		t.Fatal(err)
	}
	got := saved.find(id)
	if got == nil || got.Email != snapshot.Email || got.CodeUnlinked || !got.BrowserProfile ||
		got.ProxyNodeID != node || got.DesktopInstanceID != id || got.Label != browser.Label {
		t.Fatal("binding changed the saved Chromium directory, name or exit")
	}
}
