package main

import (
	"errors"
	"strings"
	"testing"
)

// Static templates must fit the smallest terminal in each range, including
// the intermediate widths reached while resizing a window.
func TestUIFirstScreenAtEveryColumnWidth(t *testing.T) {
	for width := 28; width <= 120; width++ {
		var out strings.Builder
		newUIApp(strings.NewReader("0\r\n"), &out, uiHooks{
			width: func() int { return width },
		}).run()
		// A pipe does not echo the newline between the prompt and the reply.
		screen, _, ok := strings.Cut(out.String(), uiPromptForWidth(width))
		if !ok {
			t.Errorf("width %d: missing menu prompt", width)
			continue
		}
		compact := strings.Join(strings.Fields(screen), "")
		for _, text := range []string{"HAVEN", "不能证明全部离线", "双账户联网验收", "只读查看账户角色", "退出"} {
			if !strings.Contains(compact, text) {
				t.Errorf("width %d: missing %q", width, text)
			}
		}
		for _, line := range strings.Split(screen, "\n") {
			if cols := uiDisplayWidth(line); cols > width {
				t.Errorf("width %d: line spans %d columns: %q", width, cols, line)
			}
		}
	}
}

func TestUILaunchErrorRedactsSplitHome(t *testing.T) {
	const home = `C:\Users\ExampleUser`
	for _, sep := range []string{"", "\x1b[31m", "\u200b", "\x00", "\u202e", "\x1b]0;title\x07", "\xff"} {
		path := strings.Replace(home, "Example", "Example"+sep, 1)
		err := errors.New("读取 " + path + " 失败")
		got := uiFormatLaunchOutcome(uiClassifyDesktopErr(err), home)
		if !strings.Contains(got, "读取 "+uiRedactedTag+" 失败") ||
			strings.Contains(got, home) || strings.ContainsAny(got, "\x1b\u200b\x00") {
			t.Errorf("separator %q: unexpected launch message %q", sep, got)
		}
	}
}

func TestUISanitizeNormalizesBothMessageAndSecrets(t *testing.T) {
	const home = "Z:/Profiles/测试\u200b员"
	const marker = "M-3209"
	const msg = "读取 Z:/Profiles/测试员 和 Z:/Profiles/测试\x1b[4m员，标记 M-\x003209。"
	want := "读取 " + uiRedactedTag + " 和 " + uiRedactedTag + "，标记 " + uiRedactedTag + "。"
	if got := uiSanitizeText(msg, home, marker, "\x1b[0m"); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestUISanitizeEscapeBeforeSecret(t *testing.T) {
	const home = "Z:/Profiles/staff"
	// A two-byte escape consumes the drive letter if stripped before redaction.
	if got := uiSanitizeText("读取 \x1b"+home, home); strings.Contains(got, "Profiles") {
		t.Fatalf("partially exposed path: %q", got)
	}
}

func TestUITruncatedKitVersion(t *testing.T) {
	const assignment = `KIT_VERSION = "9.10.11"`
	// A single opening quote must never double as a closing quote.
	for _, eol := range []string{"", "\n", "\r\n"} {
		for n := 0; n <= len(assignment); n++ {
			line := assignment[:n] + eol
			want := kitUnknownVersion
			if n == len(assignment) {
				want = "9.10.11"
			}
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Errorf("input %q: panic %v", line, r)
					}
				}()
				if got := uiParseKitVersion([]byte(line)); got != want {
					t.Errorf("input %q: got %q, want %q", line, got, want)
				}
			}()
		}
	}
}

func TestUIMenuAtLongestKitVersion(t *testing.T) {
	for _, tc := range []struct {
		width int
		menu  func(string) string
	}{
		{28, buildUIMenuUltraNarrow},
		{38, buildUIMenuNarrow},
		{54, buildUIMenuMedium},
		{80, buildUIMenuStandard},
		{96, buildUIMenuWide},
	} {
		for _, kv := range []string{"999.999.999", kitUnknownVersion} {
			menu := tc.menu(kv)
			if !strings.Contains(menu, kv) {
				t.Errorf("width %d: missing %q", tc.width, kv)
			}
			for _, line := range strings.Split(menu, "\n") {
				if n := uiDisplayWidth(line); n > tc.width {
					t.Errorf("width %d: %d columns in %q", tc.width, n, line)
				}
			}
		}
	}
}

func TestUISanitizeWindowsHomeVariants(t *testing.T) {
	const home = "Z:\\Profiles\\测试人员 (1)"
	for _, path := range []string{
		"z:/profiles/测试人员 (1)",
		"Z:\\PROFILES\\测试\u200b人员 (1)",
		"Z:\\\\Profiles\\\\测试人员 (1)",
	} {
		got := uiSanitizeError(errors.New("启动失败 "+path+"，请重试"), home)
		if got != "启动失败 "+uiRedactedTag+"，请重试" {
			t.Errorf("unmasked profile for %q", path)
		}
	}
}
