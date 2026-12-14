package bridge_test

import (
	"bytes"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/Lee-xeo/Claude-Cage/internal/records"
	b "github.com/Lee-xeo/Claude-Cage/internal/records/bridge"
)

// These arguments are JSON literals, before any decoder can change them.
func boundaryList(owner, id, chosen string) []byte {
	return []byte(fmt.Sprintf(`{"schema":1,"space":%s,"items":[{"key":%s,"no":"01","title":"t","note":"","inactive":false}],"chosen":%s}`, owner, id, chosen))
}

type boundaryCount struct {
	b.Store
	calls int
}

func (s *boundaryCount) Read(k string) (records.Record, error) { s.calls++; return s.Store.Read(k) }
func (s *boundaryCount) Create(k string, p []byte) (records.Record, error) {
	s.calls++
	return s.Store.Create(k, p)
}
func (s *boundaryCount) Update(k string, v uint64, f func([]byte) ([]byte, error)) (records.Record, error) {
	s.calls++
	return s.Store.Update(k, v, f)
}

func TestIdentityBoundary(t *testing.T) {
	// "alpha" and the genuine replacement character are separate synthetic spaces.
	for _, tc := range []struct{ name, space, owner, id, choice string }{
		{"bad-key", "alpha", `"alpha"`, `"\ud800"`, "null"},
		{"bad-chosen", "alpha", `"alpha"`, `"�"`, `"\udc00"`},
		{"escape-then-lone", "alpha", `"alpha"`, `"\\\uDA14"`, "null"},
		{"bad-space", "�", `"\ud800"`, `"a"`, "null"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := boundaryList(tc.owner, tc.id, tc.choice)
			original := bytes.Clone(raw)
			good := boundaryList(`"`+tc.space+`"`, `"ok"`, `"ok"`)
			if v, e := b.Legacy(tc.space, raw); !errors.Is(e, b.ErrInvalid) || !reflect.DeepEqual(v, b.View{}) {
				t.Errorf("bad identity accepted on read: err=%v rows=%d", e, len(v.Rows))
			}
			t.Run("no-create-or-update", func(t *testing.T) {
				for _, v := range []uint64{0, 1} {
					dir := t.TempDir()
					db := openAt(t, dir)
					if v == 1 {
						if _, e := db.Create(b.Key, good); e != nil {
							t.Fatal(e)
						}
					}
					count := &boundaryCount{Store: db}
					n, e := b.Mirror(count, tc.space, raw, v)
					if n != 0 || !errors.Is(e, b.ErrInvalid) || count.calls != 0 {
						t.Errorf("expected=%d result=%d err=%v storeCalls=%d, want rejection before I/O", v, n, e, count.calls)
					}
					if e := db.Close(); e != nil {
						t.Fatal(e)
					}
					after := openAt(t, dir)
					r, re := after.Read(b.Key)
					if v == 0 && !errors.Is(re, records.ErrMissing) {
						t.Errorf("after reopen: empty directory has version=%d readErr=%v", r.Version, re)
					}
					if v == 1 && (re != nil || r.Version != 1 || !bytes.Equal(r.Value, good)) {
						t.Errorf("after reopen: existing v1 changed, version=%d sameBytes=%t readErr=%v", r.Version, bytes.Equal(r.Value, good), re)
					}
				}
			})
			t.Run("existing-invalid-copy", func(t *testing.T) {
				db := openAt(t, t.TempDir())
				if _, e := db.Create(b.Key, raw); e != nil {
					t.Fatal(e)
				}
				if v, n, e := b.Preview(db, tc.space); !errors.Is(e, b.ErrInvalid) || n != 0 || !reflect.DeepEqual(v, b.View{}) {
					t.Errorf("invalid stored identity exposed: version=%d err=%v", n, e)
				}
				n, e := b.Mirror(db, tc.space, good, 1)
				r, re := db.Read(b.Key)
				if !errors.Is(e, b.ErrInvalid) || n != 0 || re != nil || r.Version != 1 || !bytes.Equal(r.Value, original) {
					t.Errorf("invalid stored identity overwritten or wrong error: version=%d err=%v stored=%d", n, e, r.Version)
				}
			})
			if !bytes.Equal(raw, original) {
				t.Error("input bytes mutated")
			}
		})
	}
}
func TestValidIdentities(t *testing.T) {
	for _, tc := range []struct{ name, raw, choice, want string }{
		{"pair", `"\uDA14\uDDFC"`, `"\uda14\uddfc"`, string(rune(0x10000 + (0xDA14-0xD800)*1024 + (0xDDFC - 0xDC00)))},
		{"min", `"\ud800\udc00"`, `"\uD800\uDC00"`, "\U00010000"},
		{"max", `"\uDBFF\uDFFF"`, `"\udbff\udfff"`, "\U0010ffff"},
		{"literal", `"\\ud800"`, `"\u005cud800"`, `\ud800`},
		{"literal-high-and-pair", `"\\ud800\ud83d\ude00"`, `"\\ud800😀"`, `\ud800😀`},
		{"genuine", `"\uFFFD"`, `"�"`, "�"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := boundaryList(`"\ufffd"`, tc.raw, tc.choice)
			db := openAt(t, t.TempDir())
			n, e := b.Mirror(db, "�", p, 0)
			if e != nil || n != 1 {
				t.Fatalf("valid input rejected: %v", e)
			}
			v, ver, e := b.Preview(db, "�")
			if e != nil || ver != 1 || len(v.Rows) != 1 || v.Rows[0].ID != tc.want || v.Current == nil || *v.Current != tc.want {
				t.Errorf("valid id did not round trip: %+v, %v", v, e)
			}
			r, e := db.Read(b.Key)
			if e != nil || !bytes.Equal(r.Value, p) {
				t.Error("bytes changed")
			}
		})
	}
}

// Seed 0, zero-based case 131. Separate input pieces can form a valid pair.
// Judge the generator independently from the code under test.
func TestOracleAcrossPieces(t *testing.T) {
	smile := xIdent{pieces: []xPiece{{raw: xU("D83D") + xU("DE00"), want: "😀"}}}
	pair := xIdent{pieces: []xPiece{{raw: xU("da14"), bad: true}, {raw: xU("DDFC"), bad: true}}}
	c := xListCase{space: "alpha", keys: []xIdent{smile, pair}, chosenMode: xChosenNull}
	ids, current, ok := c.oracle()
	want := string(rune(0x10000 + (0xDA14-0xD800)*1024 + (0xDDFC - 0xDC00)))
	if !ok || current != nil || !reflect.DeepEqual(ids, []string{"😀", want}) {
		t.Errorf("seed 0 case 131: valid pair spans two pieces, want [U+1F600 U+%X], got %q accepted=%v", []rune(want)[0], ids, ok)
	}
}
