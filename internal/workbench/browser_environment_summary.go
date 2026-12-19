package workbench

import (
	"encoding/json"
	"regexp"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/guestprofile"
)

// This opt-in readout has a much narrower output than a full device report.
// It never returns account paths, hostnames, egress addresses or hardware IDs.
type browserEnvironmentSummary struct {
	Target          string    `json:"target"`
	CheckedAt       time.Time `json:"checked_at"`
	Timezone        string    `json:"timezone,omitempty"`
	Locale          string    `json:"locale,omitempty"`
	BrowserTimezone string    `json:"browser_timezone,omitempty"`
	Language        string    `json:"browser_language,omitempty"`
	Width           int       `json:"width,omitempty"`
	Height          int       `json:"height,omitempty"`
	PixelRatio      float64   `json:"pixel_ratio,omitempty"`
	InitialWidth    int       `json:"initial_width,omitempty"`
	InitialHeight   int       `json:"initial_height,omitempty"`
	ViewportWidth   int       `json:"viewport_width,omitempty"`
	ViewportHeight  int       `json:"viewport_height,omitempty"`
	WebGLState      string    `json:"webgl_state,omitempty"`
	CanvasState     string    `json:"canvas_state,omitempty"`
	Renderer        string    `json:"renderer_class,omitempty"`
}

const browserEnvironmentTarget = "browser-summary"

// Do not infer the current guest state from saved preferences or the client OS.
const browserRegionProbe = `python3 -I - <<'HAVEN_BROWSER_REGION'
import json, locale
from pathlib import Path
region = {}
try:
    zone = str(Path("/etc/localtime").resolve(strict=True).relative_to("/usr/share/zoneinfo"))
    region["timezone"] = zone
except (OSError, ValueError, RuntimeError):
    pass
try:
    region["locale"] = locale.setlocale(locale.LC_MESSAGES, "")
except (OSError, locale.Error):
    pass
print(json.dumps(region))
HAVEN_BROWSER_REGION`

var regionTimezone = regexp.MustCompile(`^[A-Za-z0-9_+-]+(/[A-Za-z0-9_+-]+)*$`)
var browserObservedLocale = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.@-]{0,63}$`)

func browserSummary(checked time.Time, region []byte, browser browserObservation, profile *guestprofile.Profile) browserEnvironmentSummary {
	out := browserEnvironmentSummary{Target: browserEnvironmentTarget, CheckedAt: checked}
	var system struct {
		Timezone string `json:"timezone"`
		Locale   string `json:"locale"`
	}
	if len(region) <= 1024 && json.Unmarshal(region, &system) == nil {
		if len(system.Timezone) <= 128 && regionTimezone.MatchString(system.Timezone) {
			out.Timezone = system.Timezone
		}
		if browserObservedLocale.MatchString(system.Locale) {
			out.Locale = system.Locale
		}
	}
	if len(browser.Timezone) <= 128 && regionTimezone.MatchString(browser.Timezone) {
		out.BrowserTimezone = browser.Timezone
	}
	if browserObservedLocale.MatchString(browser.Language) {
		out.Language = browser.Language
	}
	if v := browser.Device; v.valid() {
		if v.Screen.Width > 0 && v.Screen.Height > 0 {
			out.Width, out.Height = v.Screen.Width, v.Screen.Height
		}
		// Configuration and measurement are intentionally distinct. A
		// diagnostic document's viewport is not the startup window size.
		if profile != nil && profile.BrowserWidth > 0 && profile.BrowserHeight > 0 {
			out.InitialWidth, out.InitialHeight = profile.BrowserWidth, profile.BrowserHeight
		}
		if v.Viewport.Width > 0 && v.Viewport.Height > 0 {
			out.ViewportWidth, out.ViewportHeight = v.Viewport.Width, v.Viewport.Height
		}
		out.WebGLState, out.CanvasState = v.WebGL.State, v.Canvas.State
		out.PixelRatio = v.Screen.PixelRatio
		out.Renderer = browserRendererClass(v.WebGL.Renderer)
	}
	return out
}
