package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lee-xeo/Claude-Cage/internal/cage"
)

func TestAccountEnvironmentSharedProjectVsUnintendedLeakAndRelogin(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	a := environmentFixture(t, home, "a")
	b := environmentFixture(t, home, "b")
	acctA := enrollObserved(t, a, observedAccount("alice@example.invalid"))
	acctB := enrollObserved(t, b, observedAccount("bob@example.invalid"))

	// Explicitly authorized shared host directory is visible to both environments
	// and points to the same host file, while private environment directories stay isolated.
	sharedDir := filepath.Join(home, "shared-project")
	if err := os.MkdirAll(sharedDir, 0700); err != nil {
		t.Fatal(err)
	}
	sharedFile := filepath.Join(sharedDir, "collab.txt")
	if err := os.WriteFile(sharedFile, []byte("shared-content"), 0600); err != nil {
		t.Fatal(err)
	}
	gotA, err := validateWorkspace(sharedDir, a.profile)
	if err != nil {
		t.Fatalf("environment A denied explicit shared dir: %v", err)
	}
	gotB, err := validateWorkspace(sharedDir, b.profile)
	if err != nil {
		t.Fatalf("environment B denied explicit shared dir: %v", err)
	}
	if gotA != gotB {
		t.Fatalf("explicit shared dir resolved differently: %q vs %q", gotA, gotB)
	}

	// Private artifacts (profiles, transfer dirs, downloads) must never cross environments.
	if err := a.prepareEnvironment(); err != nil {
		t.Fatal(err)
	}
	if err := b.prepareEnvironment(); err != nil {
		t.Fatal(err)
	}
	downloadA := SavedDownload{
		ID:   "11111111-1111-4111-8111-111111111111",
		Name: "alice-report.pdf",
		Path: filepath.Join(cage.EnvironmentDir(a.profile), "Downloads", "alice-report.pdf"),
	}
	if err := rememberDownload(a.profile, downloadA, true); err != nil {
		t.Fatal(err)
	}
	resB := request(b, "GET", "/api/browser/files/saved", "", "", true)
	if resB.Code != http.StatusOK || strings.Contains(resB.Body.String(), "alice-report.pdf") || strings.Contains(resB.Body.String(), downloadA.ID) {
		t.Fatalf("environment B saw environment A download: %d %s", resB.Code, resB.Body.String())
	}

	// Logout + re-login on A preserves A's binding and rejects B's identity.
	if err := a.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{}}); err != nil {
		t.Fatal(err)
	}
	a.claudeAccounts.probe = func(context.Context, string) (claudeGuestSnapshot, error) {
		return observedAccount("bob@example.invalid"), nil
	}
	if _, _, err := a.inspectClaudeDefault(t.Context(), true); !errors.Is(err, errEnvironmentIdentity) {
		t.Fatalf("environment A allowed foreign re-login after removal: %v", err)
	}
	a.claudeAccounts.probe = func(context.Context, string) (claudeGuestSnapshot, error) {
		return observedAccount("alice@example.invalid"), nil
	}
	if _, _, err := a.inspectClaudeDefault(t.Context(), true); err != nil {
		t.Fatalf("environment A rejected original owner re-login: %v", err)
	}

	// Locking A blocks protected routes on A without affecting B.
	a.account.lock()
	if w := request(a, "GET", "/api/<wsl-user>-accounts", "", "", true); w.Code != http.StatusLocked {
		t.Fatalf("locked environment A served <wsl-user>-accounts: %d", w.Code)
	}
	if w := request(b, "GET", "/api/<wsl-user>-accounts", "", "", true); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), acctB.ID) || strings.Contains(w.Body.String(), acctA.Email) {
		t.Fatalf("locking A disrupted B or leaked A: %d %s", w.Code, w.Body.String())
	}
}

func TestDesktopStartBlockedWhenGuestUpdateRequired(t *testing.T) {
	s := testServer(t)
	s.guestUpdateRequired = true

	if err := s.startClaudeDesktop(); err == nil || !strings.Contains(err.Error(), "更新") {
		t.Fatalf("default desktop started while guestUpdateRequired=true: %v", err)
	}

	id := strings.Repeat("a", 24)
	if err := s.saveClaudeAccounts(claudeAccountList{
		DefaultDesktopRemoved: true,
		Accounts:              []claudeAccount{{ID: id, Source: "managed", Email: "a@example.invalid", Organization: "org", DesktopInstanceID: id}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.changeAccountDesktop(t.Context(), id, claudeAccount{ID: id, DesktopInstanceID: id}, "start"); err == nil || !strings.Contains(err.Error(), "更新") {
		t.Fatalf("account desktop started while guestUpdateRequired=true: %v", err)
	}
	if err := s.runDesktopAppSession(t.Context(), desktopAppTarget{id: id}, "start"); err == nil || !strings.Contains(err.Error(), "更新") {
		t.Fatalf("plugin desktop app started while guestUpdateRequired=true: %v", err)
	}
}

func TestBrowserDownloadNameRejectsCrossPlatformDangerousNames(t *testing.T) {
	valid := []string{"report.txt", "中文报告 2026.pdf", "archive.tar.gz", "notes"}
	for _, name := range valid {
		if !browserDownloadName(name) {
			t.Errorf("valid download name rejected: %q", name)
		}
	}
	invalid := []string{
		"", ".", "..", "a/b", `a\b`, "a:b", "x<y>.txt", `a"b.txt`, "a|b.txt", "a?b.txt", "a*b.txt",
		"photo\u202Egnp.exe", "bad\x7fname.txt", "c1\u0085name.txt",
		"CON", "con", "PRN", "AUX", "NUL", "nul.txt", "COM1", "com9.exe", "LPT1.pdf",
		"a.exe.", "a.exe ", "report. ",
	}
	for _, name := range invalid {
		if browserDownloadName(name) {
			t.Errorf("dangerous download name accepted: %q", name)
		}
	}
}

func TestDesktopCatalogAndAccountsConsistentOnQuarantine(t *testing.T) {
	s := testServer(t)
	// Mixed default + named desktop conflict must be quarantined consistently across all endpoints.
	mixed := claudeAccountList{
		Accounts: []claudeAccount{
			{ID: strings.Repeat("a", 24), Source: "managed", Email: "a@example.invalid", Organization: "org", DesktopInstanceID: strings.Repeat("a", 24)},
		},
	}
	if err := writePrivate(filepath.Join(s.profile, "<wsl-user>-accounts.json"), mixed); err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{"/api/desktop-instances", "/api/<wsl-user>-accounts"} {
		w := request(s, "GET", route, "", "", true)
		var out map[string]any
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &out) != nil || out["legacy_conflict"] != true {
			t.Fatalf("%s did not report legacy_conflict: %d %s", route, w.Code, w.Body.String())
		}
	}
	if _, err := s.selectClaudeAccount("", false, ""); !errors.Is(err, errEnvironmentShared) {
		t.Fatalf("CLI account selection did not quarantine mixed profile: %v", err)
	}
}
