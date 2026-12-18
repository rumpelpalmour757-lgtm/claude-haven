//go:build windows

package clipboardfiles

import (
	"archive/tar"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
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

// Only a volume that answers "no named streams" may skip the mark. A query
// that fails, for any reason, still writes the mark or refuses the copy.
func TestMarkIsSkippedOnlyForVolumesWithoutStreams(t *testing.T) {
	file, err := os.Create(filepath.Join(t.TempDir(), "tool.exe"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	writeFails := errors.New("stream refused")
	cases := []struct {
		name       string
		flags      uint32
		queryErr   error
		writeErr   error
		wantWrite  bool
		wantRefuse bool
	}{
		{name: "streams supported", flags: windows.FILE_NAMED_STREAMS, wantWrite: true},
		{name: "streams supported, write fails", flags: windows.FILE_NAMED_STREAMS, writeErr: writeFails, wantWrite: true, wantRefuse: true},
		{name: "confirmed without streams", flags: 0},
		{name: "query invalid parameter, write works", queryErr: windows.ERROR_INVALID_PARAMETER, wantWrite: true},
		{name: "query not supported, write fails", queryErr: windows.ERROR_NOT_SUPPORTED, writeErr: writeFails, wantWrite: true, wantRefuse: true},
		{name: "query invalid function, write fails", queryErr: windows.ERROR_INVALID_FUNCTION, writeErr: writeFails, wantWrite: true, wantRefuse: true},
		{name: "query access denied, write fails", queryErr: windows.ERROR_ACCESS_DENIED, writeErr: writeFails, wantWrite: true, wantRefuse: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			wrote := false
			err := markWith(file, func(*os.File) (uint32, error) { return c.flags, c.queryErr },
				func(string) error { wrote = true; return c.writeErr })
			if wrote != c.wantWrite {
				t.Errorf("wrote mark = %v, want %v", wrote, c.wantWrite)
			}
			if (err != nil) != c.wantRefuse {
				t.Errorf("err = %v, want refused = %v", err, c.wantRefuse)
			}
			if c.wantRefuse && !errors.Is(err, writeFails) {
				t.Errorf("err = %v does not carry the write failure", err)
			}
		})
	}
	// The real volume of the temporary folder (NTFS on Windows runners) gets the mark.
	if err := markFromGuest(file); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(file.Name() + ":Zone.Identifier"); err != nil || string(data) != zoneIdentifier {
		t.Errorf("zone identifier %q err=%v", data, err)
	}
}
