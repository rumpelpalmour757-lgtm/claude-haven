package workbench

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/diagnostics"
)

// Read the real listener's registrations while unlocked. This also covers
// mobile routes assembled at runtime and sub-registrars in other files.
func extractServerAPIRoutes(t *testing.T, s *Server) [][2]string {
	t.Helper()
	w := request(s, "GET", "/api/agent/routes", "", "", true)
	var patterns []string
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &patterns) != nil {
		t.Fatalf("route discovery failed: %d", w.Code)
	}
	// The private gateway stream is deliberately absent from agent discovery.
	routes := [][2]string{{"GET", "/api/gateway-access"}}
	for _, pattern := range patterns {
		method, path, ok := strings.Cut(pattern, " ")
		if !ok || !strings.HasPrefix(path, "/api/") {
			continue
		}
		if path == "/api/gateway-access" {
			t.Fatal("internal authorization endpoint listed for agents")
		}
		routes = append(routes, [2]string{method, path})
	}
	if len(routes) < 80 {
		t.Fatalf("expected >= 80 registered /api routes, got %d", len(routes))
	}
	return routes
}

func fillPathParams(pattern string) string {
	replacer := strings.NewReplacer(
		"{id}", "11111111-1111-4111-8111-111111111111",
		"{action}", "status",
		"{target}", "browser",
		"{plugin}", "demo",
		"{app}", "demo",
	)
	return replacer.Replace(pattern)
}

func TestLockedDefaultDenyExhaustiveRouteTraversalAndZeroLeak(t *testing.T) {
	s := testServer(t)
	a, err := loadLocalAccount(s.profile)
	if err != nil {
		t.Fatal(err)
	}
	const (
		secretUser    = "SECRET-USER-ALPHA-991"
		secretProject = "SECRET-PROJECT-BETA-882"
		secretDiag    = "SECRET-DIAG-GAMMA-773"
	)
	if _, err := a.createAccount(secretUser, "lock-test-password", ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.lock)
	s.account = a
	routes := extractServerAPIRoutes(t, s)

	// Seed a sensitive project path and a sensitive diagnostic entry.
	projDir := filepath.Join(t.TempDir(), secretProject)
	if err := os.MkdirAll(projDir, 0700); err != nil {
		t.Fatal(err)
	}
	s.preferences.Workspace = projDir
	s.jobs.state = Job{ID: "job123456789", Kind: "start", Running: true, Message: "working on " + secretProject + " for " + secretUser, Error: secretDiag}
	_ = diagnostics.New(s.profile).Record("warn", "test", "diagnostic detail "+secretDiag+" for "+secretUser)

	// Lock the account.
	if err := a.lockAccess(false); err != nil {
		t.Fatal(err)
	}

	// Minimal explicit allowlist for authenticated sessions while locked.
	allowedWhenLocked := map[string]bool{
		"POST /api/session":                     true,
		"POST /api/launch":                      true, // launcher-token bootstrap
		"POST /api/handoff":                     true, // launcher-token bootstrap
		"GET /api/remote/manifest":              true,
		"GET /api/account":                      true,
		"POST /api/account/{action}":            true, // non-unlock actions still return 423 inside accountAction
		"GET /api/appearance":                   true,
		"GET /api/client/about":                 true,
		"GET /api/client/language":              true,
		"POST /api/client/language":             true,
		"POST /api/desktop-local/{action}":      true, // launcher-token authenticated
		"POST /api/desktop-local/trusted-login": true, // launcher-token authenticated
		"POST /api/desktop-owner":               true, // desktopEntry only
	}

	for _, rt := range routes {
		method, pattern := rt[0], rt[1]
		if allowedWhenLocked[method+" "+pattern] {
			continue
		}
		path := fillPathParams(pattern)
		body := ""
		if method == "POST" || method == "PUT" || method == "PATCH" {
			body = "{}"
		}
		r := httptest.NewRequest(method, s.origin+path, strings.NewReader(body))
		r.Header.Set("Origin", s.origin)
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: s.cookieName(), Value: s.currentSession()})
		if pattern == "/api/host-cli" {
			// Supply valid host-CLI proof to verify the account lock gate blocks it too.
			r.Header.Set(hostCLIHeader, hostCLIProof(s.token))
		}
		w := httptest.NewRecorder()
		s.handler().ServeHTTP(w, r)
		if w.Code != http.StatusLocked {
			t.Errorf("LOCK BYPASS: %s %s (pattern %s) returned %d instead of 423: %q", method, path, pattern, w.Code, w.Body.String())
		}
	}

	// Explicitly double-check previously bypassing routes & plugin views.
	for _, tc := range [][2]string{
		{"GET", "/api/client/approvals/events"},
		{"POST", "/api/client/approvals/abc"},
		{"GET", "/api/client/notifications"},
		{"POST", "/api/client/notifications"},
		{"POST", "/api/client/about"},
		{"GET", "/api/agent/native"},
		{"POST", "/api/agent/native"},
		{"POST", "/api/agent/native/window"},
		{"GET", "/api/agent/routes"},
		{"GET", "/api/diagnostics"},
		{"POST", "/api/diagnostics/events"},
		{"GET", "/api/diagnostics/export"},
		{"POST", "/api/account/profile"},
		{"POST", "/api/account/password"},
		{"POST", "/api/account/device-enroll"},
		{"POST", "/api/account/device-revoke"},
		{"POST", "/api/account/recovery-generate"},
		{"GET", "/plugin-views/demo/" + strings.Repeat("a", 32) + "/main/"},
	} {
		w := request(s, tc[0], tc[1], s.origin, "{}", true)
		if w.Code != http.StatusLocked {
			t.Errorf("CRITICAL LOCK BYPASS: %s %s returned %d (want 423)", tc[0], tc[1], w.Code)
		}
	}

	// Verify NONE of the allowlisted locked responses leak username, project name, or diagnostic detail.
	checkNoLeak := func(label string, body string) {
		for _, needle := range []string{secretUser, secretProject, secretDiag} {
			if strings.Contains(body, needle) {
				t.Errorf("LOCK INFO LEAK in %s: exposed %q in %s", label, needle, body)
			}
		}
	}
	for _, ep := range []string{"/api/account", "/api/appearance", "/api/client/about", "/api/client/language"} {
		w := request(s, "GET", ep, "", "", true)
		if w.Code != http.StatusOK {
			t.Fatalf("allowlisted locked route %s failed: %d %s", ep, w.Code, w.Body.String())
		}
		checkNoLeak(ep, w.Body.String())
	}
	// Agent-initiator locked status read must also redact everything sensitive.
	for _, ep := range []string{"/api/status", "/api/agent/jobs/job123456789"} {
		r := httptest.NewRequest("GET", s.origin+ep, nil)
		r.Header.Set(jobInitiatorHeader, jobInitiatorAgent)
		r.AddCookie(&http.Cookie{Name: s.cookieName(), Value: s.currentSession()})
		w := httptest.NewRecorder()
		s.handler().ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("locked agent read %s failed: %d", ep, w.Code)
		}
		checkNoLeak("agent:"+ep, w.Body.String())
	}
}

func TestLockedDisconnectsApprovalSSEAndCancelsQueuedNativeWork(t *testing.T) {
	s := testServer(t)
	ts := httptest.NewServer(s.handler())
	defer ts.Close()
	s.origin = ts.URL

	// 1. Open active approval SSE stream while unlocked.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sseReq, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/client/approvals/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	sseReq.AddCookie(&http.Cookie{Name: s.cookieName(), Value: s.currentSession()})
	sseReq.AddCookie(&http.Cookie{Name: s.cookieName() + "-desktop", Value: trustedViewProof(s.token)})
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatal(err)
	}
	defer sseResp.Body.Close()
	if sseResp.StatusCode != http.StatusOK {
		t.Fatalf("unlocked approvals SSE status=%d want 200", sseResp.StatusCode)
	}

	// 2. Queue a pending agent-native item while unlocked.
	ticket := s.issueTicket()
	reg := request(s, "POST", "/api/agent/native/window", s.origin, `{"ticket":"`+ticket+`"}`, true)
	if reg.Code != http.StatusOK {
		t.Fatalf("register native window: %d %s", reg.Code, reg.Body.String())
	}
	subReq := httptest.NewRequest("POST", s.origin+"/api/agent/native", strings.NewReader(`{"connection_id":"local","request":{"action":"clipboardRead"}}`))
	subReq.Header.Set("Origin", s.origin)
	subReq.Header.Set("Content-Type", "application/json")
	subReq.AddCookie(&http.Cookie{Name: s.cookieName(), Value: s.currentSession()})
	subReq.AddCookie(&http.Cookie{Name: s.cookieName() + "-desktop", Value: trustedViewProof(s.token)})
	subW := httptest.NewRecorder()
	s.handler().ServeHTTP(subW, subReq)
	if subW.Code != http.StatusAccepted {
		t.Fatalf("submit native item: %d %s", subW.Code, subW.Body.String())
	}

	// 3. Lock the account via HTTP API.
	s.agentNativeQueue.mu.Lock()
	s.agentNativeQueue.items = append(s.agentNativeQueue.items, &agentNativeItem{
		ID: "in-progress", Status: "running", Request: json.RawMessage(`{"action":"example"}`), claimed: time.Now(), created: time.Now(),
	})
	s.agentNativeQueue.mu.Unlock()
	lockW := request(s, "POST", "/api/account/lock", s.origin, "{}", true)
	if lockW.Code != http.StatusOK {
		t.Fatalf("lock failed: %d %s", lockW.Code, lockW.Body.String())
	}

	// 4. Active SSE stream MUST close promptly after lock.
	closed := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, sseResp.Body)
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("active /api/client/approvals/events SSE stayed open after lock")
	}

	// 5. Queued native item MUST be marked failed (not left pending for later execution).
	s.agentNativeQueue.mu.Lock()
	for _, item := range s.agentNativeQueue.items {
		if item.Status != "failed" || item.Request != nil {
			t.Errorf("queued agent native item %s stayed %q after lock", item.ID, item.Status)
		}
		if got := strings.Contains(item.Error, "可能已执行"); got != (item.ID == "in-progress") {
			t.Errorf("unexpected execution warning for %s: %q", item.ID, item.Error)
		}
	}
	s.agentNativeQueue.mu.Unlock()
}

func TestWorkspaceControlBridgeRejectsAllRoutesWhenLocked(t *testing.T) {
	s := testServer(t)
	s.bundledPlugins().ensure()
	bridge, err := s.startWorkspaceControlBridge()
	if err != nil {
		t.Fatal(err)
	}
	defer bridge.Close()

	call := func(method, path, body string) int {
		t.Helper()
		req, err := http.NewRequest(method, bridge.URL()+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+bridge.Token())
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}

	if code := call(http.MethodGet, "/status", ""); code != http.StatusOK {
		t.Fatalf("unlocked bridge /status=%d want 200", code)
	}

	s.account.lock()
	for _, tc := range [][3]string{
		{http.MethodGet, "/status", ""},
		{http.MethodPost, "/appearance", `{"mode":"dark"}`},
		{http.MethodPost, "/preferences", `{"clock_12_hour":true}`},
		{http.MethodPost, "/extensions", `{"action":"disable","name":"plugin-studio"}`},
	} {
		if code := call(tc[0], tc[1], tc[2]); code != http.StatusLocked {
			t.Errorf("locked workspace-control %s %s returned %d want 423", tc[0], tc[1], code)
		}
	}
}

func TestDeviceEnrollmentRequiresPasswordReauthentication(t *testing.T) {
	s := testServer(t)
	a := newTestAccount(t)
	s.account = a

	// Missing password must fail.
	w := request(s, "POST", "/api/account/device-enroll", s.origin, `{"kind":"biometric"}`, true)
	if w.Code == http.StatusOK {
		t.Fatalf("device-enroll succeeded without password: %d %s", w.Code, w.Body.String())
	}
	a.nextAttempt = time.Time{}

	// Wrong password must fail.
	w = request(s, "POST", "/api/account/device-enroll", s.origin, `{"kind":"biometric","password":"wrong-password"}`, true)
	if w.Code == http.StatusOK {
		t.Fatalf("device-enroll succeeded with wrong password: %d %s", w.Code, w.Body.String())
	}
	a.nextAttempt = time.Time{}

	// Correct password must succeed.
	w = request(s, "POST", "/api/account/device-enroll", s.origin, `{"kind":"biometric","password":"initial-test-password"}`, true)
	if w.Code != http.StatusOK {
		t.Fatalf("device-enroll failed with valid password: %d %s", w.Code, w.Body.String())
	}
	var cred deviceCredential
	if err := json.Unmarshal(w.Body.Bytes(), &cred); err != nil || cred.ID == "" || cred.Secret == "" {
		t.Fatalf("invalid device credential reply: %s", w.Body.String())
	}
}

func TestPasswordChangeLogoutAndRevocationInvalidateSessionsAndCredentials(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())

	s := testServer(t)
	a := newTestAccount(t)
	s.account = a
	devices, err := trustedDevicesDir()
	if err != nil {
		t.Fatal(err)
	}

	// Enroll biometric device and trusted login.
	cred, err := a.enrollDevice("biometric", "initial-test-password")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.trustedLogin("enable", "initial-test-password", devices); err != nil {
		t.Fatal(err)
	}
	trustFile := filepath.Join(devices, a.record.TrustedUnlock.ID+".json")
	if _, err := os.Stat(trustFile); err != nil {
		t.Fatalf("expected trusted-local file before password change: %v", err)
	}

	// Capture old session cookie and old epoch.
	oldSession := s.currentSession()
	oldEpoch, _ := a.access()

	// 1. Password change must revoke devices, trusted login, rotate session, and cancel old epoch.
	w := request(s, "POST", "/api/account/password", s.origin, `{"old_password":"initial-test-password","password":"rotated-test-password","confirm_password":"rotated-test-password"}`, true)
	if w.Code != http.StatusOK {
		t.Fatalf("password change failed: %d %s", w.Code, w.Body.String())
	}
	if s.currentSession() == oldSession {
		t.Fatal("password change did not rotate session token")
	}
	select {
	case <-oldEpoch.Done():
	default:
		t.Fatal("password change did not cancel previous access epoch")
	}
	// Request using OLD session cookie MUST return 401.
	oldReq := httptest.NewRequest("GET", s.origin+"/api/settings", nil)
	oldReq.AddCookie(&http.Cookie{Name: s.cookieName(), Value: oldSession})
	oldW := httptest.NewRecorder()
	s.handler().ServeHTTP(oldW, oldReq)
	if oldW.Code != http.StatusUnauthorized {
		t.Fatalf("old session cookie worked after password change: %d", oldW.Code)
	}
	// Stale trusted-local file must be deleted and old device/trusted login must fail.
	if _, err := os.Stat(trustFile); !os.IsNotExist(err) {
		t.Fatalf("trusted-local file survived password change: %v", err)
	}
	a.lock()
	if err := a.unlockDevice("biometric", cred); err == nil {
		t.Fatal("old biometric credential still unlocked after password change")
	}
	if err := a.trustedLogin("resume", "", devices); err == nil {
		t.Fatal("old trusted login still unlocked after password change")
	}
	// Re-login with new password works cleanly.
	if w := request(s, "POST", "/api/account/unlock", s.origin, `{"password":"rotated-test-password"}`, true); w.Code != http.StatusOK {
		t.Fatalf("re-login after password change failed: %d %s", w.Code, w.Body.String())
	}

	// 2. Device revocation must invalidate old session cookie and old device credential.
	cred2, err := a.enrollDevice("biometric", "rotated-test-password")
	if err != nil {
		t.Fatal(err)
	}
	sessionBeforeRevoke := s.currentSession()
	w = request(s, "POST", "/api/account/device-revoke", s.origin, `{"kind":"biometric"}`, true)
	if w.Code != http.StatusOK {
		t.Fatalf("device-revoke failed: %d %s", w.Code, w.Body.String())
	}
	if s.currentSession() == sessionBeforeRevoke {
		t.Fatal("device-revoke did not rotate session token")
	}
	revokedReq := httptest.NewRequest("GET", s.origin+"/api/settings", nil)
	revokedReq.AddCookie(&http.Cookie{Name: s.cookieName(), Value: sessionBeforeRevoke})
	revokedW := httptest.NewRecorder()
	s.handler().ServeHTTP(revokedW, revokedReq)
	if revokedW.Code != http.StatusUnauthorized {
		t.Fatalf("old session cookie worked after device revocation: %d", revokedW.Code)
	}
	a.lock()
	if err := a.unlockDevice("biometric", cred2); err == nil {
		t.Fatal("revoked biometric credential still unlocked")
	}
	if err := a.unlock("rotated-test-password"); err != nil {
		t.Fatal(err)
	}

	// 3. Logout (when stop succeeds) must invalidate old session cookie and revoke devices/trust.
	sessionBeforeLogout := s.currentSession()
	finished := make(chan struct{})
	s.launch(httptest.NewRecorder(), "stop", func() error {
		<-finished
		return nil
	})
	w = request(s, "POST", "/api/account/logout", s.origin, "{}", true)
	if w.Code != http.StatusOK {
		t.Fatalf("logout failed: %d %s", w.Code, w.Body.String())
	}
	close(finished)
	s.op.Lock()
	s.op.Unlock()
	if s.currentSession() == sessionBeforeLogout {
		t.Fatal("logout did not rotate/invalidate session token")
	}
	logoutReq := httptest.NewRequest("GET", s.origin+"/api/settings", nil)
	logoutReq.AddCookie(&http.Cookie{Name: s.cookieName(), Value: sessionBeforeLogout})
	logoutW := httptest.NewRecorder()
	s.handler().ServeHTTP(logoutW, logoutReq)
	if logoutW.Code != http.StatusUnauthorized {
		t.Fatalf("old session cookie worked after logout: %d", logoutW.Code)
	}
}
