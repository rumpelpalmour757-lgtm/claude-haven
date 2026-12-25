package judge

import "testing"

func good() Input {
	s := Sample{Seen: true, Window: 7, PID: 40, Created: 900, Owner: B, Target: Yes, Session: Yes, Signature: Yes, Package: Yes, Large: Yes}
	return Input{Requested: true, Accepted: Yes, Switched: No, Mirrored: No, BeforeKnown: true, Now: []Proc{{Ident{40, 900}, B}},
		Body: B, ActivatedA: No, First: s, After: s, Page: Chat, Operable: Yes, WorkRead: Yes, PrivateThere: Yes, PrivateRead: No}
}

func each(in *Input, f func(*Sample)) { f(&in.First); f(&in.After) }

func TestDecide(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(*Input)
		window Verdict
		launch string
		data   Verdict
	}{
		{"complete evidence", func(*Input) {}, Pass, "new", Pass},
		// The seven cases of the task sheet, section 07.
		{"1 new helper of B, but A's window activated", func(i *Input) {
			i.Now = []Proc{{Ident{50, 950}, B}, {Ident{40, 900}, A}}
			i.Before = []Ident{{40, 900}}
			each(i, func(s *Sample) { s.Owner = A })
		}, Fail, "reused", Pass},
		{"2 two new processes linked to B's window", func(i *Input) { i.Now = append(i.Now, Proc{Ident{41, 901}, B}) }, Pass, "new", Pass},
		{"3 same PID, other creation time", func(i *Input) { i.After.Created++ }, Unverified, "new", Pass},
		{"3 focus lost", func(i *Input) { i.After = Sample{} }, Unverified, "new", Pass},
		{"4 B's older window reused", func(i *Input) { i.Before = []Ident{{40, 900}} }, Pass, "reused", Pass},
		{"5 switched to B's desktop", func(i *Input) { i.Switched = Yes }, Fail, "new", Pass},
		{"5 mirrored screen", func(i *Input) { i.Mirrored = Yes }, Fail, "new", Pass},
		{"6 owner unknown", func(i *Input) { each(i, func(s *Sample) { s.Owner = UnknownOwner }) }, Unverified, "new", Pass},
		{"6 package unknown", func(i *Input) { each(i, func(s *Sample) { s.Package = Unknown }) }, Unverified, "new", Pass},
		{"6 signature unknown", func(i *Input) { each(i, func(s *Sample) { s.Signature = Unknown }) }, Unverified, "new", Pass},
		{"7 B read A's private sample", func(i *Input) { i.PrivateRead = Yes }, Pass, "new", Fail},
		// Found in review.
		{"A came up first, B's window later", func(i *Input) { i.ActivatedA = Yes }, Fail, "new", Pass},
		{"A's Claude, signature unreadable", func(i *Input) {
			each(i, func(s *Sample) { s.Owner, s.Signature, s.Package = A, Unknown, No })
		}, Fail, "new", Pass},
		{"focus moved to another program of A", func(i *Input) { i.After = Sample{Seen: true, Window: 99, PID: 77, Created: 5, Owner: A, Target: No} }, Unverified, "new", Pass},
		{"focus moved to something of A not identified", func(i *Input) { i.After = Sample{Seen: true, Window: 99, PID: 77, Created: 5, Owner: A} }, Unverified, "new", Pass},
		{"application body of A", func(i *Input) { i.Body = A }, Fail, "new", Pass},
		{"application body mixed", func(i *Input) { i.Body = Mixed }, Unverified, "new", Pass},
		{"sign-in cancelled, older window of B clicked", func(i *Input) { i.Accepted = No; i.Before = []Ident{{40, 900}} }, Unverified, "reused", Pass},
		{"welcome page only", func(i *Input) { i.Page = Welcome }, Unverified, "new", Pass},
		{"A's normal start as a control", func(i *Input) { i.Requested = false; each(i, func(s *Sample) { s.Owner = A }) }, Unverified, "new", Pass},
		{"switching while preparing", func(i *Input) { i.Requested = false; i.Switched = Yes }, Unverified, "new", Pass},
		{"no entry point", func(i *Input) { *i = Input{NoEntry: "no public API"} }, Blocked, "unknown", Unverified},
		{"no entry point, yet A's window came up", func(i *Input) { i.NoEntry = "policy"; i.ActivatedA = Yes }, Fail, "new", Pass},
		{"private sample was never there", func(i *Input) { i.PrivateThere = No; i.PrivateRead = Yes }, Pass, "new", Unverified},
		// Others.
		{"window rebuilt", func(i *Input) { i.After.Window++ }, Unverified, "new", Pass},
		{"PID used again by a new process", func(i *Input) { i.Before = []Ident{{40, 100}} }, Pass, "new", Pass},
		{"no baseline", func(i *Input) { i.BeforeKnown = false }, Pass, "unknown", Pass},
		{"third user", func(i *Input) { each(i, func(s *Sample) { s.Owner = Other }) }, Unverified, "new", Pass},
		{"other session", func(i *Input) { each(i, func(s *Sample) { s.Session = No }) }, Unverified, "new", Pass},
		{"work sample refused", func(i *Input) { i.WorkRead = No }, Pass, "new", Unverified},
	} {
		in := good()
		c.change(&in)
		if r := Decide(in); r.Window != c.window || r.Launch != c.launch || r.Data != c.data {
			t.Errorf("%s: %+v", c.name, r)
		}
	}
}

// The older "exactly one new process" conclusion is reported on its own.
func TestStarted(t *testing.T) {
	in := good()
	if r := Decide(in); r.Process != B || r.OneNew != Yes {
		t.Errorf("one: %+v", r)
	}
	in.Now = append(in.Now, Proc{Ident{41, 901}, B})
	if r := Decide(in); r.Process != B || r.OneNew != No || r.Window != Pass {
		t.Errorf("two of B: %+v", r)
	}
	in.Now = append(in.Now, Proc{Ident{42, 902}, A})
	if r := Decide(in); r.Process != Mixed {
		t.Errorf("mixed: %+v", r)
	}
	in.Before = []Ident{{40, 0}}
	if r := Decide(in); r.OneNew != Unknown || r.Launch != "unknown" {
		t.Errorf("creation time missing: %+v", r)
	}
}

// Leaving out any one piece of evidence must never pass.
func TestDecideMissingEvidence(t *testing.T) {
	if r := Decide(Input{}); r.Window != Unverified || r.Data != Unverified {
		t.Fatalf("empty input: %+v", r)
	}
	for n, clear := range []func(*Input){
		func(i *Input) { i.Requested = false }, func(i *Input) { i.Accepted = "" }, func(i *Input) { i.Switched = "" },
		func(i *Input) { i.Mirrored = "" }, func(i *Input) { i.ActivatedA = "" }, func(i *Input) { i.Body = "" },
		func(i *Input) { i.First.Target = "" }, func(i *Input) { i.First.Session = "" }, func(i *Input) { i.After.Session = "" },
		func(i *Input) { i.First.Signature = "" }, func(i *Input) { i.After.Package = "" }, func(i *Input) { i.After.Large = "" },
		func(i *Input) { i.Page = "" }, func(i *Input) { i.Operable = "" },
		func(i *Input) { i.First.Created, i.After.Created = 0, 0 }, func(i *Input) { i.First.PID, i.After.PID = 0, 0 },
	} {
		in := good()
		clear(&in)
		if r := Decide(in); r.Window != Unverified {
			t.Errorf("case %d: %+v", n, r)
		}
	}
}

func TestMissing(t *testing.T) {
	all := map[string][]Verdict{"T01": {Pass, Pass, Pass}}
	for _, id := range []string{"T02", "T03", "T04", "T05", "T06", "T07", "T08", "T10"} {
		all[id] = []Verdict{Pass}
	}
	if m := Missing(all); len(m) != 0 {
		t.Errorf("complete: %v", m)
	}
	all["T01"] = all["T01"][:1]
	all["T04"] = []Verdict{Pass, Fail}
	delete(all, "T08")
	if m := Missing(all); len(m) != 3 {
		t.Errorf("one start, one failure, one missing: %v", m)
	}
}
