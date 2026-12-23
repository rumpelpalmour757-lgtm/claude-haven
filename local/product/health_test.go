package main

import (
	"context"
	"fmt"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestHealthConfigReport(t *testing.T) {
	d := healthData{dns: hSeen, proxy: hUnknown, auto: hSeen, route6: hAbsent, zone: "Asia/Taipei"}
	r := healthRender(d, time.Date(2026, 11, 10, 0, 1, 2, 0, time.FixedZone("Personal", -(3*3600+30*60))))
	for _, s := range []string{"Asia/Taipei", "UTC-03:30", "自动时区设置"} {
		if !strings.Contains(r.Local, s) || strings.Contains(r.Share, s) {
			t.Errorf("local/share split failed for %q", s)
		}
	}
	d.zone = "\x1b[2J\nPRIVATE"
	d.auto = hAbsent
	r2 := healthRender(d, time.Unix(0, 0))
	if strings.Contains(r2.Local, "PRIVATE") || r2.Share != r.Share || !strings.Contains(r.Share, "待核实") {
		t.Fatal("nonfixed share fields")
	}
}
func TestHealthParseOS(t *testing.T) {
	if h := healthSystemTokens("R4=1\r\nR6=0 DNS=1"); h.route4 != hSeen || h.route6 != hAbsent || h.firewall != hUnknown || h.dns != hSeen {
		t.Error("incomplete windows data")
	}
	for _, s := range []string{"R4=1 R4=0", "garbage", "FW=1 ERR", "DNS=3"} {
		if healthSystemTokens(s) != (healthData{}) {
			t.Error("unexpected token accepted")
		}
	}
	if healthMacDNS("DNS configuration\n nameserver[0] : 2001:db8::1") != hSeen || healthMacDNS("failure") != hUnknown {
		t.Error("dns")
	}
	if healthMacRoute("Destination Gateway Flags Netif\n default 192.0.2.1 UGSc en0") != hSeen || healthMacRoute("not found") != hUnknown || healthMacRoute("Destination Gateway Flags") != hAbsent {
		t.Error("routing")
	}
	if healthMacProxies("<dictionary> {\n HTTPEnable : 0\n SOCKSEnable : 1\n}") != hSeen || healthMacProxies("<dictionary> {\n HTTPEnable : 0\n}") != hAbsent || healthMacProxies("") != hUnknown {
		t.Error("proxy")
	}
}
func TestHealthRejectSpecialAddresses(t *testing.T) {
	for _, s := range []string{"0.0.0.0", "0.1.2.3", "127.0.0.1", "10.2.3.4", "100.64.0.1", "169.254.1.1", "172.31.1.2", "192.0.2.4", "192.168.1.1", "198.18.0.2", "198.51.100.2", "203.0.113.1", "224.0.0.1", "255.255.255.255", "::", "::1", "fc00::1", "fe80::1%en0", "ff02::1", "::ffff:127.0.0.1", "64:ff9b::a00:1", "2002::1", "2001:db8::2", "3fff::2", "2001::1"} {
		if healthEligible(netip.MustParseAddr(s)) {
			t.Errorf("accepted %s", s)
		}
	}
}
func TestHealthLiveOfflineMock(t *testing.T) {
	ips := []netip.Addr{netip.MustParseAddr("192.168.0.1"), netip.MustParseAddr("::ffff:93.184.216.34"), netip.MustParseAddr("1.1.1.1"), netip.MustParseAddr("2606:2800:220:1:248:1893:25c8:1946")}
	var mu sync.Mutex
	seen := map[netip.Addr]int{}
	r := healthProbe(context.Background(), func(c context.Context, n, h string) ([]netip.Addr, error) {
		if n != "ip" || h != "example.com." {
			t.Error("wrong target")
		}
		if _, ok := c.Deadline(); !ok {
			t.Error("unbounded lookup")
		}
		return ips, nil
	}, func(_ context.Context, a netip.Addr) bool { mu.Lock(); defer mu.Unlock(); seen[a]++; return a.Is4() })
	if len(seen) != 2 || seen[ips[1].Unmap()] != 1 || seen[ips[3]] != 1 {
		t.Fatal(seen)
	}
	if !strings.Contains(r.Local, "已连接并验证证书") || !strings.Contains(r.Local, "待核实") || r.Share != r.Local {
		t.Fatal(r)
	}
	for _, ip := range ips {
		if strings.Contains(r.Share, ip.String()) {
			t.Error("address surfaced")
		}
	}
}
func TestHealthNoConnectOnResolverFailure(t *testing.T) {
	for _, e := range []error{nil, fmt.Errorf("sensitive-error")} {
		r := healthProbe(context.Background(), func(context.Context, string, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, e
		}, func(context.Context, netip.Addr) bool { t.Error("unexpected connection"); return true })
		if strings.Contains(r.Local, "sensitive-error") || strings.Contains(r.Share, "已连接") {
			t.Fatal(r)
		}
	}
}
