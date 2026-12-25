// Package judge decides what an observation of a window proves. It has no
// platform calls, so every rule can be tested with made-up input. Known facts
// that break the goal are judged first; anything missing stays unverified.
package judge

type Verdict string

const (
	Pass       Verdict = "PASS"
	Fail       Verdict = "FAIL"
	Unverified Verdict = "UNVERIFIED"
)

// Tri keeps "not known" apart from "no".
type Tri string

const (
	Yes     Tri = "yes"
	No      Tri = "no"
	Unknown Tri = "unknown"
)

type Owner string

const (
	A            Owner = "A"
	B            Owner = "B"
	Other        Owner = "other"
	UnknownOwner Owner = "unknown"
)

// Sample is one look at the window in front. Raw identifiers stay in memory:
// they are compared here and never written to a report.
type Sample struct {
	Seen      bool
	Window    uint64
	PID       uint32
	Created   uint64
	Owner     Owner
	Session   Tri // same interactive session as A's observer
	Signature Tri // official publisher
	Package   Tri // the app registration recorded under B
	Main      Tri // the real main window, not a splash, dialog or browser
}

type Ident struct {
	PID     uint32
	Created uint64
}

type Input struct {
	Requested    bool // a start as B was asked for in this run
	Switched     Tri  // A left their own desktop
	Mirrored     Tri  // the picture comes from a remote or mirrored screen
	Before       []Ident
	BeforeKnown  bool
	First, After Sample // once settled, and again after typing
	Operable     Tri    // A typed into it and the text arrived
	WorkRead     Tri    // B can read the work sample
	PrivateThere Tri    // A confirmed the private sample exists
	PrivateRead  Tri    // B can read A's private sample
}

type Result struct {
	Requested bool     `json:"requested"`
	Process   Owner    `json:"process_owner"`
	Window    Verdict  `json:"window"`
	Launch    string   `json:"launch"` // new, reused or unknown
	Data      Verdict  `json:"data"`
	Release   bool     `json:"release"`
	Why       []string `json:"why"`
}

func same(a, b Sample) bool {
	return a.Seen && b.Seen && a.Window != 0 && a.Window == b.Window &&
		a.PID != 0 && a.PID == b.PID && a.Created != 0 && a.Created == b.Created && a.Owner == b.Owner
}

func Decide(in Input) Result {
	r := Result{Requested: in.Requested, Process: UnknownOwner, Window: Unverified, Launch: "unknown", Data: data(in)}
	why := func(s string) { r.Why = append(r.Why, s) }
	if in.First.Seen {
		r.Process = in.First.Owner
	}
	r.Launch = launch(in)

	switch {
	case in.Switched == Yes:
		r.Window = Fail
		why("switched to another desktop")
	case in.Mirrored == Yes:
		r.Window = Fail
		why("mirrored picture, not a native window")
	case in.Requested && (activatedA(in.First) || activatedA(in.After)):
		r.Window = Fail
		why("asked for B, A's window came up")
	default:
		for _, c := range []struct {
			ok  bool
			msg string
		}{
			{in.Requested, "no start as B was requested"},
			{in.Switched == No, "not known whether A stayed on their desktop"},
			{in.Mirrored == No, "not known whether the window is native"},
			{same(in.First, in.After), "the two samples are not the same window and process"},
			{in.First.Owner == B, "owner is not confirmed as B"},
			{in.First.Session == Yes && in.After.Session == Yes, "session does not match or is unknown"},
			{in.First.Signature == Yes && in.After.Signature == Yes, "official signature not confirmed"},
			{in.First.Package == Yes && in.After.Package == Yes, "package not matched to B's registration"},
			{in.First.Main == Yes && in.After.Main == Yes, "not confirmed as the main window"},
			{in.Operable == Yes, "typing from A's desktop not confirmed"},
		} {
			if !c.ok {
				why(c.msg)
			}
		}
		if len(r.Why) == 0 {
			r.Window = Pass
		}
	}
	r.Release = r.Window == Pass && r.Data == Pass && r.Launch == "new"
	return r
}

func activatedA(s Sample) bool { return s.Seen && s.Owner == A && s.Signature != No && s.Main != No }

func launch(in Input) string {
	s := in.First
	if !in.BeforeKnown || !s.Seen || s.PID == 0 || s.Created == 0 {
		return "unknown"
	}
	for _, b := range in.Before {
		if b.PID != s.PID {
			continue
		}
		if b.Created == 0 {
			return "unknown"
		}
		if b.Created == s.Created {
			return "reused"
		}
	}
	return "new"
}

func data(in Input) Verdict {
	if in.PrivateRead == Yes {
		return Fail
	}
	if in.WorkRead == Yes && in.PrivateThere == Yes && in.PrivateRead == No {
		return Pass
	}
	return Unverified
}
