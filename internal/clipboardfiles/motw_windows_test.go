//go:build windows

package clipboardfiles

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestGuestFilesCarryMarkOfTheWeb(t *testing.T) {
	var archive bytes.Buffer
	writer := tar.NewWriter(&archive)
	for _, entry := range []struct{ name, body string }{{"setup.exe", "MZ"}, {"folder/run.js", "x"}} {
		if err := writer.WriteHeader(&tar.Header{Name: entry.name, Mode: 0600, Size: int64(len(entry.body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write([]byte(entry.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if _, err := read(&archive, func() (string, error) { return root, nil }); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"setup.exe", filepath.Join("folder", "run.js")} {
		data, err := os.ReadFile(filepath.Join(root, name) + ":Zone.Identifier")
		if err != nil || string(data) != zoneIdentifier {
			t.Errorf("%s: zone identifier %q err=%v", name, data, err)
		}
	}

	saved, err := save(bytes.NewReader([]byte("MZ")), "tool.exe", func() (string, error) { return t.TempDir(), nil })
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(saved + ":Zone.Identifier"); err != nil || string(data) != zoneIdentifier {
		t.Errorf("saved file zone identifier %q err=%v", data, err)
	}

	// A trailing space would create "tool.exe" but mark "tool.exe ", a new sibling.
	spaced := t.TempDir()
	if _, err := save(bytes.NewReader([]byte("MZ")), "tool.exe ", func() (string, error) { return spaced, nil }); err == nil {
		t.Error("saved a name that Windows rewrites")
	}
	if entries, _ := os.ReadDir(spaced); len(entries) != 0 {
		t.Errorf("left %d entries for a refused name", len(entries))
	}
}
