package main

import "testing"

func TestCacheProcessOwnersAndNode(t *testing.T) {
	cacheProcessBusy := func(owner cacheOwner, name string) bool {
		var a cacheActivity
		return a.busy(owner, false, func() string { return name })
	}
	for _, name := range []string{"Claude", "Claude.exe", "Claude Helper (GPU)", "claude-code", "node", "NODE.EXE", "nodejs", "node22", "2.3.11"} {
		if !cacheProcessBusy(cacheCurrent, name) || !cacheProcessBusy(cacheUnknown, name) {
			t.Errorf("missed candidate %q", name)
		}
		if cacheProcessBusy(cacheOther, name) {
			t.Errorf("blocked other account %q", name)
		}
	}
	for _, name := range []string{"WebClient", "unrelatedclaude", "unrelated-node", "notnode.exe", "nodepad.exe", "noderunner.exe", "service"} {
		if cacheProcessBusy(cacheCurrent, name) || cacheProcessBusy(cacheUnknown, name) {
			t.Errorf("false positive %q", name)
		}
	}
	if !cacheProcessBusy(cacheCurrent, "") {
		t.Fatal("missing name accepted")
	}
}

func TestCacheSkipOtherProcessAndValidateSelf(t *testing.T) {
	noName := func() string { t.Fatal("unrelated executable read"); return "" }
	var a cacheActivity
	if a.busy(cacheOther, false, noName) || a.sawSelf {
		t.Fatal("unrelated account affected self-check")
	}
	if !a.busy(cacheUnknown, true, noName) || !a.busy(cacheOther, true, noName) || a.sawSelf {
		t.Fatal("unverified own PID accepted")
	}
	if a.busy(cacheCurrent, true, noName) || !a.sawSelf {
		t.Fatal("self check failed")
	}
	if !a.busy(cacheUnknown, false, func() string { return "node.exe" }) {
		t.Fatal("unattributed Node allowed")
	}
}
