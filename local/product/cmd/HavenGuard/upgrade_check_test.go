package main

import (
	"errors"
	"strings"
	"testing"
)

func TestUpgradeUninstallCheckEvidence(t *testing.T) {
	for _, tt := range []struct {
		name       string
		registered string
		rules      bool
		hints      []string
		want       string
	}{
		{name: "normal", want: "未见本工具登记或规则线索，仍需人工核对系统防火墙"},
		{name: "registered", registered: testSID, want: "请先按 3/4 撤回并复查，再升级/卸载"},
		{name: "rules", registered: testSID, rules: true, want: "请先按 3/4 撤回并复查，再升级/卸载"},
		{name: "candidate", hints: []string{otherSID}, want: "请先按 3/4 撤回并复查，再升级/卸载"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := fixture(t)
			f.receipt, f.active = tt.registered, tt.rules
			f.hints = func() ([]string, error) { return tt.hints, nil }
			f.action("5")
			got := f.log.String()
			if f.writes != 0 || f.prompts != 0 || f.receipt != tt.registered || f.active != tt.rules {
				t.Fatal("upgrade check changed state", got)
			}
			if !strings.Contains(got, tt.want) {
				t.Fatal(got)
			}
			if strings.Contains(got, "可删除规则或登记") || strings.Contains(got, "已删除规则或登记") {
				t.Fatal("check must never describe deletion as available", got)
			}
		})
	}
}

func TestUpgradeUninstallCheckFailuresForbidUpgrade(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(*model)
	}{
		{name: "read failure", run: func(f *model) {
			f.ctrl.Read = func() (string, error) { return "", errors.New("record read failed") }
		}},
		{name: "status failure", run: func(f *model) {
			f.receipt = testSID
			f.ctrl.Status = func(string) (bool, error) { return false, errors.New("status read failed") }
		}},
		{name: "hint failure", run: func(f *model) {
			f.hints = func() ([]string, error) { return nil, errors.New("hint read failed") }
		}},
		{name: "malformed registration", run: func(f *model) {
			f.receipt = "not-a-sid"
		}},
		{name: "malformed hint", run: func(f *model) {
			f.hints = func() ([]string, error) { return []string{"foreign text"}, nil }
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := fixture(t)
			tt.run(f)
			f.action("5")
			got := f.log.String()
			if f.writes != 0 || f.prompts != 0 || !strings.Contains(got, "无法确认，禁止升级/卸载") {
				t.Fatal(got)
			}
			if strings.Contains(got, "foreign text") {
				t.Fatal("untrusted clue text echoed", got)
			}
		})
	}
}

func TestUpgradeUninstallCheckIsRepeatableAndReadOnly(t *testing.T) {
	f := fixture(t)
	reads, statuses, hints := 0, 0, 0
	f.ctrl.Read = func() (string, error) {
		reads++
		return "", nil
	}
	f.ctrl.Status = func(string) (bool, error) {
		statuses++
		return false, nil
	}
	f.hints = func() ([]string, error) {
		hints++
		return nil, nil
	}
	f.action("5")
	f.action("5")
	if f.writes != 0 || f.prompts != 0 || f.receipt != "" || f.active {
		t.Fatal("repeated check changed state", f.log.String())
	}
	if reads != 2 || statuses != 0 || hints != 2 {
		t.Fatal("each check must repeat its read-only inventory", reads, statuses, hints)
	}
	if strings.Count(f.log.String(), "未见本工具登记或规则线索，仍需人工核对系统防火墙") != 2 {
		t.Fatal(f.log.String())
	}
}

func TestUpgradeCheckRequiresInjectedReader(t *testing.T) {
	ok := func() (string, error) { return "", nil }
	status := func(string) (bool, error) { return false, nil }
	hints := func() ([]string, error) { return nil, nil }
	for _, tt := range []struct {
		recorded func() (string, error)
		status   func(string) (bool, error)
		hints    func() ([]string, error)
	}{
		{nil, status, hints}, {ok, nil, hints}, {ok, status, nil},
	} {
		if got := evaluateUpgradeCheck(tt.recorded, tt.status, tt.hints); got.decision != upgradeUnknown {
			t.Fatal("missing dependency must not report a clear system")
		}
	}
}
