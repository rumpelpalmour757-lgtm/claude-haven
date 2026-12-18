package main

// Native port of the kit's offline/explicit live split. Private display text and
// shareable observations are assembled separately, never by redacting raw logs.
import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"time"
)

type HealthResult struct{ Local, Share string }
type healthState uint8

const (
	hUnknown healthState = iota
	hSeen
	hAbsent
)

type healthData struct {
	up, v4, v6, tunnel                         healthState
	route4, route6, dns, proxy, firewall, auto healthState
	zone                                       string
}

func hState(b bool) healthState {
	if b {
		return hSeen
	}
	return hAbsent
}
func (s healthState) text(yes, no string) string {
	switch s {
	case hSeen:
		return yes
	case hAbsent:
		return no
	}
	return "待核实"
}

func healthZone(zone string) string {
	if len(zone) == 0 || len(zone) > 100 || strings.Contains(zone, "..") {
		return "待核实"
	}
	for _, c := range zone {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune(" _+-./()", c)) {
			return "待核实"
		}
	}
	return zone
}

func healthRender(h healthData, now time.Time) HealthResult {
	var b strings.Builder
	b.WriteString("网络配置  ·  离线快照\n")
	for _, row := range []struct {
		label string
		state healthState
	}{
		{"启用的非回环网卡", h.up}, {"本地 IPv4 地址", h.v4}, {"本地 IPv6 地址", h.v6},
		{"IPv4 默认路由", h.route4}, {"IPv6 默认路由", h.route6}, {"DNS 服务器配置", h.dns},
		{"代理设置线索", h.proxy}, {"隧道接口线索", h.tunnel},
	} {
		fmt.Fprintf(&b, "  %s    %s\n", row.label, row.state.text("已发现", "未发现"))
	}
	fmt.Fprintf(&b, "  防火墙配置    %s\n", h.firewall.text("显示已开启", "存在关闭项"))
	b.WriteString("防火墙配置不证明出站阻断。未验证实际出口、DNS 加密或应用流量隔离。\n")
	share := b.String()
	_, offset := now.Zone()
	sign := "+"
	if offset < 0 {
		sign = "-"
		offset = -offset
	}
	fmt.Fprintf(&b, "\n时区  ·  仅本机显示\n  系统时区    %s\n  当前进程时间偏移    UTC%s%02d:%02d\n  自动时区设置线索    %s\n", healthZone(h.zone), sign, offset/3600, (offset%3600)/60, h.auto.text("显示已开启", "显示已关闭"))
	b.WriteString("系统时区可能影响所有账户。Haven 没有更改它。\n")
	return HealthResult{Local: b.String(), Share: share}
}

// Limit output even if an OS component malfunctions.
type healthBuffer struct{ strings.Builder }

func (b *healthBuffer) Write(p []byte) (int, error) {
	if len(p) > 1024*1024-b.Len() {
		return 0, os.ErrInvalid
	}
	return b.Builder.Write(p)
}
func healthRun(ctx context.Context, exe, dir string, env []string, args ...string) (string, bool) {
	c := exec.CommandContext(ctx, exe, args...)
	c.Dir = dir
	c.Env = env
	c.WaitDelay = 300 * time.Millisecond
	var dst healthBuffer
	c.Stdout = &dst
	if c.Run() != nil {
		return "", false
	}
	return strings.TrimSpace(dst.String()), true
}

// Missing observations must never turn into a positive result.
func healthInspect() HealthResult {
	ctx, cancel := context.WithTimeout(context.Background(), 9*time.Second)
	defer cancel()
	type signal struct {
		sys  bool
		data healthData
	}
	done := make(chan signal, 2)
	go func() { done <- signal{true, healthSystem(ctx)} }()
	go func() { done <- signal{false, healthInterfaces()} }()
	var d, ifaces healthData
collect:
	for i := 0; i < 2; i++ {
		select {
		case <-ctx.Done():
			break collect
		case r := <-done:
			if r.sys {
				d = r.data
			} else {
				ifaces = r.data
			}
		}
	}
	d.up, d.v4, d.v6, d.tunnel = ifaces.up, ifaces.v4, ifaces.v6, ifaces.tunnel
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
		if os.Getenv(k) != "" {
			d.proxy = hSeen
			break
		}
	}
	return healthRender(d, time.Now())
}

func healthInterfaces() healthData {
	list, err := net.Interfaces()
	if err != nil || len(list) == 0 {
		return healthData{}
	}
	d := healthData{up: hAbsent, v4: hAbsent, v6: hAbsent, tunnel: hAbsent}
	uncertain := false
	for _, v := range list {
		if v.Flags&net.FlagLoopback != 0 || v.Flags&net.FlagUp == 0 {
			continue
		}
		d.up = hSeen
		name := strings.ToLower(v.Name)
		if v.Flags&net.FlagPointToPoint != 0 || strings.HasPrefix(name, "utun") || strings.HasPrefix(name, "tun") ||
			strings.HasPrefix(name, "tap") || strings.HasPrefix(name, "wg") || strings.Contains(name, "vpn") || strings.Contains(name, "tunnel") {
			d.tunnel = hSeen
		}
		addresses, e := v.Addrs()
		if e != nil {
			uncertain = true
			continue
		}
		for _, a := range addresses {
			if ip, ok := a.(*net.IPNet); ok && ip.IP.IsGlobalUnicast() {
				if ip.IP.To4() != nil {
					d.v4 = hSeen
				} else {
					d.v6 = hSeen
				}
			}
		}
	}
	if uncertain {
		if d.v4 == hAbsent {
			d.v4 = hUnknown
		}
		if d.v6 == hAbsent {
			d.v6 = hUnknown
		}
	}
	return d
}

// OS output helpers live here so the parser tests run without either host.
func healthSystemTokens(s string) healthData {
	var h healthData
	used := make(map[string]bool)
	for _, row := range strings.Fields(s) {
		k, v, ok := strings.Cut(row, "=")
		if !ok || used[k] || v != "0" && v != "1" {
			return healthData{}
		}
		used[k] = true
		val := hState(v == "1")
		switch k {
		case "R4":
			h.route4 = val
		case "R6":
			h.route6 = val
		case "DNS":
			h.dns = val
		case "FW":
			h.firewall = val
		default:
			return healthData{}
		}
	}
	return h
}
func healthMacProxies(s string) healthState {
	if !strings.HasPrefix(s, "<dictionary> {") || !strings.HasSuffix(s, "}") {
		return hUnknown
	}
	for _, row := range strings.Split(s, "\n") {
		k, v, ok := strings.Cut(row, ":")
		switch strings.TrimSpace(k) {
		case "HTTPEnable", "HTTPSEnable", "SOCKSEnable", "ProxyAutoConfigEnable", "ProxyAutoDiscoveryEnable", "FTPEnable":
			if !ok {
				return hUnknown
			}
			switch strings.TrimSpace(v) {
			case "1":
				return hSeen
			case "0":
			default:
				return hUnknown
			}
		}
	}
	return hAbsent
}
func healthMacDNS(s string) healthState {
	if !strings.HasPrefix(s, "DNS configuration") {
		return hUnknown
	}
	for _, row := range strings.Split(s, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(row), "nameserver[") {
			continue
		}
		_, val, ok := strings.Cut(row, ":")
		a, e := netip.ParseAddr(strings.TrimSpace(val))
		if ok && e == nil && !a.IsUnspecified() {
			return hSeen
		}
		return hUnknown
	}
	return hAbsent
}
func healthMacRoute(s string) healthState {
	header := false
	for _, row := range strings.Split(s, "\n") {
		f := strings.Fields(row)
		if len(f) < 3 {
			continue
		}
		if f[0] == "Destination" && f[1] == "Gateway" && f[2] == "Flags" {
			header = true
		}
		if header && (f[0] == "default" || strings.HasPrefix(f[0], "default%") || f[0] == "0.0.0.0/0" || f[0] == "::/0") {
			return hSeen
		}
	}
	if header {
		return hAbsent
	}
	return hUnknown
}

// Only direct TLS to the named public test server on 443. Resolve once, pin
// each selected literal, and have crypto/tls verify the certificate for that
// hostname. Do not follow redirects, use browser credentials or send HTTP.
const healthSite = "example.com"

var healthDeny = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
}

func healthEligible(a netip.Addr) bool {
	if !a.IsGlobalUnicast() || a.IsPrivate() || a.Is4In6() || a.Zone() != "" {
		return false
	}
	if a.Is6() && a.As16()[0]&0xe0 != 0x20 {
		return false
	}
	for _, p := range healthDeny {
		if p.Contains(a) {
			return false
		}
	}
	return true
}
func healthTLS(ctx context.Context, a netip.Addr) bool {
	if !healthEligible(a) {
		return false
	}
	network := "tcp4"
	if a.Is6() {
		network = "tcp6"
	}
	d := tls.Dialer{Config: &tls.Config{ServerName: healthSite, MinVersion: tls.VersionTLS12}}
	conn, e := d.DialContext(ctx, network, net.JoinHostPort(a.String(), "443"))
	if e != nil {
		return false
	}
	_ = conn.Close()
	return true
}
func healthLive() HealthResult {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	return healthProbe(ctx, net.DefaultResolver.LookupNetIP, healthTLS)
}

func healthProbe(ctx context.Context, lookup func(context.Context, string, string) ([]netip.Addr, error), dial func(context.Context, netip.Addr) bool) HealthResult {
	c, stop := context.WithTimeout(ctx, 3500*time.Millisecond)
	ips, e := lookup(c, "ip", healthSite+".")
	stop()
	var picked [2]netip.Addr
	dns := "待核实"
	if e == nil && len(ips) > 0 {
		dns = "已返回地址"
		for _, a := range ips {
			// Go may return IPv4 in its IPv4-mapped IPv6 representation.
			// Classify, filter and dial the canonical IPv4 address.
			if a.Zone() != "" {
				continue
			}
			a = a.Unmap()
			if !healthEligible(a) {
				continue
			}
			i := 0
			if a.Is6() {
				i = 1
			}
			if !picked[i].IsValid() {
				picked[i] = a
			}
		}
	}
	states := [2]string{"未测到可用公网地址", "未测到可用公网地址"}
	done := make(chan int, 2)
	n := 0
	for i, a := range picked {
		if !a.IsValid() {
			continue
		}
		states[i] = "未证实连通，待核实"
		n++
		go func() {
			if dial(ctx, a) {
				done <- i
			} else {
				done <- -1
			}
		}()
	}
	for ; n > 0; n-- {
		select {
		case i := <-done:
			if i >= 0 {
				states[i] = "已连接并验证证书"
			}
		case <-ctx.Done():
			n = 0
		}
	}
	s := fmt.Sprintf("联网抽检  ·  example.com\n  系统域名解析    %s\n  IPv4 TLS    %s\n  IPv6 TLS    %s\n仅反映 Haven 本次连接。解析可能命中缓存，超时不能证明已被阻断。\n", dns, states[0], states[1])
	return HealthResult{Local: s, Share: s}
}
