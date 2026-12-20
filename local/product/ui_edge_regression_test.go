package main

import (
	"errors"
	"strings"
	"testing"
)

// Static templates must fit the smallest terminal in each range, including
// the intermediate widths reached while resizing a window.
func TestUIFirstScreenAtEveryColumnWidth(t *testing.T) {
	for width := 32; width <= 120; width++ {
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
	for _, sep := range []string{"", "\x1b[31m", "\u200b", "\x00"} {
		path := strings.Replace(home, "Example", "Example"+sep, 1)
		err := errors.New("读取 " + path + " 失败")
		got := uiFormatLaunchOutcome(uiClassifyDesktopErr(err), home)
		if !strings.Contains(got, "读取 "+uiRedactedTag+" 失败") ||
			strings.Contains(got, home) || strings.ContainsAny(got, "\x1b\u200b\x00") {
			t.Errorf("separator %q: unexpected launch message %q", sep, got)
		}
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
