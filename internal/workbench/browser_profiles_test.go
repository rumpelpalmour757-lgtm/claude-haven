package workbench

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	testProfileID  = "a1b2c3d4e5f6a1b2c3d4e5f6"
	testProfileID2 = "11223344556677889900aabb"
)

func validTestProfile(id string, number int) BrowserProfile {
	return BrowserProfile{
		ID:           id,
		Number:       number,
		Name:         "环境 #1",
		Group:        defaultProfileGroup,
		AutoTimezone: true,
		AutoLanguage: true,
		Fingerprint: BrowserProfileFingerprint{
			DisplayWidth:    1920,
			DisplayHeight:   1080,
			BrowserWidth:    1440,
			BrowserHeight:   900,
			DisplayScale:    2,
			GraphicsBackend: "auto",
			WebGL:           "native",
			Canvas:          "native",
			WebRTCPolicy:    "disable_non_proxied_udp",
			ExtensionSuffix: "0123456789abcdef",
		},
	}
}

func writeProfileStore(t *testing.T, dir string, store browserProfileStore) {
	t.Helper()
	data, err := json.Marshal(store)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, browserProfilesFilename), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoadBrowserProfilesValidation(t *testing.T) {
	valid := browserProfileStore{
		Version:    browserProfilesVersion,
		NextNumber: 2,
		Profiles:   []BrowserProfile{validTestProfile(testProfileID, 1)},
	}
	cases := []struct {
		name    string
		mutate  func(*browserProfileStore)
		wantErr bool
	}{
		{name: "valid", mutate: func(*browserProfileStore) {}},
		{name: "future version", mutate: func(s *browserProfileStore) { s.Version = browserProfilesVersion + 1 }, wantErr: true},
		{name: "negative version", mutate: func(s *browserProfileStore) { s.Version = -1 }, wantErr: true},
		{name: "duplicate id", mutate: func(s *browserProfileStore) {
			s.Profiles = append(s.Profiles, validTestProfile(testProfileID, 2))
		}, wantErr: true},
		{name: "duplicate number", mutate: func(s *browserProfileStore) {
			s.Profiles = append(s.Profiles, validTestProfile(testProfileID2, 1))
		}, wantErr: true},
		{name: "invalid id", mutate: func(s *browserProfileStore) { s.Profiles[0].ID = "not-hex" }, wantErr: true},
		{name: "invalid proxy node", mutate: func(s *browserProfileStore) { s.Profiles[0].ProxyNodeID = "nope" }, wantErr: true},
		{name: "invalid fingerprint enum", mutate: func(s *browserProfileStore) { s.Profiles[0].Fingerprint.WebGL = "spoofed" }, wantErr: true},
		{name: "window larger than display", mutate: func(s *browserProfileStore) {
			s.Profiles[0].Fingerprint.BrowserWidth = 3840
		}, wantErr: true},
		{name: "invalid timezone", mutate: func(s *browserProfileStore) {
			s.Profiles[0].AutoTimezone = false
			s.Profiles[0].Timezone = "Mars/Olympus"
		}, wantErr: true},
		{name: "invalid startup url", mutate: func(s *browserProfileStore) {
			s.Profiles[0].StartupURLs = []string{"file:///etc/passwd"}
		}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			store := valid
			store.Profiles = append([]BrowserProfile(nil), valid.Profiles...)
			tc.mutate(&store)
			writeProfileStore(t, dir, store)
			s := &Server{profile: dir}
			loaded, err := s.loadBrowserProfiles()
			if tc.wantErr && err == nil {
				t.Fatalf("expected load error, got store %+v", loaded)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected load error: %v", err)
			}
		})
	}
}

func profileRequest(id string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/api/browser-profiles/"+id, nil)
	req.SetPathValue("id", id)
	return req
}

// Rotate/delete must refuse while the guest is down instead of clearing
// only the host record and orphaning guest cookies/downloads.
func TestRotateDeleteBrowserProfileNotReady(t *testing.T) {
	for _, tc := range []struct {
		name    string
		handler func(*Server, http.ResponseWriter, *http.Request)
	}{
		{name: "close", handler: (*Server).closeBrowserProfile},
		{name: "rotate", handler: (*Server).rotateBrowserProfile},
		{name: "delete", handler: (*Server).deleteBrowserProfile},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeProfileStore(t, dir, browserProfileStore{
				Version:    browserProfilesVersion,
				NextNumber: 2,
				Profiles:   []BrowserProfile{validTestProfile(testProfileID, 1)},
			})
			s := &Server{profile: dir} // ready=false, no token
			rec := httptest.NewRecorder()
			tc.handler(s, rec, profileRequest(testProfileID))
			if rec.Code != http.StatusConflict {
				t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusConflict, rec.Body.String())
			}
			store, err := s.loadBrowserProfiles()
			if err != nil || len(store.Profiles) != 1 {
				t.Fatalf("host record changed while guest not ready: %+v err=%v", store, err)
			}
		})
	}
}

// A missing host record is reported before any guest call is attempted, so
// the guest is never wiped for a profile the host does not know.
func TestRotateDeleteBrowserProfileNotFound(t *testing.T) {
	for _, tc := range []struct {
		name    string
		handler func(*Server, http.ResponseWriter, *http.Request)
	}{
		{name: "rotate", handler: (*Server).rotateBrowserProfile},
		{name: "delete", handler: (*Server).deleteBrowserProfile},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeProfileStore(t, dir, browserProfileStore{
				Version:    browserProfilesVersion,
				NextNumber: 2,
				Profiles:   []BrowserProfile{validTestProfile(testProfileID, 1)},
			})
			s := &Server{profile: dir, ready: true, credentials: guestCredentials{Token: "test-token"}}
			rec := httptest.NewRecorder()
			tc.handler(s, rec, profileRequest(testProfileID2))
			if rec.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusNotFound, rec.Body.String())
			}
		})
	}
}

func TestSaveBrowserProfilesFailure(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := &Server{profile: filepath.Join(blocker, "nested")}
	if err := s.saveBrowserProfiles(browserProfileStore{Profiles: []BrowserProfile{validTestProfile(testProfileID, 1)}}); err == nil {
		t.Fatal("expected save error when profile directory is under a regular file")
	}
}

func serveProfileListForTest(t *testing.T, s *Server, reply string) {
	t.Helper()
	s.ready, s.credentials.Token = true, "token"
	s.browserControl = browserClientForTest(t, s, browserTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/profile-list" {
			t.Errorf("unexpected guest request %s", r.URL.Path)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(reply)), Request: r}, nil
	}))
}

func TestBrowserProfileExitRequiresKnownRuntime(t *testing.T) {
	const row = `{"profiles":[{"id":"` + testProfileID + `",`
	const clearNode = `{"name":"edited","proxy_node_id":""}`
	const changePolicy = `{"name":"edited","exit_policy":{"mode":"dynamic","scope":"country","country_code":"US"}}`
	for _, tc := range []struct{ name, node, body, reply string }{
		{"clear without guest or VM record", testProfileID2, clearNode, ""},
		{"policy without guest or VM record", "", changePolicy, ""},
		{"missing running", testProfileID2, clearNode, row + `"tab_count":0}]}`},
		{"null running", testProfileID2, clearNode, row + `"running":null,"tab_count":0}]}`},
		{"missing tab count", testProfileID2, clearNode, row + `"running":false}]}`},
		{"contradictory status", testProfileID2, clearNode, row + `"running":false,"tab_count":1}]}`},
		{"negative tab count", testProfileID2, clearNode, row + `"running":false,"tab_count":-1}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &Server{profile: t.TempDir()}
			p := validTestProfile(testProfileID, 1)
			p.ProxyNodeID = tc.node
			writeProfileStore(t, s.profile, browserProfileStore{
				Version: browserProfilesVersion, NextNumber: 2, Profiles: []BrowserProfile{p},
			})
			if tc.reply != "" {
				serveProfileListForTest(t, s, tc.reply)
			}
			req := httptest.NewRequest(http.MethodPut, "/api/browser-profiles/"+p.ID, strings.NewReader(tc.body))
			req.SetPathValue("id", p.ID)
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			s.updateBrowserProfile(rec, req)
			if rec.Code != http.StatusConflict {
				t.Fatalf("exit update returned %d, want 409", rec.Code)
			}
			store, err := s.loadBrowserProfiles()
			if err != nil || len(store.Profiles) != 1 {
				t.Fatalf("profile lost: %v", err)
			}
			if got := store.Profiles[0]; got.ProxyNodeID != p.ProxyNodeID || got.ExitPolicy != nil || got.Name != p.Name {
				t.Fatalf("refused update changed profile: %+v", got)
			}
		})
	}
}

// An invalid exit_policy must be rejected on create/update before it is
// persisted: once stored, loadBrowserProfiles refuses the whole store and
// every profile (including repairing this one) becomes inaccessible.
func TestCreateUpdateBrowserProfileRejectsInvalidExitPolicy(t *testing.T) {
	dir := t.TempDir()
	writeProfileStore(t, dir, browserProfileStore{
		Version:    browserProfilesVersion,
		NextNumber: 2,
		Profiles:   []BrowserProfile{validTestProfile(testProfileID, 1)},
	})
	s := &Server{profile: dir}
	invalid := []byte(`{"name":"环境 #1","exit_policy":{"mode":"invalid"}}`)

	rec := httptest.NewRecorder()
	createReq := httptest.NewRequest(http.MethodPost, "/api/browser-profiles", bytes.NewReader(invalid))
	createReq.Header.Set("Content-Type", "application/json")
	s.createBrowserProfile(rec, createReq)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("create status = %d, want %d; body=%s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/browser-profiles/"+testProfileID, bytes.NewReader(invalid))
	req.SetPathValue("id", testProfileID)
	req.Header.Set("Content-Type", "application/json")
	s.updateBrowserProfile(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("update status = %d, want %d; body=%s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}

	store, err := s.loadBrowserProfiles()
	if err != nil || len(store.Profiles) != 1 || store.Profiles[0].ExitPolicy != nil {
		t.Fatalf("store changed by rejected requests: %+v err=%v", store, err)
	}

	// A valid policy is accepted and stored normalized once the guest confirms it is stopped.
	serveProfileListForTest(t, s, `{"profiles":[{"id":"`+testProfileID+`","running":false,"tab_count":0}]}`)
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/browser-profiles/"+testProfileID,
		bytes.NewReader([]byte(`{"name":"环境 #1","exit_policy":{"mode":"dynamic","scope":"country","country_code":"us"}}`)))
	req.SetPathValue("id", testProfileID)
	req.Header.Set("Content-Type", "application/json")
	s.updateBrowserProfile(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid update status = %d, want %d; body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	store, err = s.loadBrowserProfiles()
	if err != nil || store.Profiles[0].ExitPolicy == nil || store.Profiles[0].ExitPolicy.CountryCode != "US" {
		t.Fatalf("valid policy not stored normalized: %+v err=%v", store.Profiles[0].ExitPolicy, err)
	}
}

func TestWave13SanitizeGuestRuntimeSecrets(t *testing.T) {
	for _, raw := range []string{
		"https://example.com/cb?x=1#/callback?code=SECRET2",
		"https://user@pass:SECRET3@example.com/",
		"https://example.com/?%63ode=SECRET4",
		"https://example.com/?client_secret=SECRET5&auth_token=SECRET6&session=SECRET7&x=1",
	} {
		item := guestProfileRuntime{ID: "0123456789abcdef01234567", Running: true, TabCount: -5, ActiveURL: raw}
		sanitizeGuestRuntime(&item)
		if strings.Contains(item.ActiveURL, "SECRET") {
			t.Fatalf("secret leaked: %s -> %s", raw, item.ActiveURL)
		}
		if !validGuestRuntime(item, false) {
			t.Fatalf("sanitized runtime invalid: %+v", item)
		}
	}
}

func TestWave13StopLinkOwnerKind(t *testing.T) {
	s := &Server{}
	cancelled := false
	s.accountNetworks.links = map[string]*accountNetworkLink{
		"0123456789abcdef01234567": {owner: "account", done: make(chan struct{}), cancel: func() { cancelled = true }},
	}
	s.stopAccountNetworkLinkKind("0123456789abcdef01234567", "profile")
	if cancelled || s.accountNetworks.links["0123456789abcdef01234567"] == nil {
		t.Fatal("profile stop tore down account link")
	}
	s.stopAccountNetworkLinkKind("0123456789abcdef01234567", "account")
	if !cancelled {
		t.Fatal("account stop did not cancel own link")
	}
}

func TestWave14StripSensitiveParamsKeepsPath(t *testing.T) {
	cases := map[string]string{
		"https://example.com/auth/login":                                                "https://example.com/auth/login",
		"https://auth.example.com/":                                                     "https://auth.example.com/",
		"https://example.com/code-review?author=alice&barcode=123":                      "https://example.com/code-review?author=alice&barcode=123",
		"https://example.com/cb?passwd=SECRET&private_key=SECRET&credential=SECRET&x=1": "https://example.com/cb?x=1",
		"https://example.com/p?x=1#section-code":                                        "https://example.com/p?x=1#section-code",
	}
	for in, want := range cases {
		if got := stripSensitiveParams(in); got != want {
			t.Fatalf("strip %s = %s want %s", in, got, want)
		}
	}
}
func TestWave14ProfileRouteKeySeparate(t *testing.T) {
	id := "0123456789abcdef01234567"
	if routeKey("profile", id) != "prof-"+id || routeKey("account", id) != id {
		t.Fatal("routeKey wrong")
	}
	s := &Server{}
	cancelled := ""
	s.accountNetworks.links = map[string]*accountNetworkLink{
		id:           {owner: "account", done: make(chan struct{}), cancel: func() { cancelled += "a" }},
		"prof-" + id: {owner: "profile", done: make(chan struct{}), cancel: func() { cancelled += "p" }},
	}
	s.stopAccountNetworkLinkKind(id, "profile")
	if cancelled != "p" || s.accountNetworks.links[id] == nil {
		t.Fatalf("profile stop wrong cancelled=%s", cancelled)
	}
	item := guestProfileRuntime{ID: id, RouteID: "prof-" + id}
	sanitizeGuestRuntime(&item)
	if item.RouteID != "prof-"+id {
		t.Fatal("prof route cleared")
	}
}

// wave46: compensation close must only report confirmed-closed when the
// guest proves it; otherwise the caller must keep the egress link.
func TestGuestCloseConfirmedWave46(t *testing.T) {
	if !guestCloseConfirmed([]byte(`{"ok":true}`), nil) {
		t.Fatal("ok reply not confirmed")
	}
	if guestCloseConfirmed([]byte(`{"ok":false}`), nil) {
		t.Fatal("ok:false read as confirmed")
	}
	if guestCloseConfirmed(nil, errors.New("浏览器档案关闭失败，旧窗口可能仍在运行")) {
		t.Fatal("close failure read as confirmed")
	}
	if !guestCloseConfirmed(nil, errors.New("浏览器档案已关闭，但 Cookie 保存失败")) {
		t.Fatal("closed-but-save-failed not confirmed")
	}
	if guestCloseConfirmed([]byte(`garbage`), nil) {
		t.Fatal("garbage reply read as confirmed")
	}
}
