package main

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"testing"
)

func TestManagerIndependentTrust(t *testing.T) {
	const id = "org.example.havenlocal.filter"
	const team = "12345678AB"
	oldTeam, oldID := pinnedManagerTeam, pinnedManagerID
	defer func() { pinnedManagerTeam, pinnedManagerID = oldTeam, oldID }()
	pinnedManagerTeam, pinnedManagerID = "", ""
	if !trustedManager(team, id, team, id) {
		t.Fatal("expected independently verified identity")
	}
	for _, pair := range [][2]string{{"", id}, {team, ""}, {team, "org....havenlocal.filter"}, {team, "ABC." + id}, {"12345678AB\n", id}, {"abcdef", id}, {"12345678AZ", id}, {team, id + ".other"}} {
		if trustedManager(pair[0], pair[1], team, id) {
			t.Fatal("mismatch accepted")
		}
	}
	pinnedManagerTeam = team
	if trustedManager(team, id, team, id) {
		t.Fatal("partially pinned build")
	}
	pinnedManagerID = id
	if !trustedManager(team, id, team, id) || trustedManager("12345678AZ", id, "12345678AZ", id) {
		t.Fatal("bad pin")
	}
}
func TestLocalSAMQualification(t *testing.T) {
	for _, s := range []string{"Other\\Alice", "AzureAD\\Alice", "PC", "PC\\", "PC\\a\\b", "pc\\a\x00", "\\x"} {
		if _, ok := localSAMName(s, "pc"); ok {
			t.Fatal("invalid origin accepted")
		}
	}
	if name, ok := localSAMName("PC\\工作", "pc"); !ok || name != "工作" {
		t.Fatal("wrong comparison")
	}
}
func TestDNSNotEvidenceOfIsolation(t *testing.T) {
	called := 0
	lookup := func(ctx context.Context, network, name string) ([]netip.Addr, error) {
		called++
		if _, ok := ctx.Deadline(); !ok || network != "ip" || name != "example.com." {
			t.Fatal("unexpected lookup")
		}
		return []netip.Addr{netip.MustParseAddr("192.0.2.5"), netip.MustParseAddr("2001:db8::4")}, nil
	}
	if r := dnsObservation(func(string) string { return "0" }, lookup); called != 0 || !strings.Contains(r, "取消") {
		t.Fatal("lookup without permission")
	}
	yes := func(string) string { return "1" }
	r := dnsObservation(yes, lookup)
	if called != 1 || !strings.Contains(r, "缓存") || !strings.Contains(r, "IPv4 和 IPv6") || strings.Contains(r, "192.0.") || strings.Contains(r, "db8") {
		t.Fatal("disclosure or incorrect evidence")
	}
	r = dnsObservation(yes, func(context.Context, string, string) ([]netip.Addr, error) { return nil, errors.New("SECRET") })
	if strings.Contains(r, "SECRET") || !strings.Contains(r, "不能证明") {
		t.Fatal("error disclosure or false pass")
	}
}
func TestRecoveryNeedsPriorSuccess(t *testing.T) {
	for a := unresolved; a <= tcpOnly; a++ {
		for b := unresolved; b <= tcpOnly; b++ {
			p := checkAccount{role: "2", compared: true, denied: [2]bool{true, false}, baseline: [2]connVerdict{b, unresolved}}
			if strings.Contains(p.recheckAfter(0, a), "已恢复 TLS") != (a == tlsConfirmed && b == tlsConfirmed) {
				t.Fatal("false recovery")
			}
		}
	}
}
