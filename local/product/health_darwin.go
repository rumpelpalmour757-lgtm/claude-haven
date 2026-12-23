package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"
)

func healthSystem(ctx context.Context) healthData {
	var h healthData
	if target, e := os.Readlink("/etc/localtime"); e == nil {
		if _, zone, ok := strings.Cut(target, "/zoneinfo/"); ok {
			h.zone = zone
		}
	}
	run := func(exe string, args ...string) string {
		c, stop := context.WithTimeout(ctx, 1100*time.Millisecond)
		defer stop()
		out, _ := healthRun(c, exe, "/", []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin", "LC_ALL=C", "LANG=C"}, args...)
		return out
	}
	switch run("/usr/bin/defaults", "read", "/Library/Preferences/com.apple.timezone.auto", "Active") {
	case "1":
		h.auto = hSeen
	case "0":
		h.auto = hAbsent
	}
	h.dns = healthMacDNS(run("/usr/sbin/scutil", "--dns"))
	h.proxy = healthMacProxies(run("/usr/sbin/scutil", "--proxy"))
	h.route4 = healthMacRoute(run("/usr/sbin/netstat", "-rn", "-f", "inet"))
	h.route6 = healthMacRoute(run("/usr/sbin/netstat", "-rn", "-f", "inet6"))
	switch fw := run("/usr/libexec/ApplicationFirewall/socketfilterfw", "--getglobalstate"); {
	case strings.Contains(fw, "State = 1"), strings.Contains(fw, "State = 2"):
		h.firewall = hSeen
	case strings.Contains(fw, "State = 0"):
		h.firewall = hAbsent
	}
	return h
}

func healthTimeSettings() error {
	if _, e := macRun("/usr/bin/open", "x-apple.systempreferences:com.apple.Date-Time-Settings.extension"); e != nil {
		return errors.New("请在系统设置里打开“通用”下的“日期与时间”。")
	}
	return nil
}
