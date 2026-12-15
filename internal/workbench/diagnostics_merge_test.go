package workbench

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lee-xeo/Claude-Cage/internal/diagnostics"
)

func diagnosticContents(t *testing.T, data []byte) map[string]string {
	t.Helper()
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	result := map[string]string{}
	for _, file := range reader.File {
		input, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(input)
		input.Close()
		if err != nil {
			t.Fatal(err)
		}
		result[file.Name] = string(content)
	}
	return result
}

func TestDiagnosticExportsIncludeSeparateDesktopLog(t *testing.T) {
	profile := t.TempDir()
	desktop := filepath.Join(profile, "desktop-entry")
	if err := diagnostics.New(profile).Record("error", "controller", "workload-sentinel"); err != nil {
		t.Fatal(err)
	}
	if err := diagnostics.New(desktop).Record("error", "frontend", "frontend-sentinel password=private-secret"); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(t.TempDir(), "offline.zip")
	if err := ExportDiagnostics(filepath.Join(profile, "config.json"), output); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	contents := diagnosticContents(t, data)
	if !strings.Contains(contents["logs/events.jsonl"], "workload-sentinel") || !strings.Contains(contents["desktop/logs/events.jsonl"], "frontend-sentinel") {
		t.Fatal("offline export omitted one log owner")
	}
	if strings.Contains(contents["desktop/logs/events.jsonl"], "private-secret") {
		t.Fatal("desktop diagnostic secret was not redacted")
	}
	var workload bytes.Buffer
	if err := diagnostics.New(profile).Export(&workload, "test", nil, "offline"); err != nil {
		t.Fatal(err)
	}
	s := &Server{profile: desktop}
	response := &http.Response{Body: io.NopCloser(bytes.NewReader(workload.Bytes())), Header: make(http.Header), Request: &http.Request{URL: &url.URL{Path: "/api/diagnostics/export"}}}
	if err := s.addDesktopDiagnosticResponse(response); err != nil {
		t.Fatal(err)
	}
	combined, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.ContentLength != int64(len(combined)) || !strings.Contains(diagnosticContents(t, combined)["desktop/logs/events.jsonl"], "frontend-sentinel") {
		t.Fatal("gateway export omitted desktop errors or returned the old content length")
	}
}

func TestDiagnosticMergeRejectsPathsOutsideFixedExport(t *testing.T) {
	for _, name := range []string{"../outside", "logs/private-identifier.jsonl", "logs/../../outside.jsonl", `logs/..\outside.jsonl`, "project.json"} {
		var input bytes.Buffer
		writer := zip.NewWriter(&input)
		file, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = file.Write([]byte("untrusted"))
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := diagnosticBundleWithDesktop(input.Bytes(), t.TempDir()); err == nil {
			t.Fatalf("untrusted ZIP entry accepted: %q", name)
		}
	}
}

func TestDiagnosticMergeReappliesLocalRedaction(t *testing.T) {
	var input bytes.Buffer
	z := zip.NewWriter(&input)
	for name, content := range map[string]string{
		"manifest.json":             `{"format":1,"guest_collection":"failed passphrase=fake-private-1","extra":"fake-private-2"}`,
		"README.txt":                "fake-private-3",
		"guest/services.log":        "WARN Cookie: a=fake-private-4; b=fake-private-5\nsafe guest\n",
		"safety/latest-report.json": `{"checks":[{"id":"policy","state":"failed","evidence":"request /path?ticket=fake-private-6","configuration":"fake-private-7"}]}`,
		"logs/events-123-456.jsonl": `{"source":"frontend","message":"timeout pass\u0070hrase=fake-private-8","old_field":"fake-private-9"}` + "\ninvalid record fake-private-10\n",
	} {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = io.WriteString(w, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := diagnosticBundleWithDesktop(input.Bytes(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	entries := diagnosticContents(t, raw)
	for n, b := range entries {
		if strings.Contains(b, "fake-private-") {
			t.Errorf("unredacted field in %s", n)
		}
		if strings.HasSuffix(n, ".json") && !json.Valid([]byte(b)) {
			t.Errorf("invalid JSON in %s", n)
		}
	}
	var event diagnostics.Event
	if json.Unmarshal([]byte(entries["logs/events-123-456.jsonl"]), &event) != nil ||
		!strings.Contains(event.Message, "timeout") || event.Source != "frontend" ||
		!strings.Contains(entries["guest/services.log"], "safe guest") ||
		!strings.Contains(entries["safety/latest-report.json"], "failed") ||
		!strings.Contains(entries["manifest.json"], "failed") {
		t.Fatal("lost diagnostic evidence")
	}
}

func TestDiagnosticMergeLimitsRedactedSize(t *testing.T) {
	var out bytes.Buffer
	quota := diagnosticOutput{target: &out, remaining: 7}
	if err := diagnostics.ReexportWorkloadEntry(&quota, "guest/services.log", strings.NewReader("pwd=1")); err == nil || out.Len() != 0 {
		t.Fatal("accepted expanded data beyond uncompressed output budget")
	}
}
