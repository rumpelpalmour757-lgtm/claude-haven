package workbench

// Independent R3 check of the startup-stability fix (8bf07d9) with the real
// controller: yesterday's events.jsonl and an expired log are both held by
// another process when the controller starts. It must open, and the startup
// records (service starting, the cleanup warning) should not be lost; after
// release a second start must record normally and rotate yesterday's log.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/diagnostics"
	"github.com/Lee-xeo/Claude-Cage/internal/host"
)

type r3Start struct {
	Ready    bool   `json:"ready"`
	Stopped  bool   `json:"stopped"`
	Problem  string `json:"problem,omitempty"`
	Duration string `json:"duration"`
	// Output is the controller's own standard output and error.
	Output string `json:"-"`
}

func r3RunController(t *testing.T, profile string) (result r3Start) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestServeShutdownHandoff$", "-test.timeout=45s")
	cmd.Env = append(os.Environ(), "CAGE_TEST_SHUTDOWN_CONFIG="+filepath.Join(profile, "config.json"))
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	defer func() {
		cancel()
		<-done
		result.Duration = time.Since(started).Round(time.Millisecond).String()
		result.Output = output.String()
	}()
	for {
		c, err := connectController(profile)
		if err == nil {
			result.Ready = true
			status, err := c.call("POST", "/api/handoff", map[string]string{"token": c.record.Token}, nil)
			c.close()
			if err != nil || status != http.StatusOK {
				result.Problem = fmt.Sprintf("handoff HTTP %d %v", status, err)
				return result
			}
			select {
			case err := <-done:
				done <- err
				result.Stopped = err == nil
				if err != nil {
					result.Problem = "controller failed after starting: " + err.Error()
				}
			case <-ctx.Done():
				result.Problem = "controller did not stop after the handoff"
			}
			return result
		}
		select {
		case err := <-done:
			done <- err
			result.Problem = fmt.Sprintf("controller exited before becoming ready: %v", err)
			if strings.Contains(output.String(), "诊断") {
				result.Problem += " (diagnostics error in output)"
			}
			return result
		case <-ctx.Done():
			result.Problem = "controller did not become ready"
			return result
		case <-time.After(25 * time.Millisecond):
		}
	}
}

type r3Logged struct {
	Name     string   `json:"name"`
	Messages []string `json:"messages"`
}

func r3ReadLogs(t *testing.T, dir string) (files []r3Logged) {
	t.Helper()
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		name := entry.Name()
		if name != "events.jsonl" && !(strings.HasPrefix(name, "events-") && strings.HasSuffix(name, ".jsonl")) {
			continue
		}
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		file := r3Logged{Name: name}
		if name != "events.jsonl" {
			file.Name = "events-<rotated>.jsonl"
		}
		scanner := bufio.NewScanner(f)
		scanner.Buffer(make([]byte, 0, 64<<10), 1<<20)
		for scanner.Scan() {
			var event struct{ Source, Message string }
			if json.Unmarshal(scanner.Bytes(), &event) == nil && (event.Source == "controller" || event.Source == "diagnostics" || event.Source == "r3") {
				message := event.Message
				if i := strings.Index(message, ":"); i > 0 && event.Source == "diagnostics" {
					message = message[:i]
				}
				file.Messages = append(file.Messages, event.Source+": "+message)
			}
		}
		f.Close()
		files = append(files, file)
	}
	return files
}

func r3Count(files []r3Logged, file, message string) int {
	n := 0
	for _, f := range files {
		if file != "" && f.Name != file {
			continue
		}
		for _, m := range f.Messages {
			if m == message {
				n++
			}
		}
	}
	return n
}

func TestR3ControllerStartsWithHeldCrossDayLog(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	logs := filepath.Join(profile, "logs")
	if err := diagnostics.New(profile).Record("info", "r3", "yesterday"); err != nil {
		t.Fatal(err)
	}
	active := filepath.Join(logs, "events.jsonl")
	yesterday := time.Now().Add(-26 * time.Hour)
	if err := os.Chtimes(active, yesterday, yesterday); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(logs, "events-1-1.jsonl")
	at := time.Now().Add(-20 * 24 * time.Hour)
	record := fmt.Sprintf("{\"time\":%q,\"level\":\"info\",\"source\":\"r3\",\"message\":\"expired\",\"pid\":1}\n", at.UTC().Format(time.RFC3339Nano))
	if err := os.WriteFile(old, []byte(record), 0600); err != nil {
		t.Fatal(err)
	}
	if err := host.ProtectFile(old); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(old, at, at); err != nil {
		t.Fatal(err)
	}
	releaseOld := r3HoldFromAnotherProcess(t, old)
	releaseActive := r3HoldFromAnotherProcess(t, active)

	first := r3RunController(t, profile)
	whileHeld := r3ReadLogs(t, logs)
	releaseActive()
	releaseOld()
	second := r3RunController(t, profile)
	after := r3ReadLogs(t, logs)
	_, oldErr := os.Stat(old)

	result := map[string]any{"test": t.Name(), "hold": r3HoldKind, "first_start": first, "logs_after_first": whileHeld,
		"second_start_after_release": second, "logs_after_second": after, "expired_log_left": oldErr == nil}
	b, _ := json.Marshal(result)
	t.Logf("R3RESULT %s", b)

	if !first.Ready || !first.Stopped {
		t.Errorf("the controller did not start and stop cleanly while logs were held: %s", first.Problem)
	}
	if r3Count(whileHeld, "", "controller: service starting") == 0 {
		t.Errorf("the controller's start was not recorded while yesterday's log was held")
	}
	if r3Count(whileHeld, "", "diagnostics: log cleanup skipped a file") == 0 {
		t.Errorf("the warning about the expired log that could not be removed was not recorded")
	}
	if !second.Ready || !second.Stopped {
		t.Errorf("the controller did not start and stop cleanly after release: %s", second.Problem)
	}
	if r3Count(after, "events.jsonl", "controller: service starting") == 0 || r3Count(after, "events.jsonl", "r3: yesterday") > 0 {
		t.Errorf("after release the new start was not recorded in a fresh active log")
	}
	if r3Count(after, "", "r3: yesterday") == 0 {
		t.Errorf("yesterday's record was lost")
	}
}
