package main

import (
	"errors"
	"testing"
)

const (
	winLaunchSID = "S-1-5-21-1-2-3-1000"
	winEntSID    = "S-1-12-1-1-2-3-1000"
)

func TestLaunchGuardDecisionFailClosed(t *testing.T) {
	cases := []struct {
		name       string
		st         launchGuardState
		want       bool
		statusCall bool
	}{
		{name: "record unreadable", st: launchGuardState{sessionSID: winLaunchSID, local: true, recordErr: errors.New("x"), status: func(string) (bool, error) { t.Fatal("status called"); return false, nil }}, want: false},
		{name: "entra sid rejected", st: launchGuardState{sessionSID: winEntSID, local: true, status: func(string) (bool, error) { t.Fatal("status called"); return false, nil }}, want: false},
		{name: "domain sid rejected", st: launchGuardState{sessionSID: winLaunchSID, local: false, status: func(string) (bool, error) { t.Fatal("status called"); return false, nil }}, want: false},
		{name: "recorded current", st: launchGuardState{sessionSID: winLaunchSID, local: true, recorded: winLaunchSID, status: func(string) (bool, error) { t.Fatal("status called"); return false, nil }}, want: false},
		{name: "nil status", st: launchGuardState{sessionSID: winLaunchSID, local: true}, want: false},
		{name: "status error", st: launchGuardState{sessionSID: winLaunchSID, local: true, status: func(string) (bool, error) { return false, errors.New("permission") }}, want: false, statusCall: true},
		{name: "status active", st: launchGuardState{sessionSID: winLaunchSID, local: true, status: func(string) (bool, error) { return true, nil }}, want: false, statusCall: true},
		{name: "clean", st: launchGuardState{sessionSID: winLaunchSID, local: true, status: func(string) (bool, error) { return false, nil }}, want: true, statusCall: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			st := tc.st
			if st.status != nil {
				inner := st.status
				st.status = func(sid string) (bool, error) {
					calls++
					if sid != st.sessionSID {
						t.Fatalf("status sid = %q want %q", sid, st.sessionSID)
					}
					return inner(sid)
				}
			}
			got, msg := launchGuardDecision(st)
			if got != tc.want {
				t.Fatalf("allow=%v want=%v msg=%q", got, tc.want, msg)
			}
			if !tc.want && msg == "" {
				t.Fatal("failure without reason")
			}
			if tc.want && msg != "" {
				t.Fatalf("success with reason %q", msg)
			}
			if (calls > 0) != tc.statusCall {
				t.Fatalf("status calls=%d", calls)
			}
		})
	}
}
