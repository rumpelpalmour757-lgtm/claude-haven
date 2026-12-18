package lockplan

import (
	"errors"
	"strings"
	"testing"
)

func TestOnlySameMachineDistinctPairEligible(t *testing.T) {
	for _, tc := range []struct {
		admin, work, title string
		ok                 bool
	}{
		{a, b, "Work", true},
		{"S-1-5-21-3399-245777-23232323-500", b, "Work", true},
		{"S-1-5-21-3399-245777-23232323-500", a, "Work", true},
		{a, a, "Work", false},
		{"S-1-5-21-3399-245777-23232323-01002", b, "Work", false},
		{"S-1-5-21-3399-245777-23232323-501", b, "Work", false},
		{"S-1-5-21-3399-245777-23232324-1001", b, "Work", false},
		{"S-1-5-18", b, "Work", false},
		{a, b, " ", false},
		{a, b, "\u202eWork", false},
		{a, b, "\tWork", false},
	} {
		p := Pair{tc.admin, tc.work, tc.title}
		if p.Eligible() != tc.ok {
			t.Errorf("incorrect eligibility for %q / %q / %q", tc.admin, tc.work, tc.title)
		}
	}
}

// No network or registry APIs. Simulate a change during the potentially slow
// registry flush. A later successful rollback would still be a transient block.
func TestEnrollmentStopsBeforeFirstRuleAfterRoleDrift(t *testing.T) {
	for _, mode := range []string{"admin-removed", "work-promoted", "same-owner", "new-console", "renamed", "changed-target"} {
		f, c := testPair()
		shown := f.pair
		c.Current = func() (Pair, error) {
			if f.sid != "" {
				switch mode {
				case "admin-removed", "work-promoted":
					return Pair{}, errors.New("role changed")
				case "same-owner":
					return Pair{b, b, "Work"}, nil
				case "new-console":
					return Pair{strings.TrimSuffix(a, "1001") + "1003", b, "Work"}, nil
				case "renamed":
					return Pair{a, b, "Replacement"}, nil
				case "changed-target":
					return Pair{a, strings.TrimSuffix(b, "1002") + "1003", "Work"}, nil
				}
			}
			return shown, nil
		}
		err := c.Apply(shown, "LOCK "+Code(b))
		if !errors.Is(err, ErrTarget) || f.writes != 0 || f.sid != "" || f.on {
			t.Errorf("%s: writes=%d active=%v receipt left=%v err=%v", mode, f.writes, f.on, f.sid != "", err)
		}
	}
}

func TestEnrollmentNeverReusesNewlyAppearingRules(t *testing.T) {
	for _, mode := range []string{"active", "unreadable"} {
		f, c := testPair()
		c.Status = func(sid string) (bool, error) {
			if f.sid != "" {
				if mode == "unreadable" {
					return false, errors.New("uncertain policy")
				}
				return true, nil
			}
			return false, nil
		}
		err := c.Apply(f.pair, "LOCK "+Code(b))
		if err == nil || f.writes != 0 || f.sid != b {
			t.Errorf("%s: unexpected write or pointer loss, writes=%d err=%v", mode, f.writes, err)
		}
	}
}

func TestPreCommitIdentityCheckProtectsChangedReceipt(t *testing.T) {
	for _, mode := range []string{"receipt-replaced", "receipt-replaced-and-demoted", "busy-policy", "lost-receipt-write"} {
		f, c := testPair()
		c.Current = func() (Pair, error) {
			if f.sid != "" {
				switch mode {
				case "receipt-replaced":
					f.sid = a
					return f.pair, nil
				case "receipt-replaced-and-demoted":
					f.sid = a
				case "busy-policy":
					f.on = true
				}
				return Pair{}, ErrTarget
			}
			return f.pair, nil
		}
		c.Forget = func(s string) error {
			if mode != "lost-receipt-write" || s != b || f.sid != b || f.on {
				t.Fatalf("unsafe cleanup: %s", mode)
			}
			return ErrReceipt
		}
		err := c.Apply(f.pair, "LOCK "+Code(b))
		if err == nil || f.writes != 0 || f.on != (mode == "busy-policy") {
			t.Fatal("unexpected policy mutation", mode, err)
		}
		if mode != "receipt-replaced" && !errors.Is(err, ErrRecovery) {
			t.Fatal("missing recovery warning", mode, err)
		}
		want := b
		if strings.HasPrefix(mode, "receipt-replaced") {
			want = a
		}
		if f.sid != want {
			t.Fatal("changed receipt lost", mode)
		}
	}
}
