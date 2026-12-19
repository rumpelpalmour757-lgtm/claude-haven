package workbench

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/guestprofile"
)

func TestBrowserSettingsSummaryRequiresTrustedMain(t *testing.T) {
	s := &Server{token: "fixture", profile: t.TempDir()}
	for _, tc := range []struct {
		owner   string
		trusted bool
		want    int
	}{
		{browserOwnerMain, false, http.StatusForbidden},
		{"", true, http.StatusBadRequest},
		{browserOwnerLauncher, true, http.StatusBadRequest},
		{browserOwnerMain, true, http.StatusConflict}, // Main is allowed but the VM is stopped.
	} {
		s.browserOwner = tc.owner
		r := httptest.NewRequest("POST", "http://localhost/api/environment/device-check", strings.NewReader(`{"target":"browser-summary"}`))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		if tc.trusted {
			r.AddCookie(&http.Cookie{Name: s.cookieName() + "-desktop", Value: trustedViewProof(s.token)})
		}
		s.deviceCheck(w, r)
		if w.Code != tc.want {
			t.Fatalf("owner=%q trusted=%v: response %d, want %d", tc.owner, tc.trusted, w.Code, tc.want)
		}
	}
}

func TestBrowserSettingsSummaryMinimizesLiveReadings(t *testing.T) {
	v := sampleDevice()
	v.Screen.Width, v.Screen.Height, v.Screen.PixelRatio = 1900, 1100, 1.5
	v.UserAgent, v.WebGL.Renderer = "private-agent", "private-renderer"
	browser := browserObservation{Device: v, Timezone: "Asia/Calcutta", ExpectedTimezone: "Asia/Kolkata", Language: "ja"}
	browser.Network.IP = "private-address"
	now := time.Now()
	got := browserSummary(now, []byte(`{"timezone":"Asia/Kolkata","locale":"ja_JP.UTF-8","hostname":"private-name"}`), browser, nil)
	if got.CheckedAt != now || got.Timezone != "Asia/Kolkata" || got.Locale != "ja_JP.UTF-8" || got.BrowserTimezone != "Asia/Calcutta" || got.Language != "ja" ||
		got.Width != 1900 || got.Height != 1100 || got.PixelRatio != 1.5 || got.Renderer != "driver-reported" {
		t.Fatal(got)
	}
	raw, err := json.Marshal(got)
	if err != nil || strings.Contains(string(raw), "private") {
		t.Fatal("sensitive details included in summary")
	}
	browser.Timezone, browser.Language = "../invalid", "en\n-US"
	v.Screen.Width = -1
	for _, data := range []string{`{"timezone":"file:///private","locale":"fr-FR\n"}`, `{"locale":"ja","timezone":false}`, ""} {
		got := browserSummary(now, []byte(data), browser, nil)
		if got != (browserEnvironmentSummary{Target: browserEnvironmentTarget, CheckedAt: now}) {
			t.Fatalf("invalid or unavailable measurements used: %+v", got)
		}
	}
}

func TestBrowserSettingsSummaryKeepsSavedWindowSeparateFromLiveScreen(t *testing.T) {
	v := sampleDevice()
	v.Screen.Width, v.Screen.Height = 1620, 970
	v.Viewport.Width, v.Viewport.Height = 900, 640
	v.WebGL.State, v.Canvas.State = "passed", "blocked"
	v.Canvas.Checksum, v.WebGL.Renderer = "01234567", "private-renderer"
	p := &guestprofile.Profile{Options: guestprofile.Options{BrowserWidth: 1200, BrowserHeight: 800, Hostname: "private-host"}}
	got := browserSummary(time.Now(), nil, browserObservation{Device: v}, p)
	if got.Width != 1620 || got.Height != 970 || got.InitialWidth != 1200 || got.InitialHeight != 800 ||
		got.ViewportWidth != 900 || got.ViewportHeight != 640 || got.WebGLState != "passed" || got.CanvasState != "blocked" {
		t.Fatal(got)
	}
	raw, err := json.Marshal(got)
	if err != nil || strings.Contains(string(raw), "private") || strings.Contains(string(raw), v.Canvas.Checksum) {
		t.Fatal("summary included a raw host, renderer or canvas checksum")
	}
	v.Canvas.State = "invalid"
	if r := browserSummary(time.Now(), nil, browserObservation{Device: v}, p); r.CanvasState != "" || r.WebGLState != "" || r.Width != 0 || r.InitialWidth != 0 {
		t.Fatal("invalid diagnostic data produced a partial graphics readout")
	}
}
