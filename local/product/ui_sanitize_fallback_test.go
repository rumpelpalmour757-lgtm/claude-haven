package main

import (
	"errors"
	"strings"
	"testing"
)

func TestUISanitizeFallbackInLaunchErrors(t *testing.T) {
	cases := []struct{ input, keep string }{
		{`"C:\Users\O’Test\MaskMe\note.txt" failed`, "failed"},
		{`'C:\Users\Example\MaskMe\note.txt' failed`, "failed"},
		{`"C:\Users\O'Test\MaskMe\note.txt" access denied`, "access denied"},
		{`“C:\Users\O'Test\MaskMe\report draft.txt”，读取失败`, "读取失败"},
		{`{"path":"C:\\Users\\O'Test\\MaskMe\\file.txt","code":42}`, `"code":42`},
		{`path=\\\\HOST01\\Users\\MaskMe\\note.txt failed`, "failed"},
		{`path=\\\\?\\UNC\\HOST01\\Users\\MaskMe\\note.txt failed`, "failed"},
		{`path=\\?\UNC\HOST01\Users\MaskMe\note.txt failed`, "failed"},
		{`C:\Users\MaskMe 失败`, "失败"},
		{`/home/MaskMe/workspace permission denied`, "permission denied"},
		{`/home/fixture/report MaskMe.txt access denied`, "access denied"},
		{`C:\Users\fixture\my report MaskMe.doc 权限不足`, "权限不足"},
		{`/home/fixture/report MaskMe，读取失败`, "读取失败"},
		{`「token」：「draft MaskMe」，读取失败`, "读取失败"},
		{`「token」：MaskMe，读取失败`, "读取失败"},
		{`『password』：『MaskMe』，读取失败`, "读取失败"},
		{`＂token＂：＂draft MaskMe＂，读取失败`, "读取失败"},
		{`{"token":"draft \"quote\" MaskMe","code":42}`, `"code":42`},
		{`token="draft MaskMe`, ""},
		{`"token":"MaskMe`, ""},
		{`token='draft MaskMe`, ""},
		{`token=“draft MaskMe`, ""},
		{`token=「draft MaskMe`, ""},
		{`"\\server\share\report MaskMe"，读取失败`, "读取失败"},
		{`"/home/test/report MaskMe"，读取失败`, "读取失败"},
		{`"C:\Users\test\report.doc MaskMe" access denied`, "access denied"},
		{`C:\Users\test\report MaskMe，读取失败`, "读取失败"},
		{`C:\Users\First MaskMe\file.txt access denied`, "access denied"},
		{`C:\\Users\\First MaskMe\\file.txt，请重试`, "请重试"},
		{`{"path":"C:\\Users\\MaskMe\\doc.txt","code":42}`, `"code":42`},
		{`file:///C:/Users/MaskMe/.claude 失败`, "失败"},
		{`file:///D:/Users/First MaskMe/doc.txt failed`, "failed"},
		{`file:///D:/Users/First%20MaskMe/doc.txt failed`, "failed"},
		{`"file:///D:/Users/test/report MaskMe" and "/home/test/draft MaskMe"`, " and "},
		{`"C:\Users\Example\report draft，MaskMe.txt" access denied`, "access denied"},
		{`「/home/example/report draft，MaskMe.txt」，请重试`, "请重试"},
		{`"C:\Users\Example\report draft，MaskMe" access denied`, "access denied"},
	}
	for _, tc := range cases {
		msg := "错误：" + tc.input
		redacted := uiSanitizeText(msg)
		launch := uiFormatLaunchOutcome(uiLaunchOutcome{State: uiLaunchUnverified, Err: errors.New(msg)})
		if strings.Contains(launch, "MaskMe") || !strings.Contains(launch, redacted) ||
			!strings.HasPrefix(redacted, "错误：") || !strings.Contains(redacted, uiRedactedTag) ||
			!strings.Contains(redacted, tc.keep) || uiSanitizeText(redacted) != redacted {
			t.Errorf("bad fallback for %q: %q (launch %q)", msg, redacted, launch)
		}
	}
	for _, msg := range []string{"错误：任务名称「MaskMe」，保留说明", "诊断编号=MaskMe", "status=502 retry pending"} {
		if got := uiSanitizeText(msg); got != msg {
			t.Errorf("changed public text %q to %q", msg, got)
		}
	}
}

func TestUISanitizeQuotedPathBeforeHomePrefix(t *testing.T) {
	const home = `C:\Users\O'Test`
	msg := `open "` + home + `\folder\MaskMe.txt" failed`
	if got := uiSanitizeText(msg, home); got != `open "`+uiRedactedTag+`" failed` {
		t.Errorf("partially masked quoted path: %q", got)
	}
}

func TestUISanitizeBarePathMessages(t *testing.T) {
	const mask = uiRedactedTag
	for _, tc := range []struct{ input, want string }{
		{`open C:\Users\Alice Smith\Downloads\Secret Project Alpha failed`, "open " + mask + " failed"},
		{`open /Users/Alice Smith/My Secret Workspace failed`, "open " + mask + " failed"},
		{`profile dir C:\Users\Alice Smith`, "profile dir " + mask},
		{`profile dir C:\Users\Alice Smith permission denied`, "profile dir " + mask + " permission denied"},
		{`open /home/test/workspace permission denied`, "open " + mask + " permission denied"},
		{`read /home/test/workspace retry failed`, "read " + mask + " retry failed"},
		{`open /home/test/workspace status=retry failed`, "open " + mask + " status=retry failed"},
		{`profile dir /home/Example 失败`, "profile dir " + mask + " 失败"},
		{`profile dir /home/Example retry requested`, "profile dir " + mask + " retry requested"},
		{`profile dir /home/Example not found`, "profile dir " + mask + " not found"},
		{`profile dir unavailable retry requested`, "profile dir unavailable retry requested"},
		{`open project file failed`, "open project file failed"},
	} {
		if got := uiSanitizeText(tc.input); got != tc.want || uiSanitizeText(got) != got {
			t.Errorf("diagnostic %q: got %q, want %q", tc.input, got, tc.want)
		}
	}
}
