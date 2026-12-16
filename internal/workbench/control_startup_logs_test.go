package workbench

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/diagnostics"
	"github.com/Lee-xeo/Claude-Cage/internal/host"
)

// The controller cleans its logs before it starts. An old log that another
// program holds open (Windows) or that was locked in Finder (macOS) made that
// cleanup fail, and the controller exited, so the window never opened.
func TestControllerStartsWithUndeletableExpiredLog(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	configPath := filepath.Join(profile, "config.json")
	if err := diagnostics.New(profile).Record("info", "test", "seed"); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(profile, "logs", "events-1-1.jsonl")
	at := time.Now().Add(-20 * 24 * time.Hour)
	record := fmt.Sprintf("{\"time\":%q,\"level\":\"info\",\"source\":\"test\",\"message\":\"old\",\"pid\":1}\n", at.UTC().Format(time.RFC3339Nano))
	if err := os.WriteFile(old, []byte(record), 0600); err != nil {
		t.Fatal(err)
	}
	if err := host.ProtectFile(old); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(old, at, at); err != nil {
		t.Fatal(err)
	}
	holdUndeletable(t, old)

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestServeShutdownHandoff$", "-test.timeout=25s")
	cmd.Env = append(os.Environ(), "CAGE_TEST_SHUTDOWN_CONFIG="+configPath)
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	defer func() { cancel(); <-done; t.Log(output.String()) }()
	for {
		c, err := connectController(profile)
		if err == nil {
			defer c.close()
			status, err := c.call("POST", "/api/handoff", map[string]string{"token": c.record.Token}, nil)
			if err != nil || status != http.StatusOK {
				t.Fatalf("shutdown: HTTP %d, %v", status, err)
			}
			select {
			case err := <-done:
				done <- err
				if err != nil {
					t.Fatalf("controller failed after starting: %v", err)
				}
			case <-ctx.Done():
				t.Fatal("controller did not stop after the handoff")
			}
			return
		}
		select {
		case err := <-done:
			done <- err
			t.Fatalf("controller exited before becoming ready: %v", err)
		case <-ctx.Done():
			t.Fatal("controller did not become ready")
		case <-time.After(25 * time.Millisecond):
		}
	}
}
