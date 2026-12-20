//go:build windows && (amd64 || arm64)

package userblock

import (
	"errors"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// Uses only Windows SID and SD conversion helpers. Never opens the engine.
func TestNativeScopeAndMatching(t *testing.T) {
	const sid = "S-1-5-21-123456789-498765432-669972283-1001"
	a, e := plan(sid)
	if e != nil {
		t.Fatal(e)
	}
	b, e := plan(sid)
	if e != nil || !ownsLayer(&a.sub, &b.sub) {
		t.Fatal("policy not reproducible", e)
	}
	other, e := plan("S-1-5-21-123456789-498765432-669972283-1002")
	if e != nil || ownsLayer(&a.sub, &other.sub) {
		t.Fatal("scope collision", e)
	}
	ids := map[guid]bool{a.sub.Key: true}
	for i, f := range a.rules {
		want := &b.rules[i]
		if ids[f.Key] || f.Sublayer != a.sub.Key || f.Layer != layers[i] || f.Action.Kind != actionBlock || !ownsFilter(&f, want) {
			t.Fatal("bad rule", i)
		}
		ids[f.Key] = true
		orig := f.Conditions
		f.Conditions = other.rules[i].Conditions
		if ownsFilter(&f, want) {
			t.Fatal("accepted another user's condition")
		}
		f.Conditions = orig
		f.Count = 0
		if ownsFilter(&f, want) {
			t.Fatal("accepted unscoped object")
		}
		f.Count = 1
		f.Flags |= 0x20
		if ownsFilter(&f, want) {
			t.Fatal("accepted disabled rule")
		}
	}
}

// Uses local data and conversion helpers only. Never opens the engine.
func TestRecoveryChecksFullObject(t *testing.T) {
	const sid = "S-1-5-21-123456789-498765432-669972283-1001"
	a, e := plan(sid)
	if e != nil {
		t.Fatal(e)
	}
	other, e := plan("S-1-5-21-123456789-498765432-669972283-1002")
	if e != nil {
		t.Fatal(e)
	}
	for i, raw := range a.rules {
		if got, err := candidateFilter(&raw); err != nil || got != sid {
			t.Fatal("own SID not recoverable", i)
		}
		for _, mutate := range []func(*filter){
			func(f *filter) { f.Data = other.rules[i].Data },
			func(f *filter) { f.Conditions = other.rules[i].Conditions },
			func(f *filter) { f.Count++ },
			func(f *filter) { f.Sublayer = other.sub.Key },
			func(f *filter) { f.Weight.Kind = 0 },
			func(f *filter) { f.Flags |= 0x20 },
			func(f *filter) { f.Key = other.rules[i].Key },
			func(f *filter) { f.Display = other.rules[i].Display },
		} {
			changed := raw
			mutate(&changed)
			if got, err := candidateFilter(&changed); err == nil || got != "" {
				t.Fatal("foreign or damaged object", i)
			}
		}
	}
}

func TestOrphanLayerAndConflictingFieldsDoNotAuthorize(t *testing.T) {
	const sid = "S-1-5-21-123456789-498765432-669972283-1001"
	p, e := plan(sid)
	if e != nil {
		t.Fatal(e)
	}
	if err := checkOrphan(&p.sub, nil); !errors.Is(err, errConflict) || !strings.Contains(err.Error(), p.sub.Key.String()) {
		t.Fatal(err)
	}
	if err := checkOrphan(&p.sub, map[guid]bool{p.sub.Key: true}); err != nil {
		t.Fatal(err)
	}
	changedLayer := p.sub
	changedLayer.Weight--
	if ownsLayer(&changedLayer, &p.sub) || strings.Join(layerDifferences(&changedLayer, &p.sub), "、") != "权重" {
		t.Fatal("layer conflict missing")
	}
	changed := p.rules[0]
	changed.Flags |= 0x20
	weight := uint64(1)
	changed.Weight.U64 = &weight
	changed.Display.Name, _ = windows.UTF16PtrFromString("PRIVATE-DISPLAY-NOT-FOR-OUTPUT")
	got, err := candidateFilter(&changed)
	if got != "" || !errors.Is(err, errConflict) || strings.Contains(err.Error(), "PRIVATE-DISPLAY") || strings.Contains(err.Error(), sid) {
		t.Fatal(got, err)
	}
	for _, label := range []string{changed.Key.String(), "出站 IPv4", "权重", "名称或描述", "启用标志"} {
		if !strings.Contains(err.Error(), label) {
			t.Fatal(label, err)
		}
	}
	unrelated := changed
	unrelated.Display = displayData{}
	if sid, e := candidateFilter(&unrelated); sid != "" || e != nil {
		t.Fatal("touched unknown filter")
	}
}

// A missing display name must not hide an otherwise exact Haven object, while
// an unmarked object with any other mismatch stays unattributed.
func TestRecoveryUsesDataWhenDisplayIsMissing(t *testing.T) {
	const sid = "S-1-5-21-123456789-498765432-669972283-1001"
	p, e := plan(sid)
	if e != nil {
		t.Fatal(e)
	}
	for i := range p.rules {
		raw := p.rules[i]
		raw.Display = displayData{}
		if got, err := candidateFilter(&raw); err != nil || got != sid {
			t.Fatalf("missing display hid own object %d: got=%q err=%v", i, got, err)
		}
		raw.Weight.Kind = 0
		if got, err := candidateFilter(&raw); got != "" || err != nil {
			t.Fatalf("unmarked mismatched object attributed %d: got=%q err=%v", i, got, err)
		}
	}
}

func TestRecoveryDescriptorBounds(t *testing.T) {
	p, err := plan("S-1-5-21-123456789-498765432-669972283-1001")
	if err != nil {
		t.Fatal(err)
	}
	for _, size := range []uint32{0, 19, 513} {
		f := p.rules[0]
		c := *f.Conditions
		var data [513]byte
		c.Value.SD = &byteBlob{Size: size, Data: &data[0]}
		f.Conditions = &c
		if got, err := candidateFilter(&f); got != "" || !errors.Is(err, errConflict) || !strings.Contains(err.Error(), "描述符不完整") {
			t.Fatalf("marked descriptor of size %d was not rejected: %q %v", size, got, err)
		}
		f.Display = displayData{}
		if got, err := candidateFilter(&f); got != "" || err != nil {
			t.Fatalf("unrelated descriptor of size %d was attributed: %q %v", size, got, err)
		}
	}
}
