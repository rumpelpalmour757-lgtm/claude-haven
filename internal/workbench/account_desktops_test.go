package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Lee-xeo/Claude-Cage/internal/exitpolicy"
	"github.com/Lee-xeo/Claude-Cage/internal/managedproxy"
)

// A live login may reconcile the owner, but must never give a different
// window permission to import a chat or write a draft into this desktop.
func TestAccountDesktopCatalogDoesNotExposeChatTransfer(t *testing.T) {
	for _, id := range []string{"default", strings.Repeat("b", 24)} {
		t.Run(id, func(t *testing.T) {
			login := claudeGuestSnapshot{LoggedIn: true, Email: "owner@example.org", Organization: "4491e880-4322-4cf7-8c34-c3ea9fc835e9"}
			owner := claudeAccount{
				ID: strings.Repeat("a", 24), Email: login.Email, Organization: login.Organization,
				DesktopInstanceID: id, DesktopStatus: "ready", Status: "signed_out", CodeUnlinked: true,
			}
			list := claudeAccountList{Standard: id != "default", Accounts: []claudeAccount{owner}}
			live := desktopObservation{Running: true, Generation: 302, Identity: &login}
			for _, entry := range list.desktopInstances(map[string]desktopObservation{id: live}) {
				if entry.ID != id {
					continue
				}
				if !entry.AccountBound || entry.AccountID != owner.ID || !entry.Running || entry.Generation != live.Generation {
					t.Fatal("lost the original account's desktop binding")
				}
				data, err := json.Marshal(entry)
				if err != nil || strings.Contains(string(data), `"chat_ready"`) ||
					strings.Contains(string(data), login.Email) || strings.Contains(string(data), login.Organization) {
					t.Fatal("desktop catalog exposed a chat target or private login details", err)
				}
				return
			}
			t.Fatal("missing desktop")
		})
	}
}

func TestDesktopCatalogUsesStableNumbersWithoutStartingGuest(t *testing.T) {
	accounts := []claudeAccount{
		{ID: strings.Repeat("a", 24), Email: "work@example.org", Label: "工作", Number: 9, DesktopDedicatedNetwork: true},
		{ID: strings.Repeat("b", 24), Email: "other@example.org", Label: "个人", Number: 3},
	}
	for _, account := range accounts {
		s := testServer(t)
		if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{account}}); err != nil {
			t.Fatal(err)
		}
		var view struct {
			Supported bool
			Single    bool `json:"single_desktop"`
			Accounts  []desktopEntry
			Instances []desktopEntry
		}
		resp := request(s, "GET", "/api/desktop-instances", s.origin, "", true)
		if resp.Code != http.StatusOK || json.Unmarshal(resp.Body.Bytes(), &view) != nil || !view.Supported || !view.Single || len(view.Accounts) != 1 || len(view.Instances) != 1 || view.Instances[0].ID != "default" {
			t.Fatalf("catalog: %d %s", resp.Code, resp.Body.String())
		}
		if a := view.Accounts[0]; a.Number != account.Number || a.ID != account.ID || a.Running || a.Dedicated != account.DesktopDedicatedNetwork {
			t.Fatalf("incorrect account state: %+v", a)
		}
	}
}

func TestDesktopInstanceNeverFallsBackToNativeDefault(t *testing.T) {
	s := testServer(t)
	id := strings.Repeat("a", 24)
	if w := request(s, "POST", "/api/desktop-instances/"+id+"/start", "https://claude.ai", "{}", true); w.Code != 403 {
		t.Fatalf("cross-origin start: %d", w.Code)
	}
	if w := request(s, "POST", "/api/desktop-instances/default/start", s.origin, "{}", true); w.Code != 404 {
		t.Fatalf("invalid instance: %d", w.Code)
	}
	if w := request(s, "POST", "/api/desktop-instances/"+id+"/stop", s.origin, "{}", false); w.Code != 401 {
		t.Fatalf("unauthenticated stop: %d", w.Code)
	}
}

func TestBoundAccountProbeUsesSubscriptionAndGuestCapability(t *testing.T) {
	first := claudeAccount{ID: strings.Repeat("a", 24), Source: "default", Email: "one@example.org", ProxyNodeID: strings.Repeat("c", 24)}
	second := claudeAccount{ID: strings.Repeat("b", 24), Source: "default", Email: "two@example.org"}
	for _, owner := range []claudeAccount{first, second} {
		s := testServer(t)
		if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{owner}}); err != nil {
			t.Fatal(err)
		}
		if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{first, second}}); !errors.Is(err, errEnvironmentShared) {
			t.Fatalf("allowed two subscriptions in the default profile: %v", err)
		}
		for _, a := range []claudeAccount{first, second} {
			route, err := s.boundGuestAccount("default", a.subject())
			if err != nil {
				t.Fatal(err)
			}
			if owner.ID == first.ID && a.ID == first.ID {
				if route == nil || route.ID != first.ID || route.ProxyNodeID != first.ProxyNodeID {
					t.Fatal("lost bound subscription's route")
				}
			} else if route != nil {
				t.Fatal("default profile took another subscription's route")
			}
		}
		if list, err := s.loadClaudeAccounts(); err != nil || len(list.Accounts) != 1 || list.Accounts[0].ID != owner.ID {
			t.Fatal("failed assignment changed ownership", err)
		}
	}
}

func TestPendingLoginProbeKeepsSelectedNodeBeforeEnrollment(t *testing.T) {
	s := testServer(t)
	id, node := strings.Repeat("a", 24), strings.Repeat("b", 24)
	if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{}, PendingLogin: id, PendingProxyNode: node}); err != nil {
		t.Fatal(err)
	}
	route, err := s.boundGuestAccount(id, "")
	if err != nil || route == nil || route.ProxyNodeID != node || route.ID != id {
		t.Fatal("login completion probe lost its draft route", route, err)
	}
	other, err := s.boundGuestAccount(strings.Repeat("c", 24), "")
	if err != nil || other != nil {
		t.Fatal("unrelated login took draft route", other, err)
	}
}

func TestDesktopMetadataRenameHTTP(t *testing.T) {
	instanceID := strings.Repeat("b", 24)
	pendingID := strings.Repeat("c", 24)
	s := testServer(t)
	if err := s.saveClaudeAccounts(claudeAccountList{
		Accounts:              []claudeAccount{{ID: strings.Repeat("a", 24), Email: "work@example.org", Label: "工作", Number: 2, DesktopInstanceID: instanceID}},
		DefaultDesktopRemoved: true,
	}); err != nil {
		t.Fatal(err)
	}
	if w := request(s, "POST", "/api/desktop-instances/"+instanceID+"/metadata", "https://claude.ai", `{"label":"研发"}`, true); w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin rename: %d", w.Code)
	}
	if w := request(s, "POST", "/api/desktop-instances/"+instanceID+"/metadata", s.origin, `{"label":"研发"}`, false); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated rename: %d", w.Code)
	}
	if w := request(s, "POST", "/api/desktop-instances/"+instanceID+"/metadata", s.origin, `{"label":"   "}`, true); w.Code != http.StatusBadRequest {
		t.Fatalf("blank rename: %d", w.Code)
	}
	if w := request(s, "POST", "/api/desktop-instances/"+strings.Repeat("f", 24)+"/metadata", s.origin, `{"label":"不存在"}`, true); w.Code != http.StatusNotFound {
		t.Fatalf("missing instance rename: %d", w.Code)
	}
	var updated desktopEntry
	if w := request(s, "POST", "/api/desktop-instances/"+instanceID+"/metadata", s.origin, `{"label":" 研发专用桌面 "}`, true); w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &updated) != nil || updated.Label != "研发专用桌面" || updated.Number != 2 {
		t.Fatalf("rename bound desktop: %d %s", w.Code, w.Body.String())
	}
	if w := request(s, "POST", "/api/desktop-instances/default/metadata", s.origin, `{"label":"主力桌面"}`, true); w.Code != http.StatusNotFound {
		t.Fatalf("rename retired default: %d", w.Code)
	}
	checkCatalog := func(s *Server, id, label string, accounts int) {
		t.Helper()
		var catalog struct {
			Accounts  []desktopEntry
			Instances []desktopEntry
		}
		w := request(s, "GET", "/api/desktop-instances", s.origin, "", true)
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &catalog) != nil {
			t.Fatalf("catalog after rename: %d %s", w.Code, w.Body.String())
		}
		if len(catalog.Accounts) != accounts || accounts == 1 && catalog.Accounts[0].Label != "工作" {
			t.Fatalf("account label must stay unchanged: %+v", catalog.Accounts)
		}
		if len(catalog.Instances) != 1 || catalog.Instances[0].ID != id || catalog.Instances[0].Label != label {
			t.Fatalf("unexpected desktop after rename: %+v", catalog.Instances)
		}
	}
	checkCatalog(s, instanceID, "研发专用桌面", 1)
	for id, label := range map[string]string{"default": "主力桌面", pendingID: "待登录工作台"} {
		other := testServer(t)
		if id == pendingID {
			if err := other.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{}, DefaultDesktopRemoved: true, PendingDesktop: id}); err != nil {
				t.Fatal(err)
			}
		}
		w := request(other, "POST", "/api/desktop-instances/"+id+"/metadata", other.origin, `{"label":"`+label+`"}`, true)
		if w.Code != http.StatusOK {
			t.Fatalf("rename %s: %d %s", id, w.Code, w.Body)
		}
		checkCatalog(other, id, label, 0)
	}
	checkCatalog(s, instanceID, "研发专用桌面", 1)
}

func TestDesktopDeleteHTTP(t *testing.T) {
	accountID := strings.Repeat("a", 24)
	instanceID := strings.Repeat("b", 24)
	pendingID := strings.Repeat("c", 24)
	account := claudeAccount{ID: accountID, Email: "work@example.org", Label: "工作", Number: 5, DesktopInstanceID: instanceID, DesktopStatus: "ready"}
	for id, fixture := range map[string]claudeAccountList{
		"default":  {Accounts: []claudeAccount{}},
		instanceID: {DefaultDesktopRemoved: true, Accounts: []claudeAccount{account}, DesktopLabels: map[string]string{instanceID: "自定义桌面"}},
		pendingID:  {DefaultDesktopRemoved: true, Accounts: []claudeAccount{}, PendingDesktop: pendingID, DesktopLabels: map[string]string{pendingID: "待删桌面"}},
	} {
		s := testServer(t)
		if err := s.saveClaudeAccounts(fixture); err != nil {
			t.Fatal(err)
		}
		path := "/api/desktop-instances/" + id
		if w := request(s, "DELETE", path, "https://claude.ai", "", true); w.Code != http.StatusForbidden {
			t.Fatalf("cross-origin delete: %d", w.Code)
		}
		if w := request(s, "DELETE", path, s.origin, "", false); w.Code != http.StatusUnauthorized {
			t.Fatalf("unauthenticated delete: %d", w.Code)
		}
		if w := request(s, "DELETE", path, s.origin, "", true); w.Code != http.StatusConflict {
			t.Fatalf("stopped vm delete: %d", w.Code)
		}
		markTestVMRunning(t, s)
		s.desktopAction = func(context.Context, string, claudeAccount, string) error {
			t.Fatal("refused delete reached the guest")
			return nil
		}
		beforeRev := s.desktopCatalogRevision.Load()
		if w := request(s, "DELETE", path, s.origin, "", true); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "最后一个") {
			t.Fatalf("sole desktop delete: %d %s", w.Code, w.Body)
		}
		if w := request(s, "DELETE", "/api/desktop-instances/"+strings.Repeat("f", 24), s.origin, "", true); w.Code != http.StatusNotFound {
			t.Fatalf("unknown desktop delete: %d", w.Code)
		}
		if id != "default" {
			if _, err := s.defaultDesktopScope(t.Context()); err == nil {
				t.Fatal("retired default must not be launchable")
			}
		}
		list, err := s.loadClaudeAccounts()
		if err != nil || !list.hasDesktop(id) || list.desktopCount() != 1 || list.PendingDesktop != fixture.PendingDesktop || list.DesktopLabels[id] != fixture.DesktopLabels[id] || s.desktopCatalogRevision.Load() != beforeRev {
			t.Fatalf("rejected delete changed the registry: %+v %v", list, err)
		}
		if id == instanceID && (list.desktopOwner(id) == nil || list.desktopOwner(id).ID != accountID) {
			t.Fatal("rejected delete changed owner")
		}
	}
	// A legacy mixed registry must remain intact for manual recovery. Even
	// a successful guest cleanup cannot authorize deleting one of its entries.
	s := testServer(t)
	legacy := claudeAccountList{
		Accounts: []claudeAccount{account}, PendingDesktop: pendingID,
		DesktopLabels: map[string]string{instanceID: "自定义桌面", pendingID: "待删桌面"},
	}
	path := filepath.Join(s.profile, "claude-accounts.json")
	if err := writePrivate(path, legacy); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	markTestVMRunning(t, s)
	s.desktopAction = func(context.Context, string, claudeAccount, string) error {
		t.Fatal("legacy delete reached the guest")
		return nil
	}
	for _, id := range []string{"default", instanceID, pendingID} {
		w := request(s, "DELETE", "/api/desktop-instances/"+id, s.origin, "", true)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), errEnvironmentShared.Error()) {
			t.Fatalf("legacy delete: %d %s", w.Code, w.Body)
		}
	}
	if after, err := os.ReadFile(path); err != nil || string(before) != string(after) || s.desktopCatalogRevision.Load() != 0 {
		t.Fatal("legacy delete changed saved desktops", err)
	}
}

func TestDesktopInstanceResizeHTTP(t *testing.T) {
	s := testServer(t)
	instanceID := strings.Repeat("b", 24)
	if err := s.saveClaudeAccounts(claudeAccountList{
		Accounts:              []claudeAccount{{ID: strings.Repeat("a", 24), Email: "work@example.org", Label: "工作", Number: 2, DesktopInstanceID: instanceID}},
		DefaultDesktopRemoved: true,
	}); err != nil {
		t.Fatal(err)
	}
	path := "/api/desktop-instances/" + instanceID + "/resize"
	if w := request(s, "POST", path, "https://claude.ai", `{"width":1000,"height":800,"scale":2}`, true); w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin resize: %d", w.Code)
	}
	if w := request(s, "GET", path, s.origin, "", true); w.Code != http.StatusNotFound && w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("resize by GET: %d", w.Code)
	}
	for _, body := range []string{
		`{"width":100,"height":800}`,
		`{"width":1000,"height":9000}`,
		`{"width":1000,"height":800,"scale":5}`,
		`{"width":1000,"height":800,"scale":0.5}`,
		`{"width":1000,"height":800,"scale":"2;reboot"}`,
		`{"width":1000,"height":800,"display":":0"}`,
	} {
		if w := request(s, "POST", path, s.origin, body, true); w.Code != http.StatusBadRequest {
			t.Fatalf("invalid resize %s: %d", body, w.Code)
		}
	}
	if w := request(s, "POST", path, s.origin, `{"width":1000,"height":800,"scale":1.5}`, true); w.Code != http.StatusConflict {
		t.Fatalf("resize with a stopped environment: %d", w.Code)
	}
	if err := writePrivate(filepath.Join(s.instanceDir(), "cage-running.json"), map[string]int{"pid": os.Getpid()}); err != nil {
		t.Fatal(err)
	}
	if w := request(s, "POST", "/api/desktop-instances/"+strings.Repeat("f", 24)+"/resize", s.origin, `{"width":1000,"height":800}`, true); w.Code != http.StatusNotFound {
		t.Fatalf("resize of another instance: %d", w.Code)
	}
}

func TestDesktopInstanceCredentialsReportDensity(t *testing.T) {
	for _, tc := range []struct {
		output  string
		ok      bool
		dynamic bool
		density float64
	}{
		// A session started by an earlier version keeps 96 DPI.
		{"abcd12341", true, false, 1},
		{"abcd12340 2\n", true, true, 2},
		{"abcd12340 fixed=1", true, false, 1},
		{"abcd12341 fixed=1.5", true, false, 1.5},
		{"abcd12341 fixed=2", true, false, 2},
		{"abcd12341 fixed=9", false, false, 0},
		{"abcd12341 1.5\n", true, true, 1.5},
		// A missing configured density falls back to the default one.
		{"abcd12340 ", true, true, 2},
		{"abcd1234", false, false, 0},
		{"abcd12342", false, false, 0},
		{"abcd12341x", false, false, 0},
	} {
		reply, ok := accountDesktopCredentials([]byte(tc.output))
		if ok != tc.ok {
			t.Fatalf("%q: ok %v", tc.output, ok)
		}
		if !ok {
			continue
		}
		if reply["password"] != "abcd1234" || reply["native_input"] != (tc.output[8] == '1') || reply["dynamic_scale"] != tc.dynamic || reply["display_scale"] != tc.density {
			t.Fatalf("%q: %v", tc.output, reply)
		}
	}
}

func TestLinuxAccountDesktopDeleteScript(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("bash script runs in Linux guest")
	}
	home := t.TempDir()
	bin := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "systemctl.log")
	systemctl := filepath.Join(bin, "systemctl")
	sudo := filepath.Join(bin, "sudo")
	flock := filepath.Join(bin, "flock")
	scriptSystemctl := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> " + logPath + "\ncase \"$1\" in\n  show) echo active ;;\n  is-active) exit 1 ;;\nesac\nexit 0\n"
	scriptSudo := "#!/bin/sh\nexec \"$@\"\n"
	scriptFlock := "#!/bin/sh\nexit 0\n"
	for path, content := range map[string]string{systemctl: scriptSystemctl, sudo: scriptSudo, flock: scriptFlock} {
		if err := os.WriteFile(path, []byte(content), 0700); err != nil {
			t.Fatal(err)
		}
	}
	targetID := strings.Repeat("a", 24)
	otherID := strings.Repeat("b", 24)
	targetDir := filepath.Join(home, ".local/share/desktop-profiles", targetID)
	otherDir := filepath.Join(home, ".local/share/desktop-profiles", otherID)
	accountDir := filepath.Join(home, ".local/share/cage/claude-accounts", targetID, "config")
	for _, dir := range []string{filepath.Join(targetDir, "data"), otherDir, accountDir} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	readonlyFile := filepath.Join(targetDir, "data", "locked")
	if err := os.WriteFile(readonlyFile, []byte("x"), 0400); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(targetDir, "launch.lock"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	runDelete := func(id string) {
		t.Helper()
		cmd := exec.Command("/bin/bash", "-c", linuxAccountDesktop, "--", id, "default", "delete")
		cmd.Env = []string{"HOME=" + home, "PATH=" + bin + ":/usr/bin:/bin"}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("delete %s failed: %v\n%s", id, err, out)
		}
	}
	runDelete(targetID)
	if _, err := os.Stat(targetDir); !os.IsNotExist(err) {
		t.Fatalf("target profile dir still exists: %v", err)
	}
	if _, err := os.Stat(otherDir); err != nil {
		t.Fatalf("other profile dir was affected: %v", err)
	}
	if _, err := os.Stat(accountDir); err != nil {
		t.Fatalf("claude account CLI config was affected: %v", err)
	}
	// Deleting an instance whose directory was never created succeeds without creating it.
	missingID := strings.Repeat("c", 24)
	runDelete(missingID)
	if _, err := os.Stat(filepath.Join(home, ".local/share/desktop-profiles", missingID)); !os.IsNotExist(err) {
		t.Fatalf("missing profile dir should not be created on delete: %v", err)
	}
	logged, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(logged), "stop desktop-"+targetID+".service") || !strings.Contains(string(logged), "reset-failed desktop-"+targetID+".service") {
		t.Fatalf("expected systemctl stop and reset-failed, got:\n%s", logged)
	}
	// Deleting the default desktop stops cage-claude-desktop.service and clears default app data and keyring without touching other desktops or Claude Code CLI data.
	defaultDirs := []string{
		filepath.Join(home, ".config/Claude"),
		filepath.Join(home, ".cache/Claude"),
		filepath.Join(home, ".local/share/Claude"),
		filepath.Join(home, ".local/share/keyrings"),
	}
	cliDir := filepath.Join(home, ".claude")
	for _, dir := range append(append([]string{}, defaultDirs...), cliDir) {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, ".config/Claude/locked"), []byte("x"), 0400); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cliDir, "history.jsonl"), []byte("{}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	runDelete("default")
	for _, dir := range defaultDirs {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("default desktop dir %s still exists: %v", dir, err)
		}
	}
	if _, err := os.Stat(otherDir); err != nil {
		t.Fatalf("other profile dir was affected by default delete: %v", err)
	}
	if _, err := os.Stat(accountDir); err != nil {
		t.Fatalf("claude account CLI config was affected by default delete: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cliDir, "history.jsonl")); err != nil {
		t.Fatalf("default Claude Code history was affected by default delete: %v", err)
	}
	// Deleting default again when its directories do not exist succeeds cleanly.
	runDelete("default")
	logged, err = os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(logged), "stop desktop-session.service") || !strings.Contains(string(logged), "reset-failed desktop-session.service") {
		t.Fatalf("expected desktop-session.service stop and reset-failed, got:\n%s", logged)
	}
}

func TestLinuxAccountDesktopScriptWiresPortalAndIsolatedInput(t *testing.T) {
	if bash, err := exec.LookPath("bash"); err == nil {
		cmd := exec.Command(bash, "-n")
		cmd.Stdin = strings.NewReader(linuxAccountDesktop)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("linux-account-desktop.sh syntax error: %v\n%s", err, out)
		}
	}
	for _, want := range []string{
		"/usr/local/libexec/desktop-files --open",
		"/usr/local/libexec/desktop-files &",
		"export GTK_USE_PORTAL=1",
		"--xdg-portal-required-version=3",
		"/usr/local/libexec/input-session",
		"--property=PrivateTmp=yes",
		"--property=EnvironmentFile=-/etc/workbench/environment",
		// Not TZ= or BROWSER_LANG= on the unit: the environment file's
		// values would win over them.
		"--property=Environment=account_tz=${CAGE_ACCOUNT_TZ}",
		"--property=Environment=account_language=${CAGE_ACCOUNT_LANGUAGE}",
		"export TZ=$account_tz",
		"client_runtime=(/usr/bin/python3 -I /usr/local/bin/client_runtime.py)",
		`${client_runtime[@]+"${client_runtime[@]}"} claude-desktop`,
		"browser-language",
		"unset browser_lang",
		"dbus-update-activation-environment DISPLAY XAUTHORITY HOME XDG_RUNTIME_DIR TZ LANG LC_ALL",
		`--lang=${desktop_lang}`,
		// The viewer's density reaches the instance through its settings manager.
		`printf '%s\n' "$!" > "$XDG_RUNTIME_DIR/xsettings.pid"`,
		`"$XDG_RUNTIME_DIR/base-display-scale"`,
		`"$XDG_RUNTIME_DIR/xsettings.fixed"`,
		`/usr/local/libexec/display-governor &`,
		`Gtk/EnableAnimations 0`,
	} {
		if !strings.Contains(linuxAccountDesktop, want) {
			t.Fatalf("linux-account-desktop.sh missing %q", want)
		}
	}
	if strings.Contains(linuxAccountDesktop, "BindPaths=/tmp/.X11-unix") {
		t.Fatal("linux-account-desktop.sh must keep /tmp/.X11-unix isolated under PrivateTmp")
	}
	// /run is mounted noexec in the guest. An opener there is skipped and the
	// system xdg-open keeps the quotes around --user-data-dir, so the login
	// callback starts a Desktop without this instance's data folder.
	if strings.Contains(linuxAccountDesktop, `"$XDG_RUNTIME_DIR/bin`) || !strings.Contains(linuxAccountDesktop, `opener="$base/bin"`) {
		t.Fatal("linux-account-desktop.sh must install its xdg-open in the private profile, not under /run")
	}
}

func TestAccountRegionOverridesFollowNodeLocationAndPreferences(t *testing.T) {
	profile := t.TempDir()
	nodeID := strings.Repeat("d", 24)
	policyDir := filepath.Join(managedproxy.Dir(profile), "account-policy")
	if err := os.MkdirAll(policyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// Fallback to ExitPolicies country when node location cache is absent.
	store := managedproxy.Store{
		Version: 1,
		Port:    17896,
		Auth:    managedproxy.Token(),
		ExitPolicies: map[string]exitpolicy.Policy{
			nodeID: {Mode: "dynamic", Scope: "country", CountryCode: "SG"},
		},
	}
	if err := store.Save(profile); err != nil {
		t.Fatal(err)
	}
	tz, lang := accountRegionOverrides(profile, nodeID, Preferences{AutoTimezone: true, AutoLanguage: true})
	if tz != "" || lang != "en-SG" {
		t.Fatalf("fallback overrides = (%q, %q), want (\"\", \"en-SG\")", tz, lang)
	}
	// Verified node location overrides both timezone and language.
	if err := os.WriteFile(filepath.Join(policyDir, nodeID+".location.json"), []byte(`{"country_code":"JP","timezone":"Asia/Tokyo"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	tz, lang = accountRegionOverrides(profile, nodeID, Preferences{AutoTimezone: true, AutoLanguage: true})
	if tz != "Asia/Tokyo" || lang != "ja-JP" {
		t.Fatalf("verified overrides = (%q, %q), want (\"Asia/Tokyo\", \"ja-JP\")", tz, lang)
	}
	// Disabled preferences suppress overrides.
	tz, lang = accountRegionOverrides(profile, nodeID, Preferences{AutoTimezone: false, AutoLanguage: true})
	if tz != "" || lang != "ja-JP" {
		t.Fatalf("auto_timezone=false overrides = (%q, %q)", tz, lang)
	}
	tz, lang = accountRegionOverrides(profile, nodeID, Preferences{AutoTimezone: true, AutoLanguage: false})
	if tz != "Asia/Tokyo" || lang != "" {
		t.Fatalf("auto_language=false overrides = (%q, %q)", tz, lang)
	}
	// Invalid or Local timezone is ignored.
	if err := os.WriteFile(filepath.Join(policyDir, nodeID+".location.json"), []byte(`{"country_code":"US","timezone":"Local"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	tz, lang = accountRegionOverrides(profile, nodeID, Preferences{AutoTimezone: true, AutoLanguage: true})
	if tz != "" || lang != "en-US" {
		t.Fatalf("Local timezone must be rejected: (%q, %q)", tz, lang)
	}
}

func TestHostCanRestoreRetiredDefaultForPhone(t *testing.T) {
	const endpoint = "/api/desktop-instances/restore-default"
	for _, merged := range []bool{false, true} {
		s := testServer(t)
		id := strings.Repeat("a", 24)
		list := claudeAccountList{DefaultDesktopRemoved: !merged, Accounts: []claudeAccount{{ID: id, Number: 2, Label: "work", Email: "work@example.org", Organization: "work", DesktopInstanceID: id}}}
		if merged {
			list.DesktopRedirects = map[string]string{"default": id}
		}
		if err := s.saveClaudeAccounts(list); err != nil {
			t.Fatal(err)
		}
		markTestVMRunning(t, s)
		if s.hasDefaultDesktop() {
			t.Fatal("retired default should not be reachable on phone")
		}
		s.desktopAction = func(context.Context, string, claudeAccount, string) error {
			t.Fatal("a second default must be rejected before guest archival")
			return nil
		}
		if configImportRequest(s, "POST", endpoint, `{"confirm":true}`, false).Code != http.StatusForbidden || configImportRequest(s, "POST", endpoint, `{}`, true).Code != http.StatusBadRequest {
			t.Fatal("restore must require the host window and explicit confirmation")
		}
		rev := s.desktopCatalogRevision.Load()
		for range 2 {
			w := configImportRequest(s, "POST", endpoint, `{"confirm":true}`, true)
			if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), errEnvironmentShared.Error()) {
				t.Fatalf("restored a second desktop: %d %s", w.Code, w.Body)
			}
		}
		saved, err := s.loadClaudeAccounts()
		if err != nil || s.hasDefaultDesktop() || saved.desktopOwner(id) == nil || saved.desktopOwner(id).ID != id || saved.desktopCount() != 1 ||
			saved.RestoredDefault != nil || saved.DefaultDesktopRemoved != list.DefaultDesktopRemoved || saved.DesktopRedirects["default"] != list.DesktopRedirects["default"] || s.desktopCatalogRevision.Load() != rev {
			t.Fatalf("failed restore changed desktop ownership: %+v %v", saved, err)
		}
	}

	// A retired default with no other desktop can still be recovered.
	s := testServer(t)
	id := strings.Repeat("b", 24)
	login := claudeGuestSnapshot{LoggedIn: true, Email: "work@example.org", Organization: "work"}
	if err := s.saveClaudeAccounts(claudeAccountList{DefaultDesktopRemoved: true, Accounts: []claudeAccount{{ID: id, Source: "managed", Email: login.Email, Organization: login.Organization}}}); err != nil {
		t.Fatal(err)
	}
	markTestVMRunning(t, s)
	calls := 0
	s.desktopAction = func(_ context.Context, instance string, _ claudeAccount, action string) error {
		calls++
		if instance != "default" || action != "restore-default" {
			t.Fatalf("unexpected operation %s %s", instance, action)
		}
		if calls == 1 {
			return errors.New("archive failed")
		}
		return nil
	}
	call := func() int { return configImportRequest(s, "POST", endpoint, `{"confirm":true}`, true).Code }
	if call() != http.StatusBadGateway || s.hasDefaultDesktop() {
		t.Fatal("failed archive must keep default retired")
	}
	if code := call(); code != http.StatusOK || !s.hasDefaultDesktop() {
		t.Fatalf("default not restored: HTTP %d", code)
	}
	restored, err := s.loadClaudeAccounts()
	if err != nil || restored.RestoredDefault == nil || restored.desktopCount() != 1 || restored.desktopOwner("default") != nil {
		t.Fatal("unexpected restored desktop", err)
	}
	changed, destination, restart := restored.bindDesktop("default", login)
	if !changed || destination != "default" || !restart || restored.RestoredDefault.AccountID != id || restored.desktopOwner(id) != nil {
		t.Fatal("restoring an account created a second display")
	}
	if err := s.saveClaudeAccounts(restored); err != nil {
		t.Fatal(err)
	}
	observed := map[string]desktopObservation{"default": {Running: true, Identity: &login}}
	if err := s.reconcileDesktops(t.Context(), observed); err != nil || !s.hasDefaultDesktop() || !observed["default"].Running {
		t.Fatal("repeated login observation retired the restored phone display", err)
	}
	s.claudeAccounts.probe = func(context.Context, string) (claudeGuestSnapshot, error) {
		return login, nil
	}
	scope, err := s.defaultDesktopScope(t.Context())
	if err != nil || !strings.Contains(scope, id+" shared "+id) {
		t.Fatal("restored display did not retain the account Code profile", scope, err)
	}
	if call() != http.StatusOK || calls != 2 {
		t.Fatal("retry repeated guest archive")
	}
}

func TestRestoreDefaultArchivesOnlyLegacyGUIData(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("guest script runs on Linux")
	}
	home := t.TempDir()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "sudo"), []byte("#!/bin/sh\n[ \"$*\" = 'systemctl stop desktop-session.service' ]\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "systemctl"), []byte("#!/bin/sh\necho loaded\n"), 0700); err != nil {
		t.Fatal(err)
	}
	moved := []string{".config/Claude/file", ".cache/Claude/file", ".local/share/Claude/file"}
	kept := []string{".claude/history", ".local/share/keyrings/key", ".local/share/desktop-profiles/account/data/file"}
	for _, name := range append(append([]string{}, moved...), kept...) {
		f := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(f), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("bash", "-c", linuxAccountDesktop, "--", "default", "default", "stop", "legacy", "restore-default")
	cmd.Env = append(os.Environ(), "HOME="+home, "PATH="+bin+":"+os.Getenv("PATH"))
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, output)
	}
	archives, err := filepath.Glob(filepath.Join(home, ".local/share/workbench/desktop-archives/default-*"))
	if err != nil || len(archives) != 1 {
		t.Fatalf("archives %v, %v", archives, err)
	}
	for _, name := range moved {
		if _, err := os.Lstat(filepath.Join(home, name)); !os.IsNotExist(err) {
			t.Fatalf("old path still present: %s", name)
		}
		data, err := os.ReadFile(filepath.Join(archives[0], name))
		if err != nil || string(data) != name {
			t.Fatalf("archive lost %s: %v", name, err)
		}
	}
	for _, name := range kept {
		data, err := os.ReadFile(filepath.Join(home, name))
		if err != nil || string(data) != name {
			t.Fatalf("protected path changed: %s: %v", name, err)
		}
	}
}

func TestDesktopCodeOwnerCheckedBeforeLaunchAndReconnect(t *testing.T) {
	for _, instance := range []string{"default", strings.Repeat("b", 24)} {
		t.Run(instance, func(t *testing.T) {
			s := testServer(t)
			a := claudeAccount{
				ID: strings.Repeat("a", 24), ProfileID: strings.Repeat("d", 24), DesktopInstanceID: instance,
				Source: "managed", Status: "ready", Email: "owner@example.invalid", Organization: "owner-org",
			}
			if err := s.saveClaudeAccounts(claudeAccountList{DefaultDesktopRemoved: instance != "default", Accounts: []claudeAccount{a}}); err != nil {
				t.Fatal(err)
			}
			reading := claudeGuestSnapshot{LoggedIn: true, Email: a.Email, Organization: a.Organization}
			var probeErr error
			s.claudeAccounts.probe = func(_ context.Context, id string) (claudeGuestSnapshot, error) {
				if id != a.ProfileID {
					t.Fatal("checked a different profile")
				}
				return reading, probeErr
			}
			opens := 0
			s.desktopAction = func(context.Context, string, claudeAccount, string) error {
				opens++
				return nil
			}
			open := func() error {
				if instance == "default" {
					scope, err := s.defaultDesktopScope(t.Context())
					if err == nil {
						if !strings.Contains(scope, a.ProfileID+" "+a.subject()) {
							t.Fatal("missing desktop owner marker")
						}
						opens++
					}
					return err
				}
				return s.changeAccountDesktop(t.Context(), instance, a, "start")
			}
			if err := open(); err != nil || opens != 1 {
				t.Fatal("matching login rejected", err)
			}
			reading.Organization = "other-org"
			if err := open(); !errors.Is(err, errEnvironmentIdentity) || opens != 1 {
				t.Fatal("reconnected with a different organization", err)
			}
			a.CodeUnlinked = true
			if err := s.checkDesktopCodeOwner(t.Context(), a); !errors.Is(err, errEnvironmentIdentity) {
				t.Fatal("a stale unlinked flag bypassed the current login check", err)
			}
			a.CodeUnlinked = false
			reading.Email = ""
			if err := open(); !errors.Is(err, errEnvironmentIdentity) || opens != 1 {
				t.Fatal("accepted an incomplete logged-in response", err)
			}
			probeErr = context.DeadlineExceeded
			if err := open(); err == nil || opens != 1 {
				t.Fatal("transient failure authorized desktop launch")
			}
			probeErr = nil
			reading = claudeGuestSnapshot{}
			if err := open(); err != nil || opens != 2 {
				t.Fatal("cleanly signed-out profile cannot reopen", err)
			}
			list, err := s.loadClaudeAccounts()
			if err != nil || len(list.Accounts) != 1 || list.Accounts[0].subject() != a.subject() || list.Accounts[0].guestID() != a.ProfileID {
				t.Fatal("admission changed owner or profile", err)
			}
		})
	}
}

func TestDesktopRefreshDiscardsOutdatedLogin(t *testing.T) {
	for _, tc := range []struct {
		name  string
		event bool
	}{{"poll", false}, {"notification", true}} {
		t.Run(tc.name, func(t *testing.T) {
			s := testServer(t)
			id := strings.Repeat("b", 24)
			reads := 0
			inspect := func(context.Context) (map[string]desktopObservation, error) {
				if !s.op.TryLock() {
					t.Fatal("slow SSH inspection blocked a new terminal")
				}
				s.op.Unlock()
				reads++
				email := "current@example.org"
				if reads == 1 {
					// Reassign the desktop after the guest started reading an old login.
					err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{}, DefaultDesktopRemoved: true, PendingDesktop: id})
					if err != nil {
						t.Fatal(err)
					}
					email = "old@example.org"
				}
				return map[string]desktopObservation{id: {Running: true, Identity: &claudeGuestSnapshot{LoggedIn: true, Email: email, Organization: "4491e880-4322-4cf7-8c34-c3ea9fc835e9"}}}, nil
			}
			seen, err := s.refreshDesktopCatalogUsing(t.Context(), tc.event, inspect)
			if err != nil {
				t.Fatal(err)
			}
			list, err := s.loadClaudeAccounts()
			if err != nil {
				t.Fatal(err)
			}
			if tc.event {
				if reads != 2 || !seen[id].Running || len(list.Accounts) != 1 || list.Accounts[0].Email != "current@example.org" || list.Accounts[0].DesktopInstanceID != id {
					t.Fatal("lost current login", list)
				}
			} else if reads != 1 || len(seen) != 0 || len(list.Accounts) != 0 || list.PendingDesktop != id {
				t.Fatal("stale desktop identity was enrolled", list)
			}
		})
	}
}
