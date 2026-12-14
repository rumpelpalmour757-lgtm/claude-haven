package bridge_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"sync"
	"testing"

	"github.com/Lee-xeo/Claude-Cage/internal/records"
	b "github.com/Lee-xeo/Claude-Cage/internal/records/bridge"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	p, e := os.ReadFile("../fixtures/" + name + ".json")
	if e != nil {
		t.Fatal(e)
	}
	return p
}
func openAt(t *testing.T, dir string) records.Store {
	t.Helper()
	db, e := records.Open(dir)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		if e := db.Close(); e != nil {
			t.Error(e)
		}
	})
	return db
}
func changed(p []byte, label string) []byte {
	return bytes.Replace(p, []byte("沿海观测"), []byte(label), 1)
}
func check(t *testing.T, db b.Store, space string, p []byte, want uint64) {
	t.Helper()
	r, e := db.Read(b.Key)
	if e != nil || r.Version != want || !bytes.Equal(r.Value, p) {
		t.Fatalf("stored bytes/version mismatch (version=%d err=%v)", r.Version, e)
	}
	old, e := b.Legacy(space, p)
	if e != nil {
		t.Fatal(e)
	}
	v, n, e := b.Preview(db, space)
	if e != nil || n != want || !reflect.DeepEqual(v, old) {
		t.Fatalf("preview mismatch (version=%d err=%v)", n, e)
	}
}
func copyOne(t *testing.T, db b.Store, space string, p []byte, expected, want uint64) {
	t.Helper()
	orig := bytes.Clone(p)
	n, e := b.Mirror(db, space, p, expected)
	if !bytes.Equal(orig, p) {
		t.Fatal("source mutated")
	}
	if e != nil || n != want {
		t.Fatalf("expected version %d, got %d (%v)", want, n, e)
	}
	check(t, db, space, p, want)
}
func fail(t *testing.T, db b.Store, space string, p []byte, expected uint64, want error) {
	t.Helper()
	orig := bytes.Clone(p)
	n, e := b.Mirror(db, space, p, expected)
	if !bytes.Equal(orig, p) {
		t.Fatal("source mutated")
	}
	if !errors.Is(e, want) || n != 0 {
		t.Fatalf("want version 0 and %v, got %d (%v)", want, n, e)
	}
}
func TestBaseView(t *testing.T) {
	v, e := b.Legacy("alpha", fixture(t, "old"))
	if e != nil {
		t.Fatal(e)
	}
	got, e := json.MarshalIndent(v, "", "  ")
	if e != nil || !bytes.Equal(got, bytes.TrimSpace(fixture(t, "view"))) {
		t.Fatal("view contract changed")
	}
	empty, e := b.Legacy("alpha", []byte(`{"schema":1,"space":"alpha","items":[],"chosen":null}`))
	if e != nil || empty.Rows == nil || len(empty.Rows) != 0 || empty.Current != nil {
		t.Fatal("bad empty view")
	}
}
func TestBaseSeparateAndReopen(t *testing.T) {
	p := fixture(t, "old")
	q := bytes.Replace(changed(p, "远山观测"), []byte(`"alpha"`), []byte(`"beta"`), 1)
	q = bytes.Replace(q, []byte(`"chosen": "item-01"`), []byte(`"chosen": "item-02"`), 1)
	da, db := t.TempDir(), t.TempDir()
	a, z := openAt(t, da), openAt(t, db)
	copyOne(t, a, "alpha", p, 0, 1)
	copyOne(t, z, "beta", q, 0, 1)
	if e := a.Close(); e != nil {
		t.Fatal(e)
	}
	if e := z.Close(); e != nil {
		t.Fatal(e)
	}
	check(t, openAt(t, da), "alpha", p, 1)
	check(t, openAt(t, db), "beta", q, 1)
}
func TestBaseRejectBeforeIO(t *testing.T) {
	p := fixture(t, "old")
	for _, bad := range [][]byte{p[:len(p)-4], {0xff}, bytes.Replace(p, []byte("item-02"), []byte("item-01"), 1), bytes.Replace(p, []byte(`"chosen": "item-01"`), []byte(`"chosen": "gone"`), 1), bytes.Replace(p, []byte(`"space"`), []byte(`"space":"beta","space"`), 1)} {
		fail(t, nil, "alpha", bad, 0, b.ErrInvalid)
	}
	fail(t, nil, "beta", p, 0, b.ErrScope)
	fail(t, nil, "alpha", make([]byte, records.MaxValue+1), 0, records.ErrSize)
}
func TestBaseRollback(t *testing.T) {
	p := fixture(t, "old")
	before, e := b.Legacy("alpha", p)
	if e != nil {
		t.Fatal(e)
	}
	a := openAt(t, t.TempDir())
	copyOne(t, a, "alpha", p, 0, 1)
	if v, n, e := b.Preview(a, "beta"); !errors.Is(e, b.ErrScope) || n != 0 || !reflect.DeepEqual(v, b.View{}) {
		t.Fatal("cross-space preview")
	}
	if e := a.Close(); e != nil {
		t.Fatal(e)
	}
	fail(t, a, "alpha", p, 0, records.ErrClosed)
	if _, _, e := b.Preview(a, "alpha"); !errors.Is(e, records.ErrClosed) {
		t.Fatal("hidden read failure")
	}
	after, e := b.Legacy("alpha", p)
	if e != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("independent read failed")
	}
}

type uncertain struct {
	b.Store
	writes int
}

func (u *uncertain) Create(k string, p []byte) (records.Record, error) {
	u.writes++
	r, e := u.Store.Create(k, p)
	if e == nil {
		e = records.ErrNotDurable
	}
	return r, e
}
func (u *uncertain) Update(k string, v uint64, f func([]byte) ([]byte, error)) (records.Record, error) {
	u.writes++
	r, e := u.Store.Update(k, v, f)
	if e == nil {
		e = records.ErrNotDurable
	}
	return r, e
}
func TestBaseUncertainCreate(t *testing.T) {
	a := &uncertain{Store: openAt(t, t.TempDir())}
	p := fixture(t, "old")
	fail(t, a, "alpha", p, 0, records.ErrNotDurable)
	if a.writes != 1 {
		t.Fatalf("write count = %d", a.writes)
	}
	check(t, a, "alpha", p, 1)
}

func TestGoalReplay(t *testing.T) {
	a := openAt(t, t.TempDir())
	p := fixture(t, "old")
	q := changed(p, "山谷")
	copyOne(t, a, "alpha", p, 0, 1)
	copyOne(t, a, "alpha", p, 0, 1)
	copyOne(t, a, "alpha", p, 1, 1)
	fail(t, a, "alpha", q, 0, records.ErrConflict)
	copyOne(t, a, "alpha", q, 1, 2)
	copyOne(t, a, "alpha", q, 1, 2)
	fail(t, a, "alpha", p, 1, records.ErrConflict)
	fail(t, a, "alpha", q, 3, records.ErrConflict)
	check(t, a, "alpha", q, 2)
}
func TestGoalRefuseWrongTarget(t *testing.T) {
	a := openAt(t, t.TempDir())
	p := fixture(t, "old")
	q := bytes.Replace(p, []byte(`"alpha"`), []byte(`"beta"`), 1)
	fail(t, a, "alpha", p, 1, records.ErrMissing)
	copyOne(t, a, "alpha", p, 0, 1)
	fail(t, a, "beta", q, 1, b.ErrScope)
	fail(t, a, "beta", q, 0, b.ErrScope)
	check(t, a, "alpha", p, 1)
	c := openAt(t, t.TempDir())
	if _, e := c.Create(b.Key, []byte("{")); e != nil {
		t.Fatal(e)
	}
	fail(t, c, "alpha", p, 1, b.ErrInvalid)
	if r, e := c.Read(b.Key); e != nil || r.Version != 1 || string(r.Value) != "{" {
		t.Fatal("invalid mirror was overwritten")
	}
}
func TestGoalUncertainUpdate(t *testing.T) {
	a := openAt(t, t.TempDir())
	p := fixture(t, "old")
	q := changed(p, "林间")
	copyOne(t, a, "alpha", p, 0, 1)
	u := &uncertain{Store: a}
	fail(t, u, "alpha", q, 1, records.ErrNotDurable)
	if u.writes != 1 {
		t.Fatalf("write count = %d", u.writes)
	}
	check(t, a, "alpha", q, 2)
	copyOne(t, a, "alpha", q, 1, 2)
}

type result struct {
	n uint64
	e error
}

func raceTwo(t *testing.T, dir string, data [2][]byte, ver uint64) [2]result {
	t.Helper()
	var got [2]result
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 2; i++ {
		db := openAt(t, dir)
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			got[i].n, got[i].e = b.Mirror(db, "alpha", data[i], ver)
		}()
	}
	close(start)
	wg.Wait()
	return got
}
func TestGoalConcurrentFirstCopy(t *testing.T) {
	dir := t.TempDir()
	p := fixture(t, "old")
	got := raceTwo(t, dir, [2][]byte{bytes.Clone(p), bytes.Clone(p)}, 0)
	for _, r := range got {
		if r.n != 1 || r.e != nil {
			t.Fatalf("same first copy got %d (%v)", r.n, r.e)
		}
	}
	check(t, openAt(t, dir), "alpha", p, 1)
}
func TestGoalConcurrentEdits(t *testing.T) {
	dir := t.TempDir()
	a := openAt(t, dir)
	p := fixture(t, "old")
	copyOne(t, a, "alpha", p, 0, 1)
	data := [2][]byte{changed(p, "溪流"), changed(p, "平原")}
	got := raceTwo(t, dir, data, 1)
	win := -1
	for i, r := range got {
		if r.e == nil && r.n == 2 && win == -1 {
			win = i
		} else if !errors.Is(r.e, records.ErrConflict) || r.n != 0 {
			t.Fatalf("unexpected result %d (%v)", r.n, r.e)
		}
	}
	if win < 0 {
		t.Fatal("no winning writer")
	}
	check(t, openAt(t, dir), "alpha", data[win], 2)
}
