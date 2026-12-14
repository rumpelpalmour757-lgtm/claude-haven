package bridge_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"

	"github.com/Lee-xeo/Claude-Cage/internal/records"
	b "github.com/Lee-xeo/Claude-Cage/internal/records/bridge"
)

// ---------- shared helpers (prefix x, independent of the code under test) ----------

// xVariant describes a synthetic source list. Its bytes and its expected view
// are both derived from these fields and the fixture files, never from
// Legacy, Mirror or Preview.
type xVariant struct {
	space  string
	label  string // replaces the first row title
	chosen string // "" means null
	pad    int    // extra spaces before the final brace
	big    string // raw JSON number kept in an unknown field
}

var (
	xLabels  = []string{"沿海观测", "远山观测", "溪流", "平原", "林间", "Δ-7", "空 格", "北区东段"}
	xChosen  = []string{"", "item-01", "item-03", "item-05"}
	xBigs    = []string{"9007199254740993", "18446744073709551617", "-0", "1e400", "123456789012345678901234567890"}
	errXIO   = errors.New("simulated read failure")
	errXDisk = errors.New("simulated write failure before writing")
	errXSync = errors.New("simulated directory sync failure")
)

func xReplace(s, old, new string) (string, error) {
	if !strings.Contains(s, old) {
		return "", fmt.Errorf("fixture text %q not found", old)
	}
	return strings.Replace(s, old, new, 1), nil
}

func xBuild(base []byte, v xVariant) ([]byte, error) {
	s := string(base)
	var err error
	steps := [][2]string{
		{`"space": "alpha"`, `"space": "` + v.space + `"`},
		{`"title": "沿海观测"`, `"title": "` + v.label + `"`},
		{`9007199254740993`, v.big},
	}
	if v.chosen == "" {
		steps = append(steps, [2]string{`"chosen": "item-01"`, `"chosen": null`})
	} else {
		steps = append(steps, [2]string{`"chosen": "item-01"`, `"chosen": "` + v.chosen + `"`})
	}
	for _, st := range steps {
		if s, err = xReplace(s, st[0], st[1]); err != nil {
			return nil, err
		}
	}
	i := strings.LastIndex(s, "}")
	s = s[:i] + strings.Repeat(" ", v.pad) + s[i:]
	return []byte(s), nil
}

func xFixtureView(t *testing.T) b.View {
	t.Helper()
	var v b.View
	if e := json.Unmarshal(fixture(t, "view"), &v); e != nil {
		t.Fatal(e)
	}
	return v
}

func xWantView(fv b.View, v xVariant) b.View {
	out := b.View{Rows: append([]b.Row(nil), fv.Rows...)}
	out.Rows[0].Label = v.label
	if v.chosen != "" {
		c := v.chosen
		out.Current = &c
	}
	return out
}

// xPadTo pads a valid list with spaces before the final brace up to n bytes.
func xPadTo(p []byte, n int) []byte {
	if len(p) > n {
		return nil
	}
	i := bytes.LastIndexByte(p, '}')
	out := make([]byte, 0, n)
	out = append(out, p[:i]...)
	out = append(out, bytes.Repeat([]byte(" "), n-len(p))...)
	return append(out, p[i:]...)
}

func xOpen(dir string) (records.Store, error) { return records.Open(dir) }

func xErrName(e error) string {
	switch {
	case e == nil:
		return "ok"
	case errors.Is(e, records.ErrConflict):
		return "conflict"
	case errors.Is(e, records.ErrMissing):
		return "missing"
	case errors.Is(e, records.ErrSize):
		return "size"
	case errors.Is(e, records.ErrClosed):
		return "closed"
	case errors.Is(e, b.ErrScope):
		return "scope"
	case errors.Is(e, b.ErrInvalid):
		return "invalid"
	case errors.Is(e, records.ErrNotDurable):
		return "notdurable"
	}
	return "other: " + e.Error()
}

// ---------- 1. sequence test against an independent model ----------

// -extra.seeds=N adds seeds 1..N to the three fixed seeds, for exploration.
var xMoreSeeds = flag.Int("extra.seeds", 0, "extra random seeds for TestExtraSequence")

type xOp struct {
	id      int
	kind    string // mirror, bad, scopeA, scopeB, reopen, closed
	dir     int
	same    bool // mirror: resubmit the bytes the model holds
	v       xVariant
	expRel  string // zero, cur, below, above
	k       uint64
	badKind int
}

func (o xOp) String() string {
	switch o.kind {
	case "mirror":
		src := fmt.Sprintf("new(label=%s chosen=%q pad=%d big=%s)", o.v.label, o.v.chosen, o.v.pad, o.v.big)
		if o.same {
			src = "same-as-stored"
		}
		return fmt.Sprintf("dir%d mirror %s expected=%s/%d", o.dir, src, o.expRel, o.k)
	case "bad":
		return fmt.Sprintf("dir%d bad#%d expected=%s/%d", o.dir, o.badKind, o.expRel, o.k)
	}
	return fmt.Sprintf("dir%d %s", o.dir, o.kind)
}

const xBadKinds = 10

type xCell struct {
	data []byte
	ver  uint64
	view b.View
}

type xEnv struct {
	t      *testing.T
	base   []byte
	fv     b.View
	spaces [2]string
	dirs   [2]string
	dbs    [2]records.Store
	model  [2]xCell
	stats  map[string]int
}

func xNewEnv(t *testing.T, base []byte, fv b.View) (*xEnv, error) {
	e := &xEnv{t: t, base: base, fv: fv, spaces: [2]string{"alpha", "beta"}, stats: map[string]int{}}
	for i := range e.dirs {
		e.dirs[i] = t.TempDir()
		db, err := xOpen(e.dirs[i])
		if err != nil {
			return nil, err
		}
		e.dbs[i] = db
	}
	return e, nil
}

func (e *xEnv) close() {
	for _, db := range e.dbs {
		_ = db.Close()
	}
}

func (e *xEnv) expected(o xOp) uint64 {
	ver := e.model[o.dir].ver
	switch o.expRel {
	case "cur":
		return ver
	case "below":
		if ver == 0 {
			return 0
		}
		return ver - 1 - o.k%ver
	case "above":
		return ver + 1 + o.k%3
	}
	return 0
}

func (e *xEnv) badBytes(dir, kind int) ([]byte, error, error) {
	v := xVariant{space: e.spaces[dir], label: "坏样例", chosen: "item-01", big: "1"}
	p, err := xBuild(e.base, v)
	if err != nil {
		return nil, nil, err
	}
	s := string(p)
	var out string
	switch kind {
	case 0:
		return p[:len(p)-4], b.ErrInvalid, nil
	case 1:
		return append([]byte{0xff}, p...), b.ErrInvalid, nil
	case 2:
		out, err = xReplace(s, `"key": "item-02"`, `"key": "item-01"`)
	case 3:
		out, err = xReplace(s, `"chosen": "item-01"`, `"chosen": "gone"`)
	case 4:
		out, err = xReplace(s, `"space"`, `"space":"`+e.spaces[dir]+`","space"`)
	case 5:
		out, err = xReplace(s, `"schema": 1`, `"schema": 2`)
	case 6:
		out, err = xReplace(s, `"space": "`+e.spaces[dir]+`"`, `"space": "  "`)
	case 7:
		out, err = xReplace(s, `"note": "北区 · 24 条记录",`, ``)
	case 8:
		return xPadTo(p, records.MaxValue+1), records.ErrSize, nil
	case 9: // chosen is required; a missing field is not "nothing chosen"
		out, err = xReplace(s, `"chosen": "item-01",`, ``)
	}
	if err != nil {
		return nil, nil, err
	}
	return []byte(out), b.ErrInvalid, nil
}

// step runs one operation and compares every observable with the model.
func (e *xEnv) step(o xOp) error {
	d := o.dir
	m := &e.model[d]
	e.stats["op:"+o.kind]++
	switch o.kind {
	case "reopen":
		if err := e.dbs[d].Close(); err != nil {
			return fmt.Errorf("close: %v", err)
		}
		db, err := xOpen(e.dirs[d])
		if err != nil {
			return fmt.Errorf("reopen: %v", err)
		}
		e.dbs[d] = db
		return e.verifyAll()
	case "closed":
		if err := e.dbs[d].Close(); err != nil {
			return fmt.Errorf("close: %v", err)
		}
		p, err := xBuild(e.base, xVariant{space: e.spaces[d], label: "关闭后", big: "2"})
		if err != nil {
			return err
		}
		orig := bytes.Clone(p)
		n, err := b.Mirror(e.dbs[d], e.spaces[d], p, m.ver)
		if n != 0 || !errors.Is(err, records.ErrClosed) {
			return fmt.Errorf("mirror on closed store: got %d (%v), want 0 ErrClosed", n, err)
		}
		if _, n2, err := b.Preview(e.dbs[d], e.spaces[d]); n2 != 0 || !errors.Is(err, records.ErrClosed) {
			return fmt.Errorf("preview on closed store: got %d (%v)", n2, err)
		}
		if !bytes.Equal(orig, p) {
			return errors.New("source mutated")
		}
		db, err := xOpen(e.dirs[d])
		if err != nil {
			return fmt.Errorf("reopen: %v", err)
		}
		e.dbs[d] = db
		e.stats["res:closed"]++
		return e.verifyAll()
	}

	var in []byte
	var wantErr error
	var wantVer uint64
	var view b.View
	space := e.spaces[d]
	exp := e.expected(o)
	switch o.kind {
	case "mirror":
		v := o.v
		v.space = space
		var err error
		if o.same && m.ver > 0 {
			in = bytes.Clone(m.data)
			view = m.view
		} else {
			if in, err = xBuild(e.base, v); err != nil {
				return err
			}
			view = xWantView(e.fv, v)
		}
		switch {
		case m.ver == 0 && exp == 0:
			wantVer = 1
		case m.ver == 0:
			wantErr = records.ErrMissing
		case exp <= m.ver && bytes.Equal(in, m.data):
			wantVer = m.ver
		case exp != m.ver:
			wantErr = records.ErrConflict
		default:
			wantVer = m.ver + 1
		}
		// Legacy itself is checked against the independent expected view.
		if got, err := b.Legacy(space, in); err != nil || !reflect.DeepEqual(got, view) {
			return fmt.Errorf("legacy view of valid input differs (err=%v)", err)
		}
	case "bad":
		var err error
		if in, wantErr, err = e.badBytes(d, o.badKind); err != nil {
			return err
		}
	case "scopeA": // own space, other space's bytes
		v := xVariant{space: e.spaces[1-d], label: "错位", chosen: "item-03", big: "3"}
		var err error
		if in, err = xBuild(e.base, v); err != nil {
			return err
		}
		wantErr = b.ErrScope
	case "scopeB": // other space name and bytes, aimed at this directory
		if m.ver == 0 {
			e.stats["skip:scopeB-empty"]++
			return e.verifyAll()
		}
		space = e.spaces[1-d]
		v := xVariant{space: space, label: "错位", chosen: "item-03", big: "3"}
		var err error
		if in, err = xBuild(e.base, v); err != nil {
			return err
		}
		wantErr = b.ErrScope
	}

	orig := bytes.Clone(in)
	n, err := b.Mirror(e.dbs[d], space, in, exp)
	if !bytes.Equal(orig, in) {
		return errors.New("source mutated")
	}
	e.stats["res:"+xErrName(err)]++
	if wantErr != nil {
		if n != 0 || !errors.Is(err, wantErr) {
			return fmt.Errorf("got %d (%v), want 0 and %v", n, err, wantErr)
		}
	} else {
		if err != nil || n != wantVer {
			return fmt.Errorf("got %d (%v), want %d", n, err, wantVer)
		}
		if wantVer > m.ver {
			e.stats["res:ok-new-version"]++
		} else {
			e.stats["res:ok-replay"]++
		}
		m.data, m.ver, m.view = bytes.Clone(in), wantVer, view
	}
	return e.verifyAll()
}

func (e *xEnv) verifyAll() error {
	for d := range e.dbs {
		m := e.model[d]
		r, err := e.dbs[d].Read(b.Key)
		if m.ver == 0 {
			if !errors.Is(err, records.ErrMissing) {
				return fmt.Errorf("dir%d should be empty: version=%d err=%v", d, r.Version, err)
			}
			continue
		}
		if err != nil || r.Version != m.ver || !bytes.Equal(r.Value, m.data) {
			return fmt.Errorf("dir%d stored version=%d err=%v, model version=%d", d, r.Version, err, m.ver)
		}
		v, n, err := b.Preview(e.dbs[d], e.spaces[d])
		if err != nil || n != m.ver || !reflect.DeepEqual(v, m.view) {
			return fmt.Errorf("dir%d preview version=%d err=%v, model version=%d", d, n, err, m.ver)
		}
		if (v.Current == nil) != (m.view.Current == nil) || (v.Current != nil && *v.Current != *m.view.Current) {
			return fmt.Errorf("dir%d current item differs", d)
		}
		if _, _, err := b.Preview(e.dbs[d], e.spaces[1-d]); !errors.Is(err, b.ErrScope) {
			return fmt.Errorf("dir%d preview under other space: %v", d, err)
		}
	}
	return nil
}

func xGenOps(seed uint64, steps int) []xOp {
	rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	rv := func() xVariant {
		return xVariant{label: xLabels[rng.IntN(len(xLabels))], chosen: xChosen[rng.IntN(len(xChosen))], pad: rng.IntN(6), big: xBigs[rng.IntN(len(xBigs))]}
	}
	rel := func() string {
		switch x := rng.IntN(100); {
		case x < 30:
			return "zero"
		case x < 70:
			return "cur"
		case x < 85:
			return "below"
		}
		return "above"
	}
	ops := []xOp{
		{kind: "mirror", dir: 0, v: rv(), expRel: "zero"},
		{kind: "mirror", dir: 1, v: rv(), expRel: "zero"},
		{kind: "mirror", dir: 0, v: rv(), same: true, expRel: "zero"},
	}
	for len(ops) < steps {
		o := xOp{dir: rng.IntN(2), v: rv(), expRel: rel(), k: rng.Uint64N(1000), badKind: rng.IntN(xBadKinds)}
		switch x := rng.IntN(100); {
		case x < 30:
			o.kind = "mirror"
		case x < 50:
			o.kind, o.same = "mirror", true
		case x < 63:
			o.kind = "bad"
		case x < 68:
			o.kind = "scopeA"
		case x < 73:
			o.kind = "scopeB"
		case x < 85:
			o.kind = "reopen"
		case x < 93:
			o.kind = "closed"
		default:
			o.kind, o.expRel = "mirror", "cur"
		}
		ops = append(ops, o)
	}
	// Every malformed-input kind appears at least once, at a random position.
	for kind := 0; kind < xBadKinds; kind++ {
		at := 3 + rng.IntN(len(ops)-2)
		o := xOp{kind: "bad", dir: rng.IntN(2), expRel: rel(), k: rng.Uint64N(1000), badKind: kind}
		ops = append(ops[:at], append([]xOp{o}, ops[at:]...)...)
	}
	for i := range ops {
		ops[i].id = i + 1
	}
	return ops
}

// xRun replays ops in fresh directories. It returns the failing index or -1.
func xRun(t *testing.T, base []byte, fv b.View, ops []xOp) (int, error, map[string]int) {
	e, err := xNewEnv(t, base, fv)
	if err != nil {
		return 0, err, nil
	}
	defer e.close()
	for i, o := range ops {
		if err := e.step(o); err != nil {
			return i, err, e.stats
		}
	}
	return -1, nil, e.stats
}

// xShrink removes operations one at a time while the same operation still
// fails with the same message.
func xShrink(t *testing.T, base []byte, fv b.View, ops []xOp, msg string) []xOp {
	target := ops[len(ops)-1].id
	budget := 400
	for changed := true; changed && budget > 0; {
		changed = false
		for i := 0; i < len(ops)-1 && budget > 0; i++ {
			try := append(append([]xOp(nil), ops[:i]...), ops[i+1:]...)
			budget--
			if at, err, _ := xRun(t, base, fv, try); at >= 0 && try[at].id == target && err.Error() == msg {
				ops = try[:at+1]
				changed = true
				i--
			}
		}
	}
	return ops
}

func TestExtraSequence(t *testing.T) {
	base := fixture(t, "old")
	fv := xFixtureView(t)
	const steps = 48 // plus one fixed step per malformed-input kind
	seeds := []uint64{20261214, 7, 424242}
	for i := 1; i <= *xMoreSeeds; i++ {
		seeds = append(seeds, uint64(i)*1000003)
	}
	for _, seed := range seeds {
		t.Run(fmt.Sprintf("seed-%d", seed), func(t *testing.T) {
			ops := xGenOps(seed, steps)
			at, err, stats := xRun(t, base, fv, ops)
			if at < 0 {
				if *xMoreSeeds > 0 && seed%1000003 == 0 {
					return
				}
				t.Logf("seed %d: %d steps, both directories matched the model after every step; %v", seed, len(ops), stats)
				return
			}
			short := xShrink(t, base, fv, ops[:at+1], err.Error())
			_, serr, _ := xRun(t, base, fv, short)
			var lines []string
			for i, o := range short {
				lines = append(lines, fmt.Sprintf("  %d. (generated step %d) %s", i+1, o.id, o))
			}
			t.Errorf("seed %d failed at step %d: %v\nshortest reproduction (%d steps, last error: %v):\n%s", seed, at+1, err, len(short), serr, strings.Join(lines, "\n"))
		})
	}
}

// ---------- 2. races released by channels ----------

// xGate pauses each store after its first Read until the test releases it,
// so both callers are known to have read the old version.
type xGate struct {
	b.Store
	once    sync.Once
	arrived chan<- uint64
	release <-chan struct{}
}

func (g *xGate) Read(k string) (records.Record, error) {
	r, e := g.Store.Read(k)
	g.once.Do(func() {
		g.arrived <- r.Version
		<-g.release
	})
	return r, e
}

func TestExtraRaces(t *testing.T) {
	base := fixture(t, "old")
	fv := xFixtureView(t)
	mk := func(label string) ([]byte, b.View) {
		v := xVariant{space: "alpha", label: label, chosen: "item-01", big: "9007199254740993"}
		p, err := xBuild(base, v)
		if err != nil {
			t.Fatal(err)
		}
		return p, xWantView(fv, v)
	}
	p0, _ := mk("沿海观测")
	pa, va := mk("溪流")
	pb, vb := mk("平原")

	// The other directory holds a beta list and must never change.
	otherDir := t.TempDir()
	ov := xVariant{space: "beta", label: "远山观测", chosen: "item-02", big: "1"}
	op, err := xBuild(base, ov)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := b.Mirror(openAt(t, otherDir), "beta", op, 0); err != nil || n != 1 {
		t.Fatalf("other directory setup: %d (%v)", n, err)
	}
	checkOther := func(t *testing.T) {
		t.Helper()
		db, err := xOpen(otherDir)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		r, err := db.Read(b.Key)
		if err != nil || r.Version != 1 || !bytes.Equal(r.Value, op) {
			t.Fatalf("other directory changed: version=%d err=%v", r.Version, err)
		}
	}

	type scenario struct {
		name   string
		prior  bool // directory starts with p0 at version 1
		exp    uint64
		data   [2][]byte
		views  [2]b.View
		same   bool
		newVer uint64
	}
	scenarios := []scenario{
		{name: "empty-first-copy-different", exp: 0, data: [2][]byte{pa, pb}, views: [2]b.View{va, vb}, newVer: 1},
		{name: "same-version-same-content", prior: true, exp: 1, data: [2][]byte{pa, bytes.Clone(pa)}, views: [2]b.View{va, va}, same: true, newVer: 2},
		{name: "same-version-different-content", prior: true, exp: 1, data: [2][]byte{pa, pb}, views: [2]b.View{va, vb}, newVer: 2},
	}
	const rounds = 20
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			wins, conflicts, both := 0, 0, 0
			for round := 0; round < rounds; round++ {
				dir := t.TempDir()
				if sc.prior {
					db, err := xOpen(dir)
					if err != nil {
						t.Fatal(err)
					}
					if n, err := b.Mirror(db, "alpha", p0, 0); err != nil || n != 1 {
						t.Fatalf("setup: %d (%v)", n, err)
					}
					db.Close()
				}
				arrived := make(chan uint64, 2)
				release := make(chan struct{})
				var got [2]result
				var stores [2]records.Store
				var wg sync.WaitGroup
				for i := 0; i < 2; i++ {
					db, err := xOpen(dir)
					if err != nil {
						t.Fatal(err)
					}
					stores[i] = db
					g := &xGate{Store: db, arrived: arrived, release: release}
					in := sc.data[i]
					wg.Add(1)
					go func() {
						defer wg.Done()
						got[i].n, got[i].e = b.Mirror(g, "alpha", in, sc.exp)
					}()
				}
				for i := 0; i < 2; i++ {
					select {
					case v := <-arrived:
						if v != sc.exp {
							t.Fatalf("round %d: a caller read version %d, want %d", round, v, sc.exp)
						}
					case <-time.After(30 * time.Second): // safety net only; ordering uses channels
						close(release)
						t.Fatalf("round %d: callers did not both read", round)
					}
				}
				close(release)
				done := make(chan struct{})
				go func() { wg.Wait(); close(done) }()
				select {
				case <-done:
				case <-time.After(30 * time.Second):
					t.Fatalf("round %d: callers did not finish (possible deadlock)", round)
				}
				for _, db := range stores {
					if err := db.Close(); err != nil {
						t.Fatal(err)
					}
				}
				winner := -1
				okCount := 0
				for i, r := range got {
					switch {
					case r.e == nil && r.n == sc.newVer:
						okCount++
						if winner < 0 {
							winner = i
						}
					case errors.Is(r.e, records.ErrConflict) && r.n == 0:
						conflicts++
					default:
						t.Fatalf("round %d caller %d: unexpected %d (%v)", round, i, r.n, r.e)
					}
				}
				if sc.same {
					if okCount != 2 {
						t.Fatalf("round %d: identical content should succeed for both, got %+v", round, got)
					}
					both++
				} else if okCount != 1 {
					t.Fatalf("round %d: want exactly one winner, got %+v", round, got)
				}
				wins++
				db, err := xOpen(dir)
				if err != nil {
					t.Fatal(err)
				}
				r, err := db.Read(b.Key)
				if err != nil || r.Version != sc.newVer || !bytes.Equal(r.Value, sc.data[winner]) {
					db.Close()
					t.Fatalf("round %d: stored version=%d err=%v; loser may have overwritten winner", round, r.Version, err)
				}
				if v, n, err := b.Preview(db, "alpha"); err != nil || n != sc.newVer || !reflect.DeepEqual(v, sc.views[winner]) {
					db.Close()
					t.Fatalf("round %d: preview after reopen differs (%d %v)", round, n, err)
				}
				db.Close()
				checkOther(t)
			}
			t.Logf("%s: rounds=%d rounds-with-winner=%d both-succeeded=%d conflicts=%d final-version=%d", sc.name, rounds, wins, both, conflicts, sc.newVer)
		})
	}
}

// ---------- 3. injected faults outside the Store ----------

type xFault struct {
	b.Store
	readFail     func(n int) error
	beforeUpdate func()
	createErr    error
	updateErr    error
	notDurable   bool
	reads        int
	creates      int
	updates      int
	applied      int
}

func (f *xFault) Read(k string) (records.Record, error) {
	f.reads++
	if f.readFail != nil {
		if e := f.readFail(f.reads); e != nil {
			return records.Record{}, e
		}
	}
	return f.Store.Read(k)
}

func (f *xFault) Create(k string, p []byte) (records.Record, error) {
	f.creates++
	if f.createErr != nil {
		return records.Record{}, f.createErr
	}
	r, e := f.Store.Create(k, p)
	if e == nil {
		f.applied++
		if f.notDurable {
			e = fmt.Errorf("%w: %w", records.ErrNotDurable, errXSync)
		}
	}
	return r, e
}

func (f *xFault) Update(k string, v uint64, fn func([]byte) ([]byte, error)) (records.Record, error) {
	f.updates++
	if f.updateErr != nil {
		return records.Record{}, f.updateErr
	}
	if f.beforeUpdate != nil {
		f.beforeUpdate()
	}
	r, e := f.Store.Update(k, v, fn)
	if e == nil {
		f.applied++
		if f.notDurable {
			e = fmt.Errorf("%w: %w", records.ErrNotDurable, errXSync)
		}
	}
	return r, e
}

func (f *xFault) writes() int { return f.creates + f.updates }

func TestExtraFaults(t *testing.T) {
	base := fixture(t, "old")
	fv := xFixtureView(t)
	build := func(t *testing.T, label string) []byte {
		t.Helper()
		p, err := xBuild(base, xVariant{space: "alpha", label: label, chosen: "item-01", big: "9007199254740993"})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := build(t, "沿海观测")
	q := build(t, "林间")
	pView := xWantView(fv, xVariant{label: "沿海观测", chosen: "item-01"})

	// stored reopens the directory and reports what is really on disk.
	stored := func(t *testing.T, dir string) (records.Record, error) {
		t.Helper()
		db, err := xOpen(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		return db.Read(b.Key)
	}
	want := func(t *testing.T, dir string, data []byte, ver uint64) {
		t.Helper()
		r, err := stored(t, dir)
		if ver == 0 {
			if !errors.Is(err, records.ErrMissing) {
				t.Fatalf("expected nothing written, got version=%d err=%v", r.Version, err)
			}
			return
		}
		if err != nil || r.Version != ver || !bytes.Equal(r.Value, data) {
			t.Fatalf("on disk: version=%d err=%v, want version %d", r.Version, err, ver)
		}
	}
	seed := func(t *testing.T, data []byte) string {
		t.Helper()
		dir := t.TempDir()
		db, err := xOpen(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if n, err := b.Mirror(db, "alpha", data, 0); err != nil || n != 1 {
			t.Fatalf("seed: %d (%v)", n, err)
		}
		return dir
	}
	mirror := func(t *testing.T, s b.Store, data []byte, exp uint64) (uint64, error) {
		t.Helper()
		orig := bytes.Clone(data)
		n, err := b.Mirror(s, "alpha", data, exp)
		if !bytes.Equal(orig, data) {
			t.Fatal("source mutated")
		}
		t.Logf("mirror expected=%d -> version=%d err=%s", exp, n, xErrName(err))
		return n, err
	}

	t.Run("read-fails-empty-dir", func(t *testing.T) {
		dir := t.TempDir()
		f := &xFault{Store: openAt(t, dir), readFail: func(int) error { return errXIO }}
		if n, err := mirror(t, f, p, 0); n != 0 || !errors.Is(err, errXIO) {
			t.Fatalf("got %d (%v)", n, err)
		}
		if f.writes() != 0 {
			t.Fatalf("writes=%d", f.writes())
		}
		want(t, dir, nil, 0)
	})
	t.Run("read-fails-existing", func(t *testing.T) {
		dir := seed(t, p)
		f := &xFault{Store: openAt(t, dir), readFail: func(int) error { return errXIO }}
		if n, err := mirror(t, f, q, 1); n != 0 || !errors.Is(err, errXIO) {
			t.Fatalf("got %d (%v)", n, err)
		}
		if f.writes() != 0 {
			t.Fatalf("writes=%d", f.writes())
		}
		want(t, dir, p, 1)
	})
	t.Run("read-reports-missing-but-mirror-exists", func(t *testing.T) {
		dir := seed(t, p)
		f := &xFault{Store: openAt(t, dir), readFail: func(n int) error {
			if n == 1 {
				return fmt.Errorf("stale listing: %w", records.ErrMissing)
			}
			return nil
		}}
		if n, err := mirror(t, f, q, 0); n != 0 || !errors.Is(err, records.ErrConflict) {
			t.Fatalf("different bytes: got %d (%v)", n, err)
		}
		if f.applied != 0 {
			t.Fatalf("applied writes=%d", f.applied)
		}
		want(t, dir, p, 1)
		f.reads = 0
		if n, err := mirror(t, f, p, 0); n != 1 || err != nil {
			t.Fatalf("same bytes: got %d (%v)", n, err)
		}
		if f.applied != 0 {
			t.Fatalf("applied writes=%d", f.applied)
		}
		want(t, dir, p, 1)
	})
	t.Run("read-fails-after-update-conflict", func(t *testing.T) {
		dir := seed(t, p)
		db := openAt(t, dir)
		other := build(t, "平原")
		f := &xFault{Store: db,
			beforeUpdate: func() { // another writer commits first
				if _, err := db.Update(b.Key, 1, func([]byte) ([]byte, error) { return other, nil }); err != nil {
					t.Fatal(err)
				}
			},
			readFail: func(n int) error {
				if n >= 2 {
					return errXIO
				}
				return nil
			}}
		if n, err := mirror(t, f, q, 1); n != 0 || !errors.Is(err, errXIO) {
			t.Fatalf("got %d (%v)", n, err)
		}
		if f.applied != 0 || f.updates != 1 {
			t.Fatalf("updates=%d applied=%d", f.updates, f.applied)
		}
		want(t, dir, other, 2)
	})
	t.Run("create-fails-before-write", func(t *testing.T) {
		dir := t.TempDir()
		f := &xFault{Store: openAt(t, dir), createErr: errXDisk}
		if n, err := mirror(t, f, p, 0); n != 0 || !errors.Is(err, errXDisk) {
			t.Fatalf("got %d (%v)", n, err)
		}
		if f.creates != 1 || f.applied != 0 {
			t.Fatalf("creates=%d applied=%d", f.creates, f.applied)
		}
		want(t, dir, nil, 0) // not written
	})
	t.Run("update-fails-before-write", func(t *testing.T) {
		dir := seed(t, p)
		f := &xFault{Store: openAt(t, dir), updateErr: errXDisk}
		if n, err := mirror(t, f, q, 1); n != 0 || !errors.Is(err, errXDisk) {
			t.Fatalf("got %d (%v)", n, err)
		}
		if f.updates != 1 || f.applied != 0 {
			t.Fatalf("updates=%d applied=%d", f.updates, f.applied)
		}
		want(t, dir, p, 1) // not written
	})
	t.Run("create-written-not-durable", func(t *testing.T) {
		dir := t.TempDir()
		db := openAt(t, dir)
		f := &xFault{Store: db, notDurable: true}
		if n, err := mirror(t, f, p, 0); n != 0 || !errors.Is(err, records.ErrNotDurable) {
			t.Fatalf("got %d (%v)", n, err)
		}
		if f.creates != 1 || f.updates != 0 || f.applied != 1 {
			t.Fatalf("creates=%d updates=%d applied=%d", f.creates, f.updates, f.applied)
		}
		want(t, dir, p, 1) // possibly written: visible now
		plain := &xFault{Store: db}
		for _, exp := range []uint64{0, 1} {
			if n, err := mirror(t, plain, p, exp); n != 1 || err != nil {
				t.Fatalf("replay expected=%d: %d (%v)", exp, n, err)
			}
		}
		if plain.writes() != 0 {
			t.Fatalf("replay rewrote: writes=%d", plain.writes())
		}
	})
	t.Run("update-written-not-durable", func(t *testing.T) {
		dir := seed(t, p)
		db := openAt(t, dir)
		f := &xFault{Store: db, notDurable: true}
		if n, err := mirror(t, f, q, 1); n != 0 || !errors.Is(err, records.ErrNotDurable) {
			t.Fatalf("got %d (%v)", n, err)
		}
		if f.creates != 0 || f.updates != 1 || f.applied != 1 {
			t.Fatalf("creates=%d updates=%d applied=%d", f.creates, f.updates, f.applied)
		}
		want(t, dir, q, 2) // possibly written: visible now
		plain := &xFault{Store: db}
		for _, exp := range []uint64{1, 2} {
			if n, err := mirror(t, plain, q, exp); n != 2 || err != nil {
				t.Fatalf("replay expected=%d: %d (%v)", exp, n, err)
			}
		}
		if n, err := mirror(t, plain, q, 3); n != 0 || !errors.Is(err, records.ErrConflict) {
			t.Fatalf("future version: %d (%v)", n, err)
		}
		if plain.writes() != 0 {
			t.Fatalf("replay rewrote: writes=%d", plain.writes())
		}
	})
	t.Run("size-exactly-max", func(t *testing.T) {
		exact := xPadTo(p, records.MaxValue)
		exactQ := xPadTo(q, records.MaxValue)
		if len(exact) != records.MaxValue || len(exactQ) != records.MaxValue {
			t.Fatalf("built %d/%d bytes", len(exact), len(exactQ))
		}
		if v, err := b.Legacy("alpha", exact); err != nil || !reflect.DeepEqual(v, pView) {
			t.Fatalf("legacy on exact size: %v", err)
		}
		dir := t.TempDir()
		f := &xFault{Store: openAt(t, dir)}
		if n, err := mirror(t, f, exact, 0); n != 1 || err != nil {
			t.Fatalf("create exact: %d (%v)", n, err)
		}
		if n, err := mirror(t, f, exactQ, 1); n != 2 || err != nil {
			t.Fatalf("update exact: %d (%v)", n, err)
		}
		if f.writes() != 2 {
			t.Fatalf("writes=%d", f.writes())
		}
		want(t, dir, exactQ, 2)
		db, err := xOpen(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, n, err := b.Preview(db, "alpha"); err != nil || n != 2 {
			t.Fatalf("preview exact after reopen: %d (%v)", n, err)
		}
	})
	t.Run("size-one-over-max", func(t *testing.T) {
		over := xPadTo(q, records.MaxValue+1)
		if len(over) != records.MaxValue+1 {
			t.Fatalf("built %d bytes", len(over))
		}
		if _, err := b.Legacy("alpha", over); !errors.Is(err, records.ErrSize) {
			t.Fatalf("legacy: %v", err)
		}
		empty := t.TempDir()
		fe := &xFault{Store: openAt(t, empty)}
		if n, err := mirror(t, fe, over, 0); n != 0 || !errors.Is(err, records.ErrSize) {
			t.Fatalf("empty dir: %d (%v)", n, err)
		}
		dir := seed(t, p)
		f := &xFault{Store: openAt(t, dir)}
		if n, err := mirror(t, f, over, 1); n != 0 || !errors.Is(err, records.ErrSize) {
			t.Fatalf("existing dir: %d (%v)", n, err)
		}
		if f.writes()+fe.writes() != 0 || f.reads+fe.reads != 0 {
			t.Fatalf("I/O before rejecting: reads=%d writes=%d", f.reads+fe.reads, f.writes()+fe.writes())
		}
		want(t, empty, nil, 0)
		want(t, dir, p, 1)
	})
	t.Run("mirror-closed-source-still-readable", func(t *testing.T) {
		dir := seed(t, p)
		db, err := xOpen(dir)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		if n, err := mirror(t, db, q, 1); n != 0 || !errors.Is(err, records.ErrClosed) {
			t.Fatalf("closed mirror: %d (%v)", n, err)
		}
		if _, _, err := b.Preview(db, "alpha"); !errors.Is(err, records.ErrClosed) {
			t.Fatalf("closed preview: %v", err)
		}
		if v, err := b.Legacy("alpha", p); err != nil || !reflect.DeepEqual(v, pView) {
			t.Fatalf("source read: %v", err)
		}
		want(t, dir, p, 1)
	})
	t.Run("mirror-damaged-source-still-readable", func(t *testing.T) {
		dir := seed(t, p)
		path := filepath.Join(dir, "row-"+b.Key+".dat")
		garbage := []byte("not a record")
		if err := os.WriteFile(path, garbage, 0o600); err != nil {
			t.Fatal(err)
		}
		f := &xFault{Store: openAt(t, dir)}
		_, n, perr := b.Preview(f, "alpha")
		if perr == nil || n != 0 {
			t.Fatalf("preview of damaged mirror reported %d (%v)", n, perr)
		}
		t.Logf("preview of damaged mirror: %s", xErrName(perr))
		for _, c := range []struct {
			data []byte
			exp  uint64
		}{{q, 1}, {p, 0}, {p, 1}} {
			if n, err := mirror(t, f, c.data, c.exp); err == nil || n != 0 {
				t.Fatalf("damaged mirror accepted a write: %d (%v)", n, err)
			}
		}
		if f.applied != 0 {
			t.Fatalf("applied writes=%d", f.applied)
		}
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, garbage) {
			t.Fatalf("damaged mirror file changed (err=%v)", err)
		}
		if v, err := b.Legacy("alpha", p); err != nil || !reflect.DeepEqual(v, pView) {
			t.Fatalf("source read: %v", err)
		}
	})
	t.Run("mirror-of-other-space", func(t *testing.T) {
		dir := t.TempDir()
		db := openAt(t, dir)
		beta, err := xBuild(base, xVariant{space: "beta", label: "远山观测", chosen: "item-02", big: "1"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Create(b.Key, beta); err != nil {
			t.Fatal(err)
		}
		f := &xFault{Store: db}
		if _, _, err := b.Preview(f, "alpha"); !errors.Is(err, b.ErrScope) {
			t.Fatalf("preview: %v", err)
		}
		for _, exp := range []uint64{0, 1} {
			if n, err := mirror(t, f, p, exp); n != 0 || !errors.Is(err, b.ErrScope) {
				t.Fatalf("expected=%d: %d (%v)", exp, n, err)
			}
		}
		if f.writes() != 0 {
			t.Fatalf("writes=%d", f.writes())
		}
		want(t, dir, beta, 1)
	})
	xInputChecks(t)
}

// ---------- input rules decided by the user on 2026-12-14 ----------
//
// 1. key and chosen must be rejected with ErrInvalid when their JSON text
//    holds an unpaired UTF-16 surrogate escape. Valid characters, emoji
//    (literal or as an escaped pair) and a genuine U+FFFD must be kept.
// 2. chosen stays required. Explicit null means nothing is chosen; a missing
//    field is ErrInvalid.
//
// The oracle below judges each whole string with its own small decoder
// (xDecode), never with Legacy, encoding/json or unicode/utf16. A piece's
// bad flag only says how the piece was generated: two pieces that are bad on
// their own, such as a high escape followed by a low escape, can together
// spell one valid character.

type xPiece struct {
	raw  string // text placed between the JSON quotes
	want string // what the piece reads as on its own (documentation only)
	bad  bool   // on its own, holds an unpaired surrogate escape
}

// xU writes a JSON unicode escape: a backslash, the letter u and four hex digits.
func xU(hex string) string { return "\\" + "u" + hex }

func xGoodPieces() []xPiece {
	return []xPiece{
		{raw: "a", want: "a"},
		{raw: "item", want: "item"},
		{raw: "观", want: "观"},
		{raw: "😀", want: "😀"},
		{raw: xU("d83d") + xU("de00"), want: "😀"},
		{raw: xU("D83D") + xU("DE00"), want: "😀"},
		{raw: string(rune(0xFFFD)), want: string(rune(0xFFFD))},
		{raw: xU("fffd"), want: string(rune(0xFFFD))},
		{raw: xU("0041"), want: "A"},
		{raw: "\\" + `"`, want: `"`},
		{raw: "👩" + string(rune(0x200d)) + "💻", want: "👩" + string(rune(0x200d)) + "💻"},
	}
}

// xEquivalent returns another valid spelling of the same piece when one exists.
func xEquivalent(pc xPiece) xPiece {
	fffd := string(rune(0xFFFD))
	switch pc.raw {
	case "😀":
		return xPiece{raw: xU("d83d") + xU("de00"), want: pc.want}
	case xU("d83d") + xU("de00"), xU("D83D") + xU("DE00"):
		return xPiece{raw: "😀", want: pc.want}
	case fffd:
		return xPiece{raw: xU("fffd"), want: pc.want}
	case xU("fffd"):
		return xPiece{raw: fffd, want: pc.want}
	case "a":
		return xPiece{raw: xU("0061"), want: "a"}
	}
	return pc
}

func xBadPiece(rng *rand.Rand) xPiece {
	high := func() string { return xU(fmt.Sprintf("%04x", 0xd800+rng.IntN(0x400))) }
	low := func() string { return xU(fmt.Sprintf("%04X", 0xdc00+rng.IntN(0x400))) }
	switch rng.IntN(5) {
	case 0:
		return xPiece{raw: high(), bad: true}
	case 1:
		return xPiece{raw: low(), bad: true}
	case 2:
		return xPiece{raw: low() + high(), bad: true} // reversed pair
	case 3:
		return xPiece{raw: high() + xU("0041"), bad: true}
	}
	return xPiece{raw: high() + "a", bad: true}
}

type xIdent struct {
	pieces []xPiece
}

func (id xIdent) raw() string {
	var b strings.Builder
	for _, p := range id.pieces {
		b.WriteString(p.raw)
	}
	return b.String()
}

// decoded is what a correct reader makes of the whole string; ok is false
// when it holds a surrogate escape outside a high-low pair.
func (id xIdent) decoded() (string, bool) { return xDecode(id.raw()) }

// xDecode reads JSON string text (between the quotes) on its own terms. It
// pairs a high escape with a low escape that follows it directly, whatever
// pieces they came from, and reports any other surrogate escape as invalid.
func xDecode(raw string) (string, bool) {
	var out strings.Builder
	hex := func(i int) (rune, bool) {
		if i+6 > len(raw) || raw[i] != '\\' || raw[i+1] != 'u' {
			return 0, false
		}
		var r rune
		for _, c := range raw[i+2 : i+6] {
			d := strings.IndexRune("0123456789abcdef", unicode.ToLower(c))
			if d < 0 {
				return 0, false
			}
			r = r*16 + rune(d)
		}
		return r, true
	}
	simple := map[byte]string{'"': `"`, '\\': `\`, '/': "/", 'b': "\b", 'f': "\f", 'n': "\n", 'r': "\r", 't': "\t"}
	for i := 0; i < len(raw); {
		if raw[i] != '\\' {
			out.WriteByte(raw[i])
			i++
			continue
		}
		if i+1 >= len(raw) {
			return "", false
		}
		if t, ok := simple[raw[i+1]]; ok {
			out.WriteString(t)
			i += 2
			continue
		}
		u, ok := hex(i)
		if !ok {
			return "", false
		}
		i += 6
		switch {
		case u >= 0xDC00 && u <= 0xDFFF:
			return "", false
		case u >= 0xD800 && u <= 0xDBFF:
			low, ok := hex(i)
			if !ok || low < 0xDC00 || low > 0xDFFF {
				return "", false
			}
			i += 6
			out.WriteRune(0x10000 + (u-0xD800)<<10 + (low - 0xDC00))
		default:
			out.WriteRune(u)
		}
	}
	return out.String(), true
}

const (
	xChosenMissing = iota
	xChosenNull
	xChosenString
)

type xListCase struct {
	space      string
	keys       []xIdent
	chosenMode int
	chosen     xIdent
	order      []int  // order of top-level fields
	decoy      bool   // a nested "chosen" inside an unknown field
	dupChosen  bool   // chosen written twice at top level
	ws         string // whitespace between tokens
}

func (c xListCase) bytes() []byte {
	var items []string
	for i, k := range c.keys {
		items = append(items, fmt.Sprintf(`{"key":%s"%s",%s"no":"%d","title":"t%d","note":"","inactive":false}`, c.ws, k.raw(), c.ws, i+1, i))
	}
	fields := []string{
		`"schema":` + c.ws + `1`,
		`"space":` + c.ws + `"` + c.space + `"`,
		`"items":` + c.ws + `[` + strings.Join(items, ","+c.ws) + `]`,
		`"optionalData":{"exact":9007199254740993}`,
	}
	if c.decoy {
		fields = append(fields, `"meta":{"chosen":null}`)
	}
	switch c.chosenMode {
	case xChosenNull:
		fields = append(fields, `"chosen":`+c.ws+`null`)
	case xChosenString:
		fields = append(fields, `"chosen":`+c.ws+`"`+c.chosen.raw()+`"`)
	}
	if c.dupChosen {
		fields = append(fields, `"chosen":null`)
	}
	ordered := make([]string, 0, len(fields))
	for _, i := range c.order {
		if i < len(fields) {
			ordered = append(ordered, fields[i])
		}
	}
	for i := range fields {
		found := false
		for _, j := range c.order {
			if i == j {
				found = true
			}
		}
		if !found {
			ordered = append(ordered, fields[i])
		}
	}
	return []byte("{" + c.ws + strings.Join(ordered, ","+c.ws) + c.ws + "}")
}

// oracle returns the expected ids and current item, or ok=false for ErrInvalid.
func (c xListCase) oracle() (ids []string, current *string, ok bool) {
	seen := map[string]bool{}
	for _, k := range c.keys {
		id, valid := k.decoded()
		if !valid || strings.TrimSpace(id) == "" || seen[id] {
			return nil, nil, false
		}
		seen[id] = true
		ids = append(ids, id)
	}
	if c.dupChosen {
		return nil, nil, false
	}
	switch c.chosenMode {
	case xChosenMissing:
		return nil, nil, false
	case xChosenString:
		w, valid := c.chosen.decoded()
		if !valid || !seen[w] {
			return nil, nil, false
		}
		current = &w
	}
	return ids, current, true
}

// check compares Legacy with the oracle and describes any mismatch.
func (c xListCase) check() string {
	in := c.bytes()
	v, err := b.Legacy(c.space, in)
	ids, cur, ok := c.oracle()
	if !ok {
		if !errors.Is(err, b.ErrInvalid) {
			got := make([]string, 0, len(v.Rows))
			for _, r := range v.Rows {
				got = append(got, fmt.Sprintf("%+q", r.ID))
			}
			gc := "null"
			if v.Current != nil {
				gc = fmt.Sprintf("%+q", *v.Current)
			}
			return fmt.Sprintf("want ErrInvalid, got err=%v ids=%v current=%s", err, got, gc)
		}
		return ""
	}
	if err != nil {
		return fmt.Sprintf("want accepted, got %v", err)
	}
	if len(v.Rows) != len(ids) {
		return fmt.Sprintf("want %d rows, got %d", len(ids), len(v.Rows))
	}
	for i, r := range v.Rows {
		if r.ID != ids[i] {
			return fmt.Sprintf("row %d id %+q, want %+q", i, r.ID, ids[i])
		}
	}
	if (cur == nil) != (v.Current == nil) || (cur != nil && *cur != *v.Current) {
		return "current item differs from the expected one"
	}
	return ""
}

func xPropertyRun(t *testing.T, name string, seeds []uint64, n int, gen func(*rand.Rand) xListCase) {
	t.Helper()
	total, rejects, accepts := 0, 0, 0
	var failures []string
	var smallest []byte
	smallMsg := ""
	for _, seed := range seeds {
		rng := rand.New(rand.NewPCG(seed, seed^0x5bd1e995))
		for i := 0; i < n; i++ {
			c := gen(rng)
			total++
			if _, _, ok := c.oracle(); ok {
				accepts++
			} else {
				rejects++
			}
			if msg := c.check(); msg != "" {
				in := c.bytes()
				if len(failures) < 3 {
					failures = append(failures, fmt.Sprintf("seed %d case %d: %s\n    input: %s", seed, i, msg, in))
				}
				if smallest == nil || len(in) < len(smallest) {
					smallest, smallMsg = in, fmt.Sprintf("seed %d case %d: %s", seed, i, msg)
				}
			}
		}
	}
	bad := 0
	if smallest != nil {
		// count all failures again cheaply for the summary
		for _, seed := range seeds {
			rng := rand.New(rand.NewPCG(seed, seed^0x5bd1e995))
			for i := 0; i < n; i++ {
				if gen(rng).check() != "" {
					bad++
				}
			}
		}
	}
	t.Logf("%s: seeds=%v cases=%d expected-accept=%d expected-reject=%d mismatches=%d", name, seeds, total, accepts, rejects, bad)
	if smallest != nil {
		t.Errorf("%s: %d of %d cases break the rule; first ones:\n  %s\nsmallest counterexample (%s):\n    %s",
			name, bad, total, strings.Join(failures, "\n  "), smallMsg, smallest)
	}
}

func xRandIdent(rng *rand.Rand, badChance int) xIdent {
	good := xGoodPieces()
	n := 1 + rng.IntN(3)
	var id xIdent
	for i := 0; i < n; i++ {
		if rng.IntN(100) < badChance {
			id.pieces = append(id.pieces, xBadPiece(rng))
		} else {
			id.pieces = append(id.pieces, good[rng.IntN(len(good))])
		}
	}
	return id
}

func xRandOrder(rng *rand.Rand) []int {
	o := rng.Perm(7)
	return o
}

func xInputChecks(t *testing.T) {
	seeds := []uint64{20261214, 7, 424242}
	wsChoices := []string{"", " ", "\n  "}

	t.Run("input-surrogate-property", func(t *testing.T) {
		xPropertyRun(t, "surrogates in key and chosen", seeds, 200, func(rng *rand.Rand) xListCase {
			c := xListCase{space: "alpha", order: xRandOrder(rng), ws: wsChoices[rng.IntN(len(wsChoices))]}
			for n := 1 + rng.IntN(3); len(c.keys) < n; {
				c.keys = append(c.keys, xRandIdent(rng, 20))
			}
			c.chosenMode = []int{xChosenNull, xChosenString, xChosenString, xChosenString}[rng.IntN(4)]
			if c.chosenMode == xChosenString {
				ref := c.keys[rng.IntN(len(c.keys))]
				switch rng.IntN(4) {
				case 0: // same spelling
					c.chosen = ref
				case 1: // equivalent valid spelling of the same string
					for _, p := range ref.pieces {
						c.chosen.pieces = append(c.chosen.pieces, xEquivalent(p))
					}
				case 2: // a lone surrogate that a lossy reader would turn into U+FFFD
					c.chosen = xIdent{pieces: []xPiece{xBadPiece(rng)}}
				default:
					c.chosen = xRandIdent(rng, 20)
				}
			}
			return c
		})
	})

	t.Run("input-surrogate-repro", func(t *testing.T) {
		ident := func(ps ...xPiece) xIdent { return xIdent{pieces: ps} }
		hi := xPiece{raw: xU("d800"), bad: true}
		hi2 := xPiece{raw: xU("dbff"), bad: true}
		lo := xPiece{raw: xU("dfff"), bad: true}
		fffd := xPiece{raw: string(rune(0xFFFD)), want: string(rune(0xFFFD))}
		fffdEsc := xPiece{raw: xU("fffd"), want: string(rune(0xFFFD))}
		emojiEsc := xPiece{raw: xU("d83d") + xU("de00"), want: "😀"}
		emoji := xPiece{raw: "😀", want: "😀"}
		cases := []struct {
			name string
			c    xListCase
		}{
			{"lone-high-key", xListCase{keys: []xIdent{ident(hi)}, chosenMode: xChosenNull}},
			{"lone-low-key", xListCase{keys: []xIdent{ident(lo)}, chosenMode: xChosenNull}},
			{"lone-key-chosen-by-fffd", xListCase{keys: []xIdent{ident(hi)}, chosenMode: xChosenString, chosen: ident(fffdEsc)}},
			{"fffd-key-chosen-by-lone", xListCase{keys: []xIdent{ident(fffd)}, chosenMode: xChosenString, chosen: ident(hi)}},
			{"two-different-lone-keys", xListCase{keys: []xIdent{ident(hi), ident(hi2)}, chosenMode: xChosenNull}},
			{"lone-chosen-no-match", xListCase{keys: []xIdent{ident(xPiece{raw: "a", want: "a"})}, chosenMode: xChosenString, chosen: ident(hi)}},
			{"keep-emoji-escaped-key-literal-chosen", xListCase{keys: []xIdent{ident(emojiEsc)}, chosenMode: xChosenString, chosen: ident(emoji)}},
			{"keep-genuine-fffd", xListCase{keys: []xIdent{ident(fffd)}, chosenMode: xChosenString, chosen: ident(fffdEsc)}},
			{"keep-chinese-and-zwj", xListCase{keys: []xIdent{ident(xPiece{raw: "观", want: "观"}), ident(xPiece{raw: "👩" + string(rune(0x200d)) + "💻", want: "👩" + string(rune(0x200d)) + "💻"})}, chosenMode: xChosenNull}},
		}
		for _, tc := range cases {
			tc.c.space = "alpha"
			t.Run(tc.name, func(t *testing.T) {
				if msg := tc.c.check(); msg != "" {
					t.Errorf("%s\n    input: %s", msg, tc.c.bytes())
				}
			})
		}
		t.Run("mirror-must-not-store-lone-key", func(t *testing.T) {
			dir := t.TempDir()
			db := openAt(t, dir)
			in := xListCase{space: "alpha", keys: []xIdent{ident(hi)}, chosenMode: xChosenNull}.bytes()
			n, err := b.Mirror(db, "alpha", in, 0)
			r, rerr := db.Read(b.Key)
			if n != 0 || !errors.Is(err, b.ErrInvalid) || !errors.Is(rerr, records.ErrMissing) {
				t.Errorf("want ErrInvalid and nothing stored, got version=%d err=%v; stored version=%d read err=%v\n    input: %s", n, err, r.Version, rerr, in)
			}
		})
	})

	t.Run("input-chosen-required-property", func(t *testing.T) {
		good := xGoodPieces()
		xPropertyRun(t, "chosen required, null allowed", seeds, 200, func(rng *rand.Rand) xListCase {
			c := xListCase{space: "alpha", order: xRandOrder(rng), ws: wsChoices[rng.IntN(len(wsChoices))], decoy: rng.IntN(3) == 0}
			for n := rng.IntN(4); len(c.keys) < n; {
				c.keys = append(c.keys, xIdent{pieces: []xPiece{good[rng.IntN(len(good))], {raw: fmt.Sprint(len(c.keys)), want: fmt.Sprint(len(c.keys))}}})
			}
			c.chosenMode = rng.IntN(3)
			if c.chosenMode == xChosenString {
				if len(c.keys) > 0 && rng.IntN(4) > 0 {
					c.chosen = c.keys[rng.IntN(len(c.keys))]
				} else {
					c.chosen = xIdent{pieces: []xPiece{{raw: "absent", want: "absent"}}}
				}
			}
			c.dupChosen = c.chosenMode != xChosenMissing && rng.IntN(10) == 0
			return c
		})
	})

	t.Run("input-chosen-required-repro", func(t *testing.T) {
		key := xIdent{pieces: []xPiece{{raw: "item-01", want: "item-01"}}}
		missing := xListCase{space: "alpha", keys: []xIdent{key}, chosenMode: xChosenMissing}
		null := xListCase{space: "alpha", keys: []xIdent{key}, chosenMode: xChosenNull}
		decoy := xListCase{space: "alpha", keys: []xIdent{key}, chosenMode: xChosenMissing, decoy: true}
		emptyMissing := xListCase{space: "alpha", chosenMode: xChosenMissing}
		for name, c := range map[string]xListCase{"missing": missing, "explicit-null": null, "only-nested-chosen": decoy, "empty-list-missing": emptyMissing} {
			t.Run(name, func(t *testing.T) {
				if msg := c.check(); msg != "" {
					t.Errorf("%s\n    input: %s", msg, c.bytes())
				}
			})
		}
		t.Run("mirror-refuses-missing-and-keeps-stored", func(t *testing.T) {
			dir := t.TempDir()
			db := openAt(t, dir)
			if n, err := b.Mirror(db, "alpha", missing.bytes(), 0); n != 0 || !errors.Is(err, b.ErrInvalid) {
				t.Fatalf("missing chosen on empty dir: %d (%v)", n, err)
			}
			if _, err := db.Read(b.Key); !errors.Is(err, records.ErrMissing) {
				t.Fatalf("something was stored: %v", err)
			}
			if n, err := b.Mirror(db, "alpha", null.bytes(), 0); n != 1 || err != nil {
				t.Fatalf("explicit null: %d (%v)", n, err)
			}
			if v, _, err := b.Preview(db, "alpha"); err != nil || v.Current != nil {
				t.Fatalf("explicit null preview: %v", err)
			}
			if n, err := b.Mirror(db, "alpha", missing.bytes(), 1); n != 0 || !errors.Is(err, b.ErrInvalid) {
				t.Fatalf("missing chosen over a stored copy: %d (%v)", n, err)
			}
			r, err := db.Read(b.Key)
			if err != nil || r.Version != 1 || !bytes.Equal(r.Value, null.bytes()) {
				t.Fatalf("stored copy changed: version=%d err=%v", r.Version, err)
			}
		})
		t.Run("stored-copy-missing-chosen-is-not-empty-selection", func(t *testing.T) {
			dir := t.TempDir()
			db := openAt(t, dir)
			damaged := missing.bytes()
			if _, err := db.Create(b.Key, damaged); err != nil {
				t.Fatal(err)
			}
			if _, n, err := b.Preview(db, "alpha"); n != 0 || !errors.Is(err, b.ErrInvalid) {
				t.Fatalf("preview of stored copy without chosen: %d (%v)", n, err)
			}
			for _, exp := range []uint64{0, 1} {
				if n, err := b.Mirror(db, "alpha", null.bytes(), exp); n != 0 || !errors.Is(err, b.ErrInvalid) {
					t.Fatalf("overwrite expected=%d: %d (%v)", exp, n, err)
				}
			}
			r, err := db.Read(b.Key)
			if err != nil || r.Version != 1 || !bytes.Equal(r.Value, damaged) {
				t.Fatalf("stored copy changed: version=%d err=%v", r.Version, err)
			}
		})
	})
}
