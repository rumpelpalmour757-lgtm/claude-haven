package workbench

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func desktopGet(t *testing.T, s *Server, generation, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("GET", s.origin+path, nil)
	req.Header.Set(connectionHeader, generation)
	req.AddCookie(&http.Cookie{Name: s.cookieName(), Value: s.currentSession()})
	req.AddCookie(&http.Cookie{Name: s.cookieName() + "-desktop", Value: trustedViewProof(s.token)})
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, req)
	return w
}

func untrustedGatewayPost(t *testing.T, s *Server, generation, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("POST", s.origin+path, strings.NewReader(body))
	req.Header.Set("Origin", s.origin)
	req.Header.Set("Content-Type", "application/json")
	if generation != "" {
		req.Header.Set(connectionHeader, generation)
	}
	req.AddCookie(&http.Cookie{Name: s.cookieName(), Value: s.currentSession()})
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, req)
	return w
}

// An untrusted browser tab attached to ServeDesktop (`cage desktop` without a
// native window owner) must never inherit the gateway's `-desktop` proof cookie
// or invoke `/api/client/trusted-login` to unlock the local workload.
func TestDesktopGatewayDoesNotEscalateUntrustedBrowserTab(t *testing.T) {
	for _, env := range []string{"LOCALAPPDATA", "XDG_CONFIG_HOME", "HOME"} {
		t.Setenv(env, t.TempDir())
	}
	workload := testServer(t)
	var err error
	workload.account, err = loadLocalAccount(workload.profile)
	if err != nil {
		t.Fatal(err)
	}
	workload.instanceID = randomToken()
	server := httptest.NewUnstartedServer(workload.handler())
	port := server.Listener.Addr().(*net.TCPAddr).Port
	workload.origin = "http://127.0.0.1:" + strconv.Itoa(port)
	server.Start()
	defer server.Close()

	record := controlFile{Port: port, PID: os.Getpid(), Token: workload.token}
	if err = writePrivate(filepath.Join(workload.profile, "control.json"), record); err != nil {
		t.Fatal(err)
	}
	c, err := openController(workload.profile)
	if err != nil {
		t.Fatal(err)
	}
	defer c.close()

	life := t.Context()
	bootstrap, cancel := context.WithTimeout(life, 5*time.Second)
	defer cancel()
	local := &desktopLocal{profile: workload.profile}
	session, err := local.localSession(life, bootstrap, c, desktopLocalReply{Identity: workload.identity, InstanceID: workload.instanceID})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	gateway := testServer(t)
	gateway.desktopEntry = true
	gateway.remote = newDesktopGateway(gateway.profile, local)
	d := gateway.remote.desktop
	d.active = &desktopTarget{id: d.generation, mode: "local", ctx: life, session: session}

	base, err := os.UserConfigDir()
	if runtime.GOOS == "windows" {
		base = os.Getenv("LOCALAPPDATA")
	}
	if err != nil {
		t.Fatal(err)
	}
	if err = workload.account.trustedLogin("create", "", filepath.Join(base, "Cage", "trusted-local")); err != nil {
		t.Fatal(err)
	}
	workload.account.lock()

	// 1. Untrusted browser tab cannot unlock via /api/client/trusted-login.
	body, _ := json.Marshal(trustedLoginRequest{Action: "resume", ConnectionID: d.generation})
	if w := untrustedGatewayPost(t, gateway, d.generation, "/api/client/trusted-login", string(body)); w.Code != http.StatusForbidden {
		t.Fatalf("untrusted browser invoked trusted-login: %d %s", w.Code, w.Body.String())
	}
	if workload.account.viewFor(true).Unlocked {
		t.Fatal("untrusted browser unlocked the local account")
	}

	// 2. Trusted native window CAN resume trusted-login.
	if w := desktopPost(t, gateway, d.generation, "/api/client/trusted-login", string(body)); w.Code != http.StatusOK {
		t.Fatalf("trusted desktop failed trusted-login: %d %s", w.Code, w.Body.String())
	}

	// 3. While unlocked into a trustedSession, an untrusted browser tab must
	// NOT inherit the gateway's -desktop cookie: workload must see it as locked
	// and refuse trusted-only local endpoints.
	untrustedAccount := gatewayRequest(gateway, "/api/account", d.generation)
	var view accountView
	if untrustedAccount.Code != http.StatusOK || json.Unmarshal(untrustedAccount.Body.Bytes(), &view) != nil || view.Unlocked {
		t.Fatalf("untrusted browser inherited trustedSession view: %d %s", untrustedAccount.Code, untrustedAccount.Body.String())
	}
	if w := gatewayRequest(gateway, "/api/settings", d.generation); w.Code != http.StatusLocked {
		t.Fatalf("untrusted browser bypassed trustedSession lock on /api/settings: %d %s", w.Code, w.Body.String())
	}

	// 4. Even when unlocked with an ordinary password session, an untrusted
	// browser tab must NOT inherit -desktop proof for trusted-only routes.
	const protect = `{"protect_local":true,"password":"secret-pass-123","confirm_password":"secret-pass-123"}`
	if w := desktopPost(t, gateway, d.generation, "/api/account/password", protect); w.Code != http.StatusOK {
		t.Fatalf("password setup failed: %d %s", w.Code, w.Body.String())
	}
	workload.account.lock()
	if err = workload.account.unlock("secret-pass-123"); err != nil {
		t.Fatalf("password unlock failed: %v", err)
	}
	if w := gatewayRequest(gateway, "/api/environment/device-reset", d.generation); w.Code != http.StatusForbidden {
		t.Fatalf("untrusted browser reached GET /api/environment/device-reset: %d %s", w.Code, w.Body.String())
	}
	if w := untrustedGatewayPost(t, gateway, d.generation, "/api/environment/device-reset/preview", `{}`); w.Code != http.StatusForbidden {
		t.Fatalf("untrusted browser reached /api/environment/device-reset/preview: %d %s", w.Code, w.Body.String())
	}

	// 5. Trusted native window still receives trusted access.
	if w := desktopGet(t, gateway, d.generation, "/api/settings"); w.Code != http.StatusOK {
		t.Fatalf("trusted desktop blocked from /api/settings: %d %s", w.Code, w.Body.String())
	}
	if w := desktopGet(t, gateway, d.generation, "/api/environment/device-reset"); w.Code != http.StatusOK {
		t.Fatalf("trusted desktop blocked from /api/environment/device-reset: %d %s", w.Code, w.Body.String())
	}
}
