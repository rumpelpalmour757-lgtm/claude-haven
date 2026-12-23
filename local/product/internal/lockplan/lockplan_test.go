package lockplan

import (
	"errors"
	"testing"
)

const a = "S-1-5-21-3399-245777-23232323-1001"
const b = "S-1-5-21-3399-245777-23232323-1002"

type fixture struct {
	pair                                    Pair
	on                                      bool
	sid                                     string
	writes                                  int
	recErr, failOff, failOn, failedReadBack bool
	checks                                  int
	local                                   []uint8
}

func testPair() (*fixture, Control) {
	f := &fixture{pair: Pair{a, b, "Work"}, local: []uint8{15, 15}}
	return f, Control{
		Read: func() (string, error) { return f.sid, nil },
		Record: func(s string) error {
			if f.recErr {
				return ErrReceipt
			}
			f.sid = s
			return nil
		},
		Forget: func(s string) error {
			if f.recErr || f.sid != s {
				return ErrReceipt
			}
			f.sid = ""
			return nil
		},
		Current: func() (Pair, error) { return f.pair, nil },
		Status: func(s string) (bool, error) {
			if s != b || f.on && f.failedReadBack {
				return false, ErrReceipt
			}
			return f.on, nil
		},
		Set: func(s string, v bool) error {
			if s != b || s != f.sid {
				panic("not exact/registered")
			}
			f.writes++
			if v && f.failOn || !v && f.failOff {
				return ErrRecovery
			}
			f.on = v
			return nil
		},
		Loopback: func() uint8 { f.checks++; return f.local[f.checks-1] },
	}
}
func TestIdentityChecks(t *testing.T) {
	for _, s := range []string{"", "*", "ALL", a + " ", a + "-0", "S-1-5-21-1-2-3-500", "S-1-5-21-1-2-3-01234", "S-1-5-18", "S-1-5-21-3-4-5-4294967295", "S-1-5-21-1-2-3-1234\x00"} {
		if ValidSID(s) || Code(s) != "" {
			t.Fatal("unsafe identity")
		}
	}
	if !ValidSID(a) || Code(a) == Code(b) || len(Code(a)) != 13 {
		t.Fatal("mismatch")
	}
}
func TestAdminProtection(t *testing.T) {
	for _, mode := range []string{"owner", "replaced", "cancel", "wrong", "busyf", "regerror", "loopFailed", "invalid"} {
		f, c := testPair()
		shown := f.pair
		action := "LOCK " + Code(b)
		switch mode {
		case "owner":
			shown.Admin = b
		case "replaced":
			f.pair.Work = a
		case "cancel":
			action = ""
		case "wrong":
			action = "LOCK " + Code(a)
		case "busyf":
			f.sid = a
		case "regerror":
			f.recErr = true
		case "loopFailed":
			f.local[0] = 0
		case "invalid":
			shown.Label = ""
		}
		if e := c.Apply(shown, action); e == nil || f.writes != 0 || f.on {
			t.Fatal(mode, e)
		}
	}
}
func TestUndoAfterAccountDeleted(t *testing.T) {
	f, c := testPair()
	if e := c.Apply(f.pair, "LOCK "+Code(b)); e != nil || !f.on || f.sid != b {
		t.Fatal(e)
	}
	f.pair = Pair{}
	if c.Remove(a) == nil || !f.on {
		t.Fatal("removed other account")
	}
	if c.Remove(b) != nil || f.on || f.sid != "" {
		t.Fatal("could not undo")
	}
}
func TestVerifyAndRollback(t *testing.T) {
	for _, mode := range []string{"main-degraded", "status-fail", "undo-fail", "add-fail"} {
		f, c := testPair()
		switch mode {
		case "main-degraded":
			f.local[1] = 13
		case "status-fail":
			f.failedReadBack = true
		case "undo-fail":
			f.failOff = true
			f.local[1] = 0
		case "add-fail":
			f.failOn = true
		}
		e := c.Apply(f.pair, "LOCK "+Code(b))
		if e == nil {
			t.Fatal(mode)
		}
		if mode == "undo-fail" {
			if !errors.Is(e, ErrRecovery) || !f.on || f.sid != b {
				t.Fatal("lost recovery pointer")
			}
		} else if f.on || f.sid != "" {
			t.Fatal(mode, "not rolled back")
		}
	}
}
func TestLoopbackControl(t *testing.T) {
	if Loopback()&1 == 0 {
		t.Fatal("IPv4 local control failed")
	}
}
