package main

import (
	"bytes"
	"errors"
	"html"
	"io/fs"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type uiHookCounts struct {
	account        int
	roleOf         int
	checkWorkspace int
	currentNetwork int
	guardPanel     int
	guardLaunchOK  int
	launchDesktop  int
	codePath       int
	runVerifiedCLI int
	openUsers      int
	openFolder     int
	manualLive     int
	advancedKit    int
	backupUI       int
	cacheUI        int
	prepareOwner   int
	probeMenu      int
	exportReport   int
}

func makeUIStubNetwork(tag byte, localText string) observedNetwork {
	var mark [32]byte
	mark[0] = tag
	return observedNetwork{
		local: HealthResult{
			Local: "网络配置  ·  离线快照\n  状态 " + localText + "\n",
			Share: "网络配置  ·  离线快照\n  启用的非回环网卡    已发现\n防火墙配置不证明出站阻断。\n",
		},
		interfaces: mark,
	}
}

func TestUIFirstScreenZeroSideEffectsAndRoleHint(t *testing.T) {
	var counts uiHookCounts
	var out bytes.Buffer
	app := newUIApp(strings.NewReader("0\n"), &out, uiHooks{
		goos:  "linux",
		width: func() int { return 80 },
		account: func() (string, string, bool, error) {
			counts.account++
			return "", "", false, errors.New("unexpected")
		},
		roleOf: func(session) roleStatus {
			counts.roleOf++
			return roleEmpty
		},
		checkWorkspace: func(session, string, bool) (verdict, error) {
			counts.checkWorkspace++
			return verdict{}, nil
		},
		currentNetwork: func() observedNetwork {
			counts.currentNetwork++
			return makeUIStubNetwork(1, "A")
		},
		guardPanel:    func(askUser) { counts.guardPanel++ },
		guardLaunchOK: func(session) bool { counts.guardLaunchOK++; return false },
		launchDesktop: func() uiLaunchOutcome { counts.launchDesktop++; return uiLaunchOutcome{State: uiLaunchDenied} },
		openFolder:    func(string) error { counts.openFolder++; return nil },
		openUsers:     func() error { counts.openUsers++; return nil },
		showEnrollment: func(session) {
			t.Fatal("unexpected enrollment on first screen")
		},
	})
	app.run()

	text := out.String()
	for _, want := range []string{"0.5.0", "修订 2", "当前角色：待核实", "选 20", "环境包 0.7.0", "选择编号 › "} {
		if !strings.Contains(text, want) {
			t.Fatalf("first screen missing %q:\n%s", want, text)
		}
	}
	if counts != (uiHookCounts{}) {
		t.Fatalf("first screen triggered unexpected side effects: %+v", counts)
	}
}

func TestUIResponsiveWidths32To120AndAll21Menus(t *testing.T) {
	widths := []int{32, 40, 60, 80, 120}
	for _, w := range widths {
		var out bytes.Buffer
		app := newUIApp(strings.NewReader("0\n"), &out, uiHooks{
			goos:  "linux",
			width: func() int { return w },
		})
		app.run()
		text := out.String()
		for _, want := range []string{"0.5.0", "修订 2", "环境包 0.7.0", "选择编号 › "} {
			if !strings.Contains(text, want) {
				t.Fatalf("width %d missing %q", w, want)
			}
		}
		for _, menuNum := range []string{"18", "19", "20", "1", "2", "7", "3", "4", "5", "8", "9", "10", "11", "17", "6", "12", "13", "14", "15", "16", "0"} {
			if !strings.Contains(text, menuNum) {
				t.Fatalf("width %d missing menu %s", w, menuNum)
			}
		}
		prompt := uiPromptForWidth(w)
		for _, line := range strings.Split(text, "\n") {
			// In non-TTY buffer tests, user input "0\n" has no TTY echo newline,
			// so the exit line immediately follows the prompt token.
			if rest, ok := strings.CutPrefix(line, prompt); ok {
				if dw := uiDisplayWidth(prompt); dw > w {
					t.Fatalf("width %d prompt overflow (%d cols): %q", w, dw, prompt)
				}
				line = rest
			}
			if dw := uiDisplayWidth(line); dw > w {
				t.Fatalf("width %d overflow (%d cols): %q", w, dw, line)
			}
		}
	}

	// Verify CJK + long path + full-width wrapping never overflows target width.
	longText := "路径提示：/Users/测试用户/VeryLongDirectoryNameForNarrowScreenCheck/HavenLocal-Work/Report_全角ＡＢＣ１２３，请按 20 查看角色并按 7 重置。"
	for _, w := range widths {
		wrapped := uiWrapParagraph(longText, w, "")
		if wrapped == "" || !strings.Contains(wrapped, "20") || !strings.Contains(wrapped, "7") {
			t.Fatalf("width %d wrap lost content: %q", w, wrapped)
		}
		for _, line := range strings.Split(wrapped, "\n") {
			if dw := uiDisplayWidth(line); dw > w {
				t.Fatalf("width %d wrap overflow (%d > %d): %q", w, dw, w, line)
			}
		}
	}
}

func TestUIBoundedInputRejectsOverlongAndCleanEOF(t *testing.T) {
	// BUG-1 regression: >64 KiB single line crashed bufio.Scanner permanently.
	overlong := strings.Repeat("X", 128*1024) + "\n20\n0\n"
	var out bytes.Buffer
	var roleCalls int
	app := newUIApp(strings.NewReader(overlong), &out, uiHooks{
		goos:    "linux",
		width:   func() int { return 80 },
		account: func() (string, string, bool, error) { return "/virtual/work", "uid-1", true, nil },
		roleOf: func(session) roleStatus {
			roleCalls++
			return roleEmpty
		},
	})
	app.run()
	text := out.String()
	if !strings.Contains(text, "输入内容过长") {
		t.Fatalf("expected overlong warning, got:\n%s", text)
	}
	if roleCalls != 1 {
		t.Fatalf("expected session to recover and execute menu 20 once, got roleCalls=%d", roleCalls)
	}

	// EOF during confirmation prompt must never confirm or busy-loop.
	var eofOut bytes.Buffer
	var exported int
	ownerLbl := ownerLabel("OwnerA")
	appEOF := newUIApp(strings.NewReader("6\n"+ownerLbl+"\n"), &eofOut, uiHooks{
		goos:           "linux",
		width:          func() int { return 80 },
		getenv:         func(string) string { return "" },
		account:        func() (string, string, bool, error) { return "/virtual/work", "uid-1", true, nil },
		validateSess:   func(session) error { return nil },
		roleOf:         func(session) roleStatus { return roleWork },
		checkWorkspace: func(session, string, bool) (verdict, error) { return verdict{true, true, true, true, false}, nil },
		currentNetwork: func() observedNetwork { return makeUIStubNetwork(1, "stable") },
		exportReport: func(inspection, string, verdict, time.Time, func(string)) error {
			exported++
			return nil
		},
	})
	appEOF.run()
	if exported != 0 {
		t.Fatalf("EOF auto-confirmed export: exported=%d", exported)
	}
	if !strings.Contains(eofOut.String(), "已取消导出") {
		t.Fatalf("expected clean cancel on EOF, got:\n%s", eofOut.String())
	}
}

func TestUIMenu376ResetCancelAndSingleCleanReport(t *testing.T) {
	home := t.TempDir()
	work := filepath.Join(home, workspace)
	if err := os.MkdirAll(work, 0700); err != nil {
		t.Fatal(err)
	}
	claudeDir := filepath.Join(home, ".claude")
	if err := os.MkdirAll(claudeDir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"stats-cache.json", "history.jsonl", "CLAUDE.md"} {
		if err := os.WriteFile(filepath.Join(claudeDir, f), []byte("SYNTHETIC_SECRET"), 0600); err != nil {
			t.Fatal(err)
		}
	}

	validLabel := ownerLabel("FixtureOwner")
	netCalls := 0
	netSeq := func() observedNetwork {
		netCalls++
		// Call 1: menu 8. Call 2: menu 6 (cancel 0). Call 3: menu 6 preview. Call 4: menu 6 confirm -> drift!
		if netCalls == 4 {
			return makeUIStubNetwork(2, "DRIFTED")
		}
		return makeUIStubNetwork(1, "STABLE")
	}

	// Flow:
	// 3 -> validLabel (enrolls work)
	// 8 (populates q.local; we also seed stale live/kit below via manualLive hook)
	// 9 (populates stale q.live)
	// 7 (resets owner, q, probe!)
	// 6 -> WrongOwner#000000 (must ask for label again and reject)
	// 6 -> "" (empty cancel -> must not write)
	// 6 -> validLabel -> "0" (cancel export -> must not write)
	// 6 -> "1" (network drifts during confirm -> must reject & write 0!)
	// 6 -> "1" (network stable -> writes strictly 1 report!)
	// 0 (quit)
	script := strings.Join([]string{
		"3", validLabel,
		"8",
		"9",
		"7",
		"6", "WrongOwner#000000",
		"6", "",
		"6", validLabel, "0",
		"6", "1",
		"6", "1",
		"0",
	}, "\n") + "\n"

	now := time.Now()
	var out bytes.Buffer
	app := newUIApp(strings.NewReader(script), &out, uiHooks{
		goos:           "linux",
		width:          func() int { return 80 },
		getenv:         func(string) string { return "" },
		now:            func() time.Time { return now },
		account:        func() (string, string, bool, error) { return home, "uid-work", true, nil },
		validateSess:   func(session) error { return nil },
		roleOf:         func(session) roleStatus { return roleWork },
		checkWorkspace: func(session, string, bool) (verdict, error) { return verdict{true, true, true, true, false}, nil },
		showEnrollment: func(session) {},
		openFolder:     func(string) error { return nil },
		currentNetwork: netSeq,
		manualLive: func(q *inspection, _ askUser) {
			q.live = HealthResult{Local: "OLD-LIVE-PRIVATE", Share: "OLD-LIVE-EVIDENCE"}
			q.liveAt = now
			q.kit = "OLD-KIT-EVIDENCE"
			q.kitAt = now
		},
		exportReport: func(q inspection, h string, v verdict, ts time.Time, w func(string)) error {
			// Use direct file write to avoid platform-specific ACL helpers in cross-OS tests
			// while still calling the exact production uiRenderReportHTML.
			key, err := randomID()
			if err != nil {
				return err
			}
			name := "Haven-Check-" + key[:12] + ".html"
			if err := exclusive(filepath.Join(h, workspace, name), uiRenderReportHTML(q, v, ts)); err != nil {
				return err
			}
			w("已保存到 ~/" + workspace + "/" + name)
			return nil
		},
	})
	app.probe = checkAccount{at: now, role: "2"}
	app.run()

	text := out.String()
	for _, want := range []string{
		"已清除本次会话的主账户标记",
		"校验码或目录名不匹配",
		"已取消输入标记",
		"已取消导出",
		"确认期间本机网络状态发生变化",
		"已保存到 ~/HavenLocal-Work/Haven-Check-",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing expected message %q in output:\n%s", want, text)
		}
	}
	if app.probe.active(now) {
		t.Fatal("stale probe baseline survived menu 7 reset")
	}

	reports, err := filepath.Glob(filepath.Join(work, "Haven-Check-*.html"))
	if err != nil || len(reports) != 1 {
		t.Fatalf("expected strictly 1 report, got %d (%v)", len(reports), reports)
	}
	raw, err := os.ReadFile(reports[0])
	if err != nil {
		t.Fatal(err)
	}
	body := string(raw)
	for _, forbidden := range []string{home, validLabel, "FixtureOwner", "SYNTHETIC_SECRET", "OLD-LIVE-EVIDENCE", "OLD-KIT-EVIDENCE", "OLD-LIVE-PRIVATE"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("report leaked forbidden/stale token %q", forbidden)
		}
	}
	for _, want := range []string{"default-src 'none'", "本机检查摘要", "不验证账户断网"} {
		if !strings.Contains(body, want) {
			t.Fatalf("report missing %q", want)
		}
	}
	for _, f := range []string{"stats-cache.json", "history.jsonl", "CLAUDE.md"} {
		got, err := os.ReadFile(filepath.Join(claudeDir, f))
		if err != nil || string(got) != "SYNTHETIC_SECRET" {
			t.Fatalf("synthetic source file %s modified or unreadable: %q %v", f, string(got), err)
		}
	}
}

func TestUIAccountSwitchWipesStaleState(t *testing.T) {
	// BUG-2 regression: OS account switch mid-session must wipe owner, q, probe.
	acct := session{home: "/virtual/workA", id: "uid-A", standard: true}
	now := time.Now()
	labelA := ownerLabel("OwnerA")
	var out bytes.Buffer
	var exported int

	step := 0
	app := newUIApp(strings.NewReader("3\n"+labelA+"\n6\n\n0\n"), &out, uiHooks{
		goos:   "linux",
		width:  func() int { return 80 },
		getenv: func(string) string { return "" },
		now:    func() time.Time { return now },
		account: func() (string, string, bool, error) {
			step++
			if step >= 2 {
				acct = session{home: "/virtual/workB", id: "uid-B", standard: true}
			}
			return acct.home, acct.id, acct.standard, nil
		},
		validateSess:   func(session) error { return nil },
		roleOf:         func(session) roleStatus { return roleWork },
		checkWorkspace: func(session, string, bool) (verdict, error) { return verdict{true, true, true, true, false}, nil },
		showEnrollment: func(session) {},
		openFolder:     func(string) error { return nil },
		currentNetwork: func() observedNetwork { return makeUIStubNetwork(1, "ok") },
		exportReport: func(inspection, string, verdict, time.Time, func(string)) error {
			exported++
			return nil
		},
	})
	app.probe = checkAccount{at: now, role: "2"}
	app.q.kit = "STALE-A-KIT"
	app.q.kitAt = now
	app.run()

	text := out.String()
	if !strings.Contains(text, "检测到当前账户或目录归属发生变化，已清空旧会话") {
		t.Fatalf("account switch was not detected:\n%s", text)
	}
	if !strings.Contains(text, "已取消输入标记") {
		t.Fatalf("account switch did not require re-entering owner label:\n%s", text)
	}
	if exported != 0 {
		t.Fatalf("unexpected export after account switch: %d", exported)
	}
	if app.q.kit != "" || app.probe.active(now) || app.owner != "" {
		t.Fatalf("stale state survived account switch: owner=%q kit=%q probeActive=%v", app.owner, app.q.kit, app.probe.active(now))
	}
}

func TestUIMenu4AllFourLaunchStatesAndHonesty(t *testing.T) {
	label := ownerLabel("OwnerA")
	cases := []struct {
		name       string
		outcome    uiLaunchOutcome
		wantSubstr string
		forbid     string
	}{
		{
			name:       "explicit_denied",
			outcome:    uiLaunchOutcome{State: uiLaunchDenied, Err: fs.ErrPermission},
			wantSubstr: "启动已明确拒绝",
			forbid:     "已成功打开",
		},
		{
			name:       "unverified",
			outcome:    uiLaunchOutcome{State: uiLaunchUnverified, Err: errors.New("fixture")},
			wantSubstr: "启动状态待核实",
			forbid:     "已成功打开",
		},
		{
			name:       "requested_only_never_claims_success",
			outcome:    uiClassifyDesktopErr(nil),
			wantSubstr: "已请求打开",
			forbid:     "已成功打开",
		},
		{
			name:       "independent_verified",
			outcome:    uiLaunchOutcome{State: uiLaunchVerified, Detail: "合成独立核验通过"},
			wantSubstr: "启动已核实",
			forbid:     "已成功隔离",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var counts uiHookCounts
			var out bytes.Buffer
			app := newUIApp(strings.NewReader("4\n"+label+"\nONLINE\n0\n"), &out, uiHooks{
				goos:   "linux",
				width:  func() int { return 80 },
				getenv: func(string) string { return "" },
				account: func() (string, string, bool, error) {
					counts.account++
					return "/virtual/work", "uid-w", true, nil
				},
				validateSess: func(session) error { return nil },
				roleOf:       func(session) roleStatus { return roleWork },
				checkWorkspace: func(session, string, bool) (verdict, error) {
					counts.checkWorkspace++
					return verdict{true, true, true, true, false}, nil
				},
				currentNetwork: func() observedNetwork {
					counts.currentNetwork++
					return makeUIStubNetwork(1, "stable")
				},
				guardLaunchOK: func(session) bool {
					counts.guardLaunchOK++
					return true
				},
				launchDesktop: func() uiLaunchOutcome {
					counts.launchDesktop++
					return tc.outcome
				},
			})
			app.run()
			text := out.String()
			if !strings.Contains(text, tc.wantSubstr) {
				t.Fatalf("%s: missing %q in:\n%s", tc.name, tc.wantSubstr, text)
			}
			if strings.Contains(text, tc.forbid) {
				t.Fatalf("%s: output contained forbidden claim %q:\n%s", tc.name, tc.forbid, text)
			}
			// Parity assertion: ZERO skipped security checks!
			// account: 1 initial + 1 readyToLaunch = 2; checkWorkspace: 1 initial + 1 post-confirm = 2;
			// currentNetwork: 1 diagnose + 1 launchUnchanged = 2; guardLaunchOK: 1; launchDesktop: 1.
			if counts.account != 2 || counts.checkWorkspace != 2 || counts.currentNetwork != 2 || counts.guardLaunchOK != 1 || counts.launchDesktop != 1 {
				t.Fatalf("%s: unexpected hook call counts (check parity): %+v", tc.name, counts)
			}
		})
	}

	// Cancel at ONLINE must call launchDesktop ZERO times.
	var cancelCounts uiHookCounts
	var cancelOut bytes.Buffer
	appCancel := newUIApp(strings.NewReader("4\n"+label+"\nNO\n0\n"), &cancelOut, uiHooks{
		goos:           "linux",
		width:          func() int { return 80 },
		getenv:         func(string) string { return "" },
		account:        func() (string, string, bool, error) { return "/virtual/work", "uid-w", true, nil },
		validateSess:   func(session) error { return nil },
		roleOf:         func(session) roleStatus { return roleWork },
		checkWorkspace: func(session, string, bool) (verdict, error) { return verdict{true, true, true, true, false}, nil },
		currentNetwork: func() observedNetwork { return makeUIStubNetwork(1, "stable") },
		guardLaunchOK:  func(session) bool { cancelCounts.guardLaunchOK++; return true },
		launchDesktop:  func() uiLaunchOutcome { cancelCounts.launchDesktop++; return uiClassifyDesktopErr(nil) },
	})
	appCancel.run()
	if cancelCounts.launchDesktop != 0 || cancelCounts.guardLaunchOK != 0 {
		t.Fatalf("cancel still invoked launch or guard: %+v", cancelCounts)
	}
	if !strings.Contains(cancelOut.String(), "已取消启动") {
		t.Fatalf("missing cancel feedback on menu 4:\n%s", cancelOut.String())
	}

	// Menu 5 CLI check-count parity when launching with mode 1.
	var cliCounts uiHookCounts
	var cliOut bytes.Buffer
	appCLI := newUIApp(strings.NewReader("5\n"+label+"\nONLINE\n1\n0\n"), &cliOut, uiHooks{
		goos:   "linux",
		width:  func() int { return 80 },
		getenv: func(string) string { return "" },
		account: func() (string, string, bool, error) {
			cliCounts.account++
			return "/virtual/work", "uid-w", true, nil
		},
		validateSess: func(session) error { return nil },
		roleOf:       func(session) roleStatus { return roleWork },
		checkWorkspace: func(session, string, bool) (verdict, error) {
			cliCounts.checkWorkspace++
			return verdict{true, true, true, true, false}, nil
		},
		currentNetwork: func() observedNetwork {
			cliCounts.currentNetwork++
			return makeUIStubNetwork(1, "stable")
		},
		guardLaunchOK: func(session) bool {
			cliCounts.guardLaunchOK++
			return true
		},
		codePath: func(string) (string, error) {
			cliCounts.codePath++
			return "/virtual/bin/claude", nil
		},
		runVerifiedCLI: func(_, _ string, _ *exec.Cmd) error {
			cliCounts.runVerifiedCLI++
			return nil
		},
	})
	appCLI.run()
	// Parity: account=3, checkWorkspace=3, currentNetwork=3, guardLaunchOK=2, codePath=2, runVerifiedCLI=1
	if cliCounts.account != 3 || cliCounts.checkWorkspace != 3 || cliCounts.currentNetwork != 3 || cliCounts.guardLaunchOK != 2 || cliCounts.codePath != 2 || cliCounts.runVerifiedCLI != 1 {
		t.Fatalf("menu 5 security check parity mismatch: %+v", cliCounts)
	}
}

func TestUIMenu181920SeparationAndPlatformHonesty(t *testing.T) {
	for _, tc := range []struct {
		goos string
		want string
	}{
		{"windows", "退出程序或重启不等于已撤回"},
		{"darwin", "未安装已签名的可用系统扩展时，不能声称控制已生效"},
		{"linux", "待核实"},
	} {
		var out bytes.Buffer
		var guardCalls, probeCalls, netCalls int
		app := newUIApp(strings.NewReader("18\n19\n20\n0\n"), &out, uiHooks{
			goos:           tc.goos,
			width:          func() int { return 80 },
			account:        func() (string, string, bool, error) { return "/virtual/user", "uid-1", true, nil },
			roleOf:         func(session) roleStatus { return roleUnknown },
			guardPanel:     func(askUser) { guardCalls++ },
			probeMenu:      func(*checkAccount, askUser, probeIdentity) { probeCalls++ },
			currentNetwork: func() observedNetwork { netCalls++; return makeUIStubNetwork(1, "x") },
		})
		app.run()
		text := out.String()
		for _, must := range []string{
			"不能替代 19",
			"不能替代 18",
			"只读目录检查（零写入、零提权、零联网）",
			tc.want,
		} {
			if !strings.Contains(text, must) {
				t.Fatalf("goos=%s missing %q in:\n%s", tc.goos, must, text)
			}
		}
		if guardCalls != 1 || probeCalls != 1 || netCalls != 0 {
			t.Fatalf("goos=%s unexpected counts guard=%d probe=%d net=%d", tc.goos, guardCalls, probeCalls, netCalls)
		}
	}
}

func TestUISanitizeStripsANSIControlsAndSecrets(t *testing.T) {
	raw := "\x1b[31m警告\x1b[0m \x1b]0;spoof-title\x07路径 /Users/SecretAlice/work 含 \u202e反转\x00和 SecretTok#abcdef"
	clean := uiSanitizeText(raw, "/Users/SecretAlice", "SecretTok#abcdef")
	for _, bad := range []string{"\x1b", "\x00", "\x07", "\u202e", "SecretAlice", "SecretTok#abcdef", "spoof-title"} {
		if strings.Contains(clean, bad) {
			t.Fatalf("unsanitized token %q remained in %q", bad, clean)
		}
	}
	if !strings.Contains(clean, "警告") || strings.Count(clean, uiRedactedTag) != 2 {
		t.Fatalf("unexpected sanitized output: %q", clean)
	}
}

func TestUIKitVersionEquivalenceAndReportParity(t *testing.T) {
	if uiKitVersion() != kitVersion() || uiKitVersion() != "0.7.0" {
		t.Fatalf("kit version mismatch: ui=%q kit=%q", uiKitVersion(), kitVersion())
	}

	edgeCases := []string{
		"",
		`KIT_VERSION = "0.7.0"`,
		"import os\r\nKIT_VERSION = \"9.10.11\"\r\n",
		"# KIT_VERSION = \"1.2.3\"\nKIT_VERSION = \"1.2.3\"\n",
		"KIT_VERSION = \"1.2.3\"\nKIT_VERSION = \"1.2.3\"\n",
		"KIT_VERSION = \"1.2.3\"\nKIT_VERSION='other'\n",
		"KIT_VERSION\t= \"1.2.3\"\n",
		"KIT_VERSION = \"1000.2.3\"\n",
		"KIT_VERSION = \"1.2\"\n",
		"KIT_VERSION = \"v1.2.3\"\n",
		"KIT_VERSION = \"0.0.0\"\r\n",
		"KIT_VERSION = \"999.999.999\"\n",
		"KIT_VERSION = \"1.2.3\" # comment\n",
	}
	for _, s := range edgeCases {
		got := uiParseKitVersion([]byte(s))
		want := embeddedKitVersion([]byte(s))
		if got != want {
			t.Fatalf("edge %q: uiParseKitVersion=%q != embeddedKitVersion=%q", s, got, want)
		}
	}

	rng := rand.New(rand.NewSource(20261219))
	alphabet := []byte("KIT_VERSION =\"\t\r\n#0123456789.abcx' ")
	buf := make([]byte, 0, 96)
	for i := 0; i < 2000; i++ {
		buf = buf[:0]
		n := rng.Intn(80)
		for j := 0; j < n; j++ {
			buf = append(buf, alphabet[rng.Intn(len(alphabet))])
		}
		if got, want := uiParseKitVersion(buf), embeddedKitVersion(buf); got != want {
			t.Fatalf("fuzz #%d %q: got=%q want=%q", i, string(buf), got, want)
		}
	}

	// Verify uiWriteVerdictSummary is byte-for-byte identical to verdict.summary() across all 32 states.
	for mask := 0; mask < 32; mask++ {
		v := verdict{
			standard:    mask&1 != 0,
			separate:    mask&2 != 0,
			blocked:     mask&4 != 0,
			control:     mask&8 != 0,
			upperDenied: mask&16 != 0,
		}
		var sb strings.Builder
		uiWriteVerdictSummary(&sb, v)
		if sb.String() != v.summary() {
			t.Fatalf("verdict mask %d mismatch:\ngot:  %q\nwant: %q", mask, sb.String(), v.summary())
		}
	}

	// Report HTML escaping parity with html.EscapeString.
	now := time.Now()
	q := inspection{
		local:   HealthResult{Local: "PRIVATE", Share: "检查 <a&b> \"c\" 'd'\n"},
		live:    HealthResult{Local: "PRIVATE", Share: "LIVE <tag>\n"},
		kit:     "KIT & 'quote'\n",
		localAt: now,
		liveAt:  now,
		kitAt:   now,
	}
	q.network = observedNetwork{local: q.local, interfaces: [32]byte{1}}
	v := verdict{true, true, true, true, false}
	gotHTML := uiRenderReportHTML(q, v, now)
	wantHTML := uiReportHTMLHead + html.EscapeString(uiRenderReportShare(q, v, now)) + uiReportHTMLTail
	if gotHTML != wantHTML {
		t.Fatalf("HTML render parity mismatch:\ngot:  %s\nwant: %s", gotHTML, wantHTML)
	}
}
