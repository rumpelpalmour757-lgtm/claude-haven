package diagnostics

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// r3HistL03Value is a fictitious credential value. It must never survive
// redaction on either the host (Go) or the guest (generated Python) path.
const r3HistL03Value = "FAKEVALUE123"

// One shared list for both paths. "control" is a key the current rules are
// known to cover; it proves the harness can see a redaction at all.
var r3HistL03Samples = []struct {
	name  string
	input string
}{
	{"control_password", "password=" + r3HistL03Value},
	{"secret_key", "secret_key=" + r3HistL03Value},
	{"session_id", "session_id: " + r3HistL03Value},
	{"pass", "pass=" + r3HistL03Value},
	{"psk", "psk=" + r3HistL03Value},
	{"pre-shared-key", "pre-shared-key=" + r3HistL03Value},
	{"auth-str", "auth-str=" + r3HistL03Value},
	{"fullwidth_colon_token", "token：" + r3HistL03Value},
	{"percent_encoded_password", "password%3D" + r3HistL03Value},
}

// L-03: every sample value must be replaced by the Go Redact and by the
// guest-side Python runner produced by GuestRunner (the same rule set).
func TestR3Hist_L03_SecretKeyVariantsRedactedOnHostAndGuest(t *testing.T) {
	t.Run("go", func(t *testing.T) {
		for _, sample := range r3HistL03Samples {
			got := Redact(sample.input)
			if sample.name == "control_password" {
				if strings.Contains(got, r3HistL03Value) {
					t.Fatalf("harness control leaked on Go path: %q", got)
				}
				continue
			}
			if strings.Contains(got, r3HistL03Value) {
				t.Errorf("Go Redact leaked sample %s: input %q -> output %q", sample.name, sample.input, got)
			} else {
				t.Logf("Go Redact ok for %s: %q", sample.name, got)
			}
		}
	})
	t.Run("guest-python", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("guest runner uses POSIX signal handling")
		}
		python, err := exec.LookPath("python3")
		if err != nil {
			t.Skip("python3 is unavailable")
		}
		script := filepath.Join(t.TempDir(), "guest.py")
		if err := os.WriteFile(script, []byte(GuestRunner()), 0600); err != nil {
			t.Fatal(err)
		}
		var input strings.Builder
		for _, sample := range r3HistL03Samples {
			input.WriteString(sample.input + "\n")
		}
		cmd := exec.Command(python, "-I", script, python, "-I", "-c", "import sys; sys.stdout.buffer.write(sys.stdin.buffer.read())")
		cmd.Stdin = strings.NewReader(input.String())
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("guest runner failed: %v %q", err, out)
		}
		lines := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
		if len(lines) != len(r3HistL03Samples) {
			t.Fatalf("guest runner returned %d lines for %d samples: %q", len(lines), len(r3HistL03Samples), out)
		}
		for i, sample := range r3HistL03Samples {
			got := lines[i]
			if sample.name == "control_password" {
				if strings.Contains(got, r3HistL03Value) {
					t.Fatalf("harness control leaked on guest path: %q", got)
				}
				continue
			}
			if strings.Contains(got, r3HistL03Value) {
				t.Errorf("guest Python runner leaked sample %s: input %q -> output %q", sample.name, sample.input, got)
			} else {
				t.Logf("guest Python runner ok for %s: %q", sample.name, got)
			}
		}
	})
}
