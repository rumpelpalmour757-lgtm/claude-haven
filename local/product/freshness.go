package main

import (
	"crypto/sha256"
	"fmt"
	"net"
	"os"
	"slices"
	"time"
)

// Go's monotonic clock may pause during sleep. Check wall time as well, and
// reject a discontinuity instead of extending a previous observation.
func withinWindow(at, now time.Time, ttl time.Duration) bool {
	if at.IsZero() || now.IsZero() || ttl <= 0 {
		return false
	}
	elapsed, wall := now.Sub(at), now.Round(0).Sub(at.Round(0))
	return ageOK(elapsed, wall, ttl)
}
func ageOK(elapsed, wall, ttl time.Duration) bool {
	return elapsed >= 0 && wall >= 0 && elapsed < ttl && wall < ttl && (elapsed-wall).Abs() < 2*time.Second
}

type observedNetwork struct {
	local      HealthResult
	interfaces [32]byte
}

func currentNetwork() observedNetwork {
	return observedNetwork{healthInspect(), interfaceMark()}
}

func interfaceMark() (v [32]byte) {
	addrs, err := net.InterfaceAddrs()
	if err != nil || len(addrs) == 0 {
		return v
	}
	list := make([]string, 0, len(addrs))
	for _, a := range addrs {
		list = append(list, a.String())
	}
	slices.Sort(list)
	h := sha256.New()
	for _, a := range list {
		fmt.Fprintln(h, a)
	}
	copy(v[:], h.Sum(nil))
	return v
}

func (n observedNetwork) usable() bool {
	return n.local.Share != "" && n.interfaces != [32]byte{}
}

func (q *inspection) observe(next observedNetwork, now time.Time) {
	if !next.usable() || next != q.network || next.local != q.local {
		q.clearActive()
	}
	q.local = next.local
	q.network = next
	q.localAt = now
}
func (q *inspection) clearActive() {
	q.live, q.kit = HealthResult{}, ""
	q.liveAt, q.kitAt = time.Time{}, time.Time{}
}
func (q inspection) valid(at, now time.Time) bool {
	return q.network.usable() && q.local == q.network.local &&
		withinWindow(q.localAt, now, 10*time.Minute) && withinWindow(at, now, 10*time.Minute)
}

// Recheck both sides of each sample. No IP, interface identifier, digest or
// clock value is written to the exported report.
func (q *inspection) beforeSample() (observedNetwork, time.Time) {
	n := currentNetwork()
	now := time.Now()
	q.observe(n, now)
	return n, now
}
func (q *inspection) afterSample(n observedNetwork, at time.Time) bool {
	next := currentNetwork()
	now := time.Now()
	q.observe(next, now)
	if n != next || !q.valid(at, now) {
		fmt.Println("采样期间环境有变或无法确认，本次结果仅显示，不加入摘要。")
		return false
	}
	return true
}
func (q *inspection) manual(ask askUser) {
	q.live, q.liveAt = HealthResult{}, time.Time{}
	if !optInLive(ask) {
		return
	}
	n, at := q.beforeSample()
	live := healthLive()
	fmt.Println(live.Local)
	if q.afterSample(n, at) {
		q.live, q.liveAt = live, at
	}
}

func (q inspection) launchCurrent(n observedNetwork, now time.Time) bool {
	return n.usable() && q.network == n && q.local == n.local && withinWindow(q.localAt, now, 2*time.Minute)
}
func (s session) readyToLaunch(get func() (string, string, bool, error)) bool {
	home, id, std, e := get()
	return e == nil && std && s.standard && id != "" && id == s.id && home == s.home && envOK(home, os.Getenv)
}
