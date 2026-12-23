package lockplan

import (
	"errors"
	"strings"
	"testing"
)

// Stop at specific boundaries in the real controller. Only the storage
// callbacks are simulated. On restart, keep flushed data and the committed
// WFP image, discarding the unflushed in-memory registry view.
func TestRecoveryFromInterruptedCommit(t *testing.T) {
	for _, tc := range []struct {
		point    string
		removing bool
		receipt  string
		policy   bool
	}{
		{"create-before-flush", false, "", false},
		{"create-after-flush", false, b, false},
		{"enable-after-commit", false, b, true},
		{"remove-after-commit", true, b, false},
		{"delete-before-flush", true, b, false},
		{"delete-after-flush", true, "", false},
	} {
		t.Run(tc.point, func(t *testing.T) {
			f, c := testPair()
			if tc.removing {
				f.sid, f.on = b, true
			}
			durable := f.sid
			stop := func(point string) {
				if point == tc.point {
					panic(tc.point)
				}
			}
			write := func(old, next, op string) error {
				return persistPointer(old, next, c.Read, func() error { f.sid = next; stop(op + "-before-flush"); return nil },
					func() error { durable = f.sid; stop(op + "-after-flush"); return nil })
			}
			c.Record = func(sid string) error { return write("", sid, "create") }
			c.Forget = func(sid string) error { return write(sid, "", "delete") }
			orig := c.Set
			c.Set = func(sid string, on bool) error {
				if err := orig(sid, on); err != nil {
					return err
				}
				if on {
					stop("enable-after-commit")
				} else {
					stop("remove-after-commit")
				}
				return nil
			}
			func() {
				defer func() {
					if p := recover(); p != tc.point {
						t.Fatalf("did not reach boundary %v", p)
					}
				}()
				if tc.removing {
					_ = c.Remove(b)
				} else {
					_ = c.Apply(f.pair, "LOCK "+Code(b))
				}
			}()
			fresh, restart := testPair()
			fresh.sid, fresh.on = durable, f.on
			fresh.pair = Pair{} // account/profile no longer exists
			if fresh.sid != tc.receipt || fresh.on != tc.policy {
				t.Fatal(fresh)
			}
			if fresh.sid != "" {
				if fresh.on {
					if e := restart.Remove(b); e != nil {
						t.Fatal(e)
					}
				} else if e := restart.ClearVerified(b); e != nil || fresh.writes != 0 {
					t.Fatal(e, fresh)
				}
			}
			if fresh.sid != "" || fresh.on {
				t.Fatal("failed to reconcile after restart")
			}
		})
	}
}

func TestReceiptCleanupStopsOnConcurrentPolicyChange(t *testing.T) {
	for _, mode := range []string{"before", "after", "after-read-error", "after-pointer-change"} {
		f, c := testPair()
		f.sid = b
		cleared := false
		c.Status = func(s string) (bool, error) {
			if s != b {
				t.Fatal("other SID queried")
			}
			if !cleared {
				return mode == "before", nil
			}
			switch mode {
			case "after-read-error":
				return false, errors.New("mock status unavailable")
			case "after-pointer-change":
				f.sid = a
			}
			return mode == "after", nil
		}
		c.Forget = func(sid string) error {
			if sid != b || mode == "before" || cleared {
				t.Fatal("unconfirmed deletion")
			}
			cleared = true
			f.sid = ""
			return nil
		}
		e := c.ClearVerified(b)
		if e == nil || f.writes != 0 {
			t.Fatal(mode, e)
		}
		switch mode {
		case "before":
			if cleared || f.sid != b {
				t.Fatal("lost receipt")
			}
		case "after":
			if !errors.Is(e, ErrRecovery) || !strings.Contains(e.Error(), "有规则无登记") {
				t.Fatal(e)
			}
		case "after-read-error":
			if !errors.Is(e, ErrRecovery) || !strings.Contains(e.Error(), "mock status unavailable") {
				t.Fatal(e)
			}
		case "after-pointer-change":
			if !errors.Is(e, ErrReceipt) || f.sid != a {
				t.Fatal(e)
			}
		}
	}
}

func TestOrphanRulePreventsNewEnrollment(t *testing.T) {
	f, c := testPair()
	f.on = true
	err := c.Apply(f.pair, "LOCK "+Code(b))
	if !errors.Is(err, ErrReceipt) || !strings.Contains(err.Error(), "有规则无登记") || f.sid != "" || f.writes != 0 || !f.on {
		t.Fatal(err)
	}
	collision := errors.New("mock object key conflict")
	c.Status = func(string) (bool, error) { return false, collision }
	if err := c.Apply(f.pair, "LOCK "+Code(b)); !errors.Is(err, collision) || f.writes != 0 || f.sid != "" {
		t.Fatal(err)
	}
}
