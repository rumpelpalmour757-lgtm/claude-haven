package workbench

// Detector self-check for TestR3CrossModuleProperty.
//
// The property test has never reported 串账户 or 真实冲突未拦下. That only
// means something if the checks can see those faults at all, so each case
// here injects one fault by hand into a fresh world (test code only, no
// business code changed) and requires the matching finding.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func xHas(w *xWorld, class, contains string) bool {
	for _, f := range w.findings {
		if f.Class == class && strings.Contains(f.Detail, contains) {
			return true
		}
	}
	return false
}

func xRequire(t *testing.T, w *xWorld, class, contains string) {
	t.Helper()
	if !xHas(w, class, contains) {
		t.Fatalf("expected [%s] containing %q, got %+v", class, contains, w.findings)
	}
}

func TestR3CrossModuleDetectors(t *testing.T) {
	const seed = 20261800

	t.Run("clean world has no findings", func(t *testing.T) {
		w := newXWorld(t, seed)
		w.check()
		if len(w.findings) != 0 {
			t.Fatalf("clean world: %+v", w.findings)
		}
	})

	t.Run("other environment's account in the list", func(t *testing.T) {
		w := newXWorld(t, seed)
		a, b := w.envs[0], w.envs[1]
		own, foreign := a.ownAccount(), b.ownAccount()
		if own == nil || foreign == nil {
			t.Fatal("missing account")
		}
		// The product's save refuses this list, so the check is fed it directly.
		a.checkAccountList(claudeAccountList{Accounts: []claudeAccount{*own, *foreign}})
		xRequire(t, w, xCross, "的账号列表出现 B")
		xRequire(t, w, xCross, "的账号列表有 2 个账号")
	})

	t.Run("other environment's account written into the file", func(t *testing.T) {
		w := newXWorld(t, seed)
		a, b := w.envs[0], w.envs[1]
		foreign := b.ownAccount()
		path := filepath.Join(a.s.profile, "<wsl-user>-accounts.json")
		a.s.claudeAccounts.mu.Lock()
		list, err := a.s.loadClaudeAccounts()
		a.s.claudeAccounts.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		foreign.Number = list.LastNumber + 1
		list.Accounts = append(list.Accounts, *foreign)
		if err := writePrivate(path, list); err != nil {
			t.Fatal(err)
		}
		w.check()
		// The product refuses to load it (fails closed); the check must say so.
		xRequire(t, w, xInconsistent, "产品拒绝载入")
	})

	t.Run("pinned owner rewritten", func(t *testing.T) {
		w := newXWorld(t, seed)
		a, b := w.envs[0], w.envs[1]
		if err := os.WriteFile(filepath.Join(a.s.profile, "account-owner.json"), b.pin, 0o600); err != nil {
			t.Fatal(err)
		}
		w.check()
		xRequire(t, w, xCross, "固定账号记录被改写")
	})

	t.Run("task bound to the other environment's account", func(t *testing.T) {
		w := newXWorld(t, seed)
		a, b := w.envs[0], w.envs[1]
		foreign := b.ownAccount()
		record := a.record(a.tasks[0].id)
		record.Account = claudeSelection{ID: foreign.ID, GuestID: foreign.guestID(), Subject: foreign.subject()}
		a.writeRecord(record)
		w.check()
		xRequire(t, w, xCross, "的会话绑定到 B 的身份")
		xRequire(t, w, xCross, "的会话绑定到不属于本环境的账号")
	})

	t.Run("terminal running on the other environment's account", func(t *testing.T) {
		w := newXWorld(t, seed)
		a, b := w.envs[0], w.envs[1]
		foreign := b.ownAccount()
		tab := a.tasks[0].tab
		tab.mu.Lock()
		tab.claudeAccountID = foreign.ID
		tab.mu.Unlock()
		w.check()
		xRequire(t, w, xCross, "在不属于本环境的账号上运行")
	})

	t.Run("step changes the other environment", func(t *testing.T) {
		saved := xOps
		defer func() { xOps = saved }()
		xOps = []xOp{{"inject", 1, func(e *xEnv) {
			other := e.other()
			if err := os.WriteFile(filepath.Join(other.s.profile, "x-injected"), []byte("x"), 0o600); err != nil {
				e.w.t.Fatal(err)
			}
		}}}
		w := newXWorld(t, seed)
		w.run(5)
		xRequire(t, w, xCross, "执行 inject 后")
		if w.step != 1 {
			t.Fatalf("run did not stop at the first crossing: step %d", w.step)
		}
	})

	t.Run("step changes the other environment's terminal", func(t *testing.T) {
		saved := xOps
		defer func() { xOps = saved }()
		xOps = []xOp{{"inject", 1, func(e *xEnv) {
			tab := e.other().tasks[0].tab
			tab.mu.Lock()
			tab.loginNotice = "x"
			tab.mu.Unlock()
		}}}
		w := newXWorld(t, seed)
		w.run(1)
		xRequire(t, w, xCross, "终端变化")
	})

	t.Run("foreign login left running after a fresh check", func(t *testing.T) {
		w := newXWorld(t, seed)
		a := w.envs[0]
		task := a.tasks[0]
		record := a.record(task.id)
		// The tick saw a new login of C, but the terminal is still live:
		// the product never ran here, which is the fault.
		a.truth = xIdentC
		a.hint = r3Hint("9", xIdentC, "")
		a.judgeTick(task, record, task.state.stamp, "ready")
		xRequire(t, w, xMissedBlock, "仍在运行")
	})

	t.Run("own login from this terminal stopped after reconnect", func(t *testing.T) {
		w := newXWorld(t, seed)
		a := w.envs[0]
		task := a.tasks[0]
		record := a.record(task.id)
		a.loginTab = task.tab
		a.hint = r3Hint("9", a.own, "old-connection")
		task.tab.mu.Lock()
		task.tab.loginNotice = "这个账号的登录已在其他终端更改。"
		task.tab.mu.Unlock()
		task.tab.stopPTY()
		<-task.tab.done
		a.judgeTick(task, record, task.state.stamp, "ready")
		xRequire(t, w, xFalseStop, "R3-7d")
	})
}
