package workbench

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/Lee-xeo/Claude-Cage/internal/cage"
)

func TestPackageInstallFailureUsesLastAPTAttempt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the Debian bootstrap requires a POSIX shell")
	}
	for _, eof := range []string{"SSL connection failed: unexpected eof while reading", "unexpected eof while reading"} {
		dir := t.TempDir()
		for name, body := range map[string]string{
			"sudo":       `exec "$@"`,
			"dpkg":       "exit 1",
			"dpkg-query": "echo 3.0.3",
			"apt-get": `case "$*" in *install*) ;; *) exit 0;; esac
if [ ! -f "$TMPDIR/interrupted" ]; then
  touch "$TMPDIR/interrupted"
  echo "E: Failed to fetch https://deb.debian.org/apt.deb  $EOF_REASON" >&2
  echo 'E: Unable to fetch some archives' >&2
else
  echo 'E: Write error (28: No space left on device)' >&2
fi
exit 100`,
		} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0700); err != nil {
				t.Fatal(err)
			}
		}
		script := strings.ReplaceAll(cage.APTBootstrapScript, ". /etc/os-release", "ID=debian; VERSION_ID=13")
		cmd := exec.Command("sh", "-c", script)
		cmd.Env = []string{"PATH=" + dir + ":/usr/bin:/bin", "TMPDIR=" + dir, "EOF_REASON=" + eof}
		out, cause := cmd.CombinedOutput()
		err := packageInstallFailure("安装基础软件包", cause, string(out))
		if cause == nil || err == nil || !strings.Contains(err.Error(), "磁盘空间不足") || strings.Contains(err.Error(), "unexpected eof") {
			t.Errorf("failed to report the final error: %v\n%s", err, out)
		}
	}
}

func TestPackageInstallFailureClassification(t *testing.T) {
	const cmd = "APT_FAILED exit=100 command=apt-get install -y --no-install-recommends git curl ripgrep\n"
	for _, tc := range []struct {
		name, log string
		reason    string
		pkg       string
	}{
		{"dns", "Err:1 https://deb.debian.org/debian trixie InRelease\n  Temporary failure resolving 'deb.debian.org'\n" + cmd, "无法解析下载服务器域名", "git curl ripgrep"},
		{"dns-nodata", "E: Failed to fetch https://deb.debian.org/debian/pool/main/n/nodejs/nodejs.deb  Something wicked happened resolving 'deb.debian.org:https' (-5 - No address associated with hostname)\n" + cmd, "无法解析下载服务器域名", "git curl ripgrep"},
		{"timeout", "Could not connect to 10.0.2.2:7890 (10.0.2.2). - connect (110: Connection timed out)\n" + cmd, "连接下载服务器失败或超时", "git curl ripgrep"},
		{"tls_eof", "E: Failed to fetch https://deb.debian.org/pkg.deb  OpenSSL error: unexpected eof while reading\n" + cmd, "APT 下载连接提前中断", "git curl ripgrep"},
		{"missing", "E: Unable to locate package ripgrep-x\n" + cmd, "找不到所需的软件包", "ripgrep-x"},
		{"candidate", "E: Package 'fd-find' has no installation candidate\nnext line\n" + cmd, "找不到所需的软件包", "fd-find"},
		{"interrupted", "E: dpkg was interrupted, you must manually run 'sudo dpkg --configure -a' to correct the problem.\n" + cmd, "上次中断的软件安装未能自动补完", "git curl ripgrep"},
		{"unknown", "something odd happened\n" + cmd, "没有可识别的原因", "git curl ripgrep"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := packageInstallFailure("安装 Linux 基础软件包", errors.New("exit status 1"), "Installing base packages...\n"+tc.log)
			if err == nil {
				t.Fatal("expected failure")
			}
			for _, want := range []string{"安装 Linux 基础软件包失败", tc.reason, "失败命令：apt-get install", "涉及软件包：" + tc.pkg, "错误输出末尾"} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("missing %q: %v", want, err)
				}
			}
			if strings.Contains(err.Error(), "7890") || strings.Contains(err.Error(), "deb.debian.org") {
				t.Fatalf("unredacted address: %v", err)
			}
		})
	}
}

func TestPackageInstallFailureWithoutMarkerFallsBack(t *testing.T) {
	if err := packageInstallFailure("安装", errors.New("x"), "Installing base packages...\nboom"); err != nil {
		t.Fatalf("no evidence must keep the generic path: %v", err)
	}
}

func TestPackageInstallFailureBoundsAndRedacts(t *testing.T) {
	log := strings.Repeat("noise\n", 50) + "proxy=http://user:pass@127.0.0.1:7890 token=abc123 " + strings.Repeat("x", 500) + "\nAPT_FAILED exit=1 command=apt-get update\n"
	msg := packageInstallFailure("安装", errors.New("x"), log).Error()
	for _, bad := range []string{"user:pass", "127.0.0.1", "abc123"} {
		if strings.Contains(msg, bad) {
			t.Fatalf("leaked %q: %s", bad, msg)
		}
	}
	if len(msg) > 1500 || strings.Count(msg, "noise") > aptTailLines {
		t.Fatalf("not bounded: %d", len(msg))
	}
}

// The first-boot Debian dependency script runs under cloud-init, and Lima
// relays its output as `[cloud-init] …` lines, bare or inside logrus msg="…".
// Its APT marker must still name the stage, not end as a bare exit 1 (#1486).
func TestPackageInstallFailureReadsCloudInitRelayedMarker(t *testing.T) {
	guest := []string{
		"Updating Debian APT 3.0.3 to a version with the delayed-item memory fix...",
		"Get:1 http://deb.debian.org/debian-security trixie-security/main amd64 apt amd64 3.0.4 [1,404 kB]",
		"Err:2 http://deb.debian.org/debian-security trixie-security/main amd64 libapt-pkg7.0 amd64 3.0.4",
		"  403  Forbidden [IP: 151.101.2.132 80]",
		"E: Failed to fetch http://deb.debian.org/debian-security/pool/updates/main/a/apt/libapt-pkg7.0_3.0.4_amd64.deb  403  Forbidden [IP: 151.101.2.132 80]",
		"E: Unable to fetch some archives, maybe run apt-get update or try with --fix-missing?",
		"APT_FAILED exit=100 command=apt-get install -y --only-upgrade --no-install-recommends apt libapt-pkg7.0",
		"+ CODE=1",
		"+ exit 1",
	}
	logrus := func(s string) string {
		return `time="2026-12-04T10:00:00+08:00" level=info msg=` + strconv.Quote("[cloud-init] "+s)
	}
	for name, wrap := range map[string]func(string) string{
		"logrus": logrus,
		"bare":   func(s string) string { return "[cloud-init] " + s },
	} {
		t.Run(name, func(t *testing.T) {
			var log strings.Builder
			for _, line := range guest {
				log.WriteString(wrap(line) + "\n")
			}
			log.WriteString("Error: Failed to start base VM. Full log: local diagnostic logs\n")
			err := packageInstallFailure("安装基础依赖", errors.New("exit status 1"), log.String())
			if err == nil {
				t.Fatal("a relayed APT marker fell back to the bare exit status")
			}
			msg := err.Error()
			for _, want := range []string{"安装基础依赖失败", "APT 未能从软件源下载部分文件", "失败命令：apt-get install", "涉及软件包：apt libapt-pkg7.0", "403  Forbidden", "可复用缓存"} {
				if !strings.Contains(msg, want) {
					t.Fatalf("missing %q: %s", want, msg)
				}
			}
			for _, bad := range []string{"deb.debian.org", "151.101", "http://", "time=", "msg=", "[cloud-init]", "退出码"} {
				if strings.Contains(msg, bad) {
					t.Fatalf("leaked %q: %s", bad, msg)
				}
			}
		})
	}
}

func TestPackageInstallFailureReadsOlderSetupOutput(t *testing.T) {
	const output = "E: Unable to locate package missing-package\n"
	const payload = "exit=100 command=apt-get install missing-package\n"
	cause := errors.New("exit status 100")
	current := packageInstallFailure("安装", cause, output+"APT_FAILED "+payload)
	older := packageInstallFailure("安装", cause, output+"CAGE_APT_FAILED "+payload)
	if current == nil || older == nil || current.Error() != older.Error() {
		t.Fatalf("old setup output lost its failure details: current=%v older=%v", current, older)
	}
}

func TestPackageInstallFailureReportsKeptPartialDownload(t *testing.T) {
	const marker = "APT_FAILED exit=100 command=apt-get install -y --no-install-recommends claude-desktop\n"
	const tail = "Err:1 https://downloads.claude.ai/claude-desktop/apt/stable/main arm64 claude-desktop arm64 1.0\n  Connection timed out\nE: Failed to fetch https://downloads.claude.ai/claude-desktop.deb  Connection timed out\n"
	err := packageInstallFailure("安装", errors.New("exit status 100"), tail+"APT_PARTIAL bytes=7864320\n"+marker)
	if err == nil {
		t.Fatal("expected failure")
	}
	msg := err.Error()
	for _, want := range []string{"连接下载服务器失败或超时", "7.5 MiB", "APT 会尝试复用匹配的缓存"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("missing %q: %s", want, msg)
		}
	}
	if strings.Contains(msg, "APT_PARTIAL") {
		t.Fatalf("partial marker leaked into the output tail: %s", msg)
	}
	for name, log := range map[string]string{
		"none":  tail + marker,
		"zero":  tail + "APT_PARTIAL bytes=0\n" + marker,
		"stale": "APT_PARTIAL bytes=4096\n" + tail + marker,
	} {
		if msg := packageInstallFailure("安装", errors.New("x"), log).Error(); strings.Contains(msg, "未完成的软件包") {
			t.Fatalf("%s: reported a partial download that was not kept: %s", name, msg)
		}
	}
	if msg := packageInstallFailure("安装", errors.New("x"), tail+"APT_PARTIAL bytes=2048\n"+marker).Error(); !strings.Contains(msg, "2 KiB") {
		t.Fatalf("small partial size: %s", msg)
	}
}
