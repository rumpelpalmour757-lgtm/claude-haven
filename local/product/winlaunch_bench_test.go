package main

import "testing"

func BenchmarkDecideDesktopLaunch(b *testing.B) {
	const sid = "S-1-5-21-1-2-3-1000"
	const root = "/pkg/Claude_1.0_x64__pzs8sxrjxfjjc"
	before := []desktopProcess{{PID: 10, SID: sid, Session: 1, Created: 100, Image: root + "/app/Claude.exe"}}
	after := []desktopProcess{{PID: 11, SID: sid, Session: 1, Created: 200, Image: root + "/app/Claude.exe"}}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if got := decideDesktopLaunch(before, after, sid, 1, root, 150); got.State != desktopLaunchConfirmed {
			b.Fatal(got.Reason)
		}
	}
}

func BenchmarkLaunchGuardDecision(b *testing.B) {
	st := launchGuardState{sessionSID: winLaunchSID, local: true, status: func(string) (bool, error) { return false, nil }}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if ok, _ := launchGuardDecision(st); !ok {
			b.Fatal("clean state rejected")
		}
	}
}
