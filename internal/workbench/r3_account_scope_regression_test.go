package workbench

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestR3DefaultAccountScopeOwnershipStartupAndWrongIdentityRejection(t *testing.T) {
	ctx := context.Background()
	s := testServer(t)

	ownerID := strings.Repeat("d", 24)
	foreignID := strings.Repeat("e", 24)
	foreignDesktop := strings.Repeat("f", 24)

	ownerSnap := claudeGuestSnapshot{LoggedIn: true, Email: "default-alpha@example.invalid", Organization: "org-alpha"}
	foreignSnap := claudeGuestSnapshot{LoggedIn: true, Email: "foreign-beta@example.invalid", Organization: "org-beta"}

	owner := claudeAccount{
		ID:           ownerID,
		Source:       "default",
		Email:        ownerSnap.Email,
		Organization: ownerSnap.Organization,
		Label:        "默认测试账号",
		Enabled:      true,
		Status:       "ready",
	}
	if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{owner}}); err != nil {
		t.Fatalf("save default account: %v", err)
	}

	// 1. Identity ownership and confinement scope for default account.
	gotDesktop, err := s.soleEnvironmentDesktop()
	if err != nil || gotDesktop != "default" {
		t.Fatalf("soleEnvironmentDesktop() = (%q, %v), want (%q, nil)", gotDesktop, err, "default")
	}
	if err := s.allowEnvironmentDesktop("default"); err != nil {
		t.Fatalf("allowEnvironmentDesktop(default) unexpected error: %v", err)
	}
	if err := s.allowEnvironmentDesktop(foreignDesktop); !errors.Is(err, errEnvironmentShared) {
		t.Fatalf("allowEnvironmentDesktop(foreign) = %v, want errEnvironmentShared", err)
	}

	command, err := s.routeAccountCommand(ctx, ownerID, "claude --version")
	if err != nil {
		t.Fatalf("routeAccountCommand(default): %v", err)
	}
	if !strings.HasPrefix(command, "exec env ROUTE_COMMAND=") || !strings.Contains(command, " sudo -n --preserve-env=ROUTE_COMMAND,HOME,USER,LOGNAME,TERM unshare -m /bin/bash -c ") {
		t.Fatalf("default account command did not enter private mount namespace:\n%.300s", command)
	}
	confinedOrder(t, command, "--account", ownerID, "--profile", "default")
	if !strings.Contains(command, "LOGIN_OWNER="+ownerID) || strings.Contains(command, "ACCOUNT_BROWSER=") || !strings.Contains(command, "claude --version") {
		t.Fatalf("default account command lost LOGIN_OWNER=%s or command body", ownerID)
	}
	invocation := command[strings.Index(command, `exec python3 -I -c "$account_confine" `):]
	if strings.Contains(invocation, "--desktop") {
		t.Fatalf("default account confinement unexpectedly passed --desktop: %s", invocation)
	}

	// 2. Normal startup and resume under matching identity (or logged-out initial state).
	for _, snap := range []claudeGuestSnapshot{ownerSnap, {LoggedIn: false}} {
		s.claudeAccounts.probe = func(context.Context, string) (claudeGuestSnapshot, error) { return snap, nil }
		if err := s.checkDesktopCodeOwner(ctx, owner); err != nil {
			t.Fatalf("checkDesktopCodeOwner(loggedIn=%v) unexpected error: %v", snap.LoggedIn, err)
		}
	}
	var startedInstance, startedAction, startedAccountID string
	s.desktopAction = func(_ context.Context, instance string, acct claudeAccount, action string) error {
		startedInstance, startedAction, startedAccountID = instance, action, acct.ID
		return nil
	}
	if err := s.changeAccountDesktop(ctx, "default", owner, "start"); err != nil {
		t.Fatalf("normal default desktop startup failed: %v", err)
	}
	if startedInstance != "default" || startedAction != "start" || startedAccountID != ownerID {
		t.Fatalf("desktopAction got (%q, %q, %q), want (default, start, %s)", startedInstance, startedAction, startedAccountID, ownerID)
	}
	if err := s.checkEnvironmentResume(&mobileRecord{
		Account: claudeSelection{ID: ownerID, Subject: owner.subject(), GuestID: "default"},
	}); err != nil {
		t.Fatalf("matching default resume rejected: %v", err)
	}

	// 3. Wrong identity and multi-account rejection.
	s.claudeAccounts.probe = func(context.Context, string) (claudeGuestSnapshot, error) { return foreignSnap, nil }
	if err := s.checkDesktopCodeOwner(ctx, owner); !errors.Is(err, errEnvironmentIdentity) {
		t.Fatalf("checkDesktopCodeOwner(foreign) = %v, want errEnvironmentIdentity", err)
	}
	if _, _, err := s.inspectClaudeDefault(ctx, true); !errors.Is(err, errEnvironmentIdentity) {
		t.Fatalf("inspectClaudeDefault(foreign) = %v, want errEnvironmentIdentity", err)
	}
	foreign := claudeAccount{
		ID:           foreignID,
		Source:       "default",
		Email:        foreignSnap.Email,
		Organization: foreignSnap.Organization,
		Label:        "外部账号",
		Number:       2,
	}
	if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{foreign}}); !errors.Is(err, errEnvironmentIdentity) {
		t.Fatalf("replacing pinned owner with foreign account = %v, want errEnvironmentIdentity", err)
	}
	if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{owner, foreign}}); !errors.Is(err, errEnvironmentShared) {
		t.Fatalf("saving two accounts in one environment = %v, want errEnvironmentShared", err)
	}
	called := false
	s.desktopAction = func(context.Context, string, claudeAccount, string) error {
		called = true
		return nil
	}
	if err := s.changeAccountDesktop(ctx, foreignDesktop, owner, "start"); !errors.Is(err, errEnvironmentShared) {
		t.Fatalf("starting unauthorized desktop in default environment = %v, want errEnvironmentShared", err)
	}
	if called {
		t.Fatal("desktopAction ran despite unauthorized desktop rejection")
	}
	if _, err := s.routeAccountCommand(ctx, foreignID, "true"); err == nil {
		t.Fatal("routeAccountCommand admitted unknown foreign account ID")
	}
	for _, bad := range []claudeSelection{
		{ID: ownerID, Subject: foreignSnap.subject(), GuestID: "default"},
		{ID: foreignID, Subject: owner.subject(), GuestID: "default"},
		{ID: ownerID, Subject: owner.subject(), GuestID: foreignID},
	} {
		if err := s.checkEnvironmentResume(&mobileRecord{Account: bad}); !errors.Is(err, errEnvironmentIdentity) {
			t.Fatalf("checkEnvironmentResume(%+v) = %v, want errEnvironmentIdentity", bad, err)
		}
	}
}

func TestR3IndependentDesktopScopeOwnershipStartupAndWrongIdentityRejection(t *testing.T) {
	ctx := context.Background()
	id := strings.Repeat("a", 24)
	desktop := strings.Repeat("c", 24)
	foreignDesktop := strings.Repeat("f", 24)

	workSnap := claudeGuestSnapshot{LoggedIn: true, Email: "work-alpha@example.invalid", Organization: "org-work"}
	foreignSnap := claudeGuestSnapshot{LoggedIn: true, Email: "foreign-beta@example.invalid", Organization: "org-foreign"}

	// 1. Bound independent BrowserProfile Desktop environment.
	s := testServer(t)
	acct := claudeAccount{
		ID:                id,
		Source:            "managed",
		BrowserProfile:    true,
		DesktopInstanceID: desktop,
		Email:             workSnap.Email,
		Organization:      workSnap.Organization,
		Label:             "独立桌面测试",
		Enabled:           true,
		Status:            "ready",
	}
	if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{acct}, DefaultDesktopRemoved: true}); err != nil {
		t.Fatalf("save independent desktop account: %v", err)
	}

	gotDesktop, err := s.soleEnvironmentDesktop()
	if err != nil || gotDesktop != desktop {
		t.Fatalf("soleEnvironmentDesktop() = (%q, %v), want (%q, nil)", gotDesktop, err, desktop)
	}
	if err := s.allowEnvironmentDesktop(desktop); err != nil {
		t.Fatalf("allowEnvironmentDesktop(own desktop) unexpected error: %v", err)
	}
	for _, denied := range []string{"default", foreignDesktop} {
		if err := s.allowEnvironmentDesktop(denied); !errors.Is(err, errEnvironmentShared) {
			t.Fatalf("allowEnvironmentDesktop(%q) = %v, want errEnvironmentShared", denied, err)
		}
	}

	// BrowserProfile account must bind LOGIN_OWNER to DesktopInstanceID (not account ID) and set ACCOUNT_BROWSER.
	command, err := s.routeAccountCommand(ctx, id, "claude --version")
	if err != nil {
		t.Fatalf("routeAccountCommand(independent desktop): %v", err)
	}
	confinedOrder(t, command, "--account", id, "--profile", id, "--desktop", desktop)
	if !strings.Contains(command, "LOGIN_OWNER="+desktop) || !strings.Contains(command, "ACCOUNT_BROWSER="+accountBrowserOpener) {
		t.Fatalf("independent BrowserProfile desktop did not export LOGIN_OWNER=%s and ACCOUNT_BROWSER", desktop)
	}
	if strings.Contains(command, "LOGIN_OWNER="+id) {
		t.Fatalf("independent BrowserProfile desktop leaked account ID as LOGIN_OWNER")
	}

	// Normal startup succeeds when the guest Code probe matches the bound owner.
	var probedGuestID string
	s.claudeAccounts.probe = func(_ context.Context, guestID string) (claudeGuestSnapshot, error) {
		probedGuestID = guestID
		return workSnap, nil
	}
	var startedInstance, startedAction string
	s.desktopAction = func(_ context.Context, instance string, _ claudeAccount, action string) error {
		startedInstance, startedAction = instance, action
		return nil
	}
	if err := s.changeAccountDesktop(ctx, desktop, acct, "start"); err != nil {
		t.Fatalf("normal independent desktop startup failed: %v", err)
	}
	if probedGuestID != id || startedInstance != desktop || startedAction != "start" {
		t.Fatalf("startup observed probe=%q instance=%q action=%q, want (%s, %s, start)", probedGuestID, startedInstance, startedAction, id, desktop)
	}

	// Wrong identity in the managed guest directory must block desktop startup before launch.
	launchCalled := false
	s.desktopAction = func(context.Context, string, claudeAccount, string) error {
		launchCalled = true
		return nil
	}
	s.claudeAccounts.probe = func(context.Context, string) (claudeGuestSnapshot, error) { return foreignSnap, nil }
	if err := s.changeAccountDesktop(ctx, desktop, acct, "start"); !errors.Is(err, errEnvironmentIdentity) {
		t.Fatalf("startup with foreign guest login = %v, want errEnvironmentIdentity", err)
	}
	if launchCalled {
		t.Fatal("desktopAction ran despite foreign identity mismatch")
	}

	// Probe failure must fail closed and refuse startup.
	s.claudeAccounts.probe = func(context.Context, string) (claudeGuestSnapshot, error) {
		return claudeGuestSnapshot{}, errors.New("probe unreachable")
	}
	if err := s.changeAccountDesktop(ctx, desktop, acct, "start"); err == nil {
		t.Fatal("startup succeeded despite failed identity probe")
	}
	if launchCalled {
		t.Fatal("desktopAction ran despite failed identity probe")
	}

	// Wrong desktop instance ID (default or foreign) must be rejected before launch.
	s.claudeAccounts.probe = func(context.Context, string) (claudeGuestSnapshot, error) { return workSnap, nil }
	for _, denied := range []string{"default", foreignDesktop} {
		if err := s.changeAccountDesktop(ctx, denied, acct, "start"); !errors.Is(err, errEnvironmentShared) {
			t.Fatalf("changeAccountDesktop(%q, start) = %v, want errEnvironmentShared", denied, err)
		}
		if launchCalled {
			t.Fatalf("desktopAction ran for disallowed desktop %q", denied)
		}
	}

	// 2. Non-BrowserProfile managed account with DesktopInstanceID binds LOGIN_OWNER to account ID (no ACCOUNT_BROWSER).
	nonBrowserEnv := testServer(t)
	nonBrowser := claudeAccount{
		ID:                id,
		Source:            "managed",
		BrowserProfile:    false,
		DesktopInstanceID: desktop,
		Email:             workSnap.Email,
		Organization:      workSnap.Organization,
		Label:             "普通托管桌面",
	}
	if err := nonBrowserEnv.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{nonBrowser}, DefaultDesktopRemoved: true}); err != nil {
		t.Fatalf("save non-browser managed account: %v", err)
	}
	nonBrowserCmd, err := nonBrowserEnv.routeAccountCommand(ctx, id, "claude --version")
	if err != nil {
		t.Fatalf("routeAccountCommand(non-browser managed): %v", err)
	}
	confinedOrder(t, nonBrowserCmd, "--account", id, "--profile", id, "--desktop", desktop)
	if !strings.Contains(nonBrowserCmd, "LOGIN_OWNER="+id) || strings.Contains(nonBrowserCmd, "ACCOUNT_BROWSER=") {
		t.Fatalf("non-browser managed account did not bind LOGIN_OWNER=%s without ACCOUNT_BROWSER", id)
	}

	// 3. Unbound BrowserProfile draft: unlogged-in starts cleanly, unexpected logged-in identity is rejected.
	draftEnv := testServer(t)
	draft := claudeAccount{
		ID:                id,
		Source:            "managed",
		BrowserProfile:    true,
		DesktopInstanceID: desktop,
		Label:             "未绑定草稿桌面",
	}
	if err := draftEnv.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{draft}, DefaultDesktopRemoved: true}); err != nil {
		t.Fatalf("save browser draft: %v", err)
	}
	draftStarted := false
	draftEnv.desktopAction = func(context.Context, string, claudeAccount, string) error {
		draftStarted = true
		return nil
	}
	draftEnv.claudeAccounts.probe = func(context.Context, string) (claudeGuestSnapshot, error) {
		return claudeGuestSnapshot{LoggedIn: false}, nil
	}
	if err := draftEnv.changeAccountDesktop(ctx, desktop, draft, "start"); err != nil {
		t.Fatalf("unlogged-in browser draft startup failed: %v", err)
	}
	if !draftStarted {
		t.Fatal("expected unlogged-in browser draft startup to invoke desktopAction")
	}

	draftStarted = false
	draftEnv.claudeAccounts.probe = func(context.Context, string) (claudeGuestSnapshot, error) {
		return foreignSnap, nil
	}
	if err := draftEnv.changeAccountDesktop(ctx, desktop, draft, "start"); !errors.Is(err, errEnvironmentIdentity) {
		t.Fatalf("browser draft with unexpected logged-in identity = %v, want errEnvironmentIdentity", err)
	}
	if draftStarted {
		t.Fatal("desktopAction ran for browser draft with unexpected logged-in identity")
	}

	// 4. Malformed account scope IDs are rejected before entering confinement or routing.
	for _, bad := range []claudeAccount{
		{ID: "../" + strings.Repeat("a", 21), DesktopInstanceID: desktop},
		{ID: id, ProfileID: "short", DesktopInstanceID: desktop},
		{ID: strings.ToUpper(id), DesktopInstanceID: desktop},
	} {
		if _, err := confinedAccountCommand(bad, "true"); !errors.Is(err, errAccountScope) {
			t.Fatalf("confinedAccountCommand(%+v) = %v, want errAccountScope", bad, err)
		}
		if _, err := s.routeSelected(ctx, bad, "true"); !errors.Is(err, errAccountScope) {
			t.Fatalf("routeSelected(%+v) = %v, want errAccountScope", bad, err)
		}
	}
}
