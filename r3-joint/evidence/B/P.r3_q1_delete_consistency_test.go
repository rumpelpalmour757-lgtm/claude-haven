package workbench

// R3 第三轮｜独立验证最小测试 v2（仅测试代码，不改产品逻辑）
// 任务单第二批·实验 1-5：删除/更新浏览器档案的失败一致性。
// 与 v1 的区别：虚拟机侧改为真实文件（cookies/<id>、downloads/profile-<id>/），
// 用 SHA-256 前后对照证明文件确实被删或未被删；并断言连接（专属网络链路）状态。
// 宿主保存失败用“档案目录为符号链接”注入：load 跟随链接可读，
// save 经 EnsurePrivateDir 拒绝链接目录而失败（真实失败路径，非测试桩）。

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
)

const (
	r3q1IDA   = "a1b2c3d4e5f6a1b2c3d4e5f6"
	r3q1IDB   = "11223344556677889900aabb"
	r3q1NodeX = "b2c3d4e5f6a1b2c3d4e5f6a7"
)

// r3q1Guest 模拟虚拟机侧：记录 /profile-delete 调用，并真正删除档案文件。
type r3q1Guest struct {
	mu            sync.Mutex
	deletes       int
	failStatus    int // !=0：以该状态拒绝（wipe=false）或删完后回复失败（wipe=true）
	failAfterWipe bool
	dir           string // 虚拟机文件根
}

func (g *r3q1Guest) cookiePath(id string) string { return filepath.Join(g.dir, "cookies", id) }
func (g *r3q1Guest) dlPath(id string) string     { return filepath.Join(g.dir, "downloads", "profile-"+id) }

func (g *r3q1Guest) seed(id string) {
	for _, p := range []string{g.cookiePath(id), filepath.Join(g.dlPath(id), "data.bin")} {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			panic(err)
		}
		if err := os.WriteFile(p, []byte("虚拟机数据-"+id+"-"+filepath.Base(p)), 0o600); err != nil {
			panic(err)
		}
	}
}

func (g *r3q1Guest) wipe(id string) {
	_ = os.Remove(g.cookiePath(id))
	_ = os.RemoveAll(g.dlPath(id))
}

// treeHash 返回 id 的虚拟机文件树摘要（路径+内容 SHA-256），不存在返回 "ABSENT"。
func (g *r3q1Guest) treeHash(id string) string {
	var paths []string
	for _, root := range []string{g.cookiePath(id), g.dlPath(id)} {
		_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() {
				return nil
			}
			paths = append(paths, p)
			return nil
		})
	}
	if len(paths) == 0 {
		return "ABSENT"
	}
	sort.Strings(paths)
	h := sha256.New()
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			return "UNREADABLE:" + err.Error()
		}
		sum := sha256.Sum256(b)
		rel, _ := filepath.Rel(g.dir, p)
		io.WriteString(h, rel+"="+hex.EncodeToString(sum[:])+"\n")
	}
	return hex.EncodeToString(h.Sum(nil))
}

func r3q1Profile(id string, number int, name, notes string) BrowserProfile {
	return BrowserProfile{
		ID:           id,
		Number:       number,
		Name:         name,
		Group:        defaultProfileGroup,
		Notes:        notes,
		AutoTimezone: true,
		AutoLanguage: true,
		Fingerprint: BrowserProfileFingerprint{
			DisplayWidth:    1920,
			DisplayHeight:   1080,
			BrowserWidth:    1440,
			BrowserHeight:   900,
			DisplayScale:    2,
			GraphicsBackend: "auto",
			WebGL:           "native",
			Canvas:          "native",
			WebRTCPolicy:    "disable_non_proxied_udp",
			ExtensionSuffix: "0123456789abcdef",
		},
	}
}

func r3q1WriteStore(t *testing.T, dir string, profiles ...BrowserProfile) {
	t.Helper()
	data, err := json.Marshal(browserProfileStore{
		Version:    browserProfilesVersion,
		NextNumber: len(profiles) + 1,
		Profiles:   profiles,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, browserProfilesFilename), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func r3q1Load(t *testing.T, profileDir string) browserProfileStore {
	t.Helper()
	store, err := (&Server{profile: profileDir}).loadBrowserProfiles()
	if err != nil {
		t.Fatalf("reload store: %v", err)
	}
	return store
}

func r3q1Req(id string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/api/browser-profiles/"+id, nil)
	req.SetPathValue("id", id)
	req.Header.Set("Content-Type", "application/json")
	return req
}

func r3q1UpdateReq(id, body string) *http.Request {
	req := httptest.NewRequest(http.MethodPut, "/api/browser-profiles/"+id, strings.NewReader(body))
	req.SetPathValue("id", id)
	req.Header.Set("Content-Type", "application/json")
	return req
}

// r3q1Server 组装一个带假客机（真实文件）与一条假专属网络链路的 Server。
func r3q1Server(t *testing.T, profileDir string, guest *r3q1Guest) *Server {
	t.Helper()
	s := &Server{profile: profileDir, ready: true, credentials: guestCredentials{Token: "c9-r3q1-token"}}
	s.browserControl = browserClientForTest(t, s, browserTransport(func(r *http.Request) (*http.Response, error) {
		guest.mu.Lock()
		defer guest.mu.Unlock()
		if r.Method == http.MethodPost && r.URL.Path == "/profile-delete" {
			guest.deletes++
			var in struct {
				ID string `json:"id"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			if guest.failStatus != 0 && !guest.failAfterWipe {
				return &http.Response{
					StatusCode: guest.failStatus,
					Body:       io.NopCloser(strings.NewReader(`{"error":"guest refused: window close failed"}`)),
				}, nil
			}
			guest.wipe(in.ID)
			if guest.failStatus != 0 && guest.failAfterWipe {
				return &http.Response{
					StatusCode: guest.failStatus,
					Body:       io.NopCloser(strings.NewReader(`{"error":"reply lost after wipe"}`)),
				}, nil
			}
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"ok":true}`))}, nil
	}))
	// 预置一条“环境正在使用专属网络”的链路，供连接状态断言。
	s.accountNetworks.links = map[string]*accountNetworkLink{}
	return s
}

func r3q1SeedLink(s *Server, id string) {
	s.accountNetworks.mu.Lock()
	defer s.accountNetworks.mu.Unlock()
	s.accountNetworks.links[id] = &accountNetworkLink{done: make(chan struct{}), cancel: func() {}}
}

func r3q1LinkExists(s *Server, id string) bool {
	s.accountNetworks.mu.Lock()
	defer s.accountNetworks.mu.Unlock()
	return s.accountNetworks.links[id] != nil
}

func r3q1Deletes(g *r3q1Guest) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.deletes
}

// 新场景：档案目录为符号链接 → 保存失败但读取正常。
func r3q1SymlinkedProfile(t *testing.T) (realDir, link string) {
	t.Helper()
	realDir = t.TempDir()
	link = filepath.Join(t.TempDir(), "profile-link")
	if err := os.Symlink(realDir, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	return realDir, link
}

// ---------------------------------------------------------------------------
// 实验 0：正常对照。
// ---------------------------------------------------------------------------
func TestR3Q1DeleteSuccessBaseline(t *testing.T) {
	dir := t.TempDir()
	guest := &r3q1Guest{dir: filepath.Join(dir, "guest")}
	r3q1WriteStore(t, dir, r3q1Profile(r3q1IDA, 1, "环境 #1", ""), r3q1Profile(r3q1IDB, 2, "环境 #2", ""))
	guest.seed(r3q1IDA)
	guest.seed(r3q1IDB)
	bBefore := guest.treeHash(r3q1IDB)

	s := r3q1Server(t, dir, guest)
	r3q1SeedLink(s, r3q1IDA)
	r3q1SeedLink(s, r3q1IDB)
	rec := httptest.NewRecorder()
	s.deleteBrowserProfile(rec, r3q1Req(r3q1IDA))
	if rec.Code != http.StatusOK {
		t.Fatalf("delete status = %d body=%s", rec.Code, rec.Body.String())
	}
	store := r3q1Load(t, dir)
	if store.findIndex(r3q1IDA) >= 0 {
		t.Fatal("A still listed after successful delete")
	}
	if store.findIndex(r3q1IDB) < 0 {
		t.Fatal("B was removed by A's delete")
	}
	if guest.treeHash(r3q1IDA) != "ABSENT" {
		t.Fatal("A guest files still present after successful delete")
	}
	if guest.treeHash(r3q1IDB) != bBefore {
		t.Fatal("B guest files changed")
	}
	if r3q1LinkExists(s, r3q1IDA) {
		t.Fatal("A network link still present after delete")
	}
	if !r3q1LinkExists(s, r3q1IDB) {
		t.Fatal("B network link was stopped")
	}
	if got := r3q1Deletes(guest); got != 1 {
		t.Fatalf("guest delete calls = %d, want 1", got)
	}
}

// ---------------------------------------------------------------------------
// 实验 1：拒绝关闭虚拟机旧窗口 → 操作完全未生效。
// ---------------------------------------------------------------------------
func TestR3Q1DeleteGuestRefusesWindowClose(t *testing.T) {
	dir := t.TempDir()
	guest := &r3q1Guest{dir: filepath.Join(dir, "guest"), failStatus: http.StatusInternalServerError}
	r3q1WriteStore(t, dir, r3q1Profile(r3q1IDA, 1, "环境 #1", ""), r3q1Profile(r3q1IDB, 2, "环境 #2", ""))
	guest.seed(r3q1IDA)
	guest.seed(r3q1IDB)
	aBefore, bBefore := guest.treeHash(r3q1IDA), guest.treeHash(r3q1IDB)

	s := r3q1Server(t, dir, guest)
	r3q1SeedLink(s, r3q1IDA)
	rec := httptest.NewRecorder()
	s.deleteBrowserProfile(rec, r3q1Req(r3q1IDA))
	if rec.Code == http.StatusOK {
		t.Fatalf("delete reported success although guest refused: body=%s", rec.Body.String())
	}
	store := r3q1Load(t, dir)
	if store.findIndex(r3q1IDA) < 0 || store.findIndex(r3q1IDB) < 0 {
		t.Fatalf("records changed although guest refused: %+v", store.Profiles)
	}
	if guest.treeHash(r3q1IDA) != aBefore {
		t.Fatal("A guest files changed although guest refused")
	}
	if guest.treeHash(r3q1IDB) != bBefore {
		t.Fatal("B guest files changed")
	}
	if !r3q1LinkExists(s, r3q1IDA) {
		t.Fatal("A network link was stopped although nothing succeeded")
	}
	t.Logf("window-refuse status=%d body=%s", rec.Code, rec.Body.String())
}

// ---------------------------------------------------------------------------
// 实验 4：虚拟机已完成删除，但电脑端没有收到成功回复。
// ---------------------------------------------------------------------------
func TestR3Q1DeleteReplyLostAfterWipe(t *testing.T) {
	dir := t.TempDir()
	guest := &r3q1Guest{dir: filepath.Join(dir, "guest"), failStatus: http.StatusInternalServerError, failAfterWipe: true}
	r3q1WriteStore(t, dir, r3q1Profile(r3q1IDA, 1, "环境 #1", ""), r3q1Profile(r3q1IDB, 2, "环境 #2", ""))
	guest.seed(r3q1IDA)
	guest.seed(r3q1IDB)
	bBefore := guest.treeHash(r3q1IDB)

	s := r3q1Server(t, dir, guest)
	r3q1SeedLink(s, r3q1IDA)
	rec := httptest.NewRecorder()
	s.deleteBrowserProfile(rec, r3q1Req(r3q1IDA))
	if rec.Code == http.StatusOK {
		t.Fatalf("reported success although reply failed: body=%s", rec.Body.String())
	}
	store := r3q1Load(t, dir)
	if store.findIndex(r3q1IDA) < 0 {
		t.Fatal("A record removed although host saw a failure")
	}
	if guest.treeHash(r3q1IDA) != "ABSENT" {
		t.Fatal("expected A guest files wiped before reply loss")
	}
	if guest.treeHash(r3q1IDB) != bBefore {
		t.Fatal("B guest files changed")
	}
	// 重启后：界面仍显示 A，虚拟机文件已不存在。
	restarted := r3q1Load(t, dir)
	if restarted.findIndex(r3q1IDA) < 0 {
		t.Fatal("A disappeared after restart although reply failed")
	}
	if guest.treeHash(r3q1IDA) != "ABSENT" {
		t.Fatal("A guest files resurrected after restart")
	}
	t.Logf("reply-lost status=%d body=%s", rec.Code, rec.Body.String())
}

// ---------------------------------------------------------------------------
// 实验 3：电脑端保存配置失败 → 客机文件已删、宿主记录保留（界面仍显示档案）。
// ---------------------------------------------------------------------------
func TestR3Q1DeleteSaveFailsAfterGuestWipe(t *testing.T) {
	realDir, link := r3q1SymlinkedProfile(t)
	guest := &r3q1Guest{dir: filepath.Join(realDir, "guest")}
	r3q1WriteStore(t, realDir, r3q1Profile(r3q1IDA, 1, "环境 #1", ""), r3q1Profile(r3q1IDB, 2, "环境 #2", ""))
	guest.seed(r3q1IDA)
	guest.seed(r3q1IDB)
	bBefore := guest.treeHash(r3q1IDB)

	s := r3q1Server(t, link, guest)
	r3q1SeedLink(s, r3q1IDA)
	r3q1SeedLink(s, r3q1IDB)
	rec := httptest.NewRecorder()
	s.deleteBrowserProfile(rec, r3q1Req(r3q1IDA))

	if rec.Code == http.StatusOK {
		t.Fatalf("delete reported success although save failed: body=%s", rec.Body.String())
	}
	if got := r3q1Deletes(guest); got != 1 {
		t.Fatalf("guest delete calls = %d, want 1", got)
	}
	// 文件级证据：A 的虚拟机文件确实已被删除。
	if guest.treeHash(r3q1IDA) != "ABSENT" {
		t.Fatal("expected A guest files actually wiped before save failure")
	}
	// 界面仍会列出 A：宿主记录未删除。
	store := r3q1Load(t, link)
	if store.findIndex(r3q1IDA) < 0 {
		t.Fatal("expected A record to survive the failed save")
	}
	if store.findIndex(r3q1IDB) < 0 {
		t.Fatal("B record was affected")
	}
	if guest.treeHash(r3q1IDB) != bBefore {
		t.Fatal("B guest files changed")
	}
	// 连接：保存失败前链路已被停止。
	if r3q1LinkExists(s, r3q1IDA) {
		t.Fatal("A network link still present although delete ran")
	}
	if !r3q1LinkExists(s, r3q1IDB) {
		t.Fatal("B network link was stopped")
	}
	// 重启后：A 仍在列表，虚拟机文件仍不存在。
	restarted := r3q1Load(t, link)
	if restarted.findIndex(r3q1IDA) < 0 {
		t.Fatal("A disappeared after restart although save failed")
	}
	if guest.treeHash(r3q1IDA) != "ABSENT" {
		t.Fatal("A guest files resurrected after restart")
	}
	t.Logf("save-fail status=%d body=%s", rec.Code, rec.Body.String())
}

// ---------------------------------------------------------------------------
// 实验 5（删除）：解除故障后重试 → 恢复、不重复、不误删 B、不误报成功。
// ---------------------------------------------------------------------------
func TestR3Q1DeleteSaveFailThenRetryClears(t *testing.T) {
	realDir, link := r3q1SymlinkedProfile(t)
	guest := &r3q1Guest{dir: filepath.Join(realDir, "guest")}
	r3q1WriteStore(t, realDir, r3q1Profile(r3q1IDA, 1, "环境 #1", ""), r3q1Profile(r3q1IDB, 2, "环境 #2", ""))
	guest.seed(r3q1IDA)
	guest.seed(r3q1IDB)
	bBefore := guest.treeHash(r3q1IDB)

	s := r3q1Server(t, link, guest)
	rec := httptest.NewRecorder()
	s.deleteBrowserProfile(rec, r3q1Req(r3q1IDA))
	if rec.Code == http.StatusOK {
		t.Fatalf("first attempt unexpectedly succeeded: %s", rec.Body.String())
	}

	// 解除故障：改用真实目录（保存恢复正常）。
	s2 := r3q1Server(t, realDir, guest)
	rec2 := httptest.NewRecorder()
	s2.deleteBrowserProfile(rec2, r3q1Req(r3q1IDA))
	if rec2.Code != http.StatusOK {
		t.Fatalf("retry status = %d body=%s", rec2.Code, rec2.Body.String())
	}
	store := r3q1Load(t, realDir)
	if store.findIndex(r3q1IDA) >= 0 {
		t.Fatal("A still listed after retry")
	}
	if store.findIndex(r3q1IDB) < 0 {
		t.Fatal("B was removed by the retry")
	}
	if guest.treeHash(r3q1IDA) != "ABSENT" {
		t.Fatal("A guest files present after retry")
	}
	if guest.treeHash(r3q1IDB) != bBefore {
		t.Fatal("B guest files changed by retry")
	}
	if got := r3q1Deletes(guest); got != 2 {
		t.Fatalf("guest delete calls = %d, want 2 (idempotent retry)", got)
	}
}

// ---------------------------------------------------------------------------
// 实验 2/5（更新）：修改 A 保存失败 → 旧设置与连接保持；解除故障重试 → 只生效一次。
// ---------------------------------------------------------------------------
func TestR3Q1UpdateSaveFailsThenRetryAppliesOnce(t *testing.T) {
	realDir, link := r3q1SymlinkedProfile(t)
	guest := &r3q1Guest{dir: filepath.Join(realDir, "guest")}
	r3q1WriteStore(t, realDir, r3q1Profile(r3q1IDA, 1, "环境 #1", "备注-旧"), r3q1Profile(r3q1IDB, 2, "环境 #2", "B-备注"))
	guest.seed(r3q1IDA)
	guest.seed(r3q1IDB)
	bBefore := guest.treeHash(r3q1IDB)

	s := r3q1Server(t, link, guest)
	r3q1SeedLink(s, r3q1IDA)
	body := `{"name":"环境 #1","notes":"备注-新"}`
	rec := httptest.NewRecorder()
	s.updateBrowserProfile(rec, r3q1UpdateReq(r3q1IDA, body))
	if rec.Code == http.StatusOK {
		t.Fatalf("update reported success although save failed: body=%s", rec.Body.String())
	}
	store := r3q1Load(t, link)
	idxA := store.findIndex(r3q1IDA)
	if idxA < 0 {
		t.Fatal("A disappeared")
	}
	if store.Profiles[idxA].Notes != "备注-旧" {
		t.Fatalf("A notes changed to %q although save failed", store.Profiles[idxA].Notes)
	}
	// 更新失败不应触碰客机文件与链路。
	if guest.treeHash(r3q1IDA) == "ABSENT" || guest.treeHash(r3q1IDB) != bBefore {
		t.Fatal("guest files changed by a failed update")
	}
	if !r3q1LinkExists(s, r3q1IDA) {
		t.Fatal("A network link was stopped by a failed update")
	}
	if got := r3q1Deletes(guest); got != 0 {
		t.Fatalf("update must not touch the guest, got %d calls", got)
	}
	t.Logf("update save-fail status=%d body=%s", rec.Code, rec.Body.String())

	// 解除故障后重试：设置只生效一次，B 保持不变。
	s2 := r3q1Server(t, realDir, guest)
	r3q1SeedLink(s2, r3q1IDA)
	rec2 := httptest.NewRecorder()
	s2.updateBrowserProfile(rec2, r3q1UpdateReq(r3q1IDA, body))
	if rec2.Code != http.StatusOK {
		t.Fatalf("retry status = %d body=%s", rec2.Code, rec2.Body.String())
	}
	store2 := r3q1Load(t, realDir)
	idx2 := store2.findIndex(r3q1IDA)
	if idx2 < 0 || store2.Profiles[idx2].Notes != "备注-新" {
		t.Fatalf("retry did not apply the update: %+v", store2.Profiles)
	}
	if store2.findIndex(r3q1IDB) < 0 || store2.Profiles[store2.findIndex(r3q1IDB)].Notes != "B-备注" {
		t.Fatal("B was modified by A's retry")
	}
	if guest.treeHash(r3q1IDB) != bBefore {
		t.Fatal("B guest files changed")
	}
}
