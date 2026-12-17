//go:build linux

package workbench

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"al.essio.dev/pkg/shellescape"
)

// These cases run account-isolation.sh and the Desktop launchers with bash
// and check the unit properties they produce. They check generated
// configuration only: whether systemd then hides what the properties name
// needs a running guest.

var (
	isolationOwn          = strings.Repeat("a", 24)
	isolationOther        = strings.Repeat("b", 24)
	isolationOwnDesktop   = strings.Repeat("c", 24)
	isolationOtherDesktop = strings.Repeat("d", 24)
	isolationApp          = strings.Repeat("e", 24)
)

type isolationGuest struct {
	home, run, data, bin, sudoLog string
}

func newIsolationGuest(t *testing.T) isolationGuest {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash unavailable")
	}
	root := t.TempDir()
	g := isolationGuest{home: filepath.Join(root, "home"), run: filepath.Join(root, "run"), bin: filepath.Join(root, "bin"), sudoLog: filepath.Join(root, "sudo.log")}
	g.data = filepath.Join(g.home, ".local/share/workbench")
	for _, dir := range []string{
		g.bin,
		g.data + "/<wsl-user>-accounts/" + isolationOwn + "/config",
		g.data + "/<wsl-user>-accounts/" + isolationOther + "/config",
		g.data + "/<wsl-user>-accounts/default",
		g.data + "/<wsl-user>-shared/backups/" + isolationOwn,
		g.data + "/<wsl-user>-shared/backups/" + isolationOther,
		g.home + "/.local/share/desktop-profiles/" + isolationOwnDesktop,
		g.home + "/.local/share/desktop-profiles/" + isolationOtherDesktop,
		g.home + "/.config/Claude",
		g.home + "/.local/share/keyrings",
		g.home + "/.<wsl-user>",
		g.run + "/desktop-" + isolationOwnDesktop,
		g.run + "/desktop-" + isolationOtherDesktop,
		g.run + "/desktop-session",
		g.run + "/systemd/system/desktop-session.service.d",
		g.run + "/workbench-browser/accounts/" + isolationOwn,
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// The default Desktop runs for the other account.
	if err := os.WriteFile(g.run+"/systemd/system/desktop-session.service.d/account-scope", []byte(isolationOther+" shared "+isolationOther+" subject\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// sudo only records what it is asked; tee keeps what it is given.
	fake := map[string]string{
		"sudo":      "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$SUDO_LOG\"\nif [ \"$1\" = tee ]; then cat > \"$SUDO_OUT/${2##*/}\"; fi\nexit 0\n",
		"systemctl": "#!/bin/sh\nexit 3\n",
	}
	for name, body := range fake {
		if err := os.WriteFile(filepath.Join(g.bin, name), []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return g
}

func (g isolationGuest) bash(t *testing.T, script string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("bash", append([]string{"-c", accountIsolationShell + "\nset -euo pipefail\n" + script, "--"}, args...)...)
	cmd.Env = append(os.Environ(), "HOME="+g.home, "PATH="+g.bin+":"+os.Getenv("PATH"), "SUDO_LOG="+g.sudoLog, "SUDO_OUT="+filepath.Dir(g.sudoLog))
	out, err := cmd.Output()
	if exit, ok := err.(*exec.ExitError); ok {
		t.Logf("stderr: %s", exit.Stderr)
	}
	return string(out), err
}

func (g isolationGuest) properties(t *testing.T, kind, account, code, instance string) []string {
	t.Helper()
	out, err := g.bash(t, `account_isolation_properties "$@"`, kind, account, code, instance, g.run)
	if err != nil {
		t.Fatalf("%s %q %q %q: %v", kind, account, code, instance, err)
	}
	return strings.Split(strings.TrimSuffix(out, "\n"), "\n")
}

// common is what every Desktop loses: the service sockets, the exits, the
// workbench secrets and the folders of every account it does not keep.
func (g isolationGuest) common() (head, secrets string) {
	uid := strconv.Itoa(os.Getuid())
	head = "InaccessiblePaths=-/run/user/" + uid + "/bus -/run/user/" + uid + "/systemd/private -/run/user/" + uid + "/docker.sock -/run/user/" + uid + "/podman/podman.sock -/run/docker.sock -/var/run/docker.sock -/run/podman/podman.sock"
	secrets = "InaccessiblePaths=-" + g.home + "/.config/workbench/code-server.yaml -" + g.home + "/.config/workbench/browser-password -" + g.home + "/.config/workbench/desktop-password"
	return
}

func (g isolationGuest) accountData(kept ...string) []string {
	lines := []string{"TemporaryFileSystem=" + g.data + "/<wsl-user>-accounts:ro"}
	for _, code := range kept {
		lines = append(lines, "BindPaths="+g.data+"/<wsl-user>-accounts/"+code)
	}
	return lines
}

func equalLines(t *testing.T, got, want []string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("properties\n got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestAccountDesktopKeepsOnlyItsOwnAccount(t *testing.T) {
	g := newIsolationGuest(t)
	head, secrets := g.common()
	want := []string{head, "TemporaryFileSystem=" + g.run + "/account-routes:ro", "InaccessiblePaths=-/tmp/.workbench-accounts"}
	want = append(want, g.accountData(isolationOwn)...)
	want = append(want,
		"TemporaryFileSystem="+g.data+"/<wsl-user>-shared/backups:ro",
		"BindPaths="+g.data+"/<wsl-user>-shared/backups/"+isolationOwn,
		"TemporaryFileSystem="+g.home+"/.local/share/desktop-profiles:ro",
		"BindPaths="+g.home+"/.local/share/desktop-profiles/"+isolationOwnDesktop,
		"TemporaryFileSystem="+g.home+"/.config/Claude:ro",
		"TemporaryFileSystem="+g.home+"/.local/share/keyrings:ro",
		"InaccessiblePaths=-"+g.home+"/.<wsl-user>/.credentials.json",
		secrets,
		"InaccessiblePaths=-"+g.run+"/desktop-"+isolationOtherDesktop,
		"InaccessiblePaths=-"+g.run+"/desktop-session",
		"BindPaths="+g.run+"/workbench-browser/accounts/"+isolationOwn+":"+g.run+"/workbench-browser",
		"SupplementaryGroups=wbacct-"+isolationOwn,
		"Environment=DESKTOP_ACCOUNT="+isolationOwn,
	)
	equalLines(t, g.properties(t, "account", isolationOwn, isolationOwn, isolationOwnDesktop), want)
}

func TestAccountDesktopPreparationMakesWhatItCovers(t *testing.T) {
	g := newIsolationGuest(t)
	if _, err := g.bash(t, `account_isolation_prepare "$@"`, isolationOwn, isolationOwnDesktop); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"<wsl-user>-accounts-removed", "desktop-archives", "<wsl-user>-shared/backups/common", "<wsl-user>-shared/backups/runtime-memory", "<wsl-user>-accounts/" + isolationOwn} {
		if info, err := os.Lstat(filepath.Join(g.data, dir)); err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
			t.Fatalf("%s: %v %v", dir, info, err)
		}
	}
	head, secrets := g.common()
	want := []string{head, "TemporaryFileSystem=" + g.run + "/account-routes:ro", "InaccessiblePaths=-/tmp/.workbench-accounts"}
	want = append(want, g.accountData(isolationOwn)...)
	want = append(want,
		"TemporaryFileSystem="+g.data+"/<wsl-user>-accounts-removed:ro",
		"TemporaryFileSystem="+g.data+"/desktop-archives:ro",
		"TemporaryFileSystem="+g.data+"/<wsl-user>-shared/backups:ro",
		"BindPaths="+g.data+"/<wsl-user>-shared/backups/common",
		"BindPaths="+g.data+"/<wsl-user>-shared/backups/runtime-memory",
		"BindPaths="+g.data+"/<wsl-user>-shared/backups/"+isolationOwn,
		"TemporaryFileSystem="+g.home+"/.local/share/desktop-profiles:ro",
		"BindPaths="+g.home+"/.local/share/desktop-profiles/"+isolationOwnDesktop,
		"TemporaryFileSystem="+g.home+"/.config/Claude:ro",
		"TemporaryFileSystem="+g.home+"/.local/share/keyrings:ro",
		"InaccessiblePaths=-"+g.home+"/.<wsl-user>/.credentials.json",
		secrets,
		"InaccessiblePaths=-"+g.run+"/desktop-"+isolationOtherDesktop,
		"InaccessiblePaths=-"+g.run+"/desktop-session",
		"BindPaths="+g.run+"/workbench-browser/accounts/"+isolationOwn+":"+g.run+"/workbench-browser",
		"SupplementaryGroups=wbacct-"+isolationOwn,
		"Environment=DESKTOP_ACCOUNT="+isolationOwn,
	)
	equalLines(t, g.properties(t, "account", isolationOwn, isolationOwn, isolationOwnDesktop), want)
}

func TestDefaultDesktopKeepsTheAccountItIsBoundTo(t *testing.T) {
	g := newIsolationGuest(t)
	if err := os.WriteFile(g.run+"/systemd/system/desktop-session.service.d/account-scope", []byte(isolationOwn+" shared default subject\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	head, secrets := g.common()
	want := []string{head, "TemporaryFileSystem=" + g.run + "/account-routes:ro", "InaccessiblePaths=-/tmp/.workbench-accounts"}
	want = append(want, g.accountData("default")...)
	want = append(want,
		"TemporaryFileSystem="+g.data+"/<wsl-user>-shared/backups:ro",
		"TemporaryFileSystem="+g.home+"/.local/share/desktop-profiles:ro",
		// Its own Electron profile and keyring, and the default login, stay.
		secrets,
		"InaccessiblePaths=-"+g.run+"/desktop-"+isolationOwnDesktop,
		"InaccessiblePaths=-"+g.run+"/desktop-"+isolationOtherDesktop,
		"BindPaths="+g.run+"/workbench-browser/accounts/"+isolationOwn+":"+g.run+"/workbench-browser",
		"SupplementaryGroups=wbacct-"+isolationOwn,
		"Environment=DESKTOP_ACCOUNT="+isolationOwn,
	)
	equalLines(t, g.properties(t, "bound", isolationOwn, "default", ""), want)

	// Bound to an account's own profile, the default login is hidden too.
	got := g.properties(t, "bound", isolationOwn, isolationOwn, "")
	if !containsLine(got, "InaccessiblePaths=-"+g.home+"/.<wsl-user>/.credentials.json") || !containsLine(got, "BindPaths="+g.data+"/<wsl-user>-accounts/"+isolationOwn) || containsLine(got, "BindPaths="+g.data+"/<wsl-user>-accounts/default") {
		t.Fatalf("bound to its own profile:\n%s", strings.Join(got, "\n"))
	}
}

func TestDesktopWithoutAccountKeepsOnlyTheSharedOpener(t *testing.T) {
	g := newIsolationGuest(t)
	got := g.properties(t, "account", "", "default", isolationOwnDesktop)
	for _, line := range got {
		if strings.Contains(line, "workbench-browser") || strings.Contains(line, "wbacct-") || strings.HasPrefix(line, "Environment=") {
			t.Fatalf("a Desktop without an account reached an account's opener: %s", line)
		}
	}
	if !containsLine(got, "InaccessiblePaths=-"+g.run+"/desktop-session") || !containsLine(got, "BindPaths="+g.data+"/<wsl-user>-accounts/default") || containsLine(got, "BindPaths="+g.data+"/<wsl-user>-accounts/"+isolationOwn) {
		t.Fatalf("pending Desktop:\n%s", strings.Join(got, "\n"))
	}
}

func TestApplicationDesktopKeepsNoAccount(t *testing.T) {
	g := newIsolationGuest(t)
	if err := os.MkdirAll(g.run+"/desktop-"+isolationApp, 0o700); err != nil {
		t.Fatal(err)
	}
	head, secrets := g.common()
	want := []string{head, "TemporaryFileSystem=" + g.run + "/account-routes:ro", "InaccessiblePaths=-/tmp/.workbench-accounts"}
	want = append(want, g.accountData()...)
	want = append(want,
		"TemporaryFileSystem="+g.data+"/<wsl-user>-shared/backups:ro",
		"TemporaryFileSystem="+g.home+"/.local/share/desktop-profiles:ro",
		"TemporaryFileSystem="+g.home+"/.config/Claude:ro",
		"TemporaryFileSystem="+g.home+"/.local/share/keyrings:ro",
		"InaccessiblePaths=-"+g.home+"/.<wsl-user>/.credentials.json",
		secrets,
		"InaccessiblePaths=-"+g.run+"/desktop-"+isolationOwnDesktop,
		"InaccessiblePaths=-"+g.run+"/desktop-"+isolationOtherDesktop,
		"InaccessiblePaths=-"+g.run+"/desktop-session",
	)
	equalLines(t, g.properties(t, "app", "", "", isolationApp), want)
}

func TestDesktopIsolationRefusesWhatItCannotName(t *testing.T) {
	g := newIsolationGuest(t)
	for _, args := range [][]string{
		{"other", isolationOwn, isolationOwn, isolationOwnDesktop},
		{"account", "../" + isolationOther, isolationOwn, isolationOwnDesktop},
		{"account", isolationOwn, "a b", isolationOwnDesktop},
		{"account", isolationOwn, isolationOwn, "../x"},
		{"bound", "", "default", ""},
	} {
		if out, err := g.bash(t, `account_isolation_properties "$@"`, append(args, g.run)...); err == nil {
			t.Fatalf("%q accepted:\n%s", args, out)
		}
	}
	// Unit properties are lists separated by spaces.
	spaced := filepath.Join(t.TempDir(), "a home")
	if err := os.MkdirAll(spaced, 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-c", accountIsolationShell+"\naccount_isolation_properties account "+isolationOwn+" "+isolationOwn+" ''")
	cmd.Env = append(os.Environ(), "HOME="+spaced)
	if out, err := cmd.Output(); err == nil {
		t.Fatalf("a home with a space was accepted:\n%s", out)
	}
}

func TestFormerDataNameIsCoveredOnce(t *testing.T) {
	g := newIsolationGuest(t)
	former := filepath.Join(g.home, ".local/share/cage")
	if err := os.Rename(g.data, former); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("cage", g.data); err != nil {
		t.Fatal(err)
	}
	got := g.properties(t, "account", isolationOwn, isolationOwn, isolationOwnDesktop)
	if !containsLine(got, "TemporaryFileSystem="+former+"/<wsl-user>-accounts:ro") || containsLine(got, "TemporaryFileSystem="+g.data+"/<wsl-user>-accounts:ro") {
		t.Fatalf("former name:\n%s", strings.Join(got, "\n"))
	}
}

func TestAccountOpenerFolderIsMadeForTheAccountsGroup(t *testing.T) {
	g := newIsolationGuest(t)
	// The opener folder must belong to the browser service, never to the
	// work user, who could then place a socket there.
	if _, err := g.bash(t, `account_isolation_root_prepare "$@"`, isolationOwn, g.run); err == nil {
		t.Fatal("a folder of the work user was taken for the browser service's")
	}
	stat := "#!/bin/sh\ncase \"$2\" in %u) echo 1001 ;; %g) echo 1002 ;; *) exit 9 ;; esac\n"
	if err := os.WriteFile(filepath.Join(g.bin, "stat"), []byte(stat), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(g.sudoLog); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if _, err := g.bash(t, `account_isolation_root_prepare "$@"`, isolationOwn, g.run); err != nil {
		t.Fatal(err)
	}
	log, err := os.ReadFile(g.sudoLog)
	if err != nil {
		t.Fatal(err)
	}
	group := "wbacct-" + isolationOwn
	want := "install -d -m 0755 " + g.run + "/account-routes\n" +
		"mkdir -m 0711 /tmp/.workbench-accounts\n" +
		`sh -c getent group "$1" >/dev/null || groupadd --system "$1" >/dev/null 2>&1 || getent group "$1" >/dev/null sh ` + group + "\n" +
		"install -d -m 2750 -o 1001 -g 1002 " + g.run + "/workbench-browser/accounts\n" +
		"install -d -m 2750 -o 1001 -g " + group + " " + g.run + "/workbench-browser/accounts/" + isolationOwn + "\n"
	if string(log) != want {
		t.Fatalf("root steps\n got:\n%s\nwant:\n%s", log, want)
	}
	// Without an account only the folders of the exits and of the account
	// commands' /tmp are made.
	if err := os.Remove(g.sudoLog); err != nil {
		t.Fatal(err)
	}
	if _, err := g.bash(t, `account_isolation_root_prepare "$@"`, "", g.run); err != nil {
		t.Fatal(err)
	}
	if log, _ := os.ReadFile(g.sudoLog); string(log) != "install -d -m 0755 "+g.run+"/account-routes\nmkdir -m 0711 /tmp/.workbench-accounts\n" {
		t.Fatalf("without an account: %s", log)
	}
	if _, err := g.bash(t, `account_isolation_root_prepare "$@"`, "x;id", g.run); err == nil {
		t.Fatal("an invalid account was accepted")
	}
}

// launch runs a Desktop launcher's start path up to the unit it would start
// and returns the arguments of that systemd-run.
func (g isolationGuest) launch(t *testing.T, script string, env []string, args ...string) ([]string, string, error) {
	t.Helper()
	start := filepath.Join(filepath.Dir(g.sudoLog), "desktop-start.sh")
	captured := filepath.Join(filepath.Dir(g.sudoLog), "unit-args")
	_ = os.Remove(captured)
	if err := os.WriteFile(start, []byte("desktop_start() { shift 2; printf '%s\\n' \"$@\" > "+shellescape.Quote(captured)+"; }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(script, ". /usr/local/lib/desktop-start.sh\n") {
		t.Fatal("the launcher no longer starts its unit through desktop-start.sh")
	}
	script = strings.ReplaceAll(script, ". /usr/local/lib/desktop-start.sh\n", ". "+shellescape.Quote(start)+"\n")
	cmd := exec.Command("bash", append([]string{"-c", script, "--"}, args...)...)
	cmd.Env = append(append(os.Environ(), "HOME="+g.home, "PATH="+g.bin+":"+os.Getenv("PATH"), "SUDO_LOG="+g.sudoLog, "SUDO_OUT="+filepath.Dir(g.sudoLog)), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, string(out), err
	}
	data, err := os.ReadFile(captured)
	if err != nil {
		return nil, string(out), err
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n"), string(out), nil
}

func TestAccountDesktopLauncherAppliesTheIsolation(t *testing.T) {
	g := newIsolationGuest(t)
	command := accountDesktopCommand("", isolationOwnDesktop, isolationOwn, "shared", "persistent", "browser", "subject")
	if !strings.Contains(command, " -c "+shellescape.Quote(accountIsolationShell+linuxAccountDesktop)+" -- ") {
		t.Fatal("the launcher is sent without the isolation functions")
	}
	if got := accountDesktopIdentity(claudeAccount{ID: isolationOwn}, true); got != "CAGE_ACCOUNT_ID="+isolationOwn+" " {
		t.Fatalf("account given to the launcher: %q", got)
	}
	if got := accountDesktopIdentity(claudeAccount{ID: isolationOwn}, false); got != "" {
		t.Fatalf("a stop names the account: %q", got)
	}
	for _, a := range []claudeAccount{{ID: "x y"}, {ID: strings.ToUpper(isolationOwn)}, {}} {
		if got := accountDesktopIdentity(a, true); got != "" {
			t.Fatalf("account %q was passed on as %q", a.ID, got)
		}
	}
	// The standalone browser needs no Claude Desktop installed.
	args, out, err := g.launch(t, accountIsolationShell+linuxAccountDesktop, []string{"CAGE_ACCOUNT_ID=" + isolationOwn}, isolationOwnDesktop, isolationOwn, "shared", "persistent", "browser", "subject")
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	session := -1
	for i, arg := range args {
		if arg == "/usr/bin/dbus-run-session" {
			session = i
			break
		}
	}
	if len(args) < 2 || args[0] != "sudo" || args[1] != "systemd-run" || session < 0 {
		t.Fatalf("unexpected unit command:\n%s", strings.Join(args, "\n"))
	}
	for _, want := range []string{
		"--property=TemporaryFileSystem=/run/account-routes:ro",
		"--property=InaccessiblePaths=-/tmp/.workbench-accounts",
		"--property=TemporaryFileSystem=" + g.data + "/<wsl-user>-accounts:ro",
		"--property=BindPaths=" + g.data + "/<wsl-user>-accounts/" + isolationOwn,
		"--property=BindPaths=" + g.home + "/.local/share/desktop-profiles/" + isolationOwnDesktop,
		"--property=InaccessiblePaths=-" + g.home + "/.<wsl-user>/.credentials.json",
		"--property=Environment=DESKTOP_ACCOUNT=" + isolationOwn,
		"--property=NoNewPrivileges=yes",
	} {
		// Properties, not arguments of the session program.
		if !containsLine(args[:session], want) {
			t.Fatalf("unit lacks %q:\n%s", want, strings.Join(args, "\n"))
		}
	}
	if log, _ := os.ReadFile(g.sudoLog); !strings.Contains(string(log), "install -d -m 0755 /run/account-routes\n") {
		t.Fatalf("the exits' folder was not made: %s", log)
	}
	// A launcher given an invalid account starts nothing.
	if args, _, err := g.launch(t, accountIsolationShell+linuxAccountDesktop, []string{"CAGE_ACCOUNT_ID=../" + isolationOther}, isolationOwnDesktop, isolationOwn, "shared", "persistent", "browser", "subject"); err == nil {
		t.Fatalf("an invalid account started a Desktop: %q", args)
	}
	// The launcher alone, without the functions in front, starts nothing
	// either: an older controller cannot start an unconfined Desktop with it.
	if args, _, err := g.launch(t, linuxAccountDesktop, []string{"CAGE_ACCOUNT_ID=" + isolationOwn}, isolationOwnDesktop, isolationOwn, "shared", "persistent", "browser", "subject"); err == nil {
		t.Fatalf("the launcher started a Desktop without its isolation: %q", args)
	}
}

func TestApplicationLauncherAppliesTheIsolation(t *testing.T) {
	command := appDesktopCommand(isolationApp, "start")
	if !strings.Contains(command, " -c "+shellescape.Quote(accountIsolationShell+linuxAppDesktop)+" -- ") {
		t.Fatal("the application launcher is sent without the isolation functions")
	}
	// Its start path reads a root-owned installation record first; the order
	// of its steps is checked here instead.
	steps := []string{`account_isolation_prepare "" ""`, `account_isolation_root_prepare ""`, `isolation=$(account_isolation_properties app "" "" "$id")`, `props+=("--property=$line")`, `desktop_start "$runtime" "$unit.service" sudo systemd-run`}
	at := 0
	for _, step := range steps {
		i := strings.Index(linuxAppDesktop[at:], step)
		if i < 0 {
			t.Fatalf("linux-app-desktop.sh lacks %q after the previous step", step)
		}
		at += i + len(step)
	}
	if !strings.Contains(linuxAppDesktop[at:], `${props[@]+"${props[@]}"}`) {
		t.Fatal("the application's unit does not take its properties")
	}
}

func TestDefaultDesktopDropInCarriesTheIsolation(t *testing.T) {
	g := newIsolationGuest(t)
	script := defaultDesktopIsolation(isolationOwn, "default") + "printf '%s\\n' \"$isolation\" | sudo tee " + filepath.Join(g.run, "40-account.conf") + " >/dev/null\n"
	cmd := exec.Command("bash", "-ec", script)
	cmd.Env = append(os.Environ(), "HOME="+g.home, "PATH="+g.bin+":"+os.Getenv("PATH"), "SUDO_LOG="+g.sudoLog, "SUDO_OUT="+filepath.Dir(g.sudoLog))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(g.sudoLog), "40-account.conf"))
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	for _, want := range []string{
		"TemporaryFileSystem=/run/account-routes:ro",
		"InaccessiblePaths=-/tmp/.workbench-accounts",
		"TemporaryFileSystem=" + g.data + "/<wsl-user>-accounts:ro",
		"BindPaths=" + g.data + "/<wsl-user>-accounts/default",
		"TemporaryFileSystem=" + g.home + "/.local/share/desktop-profiles:ro",
		"Environment=DESKTOP_ACCOUNT=" + isolationOwn,
	} {
		if !containsLine(got, want) {
			t.Fatalf("drop-in lacks %q:\n%s", want, data)
		}
	}
	if containsLine(got, "BindPaths="+g.data+"/<wsl-user>-accounts/"+isolationOwn) || containsLine(got, "InaccessiblePaths=-"+g.home+"/.<wsl-user>/.credentials.json") {
		t.Fatalf("the default profile's Desktop kept the wrong login:\n%s", data)
	}
}

func containsLine(lines []string, want string) bool {
	for _, line := range lines {
		if line == want {
			return true
		}
	}
	return false
}
