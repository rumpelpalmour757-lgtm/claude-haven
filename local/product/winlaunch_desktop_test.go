package main

import (
	"strings"
	"testing"
)

func TestDecideDesktopLaunch(t *testing.T) {
	const sid = "S-1-5-21-1-2-3-1000"
	const root = "/pkg/Claude_1.0_x64__pzs8sxrjxfjjc"
	base := desktopProcess{PID: 10, SID: sid, Session: 1, Created: 100, Image: root + "/app/Claude.exe"}
	for _, tc := range []struct {
		name   string
		before []desktopProcess
		after  []desktopProcess
		state  desktopLaunchState
	}{
		{name: "no process", after: nil, state: desktopLaunchUnverified},
		{name: "reused instance", before: []desktopProcess{base}, after: []desktopProcess{base}, state: desktopLaunchUnverified},
		{name: "new process", before: []desktopProcess{base}, after: []desktopProcess{base, {PID: 11, SID: sid, Session: 1, Created: 200, Image: root + "/app/Claude.exe"}}, state: desktopLaunchConfirmed},
		{name: "pid reused new creation", before: []desktopProcess{base}, after: []desktopProcess{{PID: 10, SID: sid, Session: 1, Created: 200, Image: root + "/app/Claude.exe"}}, state: desktopLaunchConfirmed},
		{name: "wrong sid", before: nil, after: []desktopProcess{{PID: 12, SID: "S-1-5-21-1-2-3-1001", Session: 1, Created: 200, Image: root + "/app/Claude.exe"}}, state: desktopLaunchRejected},
		{name: "wrong session", before: nil, after: []desktopProcess{{PID: 13, SID: sid, Session: 2, Created: 200, Image: root + "/app/Claude.exe"}}, state: desktopLaunchRejected},
		{name: "too old", before: nil, after: []desktopProcess{{PID: 14, SID: sid, Session: 1, Created: 50, Image: root + "/app/Claude.exe"}}, state: desktopLaunchUnverified},
		{name: "outside package", before: nil, after: []desktopProcess{{PID: 15, SID: sid, Session: 1, Created: 200, Image: "/tmp/Claude.exe"}}, state: desktopLaunchRejected},
		{name: "two fresh", before: nil, after: []desktopProcess{
			{PID: 16, SID: sid, Session: 1, Created: 200, Image: root + "/app/Claude.exe"},
			{PID: 17, SID: sid, Session: 1, Created: 201, Image: root + "/app/Claude.exe"},
		}, state: desktopLaunchUnverified},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := decideDesktopLaunch(tc.before, tc.after, sid, 1, root, 150)
			if got.State != tc.state {
				t.Fatalf("state=%v want=%v pid=%d reason=%q", got.State, tc.state, got.PID, got.Reason)
			}
			if got.Reason == "" {
				t.Fatal("decision without reason")
			}
		})
	}
}

func TestPathInside(t *testing.T) {
	for _, tc := range []struct {
		root, path string
		want       bool
	}{
		{"/pkg", "/pkg/app/Claude.exe", true},
		{"/pkg", "/pkg-evil/Claude.exe", false},
		{"/pkg", "/pkg/../outside", false},
		{"/pkg", "/pkg", false},
		{"", "/pkg/app", false},
	} {
		if got := pathInside(tc.root, tc.path); got != tc.want {
			t.Fatalf("pathInside(%q,%q)=%v", tc.root, tc.path, got)
		}
	}
}

func TestUIDesktopObservationOutcome(t *testing.T) {
	for _, tc := range []struct {
		state desktopLaunchState
		want  uiLaunchState
		text  string
	}{
		{desktopLaunchConfirmed, uiLaunchVerified, "新进程 42"},
		{desktopLaunchRejected, uiLaunchUnverified, "核验不通过"},
		{desktopLaunchUnverified, uiLaunchUnverified, "任务管理器"},
	} {
		got := desktopOutcome(desktopLaunchDecision{State: tc.state, PID: 42, Reason: "fixture-secret"})
		message := uiFormatLaunchOutcome(got, "fixture-secret")
		if got.State != tc.want || !strings.Contains(message, tc.text) || strings.Contains(message, "fixture-secret") || strings.Contains(message, "系统仅确认") {
			t.Fatalf("state %d produced %d, %q", tc.state, got.State, message)
		}
		if strings.Contains(message, "启动已核实") != (tc.state == desktopLaunchConfirmed) {
			t.Fatalf("incorrect verification status: %s", message)
		}
	}
}
