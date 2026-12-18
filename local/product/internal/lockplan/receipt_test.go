package lockplan

import (
	"errors"
	"testing"
)

func TestReceiptRequiresOneCanonicalTerminatedSID(t *testing.T) {
	encode := func(s string) []byte {
		b := make([]byte, 2*(len(s)+1))
		for i := range s {
			b[2*i] = s[i]
		}
		return b
	}
	raw := encode(b)
	if got, e := decodePointer(raw); e != nil || got != b {
		t.Fatal(got, e)
	}
	high := encode(b)
	high[1] = 1
	for _, bad := range [][]byte{nil, {}, high, raw[:len(raw)-1], raw[:len(raw)-2], encode(""), encode(b + "\x00"), encode(b + "\x00" + a), encode(a + " "), make([]byte, 512)} {
		if sid, e := decodePointer(bad); e == nil || sid != "" {
			t.Fatal("bad raw data accepted")
		}
	}
}

func TestPersistPointerVerifiesBeforeAndAfter(t *testing.T) {
	for _, deleting := range []bool{false, true} {
		old, next := "", b
		if deleting {
			old, next = next, old
		}
		for _, fault := range []string{"before", "changed", "write", "flush", "after", "mismatch", ""} {
			have, ops := old, ""
			read := func() (string, error) {
				ops += "r"
				first := len(ops) == 1
				if first && fault == "before" || !first && fault == "after" {
					return "", ErrReceipt
				}
				if first && fault == "changed" || !first && fault == "mismatch" {
					return a, nil
				}
				return have, nil
			}
			write := func() error {
				ops += "w"
				if fault == "write" {
					return ErrReceipt
				}
				have = next
				return nil
			}
			flush := func() error {
				ops += "f"
				if fault == "flush" {
					return ErrReceipt
				}
				return nil
			}
			err := persistPointer(old, next, read, write, flush)
			want := map[string]string{"before": "r", "changed": "r", "write": "rw", "flush": "rwf", "after": "rwfr", "mismatch": "rwfr", "": "rwfr"}[fault]
			if ops != want || (err == nil) != (fault == "") {
				t.Fatal(deleting, fault, ops, err)
			}
		}
	}
	for _, p := range [][2]string{{"", ""}, {a, b}, {a, a}, {"*", ""}, {"", "*"}} {
		if persistPointer(p[0], p[1], nil, nil, nil) == nil {
			t.Fatal("unsafe mutation")
		}
	}
}

func TestApplyStopsBeforeWFPOnUncertainFlush(t *testing.T) {
	f, c := testPair()
	write := c.Record
	c.Record = func(s string) error {
		return persistPointer("", s, c.Read, func() error { return write(s) }, func() error { return ErrReceipt })
	}
	if err := c.Apply(f.pair, "LOCK "+Code(b)); !errors.Is(err, ErrReceipt) || f.sid != b || f.writes != 0 || f.on {
		t.Fatal("new policy or lost recovery pointer", err)
	}
	if err := c.Remove(b); err != nil || f.sid != "" {
		t.Fatal("could not clear after verification", err)
	}
}

func TestRemoveRejectsUnverifiedClear(t *testing.T) {
	for _, mode := range []string{"concurrent", "after", "flush", "not-cleared"} {
		f, c := testPair()
		f.sid, f.on = b, true
		s := c.Status
		c.Status = func(sid string) (bool, error) {
			ok, err := s(sid)
			if mode == "concurrent" {
				f.sid = a
			}
			return ok, err
		}
		c.Forget = func(sid string) error {
			if mode == "concurrent" || sid != b || f.on {
				t.Fatal("invalid delete", mode)
			}
			switch mode {
			case "flush":
				f.sid = ""
				return ErrReceipt
			case "after":
				f.sid = a
			}
			return nil
		}
		if err := c.Remove(b); !errors.Is(err, ErrReceipt) || f.on || f.writes != 1 {
			t.Fatal(mode, err)
		}
		if (mode == "concurrent" || mode == "after") && f.sid != a {
			t.Fatal("overwrote changed pointer")
		}
	}
}

func TestApplyRejectsChangedPointerAfterCommit(t *testing.T) {
	f, c := testPair()
	set := c.Set
	c.Set = func(sid string, block bool) error {
		if !block {
			t.Fatal("changed pointer must block automatic removal")
		}
		err := set(sid, block)
		f.sid = a
		return err
	}
	if err := c.Apply(f.pair, "LOCK "+Code(b)); !errors.Is(err, ErrRecovery) || f.sid != a || !f.on {
		t.Fatal(err)
	}
}
