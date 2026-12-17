//go:build !windows

package workbench

// R3 第二批｜独立恢复场景测试（仅测试代码）。
// 复用 r3_relay_restore_unix_test.go 的模拟客机与同步点（真实 SSH 进程不存在），
// 覆盖：A 恢复中 B 断线并交换；重复恢复请求；三个时点主动停止；先失败后成功再迟到结果。
// 全部身份、节点与工作目录均为虚构；不使用真实账户、真实网络或真实虚拟机。

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

type r3q2Fixture struct {
	s     *Server
	g     *r3RelayGuest
	nodes []string
	a, b  string
}

func r3q2New(t *testing.T) *r3q2Fixture {
	t.Helper()
	h := newFakeSSHHost(t)
	s := testServer(t)
	g := newR3RelayGuest(t, h, s)
	nodes := r3Nodes(t, s, g)
	a, b := strings.Repeat("a", 24), strings.Repeat("b", 24)
	g.ids[a], g.ids[b] = "A", "B"
	owners := r3Owners{
		accounts: map[string]string{a: nodes[0]},
		profiles: map[string]string{b: nodes[1]},
	}
	r3SaveOwners(t, s, owners)
	g.inUse(t, a, b)
	readyForAccountRelays(t, s)
	for _, id := range []string{a, b} {
		if err := s.ensureAccountNetwork(t.Context(), id, owners.node(id)); err != nil {
			t.Fatal(err)
		}
	}
	return &r3q2Fixture{s: s, g: g, nodes: nodes, a: a, b: b}
}

func (f *r3q2Fixture) drop(t *testing.T, id string) {
	t.Helper()
	links := r3Links(f.s)
	n, ok := links[id]
	if !ok {
		t.Fatalf("no live relay for %s before drop", f.g.name(id))
	}
	f.g.touch(t, "drop-"+strconv.Itoa(n))
}

func (f *r3q2Fixture) waiting(t *testing.T) string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		entries, _ := os.ReadDir(f.g.state)
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "waiting-") {
				return strings.TrimPrefix(e.Name(), "waiting-")
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("no restore attempt was held before timeout")
	return ""
}

func (f *r3q2Fixture) settle(t *testing.T, ids ...string) {
	t.Helper()
	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		live := r3Links(f.s)
		all := true
		for _, id := range ids {
			if _, ok := live[id]; !ok {
				all = false
			}
		}
		if all {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Errorf("settle timeout; live=%v started=%v", r3Links(f.s), f.g.started())
}

func (f *r3q2Fixture) report(t *testing.T, name string) {
	t.Helper()
	r3Report(t, map[string]any{
		"test": name, "live": r3Links(f.s), "started": f.g.started(),
		"probe_count": r3q2ProbeCount(f.g),
	})
}

func r3q2ProbeCount(g *r3RelayGuest) int {
	b, err := os.ReadFile(filepath.Join(g.state, "probes"))
	if err != nil {
		return 0
	}
	return strings.Count(string(b), "probe")
}

func (f *r3q2Fixture) relayStartsFor(t *testing.T, id string) int {
	t.Helper()
	count := 0
	for _, r := range f.g.started() {
		if r.ID == f.g.name(id) {
			count++
		}
	}
	return count
}

// A 正在恢复时 B 断线：A 完成后 B 也应恢复；交换 A/B 再测一遍。
func TestR3Q2RestoreWhileOtherDropsSwapped(t *testing.T) {
	for _, swapped := range []bool{false, true} {
		name := "A-restoring-B-drops"
		if swapped {
			name = "B-restoring-A-drops"
		}
		t.Run(name, func(t *testing.T) {
			f := r3q2New(t)
			first, second := f.a, f.b
			if swapped {
				first, second = f.b, f.a
			}
			r3Monitor(t, f.s, time.Second)
			f.g.touch(t, "hold-start")
			f.drop(t, first)
			f.waiting(t) // 第一次恢复被同步点固定住
			f.drop(t, second) // 恰好此时另一个档案断线
			f.g.remove("hold-start")
			f.settle(t, first, second)
			f.report(t, t.Name())
			live := r3Links(f.s)
			if _, ok := live[second]; !ok {
				t.Errorf("namespace %s dropped during restore did not come back", f.g.name(second))
			}
		})
	}
}

// 同一档案在恢复结束前收到第二个恢复请求：不得启动重复中继。
func TestR3Q2DuplicateRestoreRequestStartsOneRelay(t *testing.T) {
	f := r3q2New(t)
	r3Monitor(t, f.s, time.Second)
	f.g.touch(t, "hold-start")
	f.drop(t, f.a)
	f.waiting(t)
	before := f.relayStartsFor(t, f.a)
	f.s.requestAccountNetworkRestore() // 第二个请求（第一个仍在运行）
	f.g.remove("hold-start")
	f.settle(t, f.a)
	time.Sleep(time.Second) // 让迟到的调度再来一轮
	after := f.relayStartsFor(t, f.a)
	f.report(t, t.Name())
	if live := r3Links(f.s); len(live) != 2 {
		t.Errorf("live relays = %v, want exactly A and B", live)
	}
	if after > before+1 {
		t.Errorf("relay starts for A = %d before retry, %d after; expected at most one extra start", before, after)
	}
}

// 在开始 / 进行中 / 即将结束三个时点主动停止任务：旧请求不得让已停止任务重启。
func TestR3Q2StaleRequestDoesNotRestartStoppedTask(t *testing.T) {
	for _, phase := range []string{"start", "middle", "end"} {
		t.Run(phase, func(t *testing.T) {
			f := r3q2New(t)
			r3Monitor(t, f.s, time.Second)
			links := r3Links(f.s)
			f.g.touch(t, "hold-start")
			f.drop(t, f.a)
			n := f.waiting(t)
			// 主动停止 A 的任务：命名空间不再被使用，链路显式停止。
			f.g.inUse(t, f.b)
			f.s.stopAccountNetworkLink(f.a)
			switch phase {
			case "start":
				f.s.requestAccountNetworkRestore()
				f.g.remove("hold-start")
			case "middle":
				f.g.remove("hold-start")
				time.Sleep(300 * time.Millisecond)
				f.s.requestAccountNetworkRestore()
			case "end":
				f.g.remove("hold-start")
				f.g.touch(t, "go-"+n)
				time.Sleep(300 * time.Millisecond)
				f.s.requestAccountNetworkRestore()
			}
			time.Sleep(2 * time.Second)
			// 验收标准是最终状态：已停止的 A 不得留在运行列表；
			// 停止前已经进入启动流程的中继允许完成，但不得再次重启。
			startsForA := f.relayStartsFor(t, f.a)
			f.report(t, t.Name())
			if _, ok := r3Links(f.s)[f.a]; ok {
				t.Errorf("stopped task A came back in phase %s", phase)
			}
			if startsForA > 2 {
				t.Errorf("stale request restarted stopped A %d times in phase %s", startsForA-2, phase)
			}
			_ = links
		})
	}
}

// 第一次恢复失败、第二次成功，随后旧请求/旧结果迟到：最终只有一条有效连接。
func TestR3Q2FirstFailsSecondSucceedsLateRequest(t *testing.T) {
	f := r3q2New(t)
	r3Monitor(t, f.s, time.Second)
	f.g.touch(t, "fail-start")
	f.drop(t, f.a)
	// 等第一次尝试失败并被退避调度（约 2s）。
	time.Sleep(4 * time.Second)
	f.g.remove("fail-start")
	f.s.requestAccountNetworkRestore()
	f.settle(t, f.a)
	// 模拟旧请求/旧结果迟到。
	f.s.requestAccountNetworkRestore()
	time.Sleep(2 * time.Second)
	f.report(t, t.Name())
	live := r3Links(f.s)
	if _, ok := live[f.a]; !ok {
		t.Error("A did not recover after the second attempt")
	}
	if len(live) != 2 {
		t.Errorf("live relays = %v, want exactly A and B (no duplicate)", live)
	}
	if got := f.relayStartsFor(t, f.a); got < 3 {
		t.Errorf("expected at least three starts for A (initial + failed + success), got %d", got)
	}
}
