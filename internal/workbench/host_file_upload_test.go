package workbench

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func hostUploadFixture(t *testing.T, paths []string) []selectedHostFile {
	t.Helper()
	files, err := openSelectedHostFiles(paths)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, file := range files {
			file.file.Close()
		}
	})
	return files
}

func TestHostFileUploadPreservesBinaryNamesAndEmptyFiles(t *testing.T) {
	name := "参考视频 #+%.mp4"
	data := []byte{0, 255, 10, 13, 128, 0}
	first, second := filepath.Join(t.TempDir(), name), filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(first, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(second, nil, 0600); err != nil {
		t.Fatal(err)
	}
	files := hostUploadFixture(t, []string{first, second})
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/input/files/desktop/"+testBrowserFileID || r.URL.Query().Get("name") != name || r.Header.Get("Origin") != "http://"+r.Host {
			t.Errorf("unexpected request %s", r.URL)
		}
		body, err := io.ReadAll(r.Body)
		expected := data
		if calls == 1 {
			expected = nil
		}
		if err != nil || !bytes.Equal(body, expected) || r.ContentLength != int64(len(expected)) {
			t.Errorf("file bytes or size changed: %v", err)
		}
		calls++
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer server.Close()
	if _, err := streamSelectedHostFiles(server.Client(), server.URL, "desktop", testBrowserFileID, files); err != nil || calls != 2 {
		t.Fatal(err, calls)
	}
}

func TestHostFileUploadRejectsFoldersLinksAndOversizeBeforeStreaming(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "large.mp4")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = file.Truncate(browserFileLimit + 1); err != nil {
		t.Fatal(err)
	}
	file.Close()
	for _, paths := range [][]string{nil, {directory}, {path}, {"relative.txt"}, make([]string, 101)} {
		if files, err := openSelectedHostFiles(paths); err == nil {
			for _, file := range files {
				file.file.Close()
			}
			t.Fatalf("accepted invalid selection: %v", paths)
		}
	}
	link := filepath.Join(directory, "link")
	if err := os.Symlink(path, link); err == nil {
		if _, err := openSelectedHostFiles([]string{link}); err == nil {
			t.Fatal("accepted symbolic link")
		}
	}
}

func TestHostFileUploadStopsAfterRejectedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "one.txt")
	if err := os.WriteFile(path, []byte("file"), 0600); err != nil {
		t.Fatal(err)
	}
	files := hostUploadFixture(t, []string{path, path})
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusConflict)
	}))
	defer server.Close()
	if _, err := streamSelectedHostFiles(server.Client(), server.URL, "browser", testBrowserFileID, files); err == nil || calls != 1 {
		t.Fatal("continued a rejected batch", err, calls)
	}
}

func TestHostFileUploadChecksEachReceiptBeforeAdvancing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sample.png")
	if err := os.WriteFile(path, []byte("content"), 0600); err != nil {
		t.Fatal(err)
	}
	files := hostUploadFixture(t, []string{path, path})
	for _, tc := range []struct {
		name, receipt string
		valid         bool
	}{
		{"plain", `{"ok":true}`, true},
		{"cleaned", `{"ok":true,"name":"sample.png","size":2,"id":"` + testBrowserFileID + `","target":"desktop"}`, true},
		{"wrong id", `{"ok":true,"id":"other"}`, false},
		{"null id", `{"ok":true,"id":null}`, false},
		{"wrong target", `{"ok":true,"target":"browser"}`, false},
		{"wrong name", `{"ok":true,"name":"other.png"}`, false},
		{"wrong count", `{"ok":true,"count":2}`, false},
		{"non-numeric count", `{"ok":true,"count":true}`, false},
		{"invalid size", `{"ok":true,"size":-1}`, false},
		{"missing", `null`, false},
		{"rejected", `{"ok":false}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				_, _ = io.WriteString(w, tc.receipt)
			}))
			defer server.Close()
			_, err := streamSelectedHostFiles(server.Client(), server.URL, "desktop", testBrowserFileID, files)
			if tc.valid && (err != nil || calls != 2) || !tc.valid && (err == nil || calls != 1) {
				t.Fatalf("unexpected receipt decision: err=%v calls=%d", err, calls)
			}
		})
	}
}
