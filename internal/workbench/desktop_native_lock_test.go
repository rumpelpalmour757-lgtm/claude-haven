package workbench

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/remotehost"
)

type controllerCookies struct {
	base       http.RoundTripper
	controller *Server
}

func (c controllerCookies) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Del("Cookie")
	r.Header.Set("Origin", c.controller.origin)
	r.AddCookie(&http.Cookie{Name: c.controller.cookieName(), Value: c.controller.session})
	r.AddCookie(&http.Cookie{Name: c.controller.cookieName() + "-desktop", Value: trustedViewProof(c.controller.token)})
	return c.base.RoundTrip(r)
}

type controllerFixture struct {
	*gatewayLocalFixture
	controller *Server
}

func (f *controllerFixture) Connect(ctx context.Context) (*remotehost.Session, error) {
	session, err := f.gatewayLocalFixture.Connect(ctx)
	if err == nil {
		session.Transport = controllerCookies{session.Transport, f.controller}
		session.Client = &http.Client{Transport: session.Transport}
	}
	return session, err
}

// The desktop window's native tasks wait in the desktop process, while the
// account they belong to is locked in the controller process behind it.
func TestLockThroughDesktopCancelsItsNativeTasks(t *testing.T) {
	for _, tc := range []struct {
		action    string
		saveFails bool
		canceled  bool
	}{
		{action: "lock", canceled: true},
		{action: "lock", saveFails: true, canceled: true},
		{action: "suspend", canceled: true},
		{action: "recovery-reset"}, // Refused: no recovery key was given.
	} {
		name := tc.action
		if tc.saveFails {
			name += " save failed"
		}
		t.Run(name, func(t *testing.T) {
			controller := testServer(t)
			if tc.saveFails {
				controller.account.path = t.TempDir()
			}
			upstream := httptest.NewServer(controller.handler())
			t.Cleanup(upstream.Close)
			controller.origin = upstream.URL
			s := testServer(t)
			s.account, s.desktopEntry = nil, true
			s.remote = newDesktopGateway(s.profile, &controllerFixture{
				gatewayLocalFixture: &gatewayLocalFixture{endpoint: upstream, status: DesktopLocalStatus{Known: true, Available: true}},
				controller:          controller,
			})
			t.Cleanup(s.remote.close)
			id := chooseLocal(t, s.remote.desktop, s.remote.desktop.context().ConnectionID)
			call := func(method, path, body string) *httptest.ResponseRecorder {
				t.Helper()
				r := httptest.NewRequest(method, s.origin+path, strings.NewReader(body))
				r.Header.Set("Origin", s.origin)
				r.Header.Set("Content-Type", "application/json")
				r.Header.Set(connectionHeader, id)
				r.Header.Set("X-Cage-Agent-Window", "window")
				r.AddCookie(&http.Cookie{Name: s.cookieName(), Value: s.session})
				r.AddCookie(&http.Cookie{Name: s.cookieName() + "-desktop", Value: trustedViewProof(s.token)})
				w := httptest.NewRecorder()
				s.handler().ServeHTTP(w, r)
				return w
			}
			submitted := call("POST", "/api/agent/native", `{"connection_id":"`+id+`","request":{"action":"clipboardRead"}}`)
			var item agentNativeItem
			if submitted.Code != http.StatusAccepted || json.Unmarshal(submitted.Body.Bytes(), &item) != nil || item.ID == "" {
				t.Fatalf("submit: %d %s", submitted.Code, submitted.Body.String())
			}
			reply := call("POST", "/api/account/"+tc.action, "{}")
			if (reply.Code == http.StatusOK) != (tc.canceled && !tc.saveFails) {
				t.Fatalf("%s: %d %s", tc.action, reply.Code, reply.Body.String())
			}
			if controller.account.view().Unlocked == tc.canceled {
				t.Fatalf("controller unlocked=%v", controller.account.view().Unlocked)
			}
			s.agentNativeQueue.windows = map[string]time.Time{"window": time.Now().Add(time.Minute)}
			claimed := call("GET", "/api/agent/native?consumer=window", "")
			if handedOut := strings.Contains(claimed.Body.String(), item.ID); claimed.Code != http.StatusOK || handedOut == tc.canceled {
				t.Fatalf("after %s the window received %d %s", tc.action, claimed.Code, claimed.Body.String())
			}
		})
	}
}
