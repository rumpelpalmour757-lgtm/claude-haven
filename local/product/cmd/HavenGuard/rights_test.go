package main

import (
	"strings"
	"testing"

	"havenlocal/internal/lockplan"
)

func TestDirectRightsNoExplicitPolicyOrRoutineRights(t *testing.T) {
	if err := directRightsResult(noPolicyAccount, nil); err != nil {
		t.Fatal(err)
	}
	if err := directRightsResult(0, []string{"SeInteractiveLogonRight", "SeDenyNetworkLogonRight", "SeChangeNotifyPrivilege"}); err != nil {
		t.Fatal(err)
	}
}

func TestDirectRightsErrorsAndUnknownRightsStopEnrollment(t *testing.T) {
	for _, tc := range []struct {
		status uint32
		values []string
		want   error
	}{
		{0xc0000022, nil, errRights},
		{0x8000001a, nil, errRights},
		{noPolicyAccount, []string{"SeDebugPrivilege"}, errRights},
		{0, nil, errRights},
		{0, make([]string, 129), errRights},
		{0, []string{"SeInteractiveLogonRight\x00hidden"}, errRights},
		{0, []string{strings.Repeat("A", 129)}, errRights},
		{0, []string{"SeUnknownPrivilege"}, errOtherRight},
		{0, []string{"SeServiceLogonRight"}, errOtherRight},
	} {
		if err := directRightsResult(tc.status, tc.values); err != tc.want {
			t.Fatalf("got %v, want %v", err, tc.want)
		}
	}
}

func TestPowerfulDirectRightsNeverPass(t *testing.T) {
	for _, right := range []string{"SeDebugPrivilege", "SeBackupPrivilege", "SeRestorePrivilege", "SeLoadDriverPrivilege", "SeImpersonatePrivilege", "SeTcbPrivilege", "SeTakeOwnershipPrivilege", "SeSecurityPrivilege", "SeCreateTokenPrivilege", "SeAssignPrimaryTokenPrivilege", "SEMANAGEVOLUMEPRIVILEGE"} {
		if err := directRightsResult(0, []string{"SeInteractiveLogonRight", right}); err != errPowerfulRight {
			t.Fatalf("accepted %s", right)
		}
	}
}

func TestRightsFailureOnlyStopsEnrollment(t *testing.T) {
	for _, deny := range []error{errRights, errPowerfulRight, errOtherRight} {
		f := fixture(t, "RESTORE", testSID, "RESTORE")
		f.ctrl.Current = func() (lockplan.Pair, error) { return lockplan.Pair{}, deny }
		f.action("1")
		if f.writes != 0 || f.prompts != 0 || !strings.Contains(f.log.String(), deny.Error()) {
			t.Fatal("enrollment did not stop before confirmation", f.log.String())
		}
		f.active, f.receipt = true, testSID
		f.action("3")
		if f.active || f.receipt != "" {
			t.Fatal("rights lookup blocked normal recovery")
		}
		f.active = true
		f.action("4")
		if f.active {
			t.Fatal("rights lookup blocked emergency recovery")
		}
	}
}

func TestCommonGroupRiskScreenDoesNotApplyPersonalAllowlist(t *testing.T) {
	called := map[string]bool{}
	err := checkAssignments(testSID, func(sid string) error {
		if called[sid] {
			t.Fatal("duplicate query")
		}
		called[sid] = true
		if sid == testSID {
			return directRightsResult(noPolicyAccount, nil)
		}
		return directRightsResult(0, []string{"SeNetworkLogonRight", "SeInteractiveLogonRight", "SeShutdownPrivilege"})
	})
	if err != nil || len(called) != 6 {
		t.Fatal(err, called)
	}
	for _, id := range []string{testSID, "S-1-5-32-545", "S-1-1-0", "S-1-5-11", "S-1-5-4", "S-1-5-113"} {
		if !called[id] {
			t.Fatal("not checked", id)
		}
	}
	err = checkAssignments(testSID, func(string) error { return errOtherRight })
	if err != errOtherRight {
		t.Fatal("direct account check weakened")
	}
}

func TestGroupPowerAndUnknownQueryDoNotBlockRecovery(t *testing.T) {
	for _, tt := range []struct{ bad, want error }{
		{directRightsResult(0, []string{"SeNetworkLogonRight", "SeDebugPrivilege"}), errGroupPower},
		{directRightsResult(0xc0000022, nil), errGroupQuery},
	} {
		f := fixture(t, "RESTORE", testSID, "RESTORE")
		f.ctrl.Current = func() (lockplan.Pair, error) {
			err := checkAssignments(testSID, func(sid string) error {
				if sid == "S-1-1-0" {
					return tt.bad
				}
				return nil
			})
			return lockplan.Pair{}, err
		}
		f.action("1")
		if f.writes != 0 || !strings.Contains(f.log.String(), tt.want.Error()) {
			t.Fatal(f.log.String())
		}
		f.receipt, f.active = testSID, true
		f.action("3")
		if f.active || f.receipt != "" {
			t.Fatal("enrollment screening blocked ordinary recovery")
		}
		f.active = true
		f.action("4")
		if f.active {
			t.Fatal("enrollment screening blocked emergency recovery")
		}
	}
}
