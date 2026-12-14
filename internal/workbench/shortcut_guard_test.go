package workbench

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestNativeAccountShortcutCLIAdapter(t *testing.T) {
	full := filepath.Join(t.TempDir(), "config.json")
	s := agentTestController(t)
	// Reuse this production listener under the actual desktop-entry location.
	s.desktopEntry = true
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { jsonReply(w, s.account.view()) }))
	t.Cleanup(endpoint.Close)
	s.remote = newDesktopGateway(s.profile, &gatewayLocalFixture{endpoint: endpoint, status: DesktopLocalStatus{Known: true}})
	t.Cleanup(s.remote.close)
	path := desktopConfigPath(full)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	record, err := os.ReadFile(filepath.Join(s.profile, "control.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivate(filepath.Join(filepath.Dir(path), "control.json"), json.RawMessage(record)); err != nil {
		t.Fatal(err)
	}
	lock, err := openControllerLock(filepath.Dir(path), os.O_CREATE|os.O_RDWR)
	if err != nil {
		t.Fatal(err)
	}
	if err := lockController(lock); err != nil {
		t.Fatal(err)
	}
	defer func() { unlockController(lock); lock.Close() }()
	s.configPath = path
	selected := chooseLocal(t, s.remote.desktop, s.remote.context().ConnectionID)
	target := AgentTarget{Scope: "desktop"}
	result, err := AgentRequest(context.Background(), full, target, "GET", "/api/client/context", nil, "", "")
	if err != nil {
		t.Fatal(err)
	}
	var current ClientContext
	_ = json.Unmarshal(result.Data, &current)
	if !current.DesktopGateway || current.ConnectionID == "" {
		t.Fatal(string(result.Data))
	}

	if current.Mode != "local" || current.ClientOnly || current.ClientPlatform != runtime.GOOS || len(selected) != 64 || current.ConnectionID != selected || current.State.State != "connected" {
		t.Fatal("bad context")
	}
	for _, unlocked := range []bool{true, false} {
		if !unlocked {
			s.account.lock()
		}
		a, e := AgentRequest(context.Background(), full, AgentTarget{Scope: "selected", Connection: selected}, "GET", "/api/account", nil, "", "")
		if e != nil || a.HTTPStatus != 200 {
			t.Fatalf("account denied: %v", e)
		}
		var v accountView
		if e := json.Unmarshal(a.Data, &v); e != nil || !v.Exists || v.Unlocked != unlocked {
			t.Fatalf("bad view %v %v", e, v.Unlocked)
		}
	}
	if _, e := AgentRequest(context.Background(), full, AgentTarget{Scope: "selected", Connection: "changed"}, "GET", "/api/account", nil, "", ""); e == nil {
		t.Fatal("stale local generation allowed")
	}
}
