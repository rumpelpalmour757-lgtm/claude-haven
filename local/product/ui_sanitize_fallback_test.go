package main

import (
	"errors"
	"strings"
	"testing"
)

func TestUISanitizeFallbackInLaunchErrors(t *testing.T) {
	cases := []struct{ input, keep string }{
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
