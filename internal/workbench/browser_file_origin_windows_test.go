package workbench

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestBrowserDownloadSaveAsMarksInternetZone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "export.txt")
	if err := saveDownloadedStream(path, strings.NewReader("ok"), 2); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var flags uint32
	if err := windows.GetVolumeInformationByHandle(windows.Handle(file.Fd()), nil, 0, nil, nil, &flags, nil, 0); err != nil {
		t.Fatal(err)
	}
	if flags&windows.FILE_NAMED_STREAMS == 0 {
		t.Skip("volume does not support alternate data streams")
	}
	data, err := os.ReadFile(path + ":Zone.Identifier")
	if err != nil || string(data) != "[ZoneTransfer]\r\nZoneId=3\r\n" {
		t.Fatalf("Internet zone not preserved on final file: %q, %v", data, err)
	}
}

func TestDesktopFileWindowsRevealIsLocal(t *testing.T) {
	for _, path := range []string{
		`D:\data\report.pdf.LNK`, `C:\data\desktop.ini`, `C:\data\shortcut.url`,
		`\\example.invalid\share\file.txt`, `\\?\C:\file.txt`, `D:\data\name:stream`, `D:\data\name.`, `D:\data\NUL`} {
		if localRevealPath(path) {
			t.Fatalf("invalid location accepted: %q", path)
		}
	}
	if !localRevealPath(`D:\文件夹\数据 #1.xlsx`) {
		t.Fatal("local drive target refused")
	}
}

func TestDesktopFileRevealPreservesExistingOrigin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "project.txt")
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	called := false
	reveal := func(ctx context.Context, got string) error {
		called = true
		if got != path || ctx.Err() != nil {
			t.Fatal(got, ctx.Err())
		}
		return nil
	}
	if err := revealCheckedLocation(path, reveal); err != nil || !called {
		t.Fatal(err)
	}
	stream := path + ":Zone.Identifier"
	const tag = "[ZoneTransfer]\r\nZoneId=2\r\n"
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	var flags uint32
	err = windows.GetVolumeInformationByHandle(windows.Handle(f.Fd()), nil, 0, nil, nil, &flags, nil, 0)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	if flags&windows.FILE_NAMED_STREAMS == 0 {
		return
	}
	if _, err := os.Stat(stream); !os.IsNotExist(err) {
		t.Fatal("revealing an untagged project file added an origin tag", err)
	}
	if err := os.WriteFile(stream, []byte(tag), 0600); err != nil {
		t.Fatal(err)
	}
	if err := revealCheckedLocation(path, reveal); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(stream); err != nil || string(got) != tag {
		t.Fatal("existing file origin changed", err)
	}
}
