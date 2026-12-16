package diagnostics

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// 0.2.5 audit L1: the guest-side Python redaction (GuestRunner) used Unicode
// word boundaries, so a secret written right next to Chinese text survived in
// journald. The fix asked for re.ASCII and samples glued to Chinese text.
// Each sample's fictitious secret must be removed on the guest path, and the
// guest output must equal the host's Redact output. Fictitious values only.
var r3HistDL1Samples = []struct {
	name, input, secret string
}{
	{"sk_token_cn", "令牌sk-ant-FAKEFAKEFAKE1234已过期", "FAKEFAKEFAKE1234"},
	{"github_token_cn", "密钥ghp_FAKEFAKEFAKEFAKE1234继续", "FAKEFAKEFAKEFAKE1234"},
	{"bearer_cn", "认证Bearer FAKEBEARER0123456失败", "FAKEBEARER0123456"},
	{"basic_cn", "头部Basic RkFLRTpGQUtFQkFTSUM=被拒绝", "RkFLRTpGQUtFQkFTSUM"},
	{"aws_key_cn", "访问AKIAFAKEFAKEFAKEFAKE无效", "AKIAFAKEFAKEFAKEFAKE"},
	{"ipv4_cn", "地址192.0.2.55连接失败", "192.0.2.55"},
	{"node_id_cn", "节点0123456789abcdef01234567已删除", "0123456789abcdef01234567"},
	{"recovery_cn", "恢复密钥0a1b2c3d-4e5f6a7b-8c9d0e1f-2a3b4c5d-6e7f8a9b-0c1d2e3f-4a5b6c7d-8e9f0a1b已生成", "4e5f6a7b"},
	{"jwt_cn", "会话eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJmYWtlIn0.FAKESIGNATURE已签发", "FAKESIGNATURE"},
	{"password_kv_cn", "配置password=FAKEPASSWORD99结束", "FAKEPASSWORD99"},
	{"control_ascii", "token sk-ant-FAKECONTROL12345 expired", "FAKECONTROL12345"},
}

func TestR3HistD_L1_GuestRedactionMatchesHostNextToChineseText(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("guest runner uses POSIX signal handling")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is unavailable")
	}
	run := func(source string) []string {
		t.Helper()
		script := filepath.Join(t.TempDir(), "guest.py")
		if err := os.WriteFile(script, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
		var input strings.Builder
		for _, sample := range r3HistDL1Samples {
			input.WriteString(sample.input + "\n")
		}
		cmd := exec.Command(python, "-I", script, python, "-I", "-c", "import sys; sys.stdout.buffer.write(sys.stdin.buffer.read())")
		cmd.Stdin = strings.NewReader(input.String())
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("guest runner failed: %v %q", err, out)
		}
		lines := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
		if len(lines) != len(r3HistDL1Samples) {
			t.Fatalf("guest runner returned %d lines for %d samples", len(lines), len(r3HistDL1Samples))
		}
		return lines
	}
	// Harness sensitivity: the same runner with Unicode word boundaries (the
	// 0.2.5 form, without re.ASCII) must leak at least one sample, or these
	// samples could not detect the regression.
	unicodeRunner := strings.ReplaceAll(GuestRunner(), ", re.ASCII)", ")")
	if unicodeRunner == GuestRunner() {
		t.Log("note: GuestRunner has no re.ASCII flag to remove")
	}
	leakedWithoutASCII := 0
	for i, line := range run(unicodeRunner) {
		if strings.Contains(line, r3HistDL1Samples[i].secret) {
			leakedWithoutASCII++
		}
	}
	t.Logf("harness control: %d of %d samples leak with Unicode word boundaries", leakedWithoutASCII, len(r3HistDL1Samples))
	if leakedWithoutASCII == 0 {
		t.Fatal("harness: samples do not distinguish ASCII from Unicode word boundaries")
	}
	lines := run(GuestRunner())
	for i, sample := range r3HistDL1Samples {
		host := Redact(sample.input)
		guest := lines[i]
		hostLeak := strings.Contains(host, sample.secret)
		guestLeak := strings.Contains(guest, sample.secret)
		t.Logf("%s: host_leak=%t guest_leak=%t equal=%t guest=%q", sample.name, hostLeak, guestLeak, host == guest, guest)
		if sample.name == "control_ascii" && (hostLeak || guestLeak) {
			t.Fatalf("harness control leaked: host=%q guest=%q", host, guest)
		}
		if guestLeak {
			t.Errorf("guest redaction kept %s next to Chinese text: %q", sample.name, guest)
		}
		if hostLeak {
			t.Errorf("host redaction kept %s next to Chinese text: %q", sample.name, host)
		}
		if host != guest {
			t.Errorf("guest and host redaction differ for %s: host=%q guest=%q", sample.name, host, guest)
		}
	}
}
