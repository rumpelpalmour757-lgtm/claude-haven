package workbench

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

// Use the same authenticated local gateway as a child window. Stub only the
// guest filesystem transport so no real VM is needed to test the grant.
func accountProjectGateway(t *testing.T, path string) (*Server, *Server, string) {
	t.Helper()
	controller, _ := queueLiveFixture(t, "idle")
	controller.projectShares = map[string]*projectShare{path: {}}
	upstream := httptest.NewServer(controller.handler())
	controller.origin = upstream.URL
	t.Cleanup(upstream.Close)
	gateway := testServer(t)
	gateway.account = nil
	gateway.desktopEntry = true
	gateway.remote = newDesktopGateway(gateway.profile, &authenticatedLocalFixture{
		gatewayLocalFixture: &gatewayLocalFixture{endpoint: upstream, status: DesktopLocalStatus{Known: true, Available: true}},
		controller:          controller,
	})
	t.Cleanup(gateway.remote.close)
	d := gateway.remote.desktop
	return gateway, controller, chooseLocal(t, d, d.context().ConnectionID)
}

func TestAccountQueueProjectGrantsAreIndependent(t *testing.T) {
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a, first, idA := accountProjectGateway(t, path)
	b, second, idB := accountProjectGateway(t, path)
	open := func(gateway *Server, id, workspace string, want int) {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"workspace": workspace, "add": true, "activate": true})
		w := desktopPost(t, gateway, id, "/api/projects/open", string(body))
		if w.Code != want {
			t.Fatalf("open: want %d, got %d %s", want, w.Code, w.Body)
		}
	}
	check := func(controller *Server, granted bool) {
		t.Helper()
		_, err := controller.projectWorkspace(path)
		if (err == nil) != granted || (controller.workspace() == path) != granted {
			t.Fatalf("grant or activation mismatch: granted=%t, workspace=%q, err=%v", granted, controller.workspace(), err)
		}
	}
	open(a, "stale", path, http.StatusConflict)
	open(a, idA, first.profile, http.StatusBadRequest)
	check(first, false)
	open(a, idA, path, http.StatusOK)
	check(first, true)
	check(second, false)
	open(b, idB, path, http.StatusOK)
	check(second, true)

	// Revoke through the normal project UI after stopping the first VM.
	first.mu.Lock()
	first.ready = false
	first.mu.Unlock()
	body, _ := json.Marshal(map[string]string{"workspace": path})
	if w := desktopPost(t, a, idA, "/api/projects/remove", string(body)); w.Code != http.StatusOK {
		t.Fatal(w.Code, w.Body)
	}
	check(first, false)
	check(second, true)
	first.account.lock()
	open(a, idA, path, http.StatusLocked)
	check(first, false)
}
