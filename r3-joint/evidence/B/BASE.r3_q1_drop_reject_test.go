package workbench

// R3 第三轮｜仅适用于包含 <wsl-user>/r3-account-network 改动的副本。
// 实验 2：清理连接被拒（dropAccountNetwork 失败）时删除/更新档案的取证。
// 文件级证据：虚拟机侧 cookies/<id> 与 downloads/profile-<id> 的前后 SHA-256。

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Lee-xeo/Claude-Cage/internal/cage"
)

// r3q1FakeVMRunning 写入 cage-running.json，使 vmAlive(profile, workspace)
// 判定环境正在运行（PID=测试进程，Started="" 恒匹配）。
func r3q1FakeVMRunning(t *testing.T, profileDir string) {
	t.Helper()
	workspace := environmentWorkspace(profileDir)
	instance := cage.InstanceName(profileDir, workspace)
	dir := filepath.Join(profileDir, "state", "lima", instance)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	payload := []byte(`{"pid":` + strconv.Itoa(os.Getpid()) + `,"started":""}`)
	if err := os.WriteFile(filepath.Join(dir, "cage-running.json"), payload, 0o600); err != nil {
		t.Fatal(err)
	}
}

// 删除 A 时连接清理被拒：客机文件已删（哈希证据）、409 返回、宿主记录保留、链路已断。
func TestR3Q1DeleteConnectionCleanupRejected(t *testing.T) {
	dir := t.TempDir()
	guest := &r3q1Guest{dir: filepath.Join(dir, "guest")}
	r3q1WriteStore(t, dir, r3q1Profile(r3q1IDA, 1, "环境 #1", ""), r3q1Profile(r3q1IDB, 2, "环境 #2", ""))
	guest.seed(r3q1IDA)
	guest.seed(r3q1IDB)
	bBefore := guest.treeHash(r3q1IDB)
	r3q1FakeVMRunning(t, dir)

	s := r3q1Server(t, dir, guest)
	r3q1SeedLink(s, r3q1IDA)
	r3q1SeedLink(s, r3q1IDB)

	rec := httptest.NewRecorder()
	s.deleteBrowserProfile(rec, r3q1Req(r3q1IDA))
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusConflict, rec.Body.String())
	}
	if got := r3q1Deletes(guest); got != 1 {
		t.Fatalf("guest delete calls = %d, want 1 (guest data wiped before cleanup)", got)
	}
	// 文件级证据：A 的虚拟机文件确实已被删除。
	if guest.treeHash(r3q1IDA) != "ABSENT" {
		t.Fatal("expected A guest files actually wiped before cleanup rejection")
	}
	store := r3q1Load(t, dir)
	if store.findIndex(r3q1IDA) < 0 {
		t.Fatal("A record lost although cleanup was rejected")
	}
	if store.findIndex(r3q1IDB) < 0 {
		t.Fatal("B record was affected")
	}
	if guest.treeHash(r3q1IDB) != bBefore {
		t.Fatal("B guest files changed")
	}
	// 连接：清理被拒时本地链路已被断开（dropAccountNetwork 先停链路再问客机）。
	if r3q1LinkExists(s, r3q1IDA) {
		t.Fatal("A network link still present although cleanup ran")
	}
	if !r3q1LinkExists(s, r3q1IDB) {
		t.Fatal("B network link was stopped")
	}
	body := rec.Body.String()
	// 提示不得宣称数据已删除（否则与实际一致）；也不得宣称一切正常。
	if strings.Contains(body, "已清除") || strings.Contains(body, "已删除") {
		t.Fatalf("message claims data already removed: %s", body)
	}
	t.Logf("cleanup-rejected status=%d body=%s", rec.Code, body)

	// 重启后：记录仍在，虚拟机文件仍不存在。
	restarted := r3q1Load(t, dir)
	if restarted.findIndex(r3q1IDA) < 0 {
		t.Fatal("A disappeared after restart")
	}
	if guest.treeHash(r3q1IDA) != "ABSENT" {
		t.Fatal("A guest files resurrected after restart")
	}
}

// 修改 A（清空专属出口）时连接清理被拒：不落盘、旧设置保留、链路已断、B 不变。
func TestR3Q1UpdateConnectionCleanupRejectedKeepsSettings(t *testing.T) {
	dir := t.TempDir()
	guest := &r3q1Guest{dir: filepath.Join(dir, "guest")}
	profileA := r3q1Profile(r3q1IDA, 1, "环境 #1", "备注-旧")
	profileA.ProxyNodeID = r3q1NodeX
	r3q1WriteStore(t, dir, profileA, r3q1Profile(r3q1IDB, 2, "环境 #2", "B-备注"))
	guest.seed(r3q1IDA)
	guest.seed(r3q1IDB)
	bBefore := guest.treeHash(r3q1IDB)
	r3q1FakeVMRunning(t, dir)

	s := r3q1Server(t, dir, guest)
	r3q1SeedLink(s, r3q1IDA)
	r3q1SeedLink(s, r3q1IDB)

	// 省略 proxy_node_id → 输入为空，触发清空出口的 dropAccountNetwork。
	body := `{"name":"环境 #1","notes":"备注-新"}`
	rec := httptest.NewRecorder()
	s.updateBrowserProfile(rec, r3q1UpdateReq(r3q1IDA, body))
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusConflict, rec.Body.String())
	}
	store := r3q1Load(t, dir)
	idxA := store.findIndex(r3q1IDA)
	if idxA < 0 {
		t.Fatal("A disappeared")
	}
	if store.Profiles[idxA].Notes != "备注-旧" {
		t.Fatalf("A notes changed although cleanup rejected: %q", store.Profiles[idxA].Notes)
	}
	if store.Profiles[idxA].ProxyNodeID != r3q1NodeX {
		t.Fatalf("A exit changed although cleanup rejected: %q", store.Profiles[idxA].ProxyNodeID)
	}
	if idxB := store.findIndex(r3q1IDB); idxB < 0 || store.Profiles[idxB].Notes != "B-备注" {
		t.Fatal("B record was affected")
	}
	if guest.treeHash(r3q1IDA) == "ABSENT" || guest.treeHash(r3q1IDB) != bBefore {
		t.Fatal("guest files changed by a refused update")
	}
	// 连接：设置说出口仍是 X，但 A 的链路已被断开（提示与实际不一致）。
	if r3q1LinkExists(s, r3q1IDA) {
		t.Fatal("A network link still present although drop ran")
	}
	if !r3q1LinkExists(s, r3q1IDB) {
		t.Fatal("B network link was stopped")
	}
	if got := r3q1Deletes(guest); got != 0 {
		t.Fatalf("update must not wipe the guest, got %d calls", got)
	}
	t.Logf("update cleanup-rejected status=%d body=%s", rec.Code, rec.Body.String())
}
