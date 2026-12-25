// Package judge decides what an observation of a window proves. It has no
// platform calls, so every rule can be tested with made-up input. Known facts
// that break the goal are judged first; anything missing stays unverified.
package judge

import "fmt"

type Verdict string

const (
	Pass       Verdict = "PASS"
	Fail       Verdict = "FAIL"
	Blocked    Verdict = "BLOCKED"
	Unverified Verdict = "UNVERIFIED"
)

// Tri keeps "not known" apart from "no". The zero value means not known.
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
	Mixed        Owner = "mixed"
	UnknownOwner Owner = "unknown"
)

type Page string

const (
	Chat    Page = "chat"
	Welcome Page = "welcome"
)

// Sample is one look at the window in front. Raw identifiers stay in memory:
// they are compared here and never written to a report.
type Sample struct {
	Seen      bool
	Window    uint64
	PID       uint32
	Created   uint64
	Owner     Owner
	Target    Tri // the program is Claude Desktop, whoever runs it
	Session   Tri // same interactive session as A's observer
	Signature Tri // publisher's signature checked
	Package   Tri // the installation recorded under B
	Large     Tri // visible, not owned by another window, window sized
}

type Ident struct {
	PID     uint32
	Created uint64
}

type Proc struct {
	Ident
	Owner Owner
}

type Input struct {
	Requested bool   // a start as B was asked for in this run
	Accepted  Tri    // the sign-in and the request went through
	NoEntry   string // confirmed missing entry point or policy, and where
	Switched  Tri    // A left their own desktop
	Mirrored  Tri    // the picture comes from a remote or mirrored screen

	Before      []Ident
	BeforeKnown bool
	Now         []Proc // the program's processes at the first sample
	Body        Owner  // the window's process and its helpers

	ActivatedA   Tri // A's Claude came up at any moment after the request
	First, After Sample
	Page         Page
	Operable     Tri // A typed into it and the text arrived

	WorkRead     Tri // B can read the work sample
	PrivateThere Tri // A confirmed the private sample exists
	PrivateRead  Tri // B can read A's private sample
}

type Result struct {
	Requested bool     `json:"requested"`
	Process   Owner    `json:"new_process_owner"`
	OneNew    Tri      `json:"exactly_one_new_process"` // Haven R3's older, separate conclusion
	Window    Verdict  `json:"window"`
	Launch    string   `json:"launch"` // new, reused or unknown
	Data      Verdict  `json:"data"`
	Why       []string `json:"why"`
}

func same(a, b Sample) bool {
	return a.Seen && b.Seen && a.Window != 0 && a.Window == b.Window &&
		a.PID != 0 && a.PID == b.PID && a.Created != 0 && a.Created == b.Created && a.Owner == b.Owner
}

func Decide(in Input) Result {
	r := Result{Requested: in.Requested, Window: Unverified, Launch: launch(in), Data: data(in)}
	r.Process, r.OneNew = started(in)
	asked := in.Requested && in.Accepted != No
	switch {
	case asked && in.Switched == Yes:
		return r.end(Fail, "switched to another desktop")
	case asked && in.Mirrored == Yes:
		return r.end(Fail, "mirrored picture, not a native window")
	case asked && (in.ActivatedA == Yes || isA(in.First) || isA(in.After)):
		return r.end(Fail, "asked for B, A's window came up")
	case asked && in.Body == A:
		return r.end(Fail, "the application body belongs to A")
	case in.NoEntry != "":
		return r.end(Blocked, in.NoEntry)
	}
	for _, c := range []struct {
		ok  bool
		msg string
	}{
		{in.Requested, "no start as B was requested"},
		{in.Accepted == Yes, "the request was refused or its outcome is unknown"},
		{in.Switched == No, "not known whether A stayed on their desktop"},
		{in.Mirrored == No, "not known whether the window is native"},
		{in.ActivatedA == No, "not known whether A's window came up in between"},
		{same(in.First, in.After), "the two samples are not the same window and process"},
		{in.First.Owner == B, "owner is not confirmed as B"},
		{in.Body == B, "application body is not confirmed as B"},
		{both(in, func(s Sample) Tri { return s.Target }), "not confirmed as Claude Desktop"},
		{both(in, func(s Sample) Tri { return s.Session }), "session does not match or is unknown"},
		{both(in, func(s Sample) Tri { return s.Signature }), "official signature not confirmed"},
		{both(in, func(s Sample) Tri { return s.Package }), "installation not matched to B's"},
		{both(in, func(s Sample) Tri { return s.Large }), "not a main-sized window"},
		{in.Page == Chat, map[bool]string{true: "welcome page only", false: "Chat page not confirmed"}[in.Page == Welcome]},
		{in.Operable == Yes, "typing from A's desktop not confirmed"},
	} {
		if !c.ok {
			r.Why = append(r.Why, c.msg)
		}
	}
	if len(r.Why) == 0 {
		r.Window = Pass
	}
	return r
}

func (r Result) end(v Verdict, why string) Result {
	r.Window, r.Why = v, []string{why}
	return r
}

func both(in Input, f func(Sample) Tri) bool { return f(in.First) == Yes && f(in.After) == Yes }

func isA(s Sample) bool { return s.Seen && s.Owner == A && s.Target == Yes }

func launch(in Input) string {
	s := in.First
	if !in.BeforeKnown || !s.Seen || s.PID == 0 || s.Created == 0 {
		return "unknown"
	}
	return map[Tri]string{Yes: "new", No: "reused", Unknown: "unknown"}[isNew(in.Before, Ident{s.PID, s.Created})]
}

func isNew(before []Ident, p Ident) Tri {
	for _, b := range before {
		if b.PID != p.PID {
			continue
		}
		if b.Created == 0 || p.Created == 0 {
			return Unknown
		}
		if b.Created == p.Created {
			return No
		}
	}
	return Yes
}

func started(in Input) (Owner, Tri) {
	if !in.BeforeKnown {
		return UnknownOwner, Unknown
	}
	owner, n := UnknownOwner, 0
	for _, p := range in.Now {
		switch isNew(in.Before, p.Ident) {
		case Unknown:
			return UnknownOwner, Unknown
		case Yes:
			if n++; n == 1 {
				owner = p.Owner
			} else if owner != p.Owner {
				owner = Mixed
			}
		}
	}
	return owner, map[bool]Tri{true: Yes, false: No}[n == 1]
}

func data(in Input) Verdict {
	switch {
	case in.PrivateThere == No:
		return Unverified
	case in.PrivateRead == Yes:
		return Fail
	case in.WorkRead == Yes && in.PrivateThere == Yes && in.PrivateRead == No:
		return Pass
	}
	return Unverified
}

// Missing lists what still stands between one platform and an experimental
// patch: three cold starts, and every other case recorded, all of them passed.
func Missing(cases map[string][]Verdict) []string {
	var out []string
	for i := 1; i <= 10; i++ {
		id, need := fmt.Sprintf("T%02d", i), 1
		if i == 9 { // a real update cannot be produced on demand
			continue
		}
		if i == 1 {
			need = 3
		}
		if len(cases[id]) < need {
			out = append(out, id+" not run often enough")
			continue
		}
		for _, v := range cases[id] {
			if v != Pass {
				out = append(out, id+" "+string(v))
				break
			}
		}
	}
	return out
}
