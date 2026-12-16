package hostbridge

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestEditLocalFileApprovesBeforeReadingContent(t *testing.T) {
	root := t.TempDir()
	secretPath := filepath.Join(root, "secret.env")
	if err := os.WriteFile(secretPath, []byte("TOKEN=super-secret-value\nDUP=x\nDUP=x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	binPath := filepath.Join(root, "binary.dat")
	if err := os.WriteFile(binPath, []byte{0x00, 0x01, 0x02, 0x03}, 0o600); err != nil {
		t.Fatal(err)
	}
	missingPath := filepath.Join(root, "does-not-exist.txt")

	denied := errors.New("denied by test")
	approvalCalls := 0
	cmd := Command{
		AllowAnyDir: true,
		ApproveFile: func(context.Context, FileRequest) error {
			approvalCalls++
			return denied
		},
	}

	cases := []struct {
		name  string
		input editLocalFileInput
	}{
		{"absent substring", editLocalFileInput{Path: secretPath, OldText: "NOT_PRESENT", NewText: "x"}},
		{"duplicate substring", editLocalFileInput{Path: secretPath, OldText: "DUP=x", NewText: "y"}},
		{"matching secret", editLocalFileInput{Path: secretPath, OldText: "super-secret-value", NewText: "z"}},
		{"binary file", editLocalFileInput{Path: binPath, OldText: "abc", NewText: "def"}},
		{"missing file", editLocalFileInput{Path: missingPath, OldText: "abc", NewText: "def"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := approvalCalls
			_, err := cmd.editLocalFile(context.Background(), tc.input)
			if !errors.Is(err, denied) {
				t.Fatalf("expected denial before file inspection, got %v", err)
			}
			if approvalCalls != before+1 {
				t.Fatalf("expected approval prompt before reading file; calls=%d", approvalCalls-before)
			}
		})
	}
}

func TestListAndSearchSkipWindowsJunctionToProtectedDir(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows NTFS junction test")
	}
	workspace := t.TempDir()
	protected := t.TempDir()
	secretFile := filepath.Join(protected, "control.json")
	if err := os.WriteFile(secretFile, []byte(`{"token":"TOP_SECRET_JUNCTION_TOKEN"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	junction := filepath.Join(workspace, "linked-profile")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", junction, protected).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J failed: %v (%s)", err, out)
	}
	cmd := Command{
		AllowAnyDir:   true,
		ProtectedDirs: func() []string { return []string{protected} },
	}
	listed, err := cmd.listLocalDir(context.Background(), listLocalDirInput{Path: workspace, MaxDepth: 4})
	if err != nil {
		t.Fatalf("listLocalDir: %v", err)
	}
	for _, entry := range listed.Entries {
		if strings.Contains(strings.ToLower(entry.Path), "control.json") || strings.EqualFold(entry.Name, "linked-profile") {
			t.Fatalf("listLocalDir exposed protected junction entry: %+v", entry)
		}
	}
	searched, err := cmd.searchLocalFiles(context.Background(), searchLocalFilesInput{Dir: workspace, Query: "TOP_SECRET_JUNCTION_TOKEN", MaxDepth: 4})
	if err != nil {
		t.Fatalf("searchLocalFiles: %v", err)
	}
	if len(searched.Matches) != 0 {
		t.Fatalf("searchLocalFiles read across protected junction: %+v", searched.Matches)
	}
}
