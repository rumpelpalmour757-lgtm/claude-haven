package diagnostics

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRedactCoversUNCPathsTildePathsQuerySecretsRecoveryKeysAndCloudTokens(t *testing.T) {
	samples := []struct {
		name      string
		input     string
		forbidden []string
	}{
		{
			name:      "windows_unc_path",
			input:     `failed to open \\fileserver.corp\finance\q4-payroll.xlsx`,
			forbidden: []string{"fileserver.corp", "finance", "q4-payroll"},
		},
		{
			name:      "tilde_home_path",
			input:     `cannot read ~/secret-project/credentials.json`,
			forbidden: []string{"secret-project", "credentials.json"},
		},
		{
			name:      "relative_oauth_callback_query",
			input:     `callback /oauth/finish?code=authCodeSecret99&state=csrfState88&access_token=tok77`,
			forbidden: []string{"authCodeSecret99", "csrfState88", "tok77"},
		},
		{
			name:      "recovery_key_8x8",
			input:     `recovery=01234567-89ABCDEF-01234567-89ABCDEF-FEDCBA98-76543210-FEDCBA98-76543210`,
			forbidden: []string{"01234567-89ABCDEF", "76543210"},
		},
		{
			name:      "cloud_api_tokens",
			input:     `aws=AKIAIOSFODNN7EXAMPLE slack=xoxb-123456-abcdef google=AIzaSyA1234567890abcdefGHIJKLMNO`,
			forbidden: []string{"AKIAIOSFODNN7EXAMPLE", "xoxb-123456-abcdef", "AIzaSyA1234567890abcdefGHIJKLMNO"},
		},
	}
	for _, tc := range samples {
		t.Run(tc.name, func(t *testing.T) {
			out := Redact(tc.input)
			for _, secret := range tc.forbidden {
				if strings.Contains(out, secret) {
					t.Errorf("Redact(%q) = %q still contains %q", tc.input, out, secret)
				}
			}
		})
	}
}

func TestRedactHostAndGuestProtectUnstructuredCredentials(t *testing.T) {
	cases := []struct{ raw, want string }{
		{"令牌sk-test-synthetic123已过期", "令牌[redacted token]已过期"},
		{"主机private.example已超时", "主机[host]已超时"},
		{"连接203.0.113.55:8123中断", "连接[ip]中断"},
		{"错误uuid=0123456789abcdef01234567重试", "错误uuid=[redacted id]重试"},
		{"timeout passphrase='phrase one' private-key: another trace=7", "timeout passphrase=[redacted] private-key: [redacted] trace=7"},
		{"pass_phrase=\"part\\\"two with space\" done", "pass_phrase=[redacted] done"},
		{"callback /done?session=sessionValue&ticket=oneTime&stage=ok", "callback /done?session=[redacted]&ticket=[redacted]&stage=ok"},
		{"request Cookie: a=red; b=blue; c=purple", "request Cookie: [redacted]"},
		{"response Set-Cookie: id=red; path=/; secure", "response Set-Cookie: [redacted]"},
		{"request authorization=Token abc123", "request authorization=[redacted]"},
		{"WARN proxy-authorization: Digest username=red, token=blue", "WARN proxy-authorization: [redacted]"},
		{"dial demo:fictional@host:3210 failed", "dial [endpoint] failed"},
		{"dial address=example:fictional@relay.invalid:3210 failed", "dial address=[endpoint] failed"},
		{"key 00000000 11111111 22222222 33333333 44444444 55555555 66666666 77777777 invalid", "key [redacted recovery key] invalid"},
		{"status=502 retry pending", "status=502 retry pending"},
	}
	var input, expected strings.Builder
	for _, tc := range cases {
		if got := Redact(tc.raw); got != tc.want || Redact(got) != tc.want {
			t.Errorf("incorrect host redaction: %q, expected %q", got, tc.want)
		}
		input.WriteString(tc.raw + "\n")
		expected.WriteString(tc.want + "\n")
	}
	t.Run("guest", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("guest uses POSIX signal handling")
		}
		python, err := exec.LookPath("python3")
		if err != nil {
			t.Skip("python3 is unavailable")
		}
		script := filepath.Join(t.TempDir(), "guest.py")
		if err := os.WriteFile(script, []byte(GuestRunner()), 0600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(python, "-I", script, python, "-I", "-c", "import sys; sys.stdout.buffer.write(sys.stdin.buffer.read())")
		cmd.Stdin = strings.NewReader(input.String())
		got, err := cmd.CombinedOutput()
		if err != nil || string(got) != expected.String() {
			t.Fatalf("guest redaction mismatch: %v, %q", err, got)
		}
	})
}
