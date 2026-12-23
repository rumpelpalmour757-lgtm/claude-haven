package cage

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Lee-xeo/Claude-Cage/internal/guestprofile"
)

func TestDesktopServicesEnforceNoNewPrivilegesAndDropCapabilities(t *testing.T) {
	claudeUnit := ClaudeDesktopProvisionScript()
	for _, want := range []string{
		"NoNewPrivileges=yes",
		"RestrictSUIDSGID=yes",
		"CapabilityBoundingSet=",
		"AmbientCapabilities=",
		"LockPersonality=yes",
		"InaccessiblePaths=-/run/docker.sock -/var/run/docker.sock",
	} {
		if !strings.Contains(claudeUnit, want) {
			t.Errorf("desktop-session.service missing %q", want)
		}
	}

	// Ensure no wildcard sudoers rules exist in desktop or guest provisioning scripts.
	wildcardSudoers := regexp.MustCompile(`NOPASSWD:[^\n']*\*`)
	for name, script := range map[string]string{
		"ClaudeDesktopProvisionScript": claudeUnit,
		"GuestSetup":                   GuestSetup,
		"DesktopAppSupportScript":      DesktopAppSupportScript(),
	} {
		if match := wildcardSudoers.FindString(script); match != "" {
			t.Errorf("%s contains wildcard sudoers rule: %q", name, match)
		}
	}

	if !strings.Contains(claudeUnit, "NOPASSWD: /usr/local/libexec/claude-desktop-open --stdin") {
		t.Error("claude-desktop-open sudoers rule must use fixed --stdin argument")
	}

	// Verify code-editor and non-broker browser services also drop privileges.
	for _, unitHeader := range []string{
		"Description=Code editor",
		"Description=Virtual browser display",
		"Description=Browser window geometry and focus",
		"Description=Browser display pacing",
		"Description=Browser web access",
	} {
		idx := strings.Index(guestServices, unitHeader)
		if idx < 0 {
			t.Fatalf("missing unit header %q", unitHeader)
		}
		section := guestServices[idx:]
		if end := strings.Index(section, "\nUNIT"); end > 0 {
			section = section[:end]
		}
		for _, want := range []string{"NoNewPrivileges=yes", "RestrictSUIDSGID=yes", "CapabilityBoundingSet="} {
			if !strings.Contains(section, want) {
				t.Errorf("unit %q missing %q", unitHeader, want)
			}
		}
	}

	// NoNewPrivileges and the network namespace end where the user's service
	// manager starts a program. Every unit a user program runs in hides it, by
	// the parent folder: the user's own folder is mounted again at each login.
	editor := guestServices[strings.Index(guestServices, "Description=Code editor"):]
	editor = editor[:strings.Index(editor, "\nUNIT")]
	for name, unit := range map[string]string{"desktop-session.service": claudeUnit, "code-editor.service": editor} {
		if !strings.Contains(unit, "\nInaccessiblePaths=-/run/user\n") {
			t.Errorf("%s can reach the user's service manager", name)
		}
		if !strings.Contains(unit, "\nInaccessiblePaths=-/run/account-routes\n") {
			t.Errorf("%s can reach every account's exit", name)
		}
	}

	// systemd skips a path that is missing when the unit starts, and the browser
	// service reaches the accounts' exits through this folder.
	if !strings.Contains(guestServices, "sudo install -d -m 0755 /run/account-routes\n") {
		t.Error("nothing creates /run/account-routes before the first exit")
	}
	browser := guestServices[strings.Index(guestServices, "Description=Persistent browser"):]
	if browser = browser[:strings.Index(browser, "\nUNIT")]; strings.Contains(browser, "account-routes") {
		t.Error("the browser service cannot reach the accounts' exits")
	}

	// Verify linux-account-desktop.sh and linux-app-desktop.sh enforce the same systemd sandboxing.
	for _, rel := range []string{
		filepath.Join("..", "workbench", "linux-account-desktop.sh"),
		filepath.Join("..", "workbench", "linux-app-desktop.sh"),
	} {
		raw, err := os.ReadFile(rel)
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		text := string(raw)
		for _, want := range []string{
			"--property=NoNewPrivileges=yes",
			"--property=RestrictSUIDSGID=yes",
			"--property=CapabilityBoundingSet=",
			"--property=AmbientCapabilities=",
			"--property=LockPersonality=yes",
			"--property=InaccessiblePaths=-/run/docker.sock",
			"--property=InaccessiblePaths=-/var/run/docker.sock",
			`"--property=InaccessiblePaths=-/run/user"`,
			`"--property=InaccessiblePaths=-/run/account-routes"`,
		} {
			if !strings.Contains(text, want) {
				t.Errorf("%s missing %q", rel, want)
			}
		}
	}
}

func TestClaudeDesktopOpenStdinValidation(t *testing.T) {
	skipGuestScriptOnWindows(t)
	dir := t.TempDir()
	// Stub systemctl and claude-desktop in a temp dir.
	if err := os.WriteFile(filepath.Join(dir, "systemctl"), []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	recorded := filepath.Join(dir, "arg.txt")
	if err := os.WriteFile(filepath.Join(dir, "claude-desktop"), []byte("#!/bin/sh\nprintf '%s' \"$1\" > "+recorded+"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	runDir := filepath.Join(dir, "run")
	if err := os.MkdirAll(runDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runDir, "bus-address"), []byte("unix:path=/tmp/fake"), 0600); err != nil {
		t.Fatal(err)
	}
	script := strings.ReplaceAll(claudeDesktopOpen, "/run/desktop-session", runDir)
	script = strings.ReplaceAll(script, "/usr/bin/claude-desktop", filepath.Join(dir, "claude-desktop"))
	scriptPath := filepath.Join(dir, "open.sh")
	if err := os.WriteFile(scriptPath, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}

	run := func(stdin string, args ...string) error {
		cmd := exec.Command("/usr/bin/env", append([]string{"PATH=" + dir + ":" + os.Getenv("PATH"), "bash", scriptPath}, args...)...)
		cmd.Stdin = strings.NewReader(stdin)
		return cmd.Run()
	}
	if err := run("claude://oauth/callback?code=abc123\n", "--stdin"); err != nil {
		t.Fatalf("valid --stdin callback rejected: %v", err)
	}
	got, err := os.ReadFile(recorded)
	if err != nil || string(got) != "claude://oauth/callback?code=abc123" {
		t.Fatalf("unexpected callback arg: %q %v", got, err)
	}
	for _, bad := range []string{"https://evil.example\n", "claude://ok\nextra", strings.Repeat("a", 9000), ""} {
		if err := run(bad, "--stdin"); err == nil {
			t.Fatalf("invalid --stdin input accepted: %q", bad[:min(len(bad), 32)])
		}
	}
}

func TestGuestProfileTranslatesWorkbenchOpenGroup(t *testing.T) {
	p := &guestprofile.Profile{Options: guestprofile.Options{Username: "devuser", BrowserUsername: "devbrowser"}}
	out := p.Linux("sudo usermod -a -G workbench-open cage\nsudo usermod -a -G workbench-open cage-browser\n")
	if !strings.Contains(out, "-G workbench-open devuser") || !strings.Contains(out, "-G workbench-open devbrowser") {
		t.Fatalf("guestprofile did not rewrite workbench-open group users: %q", out)
	}
}

func TestGuestOpenUsesUnixSocketWithoutSudoUnderNoNewPrivileges(t *testing.T) {
	skipGuestScriptOnWindows(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node unavailable")
	}
	dir := t.TempDir()
	// t.TempDir() under macOS's per-user temporary directory gives a socket
	// path of about 130 bytes, past the 104-byte Unix socket limit, and Node
	// then exits without listening. Keep the socket in a short /tmp folder.
	sockDir, err := os.MkdirTemp("/tmp", "cage-open-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sockPath := filepath.Join(sockDir, "open.sock")
	// Start a minimal Node Unix-socket listener to verify guest-open never invokes sudo.
	serverJS := filepath.Join(dir, "srv.mjs")
	recorded := filepath.Join(dir, "req.json")
	code := `import http from "node:http";
import {writeFileSync} from "node:fs";
const s = http.createServer(async (req, res) => {
  let body = "";
  for await (const c of req) body += c;
  writeFileSync(process.argv[3], JSON.stringify({method: req.method, url: req.url, body: JSON.parse(body || "{}")}));
  res.end('{"ok":true}');
  s.close();
});
s.listen(process.argv[2], () => console.log("READY"));
`
	if err := os.WriteFile(serverJS, []byte(code), 0600); err != nil {
		t.Fatal(err)
	}
	srv := exec.Command(node, serverJS, sockPath, recorded)
	var srvErr strings.Builder
	srv.Stderr = &srvErr
	stdout, err := srv.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = srv.Process.Kill(); _ = srv.Wait() }()
	buf := make([]byte, 16)
	if _, err := stdout.Read(buf); err != nil {
		_ = srv.Wait()
		t.Fatalf("socket server did not become ready: %v\n%s", err, srvErr.String())
	}
	// Provide a poison sudo stub that fails if invoked.
	if err := os.WriteFile(filepath.Join(dir, "sudo"), []byte("#!/bin/sh\necho 'sudo must not be called' >&2\nexit 99\n"), 0755); err != nil {
		t.Fatal(err)
	}
	script := strings.ReplaceAll(guestOpen, "/run/workbench-browser/open.sock", sockPath)
	script = strings.ReplaceAll(script, "/usr/bin/node", `"`+node+`"`)
	cmd := exec.Command("sh", "-c", script, "open", "https://example.invalid/docs")
	cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "HOME="+dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("guest-open via open.sock failed: %v\n%s", err, out)
	}
	raw, err := os.ReadFile(recorded)
	if err != nil {
		t.Fatalf("open.sock did not record request: %v", err)
	}
	if !strings.Contains(string(raw), `"/new"`) || !strings.Contains(string(raw), `"https://example.invalid/docs"`) {
		t.Fatalf("unexpected open.sock payload: %s", raw)
	}
}
