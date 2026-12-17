package workbench

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

// The helper's source travels inside each command; it must be the reviewed
// file, and its heredoc must not end early.
func TestAccountConfineHelperIsEmbeddedWhole(t *testing.T) {
	source, err := os.ReadFile("account-confine.py")
	if err != nil {
		t.Fatal(err)
	}
	if accountConfineHelper != string(source) || accountConfineHelper == "" {
		t.Fatal("the embedded helper differs from account-confine.py")
	}
	for _, line := range strings.Split(accountConfineHelper, "\n") {
		if line == "ACCOUNT_CONFINE" {
			t.Fatal("the helper contains its own heredoc terminator")
		}
	}
}

// confinedOrder checks that a wrapped account command masks the services
// first, then runs the confinement helper for exactly this account, and only
// then lets setpriv drop to the work user for good.
func confinedOrder(t *testing.T, wrapped string, args ...string) {
	t.Helper()
	mask := strings.Index(wrapped, "/run/dbus/system_bus_socket")
	group := strings.Index(wrapped, "getent group wbacct-"+args[1]+" >/dev/null || groupadd --system wbacct-"+args[1]+" ")
	helper := strings.Index(wrapped, `exec python3 -I -c "$account_confine" `)
	drop := strings.Index(wrapped, `setpriv --reuid="$SUDO_UID" --regid="$SUDO_GID" --keep-groups --no-new-privs /bin/bash`)
	if mask < 0 || group < mask || helper < group || drop < helper {
		t.Fatalf("masks, account group, helper and privilege drop are not in order (%d, %d, %d, %d):\n%.400s", mask, group, helper, drop, wrapped)
	}
	// Only the helper, which sets the groups itself, may keep them.
	if strings.Count(wrapped, "--keep-groups") != 1 || strings.Contains(wrapped, "--init-groups") {
		t.Fatal("the confined privilege drop keeps groups it did not set")
	}
	if !strings.Contains(wrapped, "Confine one Claude account") {
		t.Fatal("the helper's source is not part of the command")
	}
	line := wrapped[helper:drop]
	want := `--uid "$SUDO_UID" --gid "$SUDO_GID" --group "$account_gid" ` + strings.Join(args, " ") + " -- "
	if !strings.Contains(line, want) {
		t.Fatalf("helper arguments %q do not contain %q", line, want)
	}
	if strings.Count(wrapped, "exec setpriv") != 0 {
		t.Fatal("a second, unconfined privilege drop remains")
	}
}

// G0/F2/F4: an account on the shared network used to run its terminal, CLI
// and jobs directly as the work user, with every other account's data,
// sockets and processes in reach. It now gets the same masks as an account
// with its own exit, plus the confinement helper.
func TestSharedNetworkAccountCommandIsConfined(t *testing.T) {
	// An environment holds one account at a time: each case has its own.
	s := testServer(t)
	id, desktop := strings.Repeat("a", 24), strings.Repeat("c", 24)
	accounts := []claudeAccount{{ID: id, Source: "managed", BrowserProfile: true, DesktopInstanceID: desktop, Label: "工作"}}
	if err := s.saveClaudeAccounts(claudeAccountList{Accounts: accounts, DefaultDesktopRemoved: true}); err != nil {
		t.Fatal(err)
	}
	command, err := s.routeAccountCommand(context.Background(), id, "<wsl-user> --version")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(command, "exec env ROUTE_COMMAND=") || !strings.Contains(command, " sudo -n --preserve-env=ROUTE_COMMAND,HOME,USER,LOGNAME,TERM unshare -m /bin/bash -c ") {
		t.Fatalf("the shared-network command does not enter a private mount namespace:\n%.300s", command)
	}
	confinedOrder(t, command, "--account", id, "--profile", id, "--desktop", desktop)
	// An account signed in through its browser owns sign-ins by its Desktop.
	if !strings.Contains(command, "LOGIN_OWNER="+desktop) || !strings.Contains(command, "<wsl-user> --version") {
		t.Fatal("the account's own command was lost")
	}
	// The account kept on the default login keeps ~/.<wsl-user>, still confined.
	s = testServer(t)
	defaultAccount := strings.Repeat("d", 24)
	accounts = []claudeAccount{{ID: defaultAccount, Source: "default", Email: "default@example.invalid", Label: "默认"}}
	if err := s.saveClaudeAccounts(claudeAccountList{Accounts: accounts}); err != nil {
		t.Fatal(err)
	}
	command, err = s.routeAccountCommand(context.Background(), defaultAccount, "true")
	if err != nil {
		t.Fatal(err)
	}
	confinedOrder(t, command, "--account", defaultAccount, "--profile", "default")
	// The helper's source, sent with the command, names the option itself:
	// only its arguments count.
	start := strings.Index(command, `exec python3 -I -c "$account_confine" `)
	end := strings.Index(command[start:], " -- ")
	if end < 0 || strings.Contains(command[start:start+end], "--desktop") {
		t.Fatalf("an account without its own Desktop kept a Desktop folder: %q", command[start:start+max(end, 0)])
	}
}

// An account with its own exit runs in net-<id> with the same helper; an
// account whose IDs cannot be confined never reaches its network or runs.
func TestRoutedAccountCommandIsConfined(t *testing.T) {
	id, desktop := strings.Repeat("a", 24), strings.Repeat("c", 24)
	scope, err := claudeAccount{ID: id, ProfileID: strings.Repeat("e", 24), DesktopInstanceID: desktop}.confinement()
	if err != nil {
		t.Fatal(err)
	}
	wrapped := wrapAccountNamespace("ip netns exec net-"+id+" unshare -m", accountTimezoneEnvironment("Europe/Berlin"), "true", scope)
	confinedOrder(t, wrapped, "--account", id, "--profile", strings.Repeat("e", 24), "--desktop", desktop)
	if setup := strings.Index(wrapped, `mount --bind "$account_environment"`); setup < 0 || setup > strings.Index(wrapped, "$account_confine") {
		t.Fatal("the region setup no longer runs before the helper")
	}
	s := testServer(t)
	for _, bad := range []claudeAccount{
		{ID: "../" + strings.Repeat("a", 21), ProxyNodeID: strings.Repeat("b", 24)},
		{ID: id, ProfileID: "x", ProxyNodeID: strings.Repeat("b", 24)},
		{ID: strings.ToUpper(id), ProxyNodeID: strings.Repeat("b", 24)},
	} {
		if _, err := s.routeSelected(context.Background(), bad, "true"); !errors.Is(err, errAccountScope) {
			t.Fatalf("routed command for %+v: %v", bad, err)
		}
		if _, err := confinedAccountCommand(bad, "true"); !errors.Is(err, errAccountScope) {
			t.Fatalf("shared command for %+v: %v", bad, err)
		}
	}
	// A Desktop ID that is not an account ID is left out, not passed on.
	if scope, err := (claudeAccount{ID: id, DesktopInstanceID: "default"}).confinement(); err != nil || scope.Desktop != "" {
		t.Fatalf("default Desktop ID kept: %+v %v", scope, err)
	}
}
