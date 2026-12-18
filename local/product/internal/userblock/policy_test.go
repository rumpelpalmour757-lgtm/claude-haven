package userblock

import (
	"errors"
	"reflect"
	"testing"
)

type fakeEngine struct {
	live, stage                                uint8
	foreign, read, brokenReadback, commitError bool
	fault                                      int
	ops                                        []int
	aborts, commits, reads                     int
}

func (f *fakeEngine) begin(read bool) error { f.stage = f.live; f.read = read; return nil }
func (f *fakeEngine) inspect() (uint8, error) {
	f.reads++
	if f.foreign {
		return 0, errConflict
	}
	if f.brokenReadback && f.reads == 2 {
		return 1, nil
	}
	return f.stage, nil
}
func (f *fakeEngine) change(i int, block bool) error {
	if f.read {
		panic("unexpected write")
	}
	f.ops = append(f.ops, i)
	if len(f.ops) == f.fault {
		return errors.New("write error")
	}
	if block {
		f.stage |= 1 << i
	} else {
		f.stage &^= 1 << i
	}
	return nil
}
func (f *fakeEngine) commit() error {
	if f.commitError {
		return errors.New("commit failed")
	}
	f.commits++
	f.live = f.stage
	return nil
}
func (f *fakeEngine) abort() { f.aborts++; f.stage = f.live }

func TestSIDAndDisjointKeys(t *testing.T) {
	for _, s := range []string{"", "SY", "S-1-5-18", "S-1-5-32-544", "S-1-5-21-1-2-3-500", "S-1-5-21-1-2-3-01000", "S-1-5-21-1-2-3-1000)", "S-1-5-21-1-2-3-4294967296", "S-1-5-21-1-2-3-1000-1", "S-1-5-21-1-2-3-1000\x00"} {
		if validSID(s) {
			t.Fatal("unsafe SID", s)
		}
	}
	seen := map[[32]byte]bool{}
	for _, s := range []string{"S-1-5-21-1-2-3-1000", "S-1-5-21-1-2-3-1001"} {
		if !validSID(s) {
			t.Fatal(s)
		}
		for i := 0; i < count; i++ {
			k := identifier(s, i)
			if seen[k] {
				t.Fatal("collision")
			}
			seen[k] = true
		}
	}
}
func TestApplyRemoveOrderAndIdempotence(t *testing.T) {
	f := &fakeEngine{}
	if e := apply(f, true); e != nil || f.live != complete || !reflect.DeepEqual(f.ops, []int{0, 1, 2, 3, 4}) {
		t.Fatal(f, e)
	}
	if e := apply(f, true); e != nil || len(f.ops) != 5 {
		t.Fatal("duplicate writes")
	}
	f.ops = nil
	if e := apply(f, false); e != nil || f.live != 0 || !reflect.DeepEqual(f.ops, []int{4, 3, 2, 1, 0}) {
		t.Fatal(f, e)
	}
	if e := apply(f, false); e != nil || len(f.ops) != 5 {
		t.Fatal("duplicate removal")
	}
}
func TestRollbackAllWriteFailures(t *testing.T) {
	for i := 1; i <= count; i++ {
		for _, start := range []uint8{0, complete} {
			f := &fakeEngine{live: start, fault: i}
			if apply(f, start == 0) == nil || f.live != start || f.aborts != 1 || f.commits != 0 {
				t.Fatal(f)
			}
		}
	}
	for _, f := range []*fakeEngine{{foreign: true}, {brokenReadback: true}, {commitError: true}} {
		if apply(f, true) == nil || f.live != 0 || f.aborts != 1 || f.commits != 0 || f.foreign && len(f.ops) != 0 {
			t.Fatal(f)
		}
	}
}
func TestPartialNeverReportedAsSafe(t *testing.T) {
	for m := uint8(1); m < complete; m++ {
		f := &fakeEngine{live: m}
		if ok, e := observe(f); ok || !errors.Is(e, errPartial) || len(f.ops) > 0 {
			t.Fatal(f, e)
		}
		if apply(f, false) != nil || f.live != 0 {
			t.Fatal("partial removal")
		}
	}
}

func TestIncompleteRuleIsNotAConflictOrPermission(t *testing.T) {
	for mask := uint8(1); mask < complete; mask++ {
		f := &fakeEngine{live: mask}
		on, e := observe(f)
		if on || !Partial(e) || len(f.ops) > 0 || f.live != mask {
			t.Fatal(mask, e)
		}
	}
	if Partial(errors.Join(errPartial, errConflict)) || Partial(errConflict) || Partial(nil) {
		t.Fatal("conflicting state allowed")
	}
	f := &fakeEngine{live: 0x80}
	if e := apply(f, false); !errors.Is(e, errConflict) || len(f.ops) > 0 || f.live != 0x80 || f.aborts != 1 {
		t.Fatal(f, e)
	}
}
