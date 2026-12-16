package workbench

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
