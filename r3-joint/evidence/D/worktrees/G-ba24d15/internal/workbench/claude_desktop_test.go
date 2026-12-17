package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestClaudeDesktopSnapshotFailureReason(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("snapshot executes in the Linux guest; fixture requires POSIX executables")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 unavailable")
	}
	dir := t.TempDir()
	for name, script := range map[string]string{
		"dpkg-query": "#!/bin/sh\nprintf 'install ok installed\\n4.4212.0\\n'\n",
		"systemctl":  "#!/bin/sh\nif [ \"$1\" = is-active ]; then printf '%s\\n' \"$TEST_ACTIVE\"; else printf '%s\\n' \"$TEST_RESULT\"; fi\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ active, result, want string }{
		{"failed", "oom-kill", "oom-kill"}, {"failed", "exit-code", ""}, {"active", "oom-kill", ""},
	} {
		cmd := exec.Command("sh", "-c", claudeDesktopSnapshot)
		cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "TEST_ACTIVE="+tc.active, "TEST_RESULT="+tc.result)
		out, err := cmd.CombinedOutput()
		var state claudeDesktopState
		if err != nil || json.Unmarshal(out, &state) != nil {
			t.Fatalf("snapshot: %v %s", err, out)
		}
		if state.FailureReason != tc.want || state.Failed != (tc.active == "failed") || state.Running != (tc.active == "active") {
			t.Fatalf("%+v: %+v", tc, state)
		}
	}
}

func TestClaudeDesktopControlBoundary(t *testing.T) {
	s := testServer(t)
	for _, path := range []string{"/api/<wsl-user>-desktop/install", "/api/<wsl-user>-desktop/update", "/api/<wsl-user>-desktop/start", "/api/<wsl-user>-desktop/stop"} {
		if w := request(s, "POST", path, s.origin, "{}", false); w.Code != 401 {
			t.Fatalf("%s without session: %d", path, w.Code)
		}
		if w := request(s, "POST", path, "https://<wsl-user>.ai", "{}", true); w.Code != 403 {
			t.Fatalf("%s cross-origin: %d", path, w.Code)
		}
		if w := request(s, "POST", path, s.origin, `{"command":"touch /tmp/untrusted"}`, true); w.Code != 400 {
			t.Fatalf("%s accepted arbitrary command: %d", path, w.Code)
		}
		if w := request(s, "POST", path, s.origin, "{}", true); w.Code != 409 {
			t.Fatalf("%s must require running VM: %d", path, w.Code)
		}
	}
	for _, body := range []string{`{"width":1,"height":1000}`, `{"width":8193,"height":1000}`, `{"width":1000,"height":8193}`, `{"width":"1024;command","height":768}`,
		`{"width":1000,"height":800,"scale":0.5}`, `{"width":1000,"height":800,"scale":4.5}`, `{"width":1000,"height":800,"scale":"2;command"}`} {
		if w := request(s, "POST", "/api/<wsl-user>-desktop/resize", s.origin, body, true); w.Code != 400 {
			t.Fatalf("invalid geometry: %d", w.Code)
		}
	}
}

func TestClaudeDesktopUpdateStopsAndRestartsRunningInstances(t *testing.T) {
	acctA := strings.Repeat("a", 24)
	acctBrowserOnly := strings.Repeat("b", 24)
	acctStopped := strings.Repeat("c", 24)

	const email = "work@example.org"
	setupServer := func(t *testing.T, id string) (*Server, *[]string) {
		t.Helper()
		s := testServer(t)
		owner := claudeAccount{ID: acctA, Source: "managed", Email: email, Organization: "org", Label: "工作", DesktopInstanceID: id, BrowserProfile: id == acctBrowserOnly}
		if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{owner}, DefaultDesktopRemoved: id != "default"}); err != nil {
			t.Fatal(err)
		}
		s.claudeAccounts.probe = func(context.Context, string) (claudeGuestSnapshot, error) {
			return claudeGuestSnapshot{LoggedIn: true, Email: owner.Email, Organization: owner.Organization}, nil
		}
		var trace []string
		s.desktopAction = func(_ context.Context, instance string, _ claudeAccount, action string) error {
			trace = append(trace, action+":"+instance)
			return nil
		}
		s.claudeDesktopHooks = &claudeDesktopTestHooks{
			inspect: func(context.Context) (map[string]desktopObservation, error) {
				return map[string]desktopObservation{id: {Running: id != acctStopped, BrowserOnly: id == acctBrowserOnly}}, nil
			},
			stopDefault: func(context.Context) error {
				trace = append(trace, "stop:default")
				return nil
			},
			startDefault: func() error {
				trace = append(trace, "start:default")
				return nil
			},
			maintenance: func(_ context.Context, script string) error {
				if !strings.Contains(script, "<wsl-user>-desktop") {
					t.Fatalf("unexpected maintenance script: %q", script)
				}
				trace = append(trace, "maintenance")
				return nil
			},
		}
		return s, &trace
	}

	for _, tc := range []struct {
		name, id string
		want     []string
	}{
		{"active-default", "default", []string{"stop:default", "maintenance", "start:default"}},
		{"active-numbered", acctA, []string{"stop:" + acctA, "maintenance", "start:" + acctA}},
		{"browser-only", acctBrowserOnly, []string{"maintenance"}},
		{"stopped", acctStopped, []string{"maintenance"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, trace := setupServer(t, tc.id)
			beforeRev := s.desktopCatalogRevision.Load()
			if err := s.updateClaudeDesktop(); err != nil {
				t.Fatalf("updateClaudeDesktop: %v", err)
			}
			if !reflect.DeepEqual(*trace, tc.want) {
				t.Fatalf("trace=%v, want %v", *trace, tc.want)
			}
			if s.desktopCatalogRevision.Load() <= beforeRev {
				t.Fatal("expected desktopCatalogRevision to advance after update")
			}
		})
	}

	for _, tc := range []struct {
		name, foreign string
		browserOnly   bool
	}{
		{"mixed-active-desktops-rejected-before-maintenance", "default", false},
		{"foreign-active-browser-only-rejected-before-maintenance", acctBrowserOnly, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, trace := setupServer(t, acctA)
			s.claudeDesktopHooks.inspect = func(context.Context) (map[string]desktopObservation, error) {
				return map[string]desktopObservation{
					acctA:      {Running: true},
					tc.foreign: {Running: true, BrowserOnly: tc.browserOnly},
				}, nil
			}
			beforeRev := s.desktopCatalogRevision.Load()
			if err := s.updateClaudeDesktop(); !errors.Is(err, errEnvironmentShared) || len(*trace) != 0 {
				t.Fatalf("mixed desktop update: trace=%v, err=%v", *trace, err)
			}
			if id, err := s.soleEnvironmentDesktop(); err != nil || id != acctA || s.desktopCatalogRevision.Load() != beforeRev {
				t.Fatalf("owner changed to %q: %v", id, err)
			}
			if _, err := os.Stat(filepath.Join(s.instanceDir(), "<wsl-user>-desktop-update.json")); !os.IsNotExist(err) {
				t.Fatalf("wrote recovery state for refused desktop: %v", err)
			}
		})
	}

	t.Run("corrupt-recovery-record-does-not-block-update", func(t *testing.T) {
		s, trace := setupServer(t, "default")
		if err := os.MkdirAll(s.instanceDir(), 0700); err != nil {
			t.Fatal(err)
		}
		recoveryPath := filepath.Join(s.instanceDir(), "<wsl-user>-desktop-update.json")
		if err := os.WriteFile(recoveryPath, []byte("{corrupt"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := s.updateClaudeDesktop(); err != nil {
			t.Fatalf("corrupt recovery record blocked update: %v", err)
		}
		want := []string{
			"stop:default", "maintenance", "start:default",
		}
		if !reflect.DeepEqual(*trace, want) {
			t.Fatalf("trace=%v, want %v", *trace, want)
		}
	})

	t.Run("failed-stop-does-not-start-maintenance", func(t *testing.T) {
		s, trace := setupServer(t, "default")
		s.claudeDesktopHooks.stopDefault = func(context.Context) error {
			*trace = append(*trace, "stop:default")
			return errors.New("default stop failed")
		}
		err := s.updateClaudeDesktop()
		want := []string{"stop:default"}
		if err == nil || !strings.Contains(err.Error(), "default stop failed") || !reflect.DeepEqual(*trace, want) {
			t.Fatalf("trace=%v, err=%v", *trace, err)
		}
	})

	t.Run("package-retry-restores-only-owned-instance-and-observed-login", func(t *testing.T) {
		s, trace := setupServer(t, acctA)
		s.claudeDesktopHooks.inspect = func(context.Context) (map[string]desktopObservation, error) {
			return map[string]desktopObservation{acctA: {Running: true, Identity: &claudeGuestSnapshot{LoggedIn: true, Email: email, Organization: "org"}}}, nil
		}
		maintenance := s.claudeDesktopHooks.maintenance
		s.claudeDesktopHooks.maintenance = func(context.Context, string) error {
			*trace = append(*trace, "maintenance-fail")
			return errors.New("apt failed")
		}
		err := s.updateClaudeDesktop()
		want := []string{"stop:" + acctA, "maintenance-fail"}
		if err == nil || !strings.Contains(err.Error(), "apt failed") || !reflect.DeepEqual(*trace, want) {
			t.Fatalf("trace=%v, err=%v", *trace, err)
		}
		s.claudeDesktopHooks.inspect = func(context.Context) (map[string]desktopObservation, error) {
			return map[string]desktopObservation{}, nil
		}
		s.desktopAction = func(_ context.Context, instance string, owner claudeAccount, action string) error {
			*trace = append(*trace, action+":"+instance+"="+owner.Email)
			return nil
		}
		s.claudeDesktopHooks.maintenance = maintenance
		if err = s.updateClaudeDesktop(); err != nil {
			t.Fatal(err)
		}
		want = append(want, "maintenance", "start:"+acctA+"="+email)
		if !reflect.DeepEqual(*trace, want) {
			t.Fatalf("trace=%v, want %v", *trace, want)
		}
		list, err := s.loadClaudeAccounts()
		if err != nil || list.desktopOwner(acctA) == nil || list.desktopOwner(acctA).DesktopStatus != "ready" {
			t.Fatal("failed to restore the native login", err)
		}
		// Once restored, a user-closed instance stays closed on the next update.
		if err = s.updateClaudeDesktop(); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(*trace, append(want, "maintenance")) {
			t.Fatalf("unexpected reopen: %v", *trace)
		}
	})

	t.Run("recovery-does-not-rebind-a-foreign-login", func(t *testing.T) {
		s, trace := setupServer(t, acctA)
		pending := map[string]*claudeGuestSnapshot{acctA: {LoggedIn: true, Email: "switched@example.org", Organization: "org"}}
		path := filepath.Join(s.instanceDir(), "<wsl-user>-desktop-update.json")
		if err := writePrivate(path, pending); err != nil {
			t.Fatal(err)
		}
		if err := s.restoreUpdatedDesktops(t.Context(), path, pending, []string{acctA}, map[string]desktopObservation{}); !errors.Is(err, errEnvironmentIdentity) || len(*trace) != 0 {
			t.Fatalf("recovery changed identity: trace=%v, err=%v", *trace, err)
		}
		list, err := s.loadClaudeAccounts()
		if err != nil || list.desktopOwner(acctA) == nil || list.desktopOwner(acctA).Email != email || list.desktopCount() != 1 {
			t.Fatal("recovery replaced the owner", err)
		}
	})

	t.Run("does-not-adopt-unregistered-running-account", func(t *testing.T) {
		s, trace := setupServer(t, "default")
		list, err := s.loadClaudeAccounts()
		if err != nil {
			t.Fatal(err)
		}
		list.find(acctA).DesktopInstanceID = ""
		if err = s.saveClaudeAccounts(list); err != nil {
			t.Fatal(err)
		}
		s.claudeDesktopHooks.inspect = func(context.Context) (map[string]desktopObservation, error) {
			return map[string]desktopObservation{acctA: {Running: true}}, nil
		}
		if err = s.updateClaudeDesktop(); !errors.Is(err, errEnvironmentShared) || len(*trace) != 0 {
			t.Fatalf("adopted unregistered desktop: trace=%v, err=%v", *trace, err)
		}
		saved, err := s.loadClaudeAccounts()
		if err != nil || !saved.hasDefaultDesktop() || saved.find(acctA) == nil || saved.find(acctA).DesktopInstanceID != "" {
			t.Fatal("update reassigned the default", err)
		}
	})

	t.Run("restart-failure-reports-updated-and-reopen-error", func(t *testing.T) {
		s, trace := setupServer(t, "default")
		start := s.claudeDesktopHooks.startDefault
		s.claudeDesktopHooks.startDefault = func() error {
			return errors.New("display timeout")
		}
		err := s.updateClaudeDesktop()
		if err == nil || !strings.Contains(err.Error(), "Claude Desktop 已更新") || !strings.Contains(err.Error(), "display timeout") {
			t.Fatalf("unexpected restart error: %v", err)
		}
		*trace = nil
		s.claudeDesktopHooks.inspect = func(context.Context) (map[string]desktopObservation, error) {
			return map[string]desktopObservation{}, nil
		}
		s.claudeDesktopHooks.startDefault = start
		if err = s.updateClaudeDesktop(); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(*trace, []string{"maintenance", "start:default"}) {
			t.Fatalf("retry should only reopen the outstanding window: %v", *trace)
		}
	})
}
