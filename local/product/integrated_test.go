package main

import (
	"strings"
	"testing"
	"time"
)

func TestOnlyEvidenceCanPass(t *testing.T) {
	for _, bad := range []string{"", "1111111111111111", "1000000000000020", "1000100000000000", "0000000000000000\nusername", "2222222222", "000000000000000x"} {
		if _, e := kitFormat([]byte(bad), false); e == nil {
			t.Fatal("invalid verdict accepted")
		}
	}
	if _, e := kitFormat([]byte("1100111011100000"), true); e == nil {
		t.Fatal("disconnect reported without test")
	}
	s, e := kitFormat([]byte("1200000002201100\r\n"), false)
	if e != nil || strings.Count(s, "未实测") != 5 || !strings.Contains(s, "16  [待核实]") {
		t.Fatal("projection incomplete", s)
	}
	online, e := kitFormat([]byte("0000110010000000"), true)
	if e != nil || strings.Count(online, "未实测") != 2 || strings.Count(online, "已通过") != 3 {
		t.Fatal("invalid monitor result")
	}
}
func TestIntegratedReportOmission(t *testing.T) {
	q := inspection{local: healthRender(healthData{zone: "Asia/Singapore", auto: hSeen}, time.Now()), live: HealthResult{Local: "/Users/OwnerSecret 203.0.113.1", Share: "已验证证书"}}
	q.network = observedNetwork{q.local, [32]byte{1}}
	q.localAt, q.liveAt, q.kitAt = time.Now(), time.Now(), time.Now()
	q.kit, _ = kitFormat([]byte("1200000002201100"), false)
	v := verdict{true, true, true, true, false}
	page := q.html(v)
	for _, p := range []string{"Asia/Singapore", "OwnerSecret", "203.0.113.1", "UTC+", "自动时区", "http://", "https://", "<script", "<iframe", "<img"} {
		if strings.Contains(page, p) {
			t.Fatal(p)
		}
	}
	for _, p := range []string{"不验证账户断网", "已验证证书", "16  [待核实]", "default-src 'none'"} {
		if !strings.Contains(page, p) {
			t.Fatal("missing", p)
		}
	}
}
func TestMaintenanceConfirm(t *testing.T) {
	for _, x := range []string{"", "1", "yes", "confirm", "CONFIRM?", "0"} {
		if validConfirm(x) || optInLive(func(string) string { return "0" }) {
			t.Fatal("non opt-in")
		}
	}
	if !validConfirm("CONFIRM") {
		t.Fatal("confirmation")
	}
}
