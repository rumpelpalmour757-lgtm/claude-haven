package workbench

import "testing"

func TestWave47FingerprintPartialDimensionKeepsOther(t *testing.T) {
	base := BrowserProfileFingerprint{DisplayWidth: 2560, DisplayHeight: 1600, BrowserWidth: 1920, BrowserHeight: 1200}
	fp, err := normalizeFingerprint(&BrowserProfileFingerprint{BrowserWidth: 1600}, base)
	if err != nil { t.Fatal(err) }
	if fp.BrowserWidth != 1600 || fp.BrowserHeight != 1200 {
		t.Fatalf("browser size = %dx%d, want 1600x1200", fp.BrowserWidth, fp.BrowserHeight)
	}
	fp, err = normalizeFingerprint(&BrowserProfileFingerprint{DisplayWidth: 2880}, base)
	if err != nil { t.Fatal(err) }
	if fp.DisplayWidth != 2880 || fp.DisplayHeight != 1600 {
		t.Fatalf("display size = %dx%d, want 2880x1600", fp.DisplayWidth, fp.DisplayHeight)
	}
}

func TestWave47AutoTimezoneDirtyValueCleared(t *testing.T) {
	tz, _, _, err := normalizeProfileRegion(true, false, "Bogus/Zone", "", "")
	if err != nil { t.Fatal(err) }
	if tz != "" { t.Fatalf("auto timezone kept dirty value %q", tz) }
}
