package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"havenlocal/internal/lockplan"
)

const (
	adminSID = "S-1-5-21-1-2-3-1001"
	testSID  = "S-1-5-21-1-2-3-1002"
	otherSID = "S-1-5-21-1-2-3-1003"
)

func TestDesktopIdentityMustMatch(t *testing.T) {
	if !activeDesktop(3, 3) || activeDesktop(1, 2) || activeDesktop(0, 0) || activeDesktop(^uint32(0), ^uint32(0)) {
		t.Fatal("non-console, switching and service sessions must stop enrollment")
	}
	if !sameConsoleIdentity("PC", "pc", "主账户", "主账户", adminSID, adminSID) {
		t.Fatal("same local identity rejected")
	}
	for _, test := range [][6]string{
		{"PC", "DOMAIN", "a", "a", adminSID, adminSID},
		{"PC", "PC", "a", "b", adminSID, adminSID},
		{"PC", "PC", "a", "a", adminSID, testSID},
		{"PC", "PC", "", "", adminSID, adminSID},
		{"", "", "a", "a", adminSID, adminSID},
		{"PC", "PC", "a", "a", "", ""},
	} {
		if sameConsoleIdentity(test[0], test[1], test[2], test[3], test[4], test[5]) {
			t.Fatalf("accepted %+v", test)
		}
	}
}

func TestLocalizedOrdinaryGroupOnly(t *testing.T) {
	for _, localized := range []string{"Users", "用户", "Benutzer", "Utilisateurs"} {
		if !onlyUsers(1, localized, localized) || onlyUsers(0, localized, localized) || onlyUsers(2, localized, localized) {
			t.Fatal("unexpected membership decision")
		}
		for _, group := range []string{"", "Administrators", "Hyper-V Administrators", "Backup Operators", "Network Configuration Operators", "custom"} {
			if onlyUsers(1, group, localized) {
				t.Fatal("accepted extra membership", group)
			}
		}
	}
}

type model struct {
	manager
	log                       bytes.Buffer
	receipt                   string
	active, held              bool
	writes, previews, prompts int
}

func fixture(t *testing.T, answers ...string) *model {
	t.Helper()
	f := &model{}
	mustHold := func() {
		t.Helper()
		if !f.held {
			t.Fatal("write outside exclusive operation")
		}
		f.writes++
	}
	f.manager = manager{
		lock: func(bool) (func(), error) {
			if f.held {
				t.Fatal("nested lock")
			}
			f.held = true
			return func() { f.held = false }, nil
		},
		ctrl: lockplan.Control{
			Read:   func() (string, error) { return f.receipt, nil },
			Record: func(s string) error { mustHold(); f.receipt = s; return nil },
			Forget: func(s string) error {
				mustHold()
				if f.receipt != s {
					t.Fatal("wrong receipt")
				}
				f.receipt = ""
				return nil
			},
			Current: func() (lockplan.Pair, error) {
				f.previews++
				return lockplan.Pair{Admin: adminSID, Work: testSID, Label: "工作"}, nil
			},
			Loopback: func() uint8 { return 15 },
			Status: func(s string) (bool, error) {
				if s != testSID {
					t.Fatal("wrong status target")
				}
				return f.active, nil
			},
			Set: func(s string, on bool) error {
				mustHold()
				if s != testSID {
					t.Fatal("wrong target")
				}
				f.active = on
				return nil
			},
		},
		ask: func(string) string {
			if f.held || len(answers) == 0 {
				t.Fatal("prompt under lock or unexpected question")
			}
			f.prompts++
			s := answers[0]
			answers = answers[1:]
			return s
		},
		out: &f.log,
		hints: func() ([]string, error) {
			if !f.active {
				return nil, nil
			}
			return []string{testSID}, nil
		},
		owned:    func(string) (bool, error) { return f.active, nil },
		access:   func(string) ([]string, error) { return nil, nil },
		readWork: func() (string, string, error) { return testSID, "工作", nil },
	}
	t.Cleanup(func() {
		if f.held {
			t.Error("management lock leaked")
		}
	})
	return f
}

func TestEnrollmentAndRecoveryDoNotHoldLockForConfirmation(t *testing.T) {
	f := fixture(t, "LOCK "+lockplan.Code(testSID), "RESTORE")
	f.action("1")
	if !f.active || f.receipt != testSID || f.previews != 4 || !strings.Contains(f.log.String(), "实际联网均未验收") {
		t.Fatal(f.log.String())
	}
	f.ctrl.Current = nil
	f.action("3")
	if f.active || f.receipt != "" || f.writes != 4 {
		t.Fatal("ordinary removal must not depend on enrollment eligibility")
	}
}

func TestSessionSwitchBeforeOrDuringInstallation(t *testing.T) {
	for _, fail := range []int{1, 2, 3, 4} {
		f := fixture(t, "LOCK "+lockplan.Code(testSID))
		current := f.ctrl.Current
		f.ctrl.Current = func() (lockplan.Pair, error) {
			p, e := current()
			if f.previews == fail {
				return lockplan.Pair{}, errSession
			}
			return p, e
		}
		f.action("1")
		if f.active || f.receipt != "" || fail < 3 && f.writes != 0 || fail == 3 && f.writes != 2 || fail == 4 && f.writes != 4 {
			t.Fatal("console switch not handled", fail, f.log.String())
		}
	}
}

func TestEmergencyRecoveryNeverTouchesAnotherReceipt(t *testing.T) {
	for _, initial := range []string{"", testSID, otherSID} {
		f := fixture(t, testSID, "RESTORE")
		f.active, f.receipt = true, initial
		f.ctrl.Current = nil
		f.hints = func() ([]string, error) { return nil, errors.New("no enumeration") }
		f.action("4")
		want := initial
		if want == testSID {
			want = ""
		}
		if f.active || f.receipt != want || !strings.Contains(f.log.String(), "不能排除") {
			t.Fatal("recovery should work by independently confirmed SID", f.log.String())
		}
	}
}

func TestOwnershipConflictOnConfirmationPreservesEverything(t *testing.T) {
	f := fixture(t, testSID, "RESTORE")
	f.active, f.receipt = true, testSID
	f.owned = func(string) (bool, error) {
		if f.held {
			return false, errors.New("conflict")
		}
		return true, nil
	}
	f.action("4")
	if f.writes != 0 || !f.active || f.receipt != testSID || !strings.Contains(f.log.String(), "候选 SID") {
		t.Fatal("unverified removal", f.log.String())
	}
}

func TestFailedReadbackNeverForgetsReceipt(t *testing.T) {
	f := fixture(t, testSID, "RESTORE")
	f.active, f.receipt = true, testSID
	f.ctrl.Status = func(string) (bool, error) { return false, errors.New("readback failed") }
	f.action("4")
	if f.writes != 1 || f.receipt != testSID {
		t.Fatal("must retain recovery reference")
	}
}

func TestCannotChangeAnyPolicyWhenBusy(t *testing.T) {
	for _, action := range []string{"1", "2", "3", "4", "5"} {
		answers := map[string][]string{"1": {"LOCK " + lockplan.Code(testSID)}, "3": {"RESTORE"}, "4": {testSID, "RESTORE"}}
		f := fixture(t, answers[action]...)
		if action != "1" {
			f.active, f.receipt = true, testSID
		}
		f.lock = func(bool) (func(), error) { return nil, errors.New("busy") }
		f.action(action)
		if f.writes != 0 || !strings.Contains(f.log.String(), "busy") {
			t.Fatal("busy lock not enforced", action)
		}
	}
}

func TestInspectReadOnlyAndRequiresSeparateVerification(t *testing.T) {
	f := fixture(t)
	f.active = true
	f.ctrl.Current = nil
	f.access = func(string) ([]string, error) { return nil, errors.New("access not verified") }
	f.action("2")
	if f.writes != 0 || !strings.Contains(f.log.String(), "access not verified") || !strings.Contains(f.log.String(), "仍需单独验证") {
		t.Fatal(f.log.String())
	}
}

func TestEmergencyHintsCannotAuthorizeAction(t *testing.T) {
	for _, answers := range [][]string{{""}, {testSID, "CANCEL"}} {
		f := fixture(t, answers...)
		f.active = true
		f.hints = func() ([]string, error) { return []string{"foreign text", testSID}, nil }
		f.action("4")
		if f.writes != 0 || strings.Contains(f.log.String(), "foreign text") {
			t.Fatal("hint treated as authorization")
		}
	}
}

func TestCurrentAdminMembershipRequiredForEnrollment(t *testing.T) {
	for _, alias := range []string{"Administrators", "管理员", "Administratoren"} {
		if !currentlyAdmin([]string{"Users", alias}, alias) {
			t.Fatal("complete local administrator membership denied")
		}
		for _, groups := range [][]string{nil, {"Users"}, {alias + " backup"}, {"", alias}, {alias, ""}} {
			if currentlyAdmin(groups, alias) {
				t.Fatal("unknown or stale membership accepted")
			}
		}
	}
	if currentlyAdmin([]string{""}, "") {
		t.Fatal("empty group accepted")
	}
}
