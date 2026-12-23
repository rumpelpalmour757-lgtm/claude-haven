package main

import (
	"strings"
	"testing"
	"time"
)

func TestFreshnessDualClock(t *testing.T) {
	at := time.Now()
	for _, c := range []struct {
		elapsed, wall time.Duration
		ok            bool
	}{
		{0, 0, true}, {time.Second, time.Second, true}, {10 * time.Minute, 10 * time.Minute, false},
		{time.Minute, 11 * time.Minute, false}, {-time.Second, time.Second, false},
		{2 * time.Minute, time.Minute, false}, {time.Minute, -time.Second, false},
	} {
		if got := ageOK(c.elapsed, c.wall, 10*time.Minute); got != c.ok {
			t.Errorf("freshness: %+v got %t", c, got)
		}
	}
	if withinWindow(time.Time{}, at, time.Minute) || withinWindow(at, at.Add(-1), time.Minute) {
		t.Fatal("unknown or backward time")
	}
}
func TestHistoryNeverCrossesNetworkContexts(t *testing.T) {
	at := time.Now()
	n := observedNetwork{HealthResult{"first-local", "summary"}, [32]byte{1}}
	var q inspection
	q.observe(n, at)
	q.live = HealthResult{Local: "PRIVATE", Share: "L1-TEST"}
	q.liveAt, q.kitAt, q.kit = at, at, "K1-TEST"
	v := verdict{true, true, true, true, false}
	clean := func(t *testing.T, r inspection) {
		t.Helper()
		x := r.html(v)
		if strings.Contains(x, "L1-TEST") || strings.Contains(x, "K1-TEST") || strings.Contains(x, "PRIVATE") {
			t.Fatal("stale or raw report")
		}
	}
	if !strings.Contains(q.share(v), "K1-TEST") || !strings.Contains(q.share(v), "L1-TEST") {
		t.Fatal("fresh results missing")
	}
	r := q
	r.local.Local = "new"
	clean(t, r)
	r = q
	r.liveAt, r.kitAt = at.Add(-10*time.Minute), at.Add(-11*time.Minute)
	clean(t, r)
	r = q
	r.liveAt, r.kitAt = at.Add(time.Minute), time.Time{}
	clean(t, r)
	for _, changed := range []observedNetwork{{n.local, [32]byte{2}}, {n.local, [32]byte{}}, {HealthResult{"changed", n.local.Share}, n.interfaces}} {
		r = q
		r.observe(changed, at)
		r.observe(n, at)
		clean(t, r)
	}
}
func TestCancelLiveDropsOldSample(t *testing.T) {
	q := inspection{liveAt: time.Now(), live: HealthResult{"private", "public"}}
	q.manual(func(string) string { return "0" })
	if q.live != (HealthResult{}) || !q.liveAt.IsZero() {
		t.Fatal("cancel retained evidence")
	}
}
func TestSameReportTextDifferentNetworkBlocksLaunch(t *testing.T) {
	at := time.Now()
	n := observedNetwork{HealthResult{"local", "summary"}, [32]byte{1}}
	var q inspection
	q.observe(n, at)
	if !q.launchCurrent(n, at) || q.launchCurrent(n, at.Add(2*time.Minute)) || q.launchCurrent(n, at.Add(-time.Second)) {
		t.Fatal("invalid confirmation lifetime")
	}
	diff := n
	diff.interfaces[0] = 2
	if q.launchCurrent(diff, at) || q.launchCurrent(observedNetwork{}, at) {
		t.Fatal("changed or unknown interfaces")
	}
	p := checkAccount{mark: n.interfaces, at: at}
	p.invalidateChanged(n.interfaces)
	if !p.active(at) {
		t.Fatal("unexpected baseline reset")
	}
	p.invalidateChanged(diff.interfaces)
	if p.active(at) || p.sameNetwork([32]byte{}) {
		t.Fatal("baseline crossed networks")
	}
}
func TestChangedIdentityStopsLaunch(t *testing.T) {
	s := session{"original", "initial", true}
	for _, recheck := range []session{{s.home, "second", true}, {"changed", s.id, true}, {s.home, s.id, false}} {
		if s.readyToLaunch(func() (string, string, bool, error) { return recheck.home, recheck.id, recheck.standard, nil }) {
			t.Fatal("identity drift")
		}
	}
}
