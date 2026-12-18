package main

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"strings"
	"time"
)

// The two expected fields are supplied independently of codesign output.
// A distributor can additionally fix both values at build time using -X.
var pinnedManagerTeam string
var pinnedManagerID string
var legalManagerID = regexp.MustCompile("^[a-zA-Z0-9-]+([.][a-zA-Z0-9-]+)+[.]havenlocal[.]filter$")
var legalManagerTeam = regexp.MustCompile("^[A-Z0-9]{10}$")

func configuredManager() (bool, bool) {
	if pinnedManagerTeam == "" && pinnedManagerID == "" {
		return false, true
	}
	return true, legalManagerTeam.MatchString(pinnedManagerTeam) && legalManagerID.MatchString(pinnedManagerID)
}

func managerIdentity(output string) (string, string, bool) {
	var team, id string
	teams, ids := 0, 0
	for _, line := range strings.Split(output, "\n") {
		if value, found := strings.CutPrefix(line, "Identifier="); found {
			id = value
			ids++
		}
		if value, found := strings.CutPrefix(line, "TeamIdentifier="); found {
			team = value
			teams++
		}
	}
	if teams != 1 || ids != 1 || !legalManagerID.MatchString(id) || !legalManagerTeam.MatchString(team) {
		return "", "", false
	}
	if configured, valid := configuredManager(); !valid || configured && !trustedManager(pinnedManagerTeam, pinnedManagerID, team, id) {
		return "", "", false
	}
	return id, team, true
}

func trustedManager(expectedTeam, expectedID, team, id string) bool {
	if !legalManagerTeam.MatchString(team) || !legalManagerID.MatchString(id) || expectedTeam != team || expectedID != id {
		return false
	}
	if pinnedManagerTeam != "" || pinnedManagerID != "" {
		return pinnedManagerTeam == team && pinnedManagerID == id
	}
	return true
}

func localSAMName(qualified, computer string) (string, bool) {
	machine, name, found := strings.Cut(qualified, "\\")
	if !found || machine == "" || !strings.EqualFold(machine, computer) || strings.TrimSpace(name) == "" || strings.ContainsAny(name, "\\/\x00\r\n") {
		return "", false
	}
	return name, true
}

type osLookup func(context.Context, string, string) ([]netip.Addr, error)

// A resolver answer can come from cache. No positive or negative response proves
// whether a packet left the machine. Never send the result to the shared report.
func dnsObservation(ask askUser, lookup osLookup) string {
	fmt.Println("单独测试系统 DNS。将通过当前系统解析器查询 example.com，解析服务可能看到来源地址。")
	fmt.Println("不指定外部 DNS、不改设置、不清缓存。若工作账户必须保持离线，请取消。")
	if ask("允许本次解析？输入 1 继续，其他输入取消 › ") != "1" {
		return "已取消，未查询。"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	values, err := lookup(ctx, "ip", healthSite+".")
	if err != nil || len(values) == 0 {
		return "本次未取得可用解析结果。超时或失败不能证明 DNS 被拦截。"
	}
	v4, v6 := false, false
	for _, ip := range values {
		ip = ip.Unmap()
		if ip.IsValid() {
			v4 = v4 || ip.Is4()
			v6 = v6 || ip.Is6()
		}
	}
	label := "未识别地址类型"
	switch {
	case v4 && v6:
		label = "IPv4 和 IPv6"
	case v4:
		label = "仅 IPv4"
	case v6:
		label = "仅 IPv6"
	}
	return "系统解析结果 · " + label + "。可能来自缓存或本机服务，未验证外网请求、DNS 出口或账户隔离。"
}

func extraChecks(option string, ask askUser, identity probeIdentity) bool {
	switch option {
	case "4":
		fmt.Println(dnsObservation(ask, net.DefaultResolver.LookupNetIP))
	case "5":
		labProbe(ask, identity)
	default:
		return false
	}
	return true
}
