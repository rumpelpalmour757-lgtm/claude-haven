package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"havenlocal/internal/lockplan"
	"net"
	"net/netip"
	"os"
	"time"
)

type connVerdict byte

const (
	unresolved connVerdict = iota
	unconfirmed
	deniedByOS
	tlsConfirmed
	tcpOnly
)

func (v connVerdict) text() string {
	switch v {
	case tlsConfirmed:
		return "TCP 连通，TLS 证书已验证"
	case tcpOnly:
		return "TCP 已连通，证书未验证"
	case deniedByOS:
		return "本机明确拒绝连接"
	case unconfirmed:
		return "连接未确认，不能当作阻断成功"
	default:
		return "没有可用地址，未实测"
	}
}

func measureConnection(ctx context.Context, a netip.Addr) connVerdict {
	if !healthEligible(a) {
		return unresolved
	}
	network := "tcp4"
	if a.Is6() {
		network = "tcp6"
	}
	d := net.Dialer{}
	c, err := d.DialContext(ctx, network, net.JoinHostPort(a.String(), "443"))
	if err != nil {
		if errors.Is(err, os.ErrPermission) || networkPermission(err) {
			return deniedByOS
		}
		return unconfirmed
	}
	defer c.Close()
	client := tls.Client(c, &tls.Config{ServerName: healthSite, MinVersion: tls.VersionTLS12})
	if client.HandshakeContext(ctx) != nil {
		return tcpOnly
	}
	return tlsConfirmed
}

type checkAccount struct {
	who                    session
	loop                   uint8
	compared, ownerChanged bool
	during                 [2]connVerdict
	connected, denied      [2]bool
	mark                   [32]byte
	addrs                  [2]netip.Addr
	at                     time.Time
	baseline               [2]connVerdict
	role                   string
}

func (p checkAccount) active(now time.Time) bool {
	return withinWindow(p.at, now, 10*time.Minute)
}
func (p checkAccount) sameNetwork(mark [32]byte) bool { return p.mark == mark && mark != [32]byte{} }
func (p *checkAccount) invalidateChanged(mark [32]byte) {
	if !p.at.IsZero() && !p.sameNetwork(mark) {
		*p = checkAccount{}
		fmt.Println("本机地址变化或无法确认，请重新建立双账户基线。")
	}
}
func summaryForProbe(now, prev connVerdict, prior, work bool) string {
	if work && (now == tlsConfirmed || now == tcpOnly) {
		return "当前账户仍能连接此地址。若期望断网，请暂停使用并检查规则。"
	}
	if !prior || prev != tlsConfirmed {
		return "缺少同地址的成功基线。"
	}
	if work && now == deniedByOS {
		return "同一地址从连通变为明确拒绝。仅限此项测试。"
	}
	if !work && now == tlsConfirmed {
		return "同一地址仍可连通，请另测日常应用和 VPN。"
	}
	if !work {
		return "主账户对照发生变化。请暂停试用，先撤回再排查。"
	}
	return "结果待核实。超时、断线、证书异常都不能证明访问被限制。"
}

// Explicitly initiated, same-program comparison on each user. No cross-user
// file or identifier exchange. The baseline stays in process memory only.
func (p *checkAccount) menu(ask askUser, identity probeIdentity) {
	fmt.Println("双账户验收  /  两个账户分别运行同一检查程序。结果不写入文件，角色须与当前账户权限和本地目录相符。另一账户须在独立窗口实测。")
	fmt.Println("1  回环自检   2  建立联网基线   3  限制期间对照   6  撤回后复测   0  返回")
	fmt.Println("4  系统解析   5  实验室双机验收（已有 TCP、新 TCP 和 UDP）")
	v := ask("选择 › ")
	if extraChecks(v, ask, identity) {
		return
	}
	restoring := v == "6"
	if restoring {
		v = "3"
	}
	if v == "1" {
		mask := lockplan.Loopback()
		for i, n := range []string{"TCP IPv4", "TCP IPv6", "UDP IPv4", "UDP IPv6"} {
			seen := "未证实，可能未启用或被阻止"
			if mask&(1<<i) != 0 {
				seen = "可用"
			}
			fmt.Println(n, seen)
		}
		fmt.Println("回环只在本机测试，不代表能否访问互联网。")
		return
	}
	if v != "2" && v != "3" {
		return
	}
	if v == "3" && !p.active(time.Now()) {
		*p = checkAccount{}
		fmt.Println("未找到十分钟内的基线。请先选 2。")
		return
	}
	role := ask("本次角色  1 主账户  2 工作账户  其他返回 › ")
	if role != "1" && role != "2" {
		return
	}
	if restoring {
		fmt.Println("撤回后以原地址恢复连通为目标。请选择建立基线时的角色。")
	}
	if v == "3" {
		if p.role != role {
			fmt.Println("请保持与基线相同的账户角色。")
			return
		}
		fmt.Println("将沿用当前窗口中基线的临时测试地址，不重新查询域名。")
	}
	fmt.Println("本项还会在本机复测 TCP、UDP 回环，并复核当前账户角色。")
	if v == "2" {
		if !optInLive(ask) {
			return
		}
	} else {
		fmt.Println("测试站点 example.com 可能看到来源地址，连接可能不经应用代理。只检查 TLS，不发送 HTTP 内容。")
		if ask("允许本次联网对照？输入 1 开始 › ") != "1" {
			return
		}
		if !p.active(time.Now()) {
			*p = checkAccount{}
			fmt.Println("基线已过期。")
			return
		}
	}
	who, valid := identity(role)
	if !valid {
		*p = checkAccount{}
		fmt.Println("未核实角色、权限或本地目录，未发起联网测试。先用 20 核对，在测试机的管理员主账户选 1，在独立标准账户选 3。")
		return
	}
	startMark := interfaceMark()
	started := time.Now()
	if startMark == [32]byte{} || (v == "3" && !p.matches(who, role, startMark, started)) {
		*p = checkAccount{}
		fmt.Println("账户、时限或本机地址变化。已停止，须重新建立基线。")
		return
	}
	ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	if v == "2" {
		*p = checkAccount{}
		r, cancel := context.WithTimeout(ctx, 4*time.Second)
		list, e := net.DefaultResolver.LookupNetIP(r, "ip", healthSite+".")
		cancel()
		if e != nil {
			fmt.Println("解析未成功，无法建立对照。")
			return
		}
		p.addrs = pickForProbe(list)
	}
	type observed struct {
		i      int
		result connVerdict
	}
	ch := make(chan observed, 2)
	for i, a := range p.addrs {
		go func() { ch <- observed{i, measureConnection(ctx, a)} }()
	}
	var now [2]connVerdict
	for range 2 {
		sample := <-ch
		now[sample.i] = sample.result
	}
	loop := lockplan.Loopback()
	after, valid := identity(role)
	endMark := interfaceMark()
	ended := time.Now()
	if !valid || who != after || startMark != endMark || !withinWindow(started, ended, time.Minute) || (v == "3" && !p.matches(after, role, endMark, ended)) {
		*p = checkAccount{}
		fmt.Println("账户或网络变化、核对超时或对照过期，本轮无效，请优先核实主账户和撤回状态。")
		return
	}
	var results [2]string
	var local string
	if v == "3" {
		results, local = p.compare(now, loop, restoring)
	}
	for i, t := range []string{"IPv4", "IPv6"} {
		fmt.Println(t, now[i].text())
		if v == "3" {
			fmt.Println("  ", results[i])
		}
	}
	if v == "3" {
		fmt.Println(local)
		if restoring {
			fmt.Println("本次对照已结束。复测请重新建立基线。")
		}
	}
	if v == "2" {
		if now[0] == tlsConfirmed || now[1] == tlsConfirmed {
			p.mark = startMark
			p.at = started
			p.who = who
			p.loop = loop
			if loop == 0 {
				fmt.Println("未建立有效回环基线，不能证明本机通信可用。")
			}
			p.baseline = now
			p.role = role
			fmt.Println("基线已记录，十分钟内可回到同一窗口选 19 → 3。退出窗口会清空。")
		} else {
			*p = checkAccount{}
			fmt.Println("无可用的成功基线。")
		}
	}
	fmt.Println("这里只测 Haven 新建的 TCP 连接。请另查 QUIC、系统代发、本机代理、主账户浏览器和 VPN。缺少任一地址族的证据均需复核。")
}

func pickForProbe(list []netip.Addr) (picked [2]netip.Addr) {
	for _, a := range list {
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
	return
}
