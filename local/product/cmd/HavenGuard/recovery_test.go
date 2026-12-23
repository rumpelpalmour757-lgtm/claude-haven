package main

import (
	"errors"
	"strings"
	"testing"

	"havenlocal/internal/lockplan"
)

func TestDisappearingLockRetriesOnlyOnce(t *testing.T) {
	for _, tt := range []struct {
		first, second, final error
		attempts             int
	}{
		{errLockGone, nil, nil, 2},
		{errLockGone, errLockGone, errLockBusy, 2},
		{errLockGone, errLockUnsafe, errLockUnsafe, 2},
		{errLockUnsafe, nil, errLockUnsafe, 1},
		{errLockBusy, nil, errLockBusy, 1},
	} {
		count := 0
		released := false
		close, _, err := acquireLock(func() (func(), bool, error) {
			count++
			if count > 2 {
				t.Fatal("unbounded retry")
			}
			issue := tt.first
			if count > 1 {
				issue = tt.second
			}
			if issue == nil {
				return func() { released = true }, true, nil
			}
			return nil, false, lockProblem(issue, "local test directory", "failed")
		})
		if count != tt.attempts || !errors.Is(err, tt.final) {
			t.Fatalf("attempts %d err %v", count, err)
		}
		if err == nil {
			if close == nil || released {
				t.Fatal("missing exclusive handle")
			}
			close()
			if !released {
				t.Fatal("handle not released")
			}
		} else if close != nil || released || !strings.Contains(err.Error(), "local test directory") {
			t.Fatal("error with missing diagnostic or live handle")
		}
	}
	if _, _, e := acquireLock(func() (func(), bool, error) { return nil, false, nil }); !errors.Is(e, errLockUnsafe) {
		t.Fatal("empty handle must not grant lock")
	}
}

func TestUnsafeLockProtectsBothRecoveryPaths(t *testing.T) {
	for _, action := range []string{"3", "4"} {
		answers := []string{"RESTORE"}
		if action == "4" {
			answers = []string{testSID, "RESTORE"}
		}
		f := fixture(t, answers...)
		f.active, f.receipt = true, testSID
		f.lock = func(enroll bool) (func(), error) {
			if enroll {
				t.Fatal("recovery incorrectly marked as enrollment")
			}
			return nil, lockProblem(errLockUnsafe, "Private test root", "同名文件非空")
		}
		f.action(action)
		if !f.active || f.receipt != testSID || f.writes != 0 {
			t.Fatal("unsafe recovery changed state")
		}
		for _, hint := range []string{"Private test root", "同名文件非空", "不要删除", "暂停试用"} {
			if !strings.Contains(f.log.String(), hint) {
				t.Fatal("missing lock instructions", hint)
			}
		}
	}
	if strings.Contains(lockProblem(errLockUnsafe, "misleading\x1b[1mpath", "bad").Error(), "misleading") {
		t.Fatal("unsafe terminal path")
	}
}

func TestEnrollmentRejectsLostReceiptAndIncompleteInventory(t *testing.T) {
	for _, scan := range []struct {
		hints []string
		err   error
	}{
		{[]string{testSID}, nil}, {[]string{otherSID}, nil}, {nil, errors.New("conflict")},
	} {
		f := fixture(t, "LOCK "+lockplan.Code(testSID))
		f.hints = func() ([]string, error) {
			if !f.held {
				t.Fatal("preflight not protected")
			}
			return scan.hints, scan.err
		}
		f.action("1")
		if f.writes != 0 || f.active || !strings.Contains(f.log.String(), "未新增限制") {
			t.Fatal(f.log.String())
		}
	}
}

func TestReceiptOnlyCleanupCannotRemovePolicy(t *testing.T) {
	f := fixture(t, "RESTORE")
	f.receipt = testSID
	f.ctrl.Set = func(string, bool) error { t.Fatal("receipt-only cleanup must not issue policy operation"); return nil }
	f.action("3")
	if f.receipt != "" || f.writes != 1 || !strings.Contains(f.log.String(), "只清理") {
		t.Fatal(f.log.String())
	}
}

func TestOrdinaryRecoveryStopsOnChangeDuringConfirmation(t *testing.T) {
	for _, mode := range []string{"changed receipt", "appeared", "disappeared", "conflict"} {
		f := fixture(t, "RESTORE")
		f.receipt = testSID
		f.active = mode != "appeared"
		previous := f.ctrl.Status
		conflict := false
		f.ctrl.Status = func(sid string) (bool, error) {
			if conflict {
				return false, errors.New("changed marker")
			}
			return previous(sid)
		}
		confirm := f.ask
		f.ask = func(s string) string {
			switch mode {
			case "changed receipt":
				f.receipt = otherSID
			case "appeared", "disappeared":
				f.active = !f.active
			case "conflict":
				conflict = true
			}
			return confirm(s)
		}
		f.action("3")
		if f.writes != 0 || f.receipt == "" || !strings.Contains(f.log.String(), "未改动") {
			t.Fatal(mode, f.log.String())
		}
	}
}

func TestDifferentReceiptIsNeverClearedInEmergency(t *testing.T) {
	// Preview, locked confirmation, post-policy readback, ClearVerified's
	// first and second pre-delete reads. Only the first change precludes
	// issuing the policy operation. Later drift must preserve the receipt.
	for at := 2; at <= 5; at++ {
		f := fixture(t, testSID, "RESTORE")
		f.receipt, f.active = testSID, true
		n := 0
		f.ctrl.Read = func() (string, error) {
			n++
			if n == at {
				f.receipt = otherSID
			}
			return f.receipt, nil
		}
		f.action("4")
		if f.receipt != otherSID || f.active != (at == 2) || f.writes > 1 {
			t.Fatal(at, f.log.String())
		}
	}
}

func TestEmergencyRecoveryPreservesDamagedReceipt(t *testing.T) {
	f := fixture(t, testSID, "RESTORE")
	f.active = true
	f.ctrl.Read = func() (string, error) { return "", errors.New("unreadable record") }
	f.action("4")
	if f.active || f.writes != 1 || !strings.Contains(f.log.String(), "未更改登记") {
		t.Fatal(f.log.String())
	}
}

func TestConflictsStopBeforeDeletion(t *testing.T) {
	for _, action := range []string{"3", "4"} {
		f := fixture(t, testSID)
		f.active, f.receipt = true, testSID
		conflict := func(string) (bool, error) { return false, errors.New("object field mismatch") }
		f.owned = conflict
		f.ctrl.Status = conflict
		f.action(action)
		if !f.active || f.receipt != testSID || f.writes != 0 || !strings.Contains(f.log.String(), "object field mismatch") {
			t.Fatal(f.log.String())
		}
	}
}

func TestStatusSeparatesRegistrationAndPolicy(t *testing.T) {
	for _, tt := range []struct {
		registered, active bool
		line               string
	}{
		{false, false, "当前候选无登记"},
		{true, false, "有登记无规则"},
		{false, true, "有规则无登记"},
		{true, true, "有登记。需要恢复"},
	} {
		f := fixture(t)
		if tt.registered {
			f.receipt = testSID
		}
		f.active = tt.active
		f.access = func(string) ([]string, error) {
			return []string{"first category", "second category"}, errors.New("unconfirmed")
		}
		f.action("2")
		got := f.log.String()
		if f.writes != 0 || !strings.Contains(got, tt.line) {
			t.Fatal(got)
		}
		for _, s := range []string{"first category", "second category", "unconfirmed", "未实测工作账户"} {
			if strings.Contains(got, s) != tt.active {
				t.Fatal(got)
			}
		}
	}
}
