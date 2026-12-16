package clipboardfiles

// Haven R3 independent test (#8, M3): names that disguise a program through
// bidirectional text controls must be refused on every path that creates a
// file from the guest's clipboard. Uses only validName, save and read, which
// exist before and after the fix, so the same file shows the failure on the
// pre-fix version and the pass after it.

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var r3BidiControls = []rune{'\u061c', '\u200e', '\u200f', '\u202a', '\u202b', '\u202c', '\u202d', '\u202e', '\u2066', '\u2067', '\u2068', '\u2069'}

func r3Tar(t *testing.T, entries map[string]string) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for name, body := range entries {
		if strings.HasSuffix(name, "/") {
			if err := tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeDir, Mode: 0o700}); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o600, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf
}

func TestR3BidiNamesRefusedEverywhere(t *testing.T) {
	for _, r := range r3BidiControls {
		name := "report" + string(r) + "fdp.exe"
		if validName(name) {
			t.Errorf("validName accepted U+%04X in %q", r, name)
		}
		dir := t.TempDir()
		if path, err := save(strings.NewReader("FICTIONAL"), name, func() (string, error) { return dir, nil }); err == nil {
			t.Errorf("save created %q for U+%04X", path, r)
		}
		for _, entry := range []string{name, "folder" + string(r) + "/inner.txt", "folder/" + name} {
			root := filepath.Join(t.TempDir(), "out")
			paths, err := read(r3Tar(t, map[string]string{entry: "FICTIONAL"}), func() (string, error) {
				return root, os.MkdirAll(root, 0o700)
			})
			if err == nil {
				t.Errorf("read accepted archive entry %q (U+%04X): %v", entry, r, paths)
			}
		}
	}
}

func TestR3OrdinaryNamesStillAccepted(t *testing.T) {
	for _, name := range []string{"报告 2026.pdf", "naïve résumé.docx", "مرحبا.txt", "שלום.txt", "photo (1).jpg", "emoji 😀.png", "a b c.txt", strings.Repeat("a", 255)} {
		if !validName(name) {
			t.Errorf("validName refused ordinary name %q", name)
		}
	}
	if validName(strings.Repeat("a", 256)) {
		t.Error("validName accepted a 256-byte name")
	}
}
