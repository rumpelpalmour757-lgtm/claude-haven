package workbench

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/remotehost"
)

// Exercise the real desktop transport and its independent controller cookie
// jar. A standalone testServer has an account, but the desktop process does not.
type authenticatedLocalFixture struct {
	*gatewayLocalFixture
	controller *Server
}

func (f *authenticatedLocalFixture) Connect(ctx context.Context) (*remotehost.Session, error) {
	u, err := url.Parse(f.endpoint.URL)
	if err != nil {
		return nil, err
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	jar.SetCookies(u, []*http.Cookie{
		{Name: f.controller.cookieName(), Value: f.controller.currentSession(), Path: "/"},
		{Name: f.controller.cookieName() + "-desktop", Value: trustedViewProof(f.controller.token), Path: "/"},
	})
	return remotehost.LocalSession(ctx, f.endpoint.URL, remotehost.PublicManifest{Platform: "linux", InstanceID: strings.Repeat("a", 64)}, jar, (&net.Dialer{}).DialContext)
}

func authenticatedDesktop(t *testing.T) (*Server, *Server, string) {
	t.Helper()
	controller := testServer(t)
	upstream := httptest.NewServer(controller.handler())
	controller.origin = upstream.URL
	t.Cleanup(upstream.Close)
	s := testServer(t)
	s.account = nil
	s.desktopEntry = true
	fixture := &authenticatedLocalFixture{
		gatewayLocalFixture: &gatewayLocalFixture{endpoint: upstream, status: DesktopLocalStatus{Known: true, Available: true}},
		controller:          controller,
	}
	s.remote = newDesktopGateway(s.profile, fixture)
	t.Cleanup(s.remote.close)
	generation := chooseLocal(t, s.remote.desktop, s.remote.desktop.context().ConnectionID)
	return s, controller, generation
}

func desktopPost(t *testing.T, s *Server, generation, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("POST", s.origin+path, strings.NewReader(body))
	req.Header.Set("Origin", s.origin)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(connectionHeader, generation)
	req.AddCookie(&http.Cookie{Name: s.cookieName(), Value: s.currentSession()})
	req.AddCookie(&http.Cookie{Name: s.cookieName() + "-desktop", Value: trustedViewProof(s.token)})
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, req)
	return w
}

func TestDesktopGatewayHonorsControllerLockAndSessionRotation(t *testing.T) {
	s, controller, id := authenticatedDesktop(t)
	if got := gatewayRequest(s, "/api/client/notifications", id); got.Code != 200 {
		t.Fatalf("open desktop: %d %s", got.Code, got.Body.String())
	}
	if got := gatewayRequest(s, "/api/client/notifications", "stale"); got.Code != http.StatusConflict {
		t.Fatalf("stale generation: %d", got.Code)
	}
	if got := gatewayRequest(s, "/api/gateway-access", id); got.Code != http.StatusNotFound {
		t.Fatalf("internal controller endpoint forwarded to window: %d", got.Code)
	}
	if got := gatewayRequest(controller, "/api/gateway-access", ""); got.Code != http.StatusForbidden {
		t.Fatalf("ordinary browser entered controller endpoint: %d", got.Code)
	}

	before := controller.currentSession()
	rotated := desktopPost(t, s, id, "/api/account/device-revoke", `{"kind":"biometric"}`)
	if rotated.Code != http.StatusOK || controller.currentSession() == before || len(rotated.Result().Cookies()) != 0 {
		t.Fatalf("controller rotation: %d %s", rotated.Code, rotated.Body.String())
	}
	if got := gatewayRequest(s, "/api/client/notifications", id); got.Code != http.StatusOK {
		t.Fatalf("controller cookie did not refresh in the desktop transport: %d", got.Code)
	}

	app := httptest.NewServer(s.handler())
	defer app.Close()
	s.origin = app.URL
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.origin+"/api/client/approvals/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(&http.Cookie{Name: s.cookieName(), Value: s.currentSession()})
	req.AddCookie(&http.Cookie{Name: s.cookieName() + "-desktop", Value: trustedViewProof(s.token)})
	resp, err := app.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("approval stream: %d", resp.StatusCode)
	}
	done := make(chan struct{})
	go func() { _, _ = io.Copy(io.Discard, resp.Body); close(done) }()

	// Lock at the controller itself, outside the gateway request path.
	controller.account.lock()
	select {
	case <-done:
		if ctx.Err() != nil {
			t.Fatal("approval stream closed only after caller timeout")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("controller lock did not close the desktop approval stream")
	}
	for _, path := range []string{"/api/client/notifications", "/api/client/approvals/events", "/api/agent/native", "/api/agent/routes", "/api/client/project-shares", "/api/client/browser-extensions", "/api/client/plugins/sync", "/api/diagnostics/events", hostViewPrefix + "example/key/view/"} {
		if got := gatewayRequest(s, path, id); got.Code != http.StatusLocked {
			t.Errorf("locked %s: %d %s", path, got.Code, got.Body.String())
		}
	}
	for _, path := range []string{"/api/client/context", "/api/client/language", "/api/account"} {
		if got := gatewayRequest(s, path, id); got.Code != 200 {
			t.Errorf("locked bootstrap %s: %d %s", path, got.Code, got.Body.String())
		}
	}
}

func TestDesktopGatewayNeverReplaysNativeWorkAfterRelock(t *testing.T) {
	s, controller, id := authenticatedDesktop(t)
	submitted := desktopPost(t, s, id, "/api/agent/native", `{"connection_id":"`+id+`","request":{"action":"clipboardRead"}}`)
	var item agentNativeItem
	if submitted.Code != http.StatusAccepted || json.Unmarshal(submitted.Body.Bytes(), &item) != nil || item.ID == "" {
		t.Fatalf("submit: %d %s", submitted.Code, submitted.Body.String())
	}
	// No gateway request observes the lock itself.
	controller.account.lock()
	controller.account.mu.Lock()
	controller.account.setKey(make([]byte, 32))
	controller.account.mu.Unlock()
	s.agentNativeQueue.windows = map[string]time.Time{"window": time.Now().Add(time.Minute)}
	req := httptest.NewRequest(http.MethodGet, s.origin+"/api/agent/native?consumer=window", nil)
	req.Header.Set(connectionHeader, id)
	req.Header.Set("X-Cage-Agent-Window", "window")
	req.AddCookie(&http.Cookie{Name: s.cookieName(), Value: s.currentSession()})
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, req)
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != "{}" {
		t.Fatalf("old work reached new account epoch: %d %s", w.Code, w.Body.String())
	}
	if got := gatewayRequest(s, "/api/agent/native/"+item.ID, id); got.Code != http.StatusGone {
		t.Fatalf("stale native result: %d", got.Code)
	}
}

func TestDesktopGatewayRejectsUnverifiedControllerResponse(t *testing.T) {
	s, _ := gatewayFixture(t)
	s.account = nil
	s.desktopEntry = true
	id := chooseLocal(t, s.remote.desktop, s.remote.desktop.context().ConnectionID)
	if got := gatewayRequest(s, "/api/client/notifications", id); got.Code != http.StatusServiceUnavailable {
		t.Fatalf("ordinary 200 response was accepted as controller authorization: %d", got.Code)
	}
}

func TestDesktopGatewayRespectsViewScope(t *testing.T) {
	s, controller, id := authenticatedDesktop(t)
	for _, desktop := range []bool{false, true} {
		var resp *httptest.ResponseRecorder
		if desktop {
			resp = trustedDesktopRequest(t, s, "GET", "/api/client/context", "", nil)
		} else {
			resp = gatewayRequest(s, "/api/client/context", id)
		}
		var view ClientContext
		if resp.Code != http.StatusOK || json.Unmarshal(resp.Body.Bytes(), &view) != nil || !view.DesktopGateway || view.BrowserView == desktop {
			t.Fatalf("wrong sign-in options for desktop=%t", desktop)
		}
	}
	controller.account.mu.Lock()
	controller.account.trustedSession = true
	controller.account.mu.Unlock()
	if got := gatewayRequest(s, "/api/client/notifications", id); got.Code != http.StatusLocked {
		t.Errorf("browser must retain its own lock state: %d", got.Code)
	}
	if got := gatewayRequest(s, "/api/account", id); got.Code != http.StatusOK || !strings.Contains(got.Body.String(), `"unlocked":false`) {
		t.Errorf("browser account status must stay locked (%d)", got.Code)
	}
	for _, path := range []string{"/api/client/notifications", "/api/account"} {
		got := trustedDesktopRequest(t, s, "GET", path, "", map[string]string{connectionHeader: id})
		if got.Code != http.StatusOK || (path == "/api/account" && !strings.Contains(got.Body.String(), `"unlocked":true`)) {
			t.Errorf("desktop lost access to %s: %d", path, got.Code)
		}
	}
	if got := request(s, "POST", "/api/client/trusted-login", s.origin, "{}", true); got.Code != http.StatusForbidden {
		t.Errorf("desktop approval required: %d", got.Code)
	}
}
