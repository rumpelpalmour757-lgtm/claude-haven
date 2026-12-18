package main

import (
	"strings"
	"testing"
	"time"
)

func TestProbeRequiresOriginalAccountAndNetwork(t *testing.T) {
	at := time.Now()
	p := checkAccount{mark: [32]byte{1}, role: "1", who: session{"home", "id", false}, at: at}
	if !p.matches(p.who, "1", p.mark, at.Add(time.Minute)) {
		t.Fatal("original primary not recognized")
	}
	for _, s := range []session{{}, {"other", "id", false}, {"home", "other", false}, {"home", "id", true}} {
		if p.matches(s, "1", p.mark, at) {
			t.Fatal("changed session accepted")
		}
	}
	if p.matches(p.who, "2", p.mark, at) || p.matches(p.who, "1", [32]byte{}, at) || p.matches(p.who, "1", p.mark, at.Add(10*time.Minute)) {
		t.Fatal("invalid comparison")
	}
}
func TestProbeDeclinesUnverifiedRoleBeforeAnyNetwork(t *testing.T) {
	for _, opt := range []string{"2", "3", "6"} {
		p := checkAccount{role: "2", at: time.Now()}
		answers := []string{opt, "2", "1"}
		called := 0
		p.menu(func(string) string { a := answers[0]; answers = answers[1:]; return a }, func(role string) (session, bool) {
			if role != "2" {
				t.Fatal("role changed")
			}
			called++
			return session{}, false
		})
		if len(answers) != 0 || called != 1 || p != (checkAccount{}) {
			t.Fatal("rejected origin retained")
		}
	}
}
func TestNoRecoveryClaimWithoutMiddlePhase(t *testing.T) {
	base := [2]connVerdict{tlsConfirmed, tlsConfirmed}
	for _, role := range []string{"1", "2"} {
		p := checkAccount{role: role, baseline: base, at: time.Now(), loop: 15}
		r, _ := p.compare(base, 15, true)
		if !strings.Contains(r[0], "未验证恢复") || p != (checkAccount{}) {
			t.Fatal("missing middle phase passed or baseline persisted")
		}
	}
}
func TestWorkLeakCannotBeOverwrittenByLaterDenial(t *testing.T) {
	base := [2]connVerdict{tlsConfirmed, tlsConfirmed}
	for _, v := range []connVerdict{tlsConfirmed, tcpOnly} {
		p := checkAccount{role: "2", baseline: base}
		p.compare([2]connVerdict{v, deniedByOS}, 15, false)
		r, _ := p.compare([2]connVerdict{deniedByOS, deniedByOS}, 15, false)
		if !strings.Contains(r[0], "曾连通") {
			t.Fatal("earlier evidence lost")
		}
		r, _ = p.compare(base, 15, true)
		if !strings.Contains(r[0], "未通过") || !strings.Contains(r[1], "已恢复 TLS") || p != (checkAccount{}) {
			t.Fatal("incorrect evidence scope")
		}
	}
}
func TestTimeoutAndMissingAddressDoNotProveFilter(t *testing.T) {
	for _, v := range []connVerdict{unresolved, unconfirmed} {
		p := checkAccount{role: "2", baseline: [2]connVerdict{tlsConfirmed, unresolved}}
		p.compare([2]connVerdict{v, deniedByOS}, 0, false)
		r, _ := p.compare([2]connVerdict{tlsConfirmed, tlsConfirmed}, 15, true)
		if !strings.Contains(r[0], "无法确认") || !strings.Contains(r[1], "没有同地址") {
			t.Fatal("unsupported conclusion")
		}
	}
}
func TestMainRegressionStickyAndIndependent(t *testing.T) {
	base := [2]connVerdict{tlsConfirmed, tlsConfirmed}
	for _, fail := range []connVerdict{tcpOnly, deniedByOS, unconfirmed, unresolved} {
		p := checkAccount{role: "1", baseline: base, loop: 15}
		p.compare([2]connVerdict{tlsConfirmed, fail}, 15, false)
		p.compare(base, 15, false)
		r, note := p.compare(base, 15, true)
		if !strings.Contains(note, "主账户曾有异常") || strings.Contains(r[1], "三次均通过") {
			t.Fatal("prior failure lost")
		}
	}
	for prior := uint8(0); prior < 16; prior++ {
		for current := uint8(0); current < 16; current++ {
			p := checkAccount{role: "1", baseline: base, loop: prior}
			_, msg := p.compare(base, current, false)
			lost := prior&^current != 0
			if strings.Contains(msg, "优先撤回") != lost || p.ownerChanged != lost {
				t.Fatalf("loopback %d -> %d", prior, current)
			}
			_, msg = p.compare(base, prior, true)
			if strings.Contains(msg, "主账户曾有异常") != lost {
				t.Fatal("loss masked after recovery")
			}
		}
	}
}
