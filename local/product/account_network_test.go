package main

import (
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestProbeDoesNotOverstateBlocking(t *testing.T) {
	for _, prior := range []bool{false, true} {
		for i := unresolved; i <= tcpOnly; i++ {
			for j := unresolved; j <= tcpOnly; j++ {
				txt := summaryForProbe(i, j, prior, true)
				if strings.Contains(txt, "从连通变为明确拒绝") != (prior && j == tlsConfirmed && i == deniedByOS) {
					t.Fatalf("%d %d %v", i, j, prior)
				}
				if (i == tcpOnly || i == tlsConfirmed) && !strings.Contains(txt, "仍能连接") {
					t.Fatal("reachable connection hidden")
				}
				owner := summaryForProbe(i, j, prior, false)
				if prior && j == tlsConfirmed && i != tlsConfirmed && !strings.Contains(owner, "撤回") {
					t.Fatal("no warning")
				}
			}
		}
	}
}

func TestProbePublicFamilies(t *testing.T) {
	var ips []netip.Addr
	for _, s := range []string{"127.0.0.1", "::ffff:10.0.0.1", "::ffff:1.1.1.1", "2606:4700:4700::1111%secret", "2606:4700:4700::1001", "8.8.8.8"} {
		ips = append(ips, netip.MustParseAddr(s))
	}
	got := pickForProbe(ips)
	if got[0].String() != "1.1.1.1" || got[1].String() != "2606:4700:4700::1001" {
		t.Fatal("unsafe selection")
	}
}
func TestProbeRoleAndTTL(t *testing.T) {
	instant := time.Now()
	p := checkAccount{at: instant, role: "1"}
	if !p.active(instant) || p.active(instant.Add(11*time.Minute)) || p.active(instant.Add(-time.Nanosecond)) {
		t.Fatal("expired baseline")
	}
	for _, choices := range [][]string{{"3", "2"}, {"3", "1", "0"}, {"2", "2", "0"}} {
		n := 0
		p.menu(func(string) string { v := choices[n]; n++; return v }, func(string) (session, bool) { t.Fatal("no identity lookup without consent"); return session{}, false })
		if n != len(choices) || p.at != instant {
			t.Fatal("unexpected baseline change")
		}
	}
}
