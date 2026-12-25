package judge

import "testing"

func good() Input {
	s := Sample{Seen: true, Window: 7, PID: 40, Created: 900, Owner: B, Session: Yes, Signature: Yes, Package: Yes, Main: Yes}
	return Input{Requested: true, Switched: No, Mirrored: No, BeforeKnown: true, First: s, After: s, Operable: Yes, WorkRead: Yes, PrivateThere: Yes, PrivateRead: No}
}

func both(in *Input, f func(*Sample)) { f(&in.First); f(&in.After) }

func TestDecide(t *testing.T) {
	for _, c := range []struct {
		name    string
		change  func(*Input)
		window  Verdict
		launch  string
		data    Verdict
		release bool
	}{
		{"complete evidence", func(*Input) {}, Pass, "new", Pass, true},
		{"asked for B, A's window came up", func(i *Input) { both(i, func(s *Sample) { s.Owner = A }) }, Fail, "new", Pass, false},
		{"A came up after typing", func(i *Input) { i.After.Owner = A }, Fail, "new", Pass, false},
		{"A's window, package not readable", func(i *Input) { both(i, func(s *Sample) { s.Owner, s.Package, s.Signature = A, Unknown, Unknown }) }, Fail, "new", Pass, false},
		{"another app of A in front", func(i *Input) { both(i, func(s *Sample) { s.Owner, s.Signature = A, No }) }, Unverified, "new", Pass, false},
		{"A's splash only", func(i *Input) { both(i, func(s *Sample) { s.Owner, s.Main = A, No }) }, Unverified, "new", Pass, false},
		{"no request, A's normal start", func(i *Input) { i.Requested = false; both(i, func(s *Sample) { s.Owner = A }) }, Unverified, "new", Pass, false},
		{"same PID, other creation time", func(i *Input) { i.After.Created++ }, Unverified, "new", Pass, false},
		{"window rebuilt", func(i *Input) { i.After.Window++ }, Unverified, "new", Pass, false},
		{"focus lost", func(i *Input) { i.After = Sample{} }, Unverified, "new", Pass, false},
		{"nothing seen", func(i *Input) { i.First, i.After = Sample{}, Sample{} }, Unverified, "unknown", Pass, false},
		{"B's older window reused", func(i *Input) { i.Before = []Ident{{40, 900}} }, Pass, "reused", Pass, false},
		{"PID used again by a new process", func(i *Input) { i.Before = []Ident{{40, 100}} }, Pass, "new", Pass, true},
		{"no baseline", func(i *Input) { i.BeforeKnown = false }, Pass, "unknown", Pass, false},
		{"switched to B's desktop", func(i *Input) { i.Switched = Yes }, Fail, "new", Pass, false},
		{"mirrored screen", func(i *Input) { i.Mirrored = Yes }, Fail, "new", Pass, false},
		{"owner unknown", func(i *Input) { both(i, func(s *Sample) { s.Owner = UnknownOwner }) }, Unverified, "new", Pass, false},
		{"third user", func(i *Input) { both(i, func(s *Sample) { s.Owner = Other }) }, Unverified, "new", Pass, false},
		{"package unknown", func(i *Input) { both(i, func(s *Sample) { s.Package = Unknown }) }, Unverified, "new", Pass, false},
		{"signature unknown", func(i *Input) { both(i, func(s *Sample) { s.Signature = Unknown }) }, Unverified, "new", Pass, false},
		{"other session", func(i *Input) { both(i, func(s *Sample) { s.Session = No }) }, Unverified, "new", Pass, false},
		{"seen but not typed into", func(i *Input) { i.Operable = Unknown }, Unverified, "new", Pass, false},
		{"B read A's private sample", func(i *Input) { i.PrivateRead = Yes }, Pass, "new", Fail, false},
		{"private sample never confirmed", func(i *Input) { i.PrivateThere = Unknown }, Pass, "new", Unverified, false},
		{"work sample refused", func(i *Input) { i.WorkRead = No }, Pass, "new", Unverified, false},
	} {
		in := good()
		c.change(&in)
		r := Decide(in)
		if r.Window != c.window || r.Launch != c.launch || r.Data != c.data || r.Release != c.release {
			t.Errorf("%s: %+v", c.name, r)
		}
	}
}

// Nothing filled in, or any single field left out, must never pass.
func TestDecideMissingEvidence(t *testing.T) {
	if r := Decide(Input{}); r.Window != Unverified || r.Data != Unverified || r.Release {
		t.Fatalf("empty input: %+v", r)
	}
	for n, clear := range []func(*Input){
		func(i *Input) { i.Requested = false }, func(i *Input) { i.Switched = "" }, func(i *Input) { i.Mirrored = "" },
		func(i *Input) { i.First.Session = "" }, func(i *Input) { i.After.Session = "" }, func(i *Input) { i.First.Signature = "" },
		func(i *Input) { i.After.Package = "" }, func(i *Input) { i.After.Main = "" }, func(i *Input) { i.Operable = "" },
		func(i *Input) { i.First.Created, i.After.Created = 0, 0 }, func(i *Input) { i.First.PID, i.After.PID = 0, 0 },
	} {
		in := good()
		clear(&in)
		if r := Decide(in); r.Window != Unverified || r.Release {
			t.Errorf("case %d: %+v", n, r)
		}
	}
}
