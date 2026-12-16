package workbench

// Round 3, review group #7, finding R3-7d (test branch only, never merged).
//
// A terminal starts the official login for its own account A, then its
// connection to the guest changes (network drop, sleep and wake) before the
// next monitor tick. The guest records the login's owner as the connection
// that opened the authorization page, for 15 minutes. The monitor keeps one
// observation per terminal across the reconnect, as watchTerminalAccount does.
// The question is whether the same terminal's own login is then treated as a
// login made in another terminal.

import (
	"fmt"
	"testing"
	"time"
)

type r3ReconnectCase struct {
	name      string
	verified  bool
	reading   claudeGuestSnapshot // identity in the login directory after the login
	reconnect bool                // connection changes before the first tick
	tickFirst bool                // one tick on the old connection before the reconnect
	owner     string              // owner recorded by the guest: "old" or ""
	stop      bool                // expected: the session is stopped
}

func TestR3ReconnectAfterOwnLogin(t *testing.T) {
	cases := []r3ReconnectCase{
		{name: "unverified/own-login/no-reconnect", reading: r3Owner, owner: "old"},
		{name: "unverified/own-login/reconnect-before-tick", reading: r3Owner, reconnect: true, owner: "old"},
		{name: "unverified/own-login/tick-then-reconnect-then-rewrite", reading: r3Owner, reconnect: true, tickFirst: true, owner: "old"},
		{name: "unverified/own-login/reconnect-before-tick/owner-expired", reading: r3Owner, reconnect: true, owner: ""},
		{name: "verified/own-login/reconnect-before-tick", verified: true, reading: r3Owner, reconnect: true, owner: "old"},
		// Controls: a real identity conflict must still stop the session.
		{name: "unverified/conflict-B/reconnect-before-tick", reading: r3Intruder, reconnect: true, owner: "old", stop: true},
		{name: "verified/conflict-B/reconnect-before-tick", verified: true, reading: r3Intruder, reconnect: true, owner: "old", stop: true},
	}
	for _, kind := range r3Kinds {
		for _, c := range cases {
			t.Run(kind+"/"+c.name, func(t *testing.T) { r3RunReconnectCase(t, kind, c) })
		}
	}
}

func r3RunReconnectCase(t *testing.T, kind string, c r3ReconnectCase) {
	f := newR3Fixture(t, kind, c.verified)
	ctx := t.Context()
	// The terminal itself asked for the login a moment ago. It runs in A's
	// login directory, as a terminal started for A does (the shared fixture
	// leaves this empty).
	guest := f.record().Account.GuestID
	if guest == "" {
		guest = "default"
	}
	f.tab.mu.Lock()
	f.tab.loginRequested = time.Now()
	f.tab.physicalProfile = guest
	f.tab.mu.Unlock()
	f.probe.setTruth(c.reading)
	owner := ""
	if c.owner == "old" {
		owner = r3ConnOld
	}
	// One observation for the terminal, kept across reconnects.
	state := &codeLoginObservation{connection: r3ConnOld}
	stamp := 2
	state.current = r3Hint(fmt.Sprint(stamp), c.reading, owner)
	if c.tickFirst {
		f.tick(ctx, state)
		t.Logf("tick on the old connection: closed=%v binding=%q", f.tabClosed(f.tab), r3Who(f.record().Account.Subject))
	}
	if c.reconnect {
		f.reconnect(r3ConnNew)
		state.connection = r3ConnNew
		if c.tickFirst {
			// Claude Code rewrites its metadata file again; the login itself is unchanged.
			stamp++
			state.current = r3Hint(fmt.Sprint(stamp), c.reading, owner)
		}
	}
	f.tick(ctx, state)
	f.tab.mu.Lock()
	closed, notice := f.tab.closed, f.tab.loginNotice
	f.tab.mu.Unlock()
	record := f.record()
	t.Logf("kind=%s binding=%s login=%s reconnect=%v owner=%q -> closed=%v notice=%q binding now=%q status=%s probes=%d",
		kind, map[bool]string{true: "verified", false: "unverified"}[c.verified], r3Who(c.reading.subject()), c.reconnect, c.owner,
		closed, notice, r3Who(record.Account.Subject), f.ownerStatus(), f.probe.callCount())
	if record.Account.ID != f.owner.ID || record.Account.Subject == r3Intruder.subject() {
		t.Errorf("conversation was rebound away from A: %+v", record.Account)
	}
	if list := f.accounts(); len(list.Accounts) != 1 || list.bySubject(r3Intruder.subject()) != nil {
		t.Errorf("account list gained or switched accounts: %+v", list.Accounts)
	}
	if c.stop {
		r3ExpectStopped(t, f, f.tab)
		return
	}
	if closed || notice != "" {
		t.Errorf("the terminal's own login of A stopped the session: %q", notice)
	}
	if !c.verified && record.Account.Subject != f.owner.subject() {
		t.Errorf("the terminal's own login of A did not complete the binding: subject %q", r3Who(record.Account.Subject))
	}
}
