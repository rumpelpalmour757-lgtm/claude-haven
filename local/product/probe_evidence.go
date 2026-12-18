package main

import (
	"strings"
	"time"
)

type probeIdentity func(role string) (session, bool)

func (s session) probeRole(role string) bool {
	if s.id == "" || s.home == "" {
		return false
	}
	switch role {
	case "1":
		return !s.standard && s.role() == roleOwner
	case "2":
		return s.standard && s.role() == roleWork
	}
	return false
}

// A baseline never leaves its terminal. Timestamps and identity are checked
// on both sides of the request, including after a slow directory lookup.
func (p checkAccount) matches(s session, role string, mark [32]byte, now time.Time) bool {
	return (role == "1" || role == "2") && p.role == role && p.who == s && s.id != "" && s.home != "" && s.standard == (role == "2") && p.active(now) && p.sameNetwork(mark)
}
func (p *checkAccount) compare(now [2]connVerdict, loop uint8, restoring bool) (lines [2]string, local string) {
	work := p.role == "2"
	for i, n := range now {
		if restoring {
			lines[i] = p.recheckAfter(i, n)
		} else {
			lines[i] = summaryForProbe(n, p.baseline[i], true, work)
			p.during[i] = n
			if n == tlsConfirmed || n == tcpOnly {
				p.connected[i] = true
			}
			if n == deniedByOS {
				p.denied[i] = true
			}
			if p.connected[i] && work && n != tlsConfirmed && n != tcpOnly {
				lines[i] += " 此前限制期间曾连通，不能用后一次结果覆盖。"
			}
			if !work && p.baseline[i] == tlsConfirmed && n != tlsConfirmed {
				p.ownerChanged = true
			}
		}
	}
	local = loopbackComparison(p.loop, loop, work, restoring)
	if !work && p.loop&^loop != 0 {
		p.ownerChanged = true
	}
	if p.ownerChanged {
		local += " 本轮主账户曾有异常或证据缺失，请暂停试用并核对撤回。"
	}
	if restoring {
		*p = checkAccount{}
	} else {
		p.compared = true
	}
	return
}
func (p checkAccount) recheckAfter(i int, n connVerdict) string {
	if p.baseline[i] != tlsConfirmed {
		return "没有同地址的成功基线，恢复状态待核实。"
	}
	if n != tlsConfirmed {
		return "未确认恢复。请先复核已撤回的限制及原有网络，勿反复覆盖配置。"
	}
	if !p.compared {
		return "当前 TLS 连通。缺少限制期间的同账户对照，未验证恢复。"
	}
	if p.role == "1" {
		if p.ownerChanged || p.during[i] != tlsConfirmed {
			return "当前 TLS 连通。主账户曾出现变化或缺少证据，请排查。"
		}
		return "该地址三次均通过 TLS 检查。仍需复查主账户应用和 VPN。"
	}
	if p.connected[i] {
		return "当前 TLS 连通。限制期间也曾连通，隔离验收未通过。"
	}
	if !p.denied[i] {
		return "当前 TLS 连通。未见明确拒绝，无法确认本轮限制的实际效果。"
	}
	return "该地址在明确拒绝后已恢复 TLS 连通。只代表这一个地址和测试程序。"
}
func loopbackComparison(baseline, current uint8, work, recovering bool) string {
	if baseline == 0 {
		return "没有成功的回环基线，本机通信待核实。"
	}
	missing := baseline &^ current
	if missing == 0 {
		return "基线中可用的回环项本次仍可用。仅限本机。"
	}
	var lost []string
	for i, name := range []string{"TCP IPv4", "TCP IPv6", "UDP IPv4", "UDP IPv6"} {
		if missing&(1<<i) != 0 {
			lost = append(lost, name)
		}
	}
	msg := "原可用回环项目本次未确认（" + strings.Join(lost, "、") + "）。"
	if !work {
		return msg + " 主账户对照异常，请暂停使用，优先撤回并复核。"
	}
	if recovering {
		return msg + " 工作账户本机通信尚未确认恢复。"
	}
	return msg + " 请单独核查工作账户本机通信。"
}
