package workbench

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The controller must open, and stop cleanly, when its diagnostics or its
// leftovers from an earlier run are damaged. Diagnostics are an aid: a log
// directory that cannot be used must not keep the window from opening.
// Uses r3RunController from r3_startup_held_log_test.go.
func TestControllerStartsDespiteDamagedLogsAndLeftovers(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prepare func(t *testing.T, profile string)
		// recorded checks that the recoverable error, or the start
		// itself, was recorded where it can be found.
		recorded func(t *testing.T, profile string, result r3Start)
	}{
		{"log directory is a file", func(t *testing.T, profile string) {
			writeTestFile(t, filepath.Join(profile, "logs"), "not a directory")
		}, outputHas("diagnostics: log cleanup failed")},
		{"active log is a directory", func(t *testing.T, profile string) {
			if err := os.MkdirAll(filepath.Join(profile, "logs", "events.jsonl"), 0700); err != nil {
				t.Fatal(err)
			}
		}, outputHas("service starting")},
		{"log directory cannot be changed", func(t *testing.T, profile string) {
			logs := filepath.Join(profile, "logs")
			if err := os.MkdirAll(logs, 0700); err != nil {
				t.Fatal(err)
			}
			immutableDir(t, logs)
		}, outputHas("diagnostics: log cleanup failed")},
		{"corrupted configuration", func(t *testing.T, profile string) {
			writeTestFile(t, filepath.Join(profile, "config.json"), "{\"cpus\": 4, \"memory\":")
		}, loggedStartAndStop},
		{"leftovers of a crashed controller", func(t *testing.T, profile string) {
			busy, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { busy.Close() })
			port := busy.Addr().(*net.TCPAddr).Port
			writeTestFile(t, filepath.Join(profile, "control-port.json"), fmt.Sprintf(`{"port":%d}`, port))
			record, _ := json.Marshal(map[string]any{"port": port, "token": "stale-token", "pid": 999999})
			writeTestFile(t, filepath.Join(profile, "control.json"), string(record))
			writeTestFile(t, filepath.Join(profile, "logs", "events.jsonl"), "{\"time\":\"2026-12-16T00:00:00Z\",\"level\":\"info\",\"source\":\"controller\",\"message\":\"service st")
		}, loggedStartAndStop},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := filepath.Join(t.TempDir(), "profile")
			if err := os.MkdirAll(profile, 0700); err != nil {
				t.Fatal(err)
			}
			tc.prepare(t, profile)
			result := r3RunController(t, profile)
			if !result.Ready || !result.Stopped {
				t.Fatalf("the controller did not start and stop cleanly: %+v", result)
			}
			tc.recorded(t, profile, result)
		})
	}
}

// outputHas checks the controller's standard error, where it reports what
// its logs cannot record.
func outputHas(want string) func(t *testing.T, profile string, result r3Start) {
	return func(t *testing.T, profile string, result r3Start) {
		t.Helper()
		if !strings.Contains(result.Output, want) {
			t.Errorf("the controller did not report %q; output:\n%s", want, result.Output)
		}
	}
}

func loggedStartAndStop(t *testing.T, profile string, result r3Start) {
	t.Helper()
	logs := r3ReadLogs(t, filepath.Join(profile, "logs"))
	for _, want := range []string{"controller: service starting", "controller: service stopped"} {
		if r3Count(logs, "events.jsonl", want) != 1 {
			t.Errorf("%q is not readable in the active log: %+v", want, logs)
		}
	}
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

// immutableDir keeps even the directory's owner from changing it, as a
// directory on a read-only or locked volume does.
func immutableDir(t *testing.T, dir string) {
	t.Helper()
	var set, clear *exec.Cmd
	switch {
	case runtime.GOOS == "darwin":
		set, clear = exec.Command("/usr/bin/chflags", "uchg", dir), exec.Command("/usr/bin/chflags", "nouchg", dir)
	case runtime.GOOS == "linux" && os.Geteuid() == 0:
		set, clear = exec.Command("chattr", "+i", dir), exec.Command("chattr", "-i", dir)
	default:
		t.Skip("this platform offers an unprivileged test no way to lock a directory")
	}
	if out, err := set.CombinedOutput(); err != nil {
		t.Skipf("cannot lock the directory: %v %s", err, out)
	}
	t.Cleanup(func() {
		if out, err := clear.CombinedOutput(); err != nil {
			t.Errorf("unlock: %v %s", err, out)
		}
	})
}
