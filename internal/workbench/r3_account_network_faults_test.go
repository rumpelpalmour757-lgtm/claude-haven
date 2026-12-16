//go:build !windows

package workbench

// Round 3, independent tests for the account network (test branch only,
// never merged). Two groups of faults around dropAccountNetwork, which stops
// an account's relay first and then asks the guest to remove its namespace:
//
//   - the guest refuses the removal: the account's configuration, the
//     message shown and what still works must agree;
//   - the change reaches the relay and the namespace, then the settings file
//     cannot be written: the old settings must still work, recover safely,
//     and no other account or browser environment may be touched.
//
// Everything runs against the stand-in guest of account_network_unix_test.go
// (fake SSH, namespaces as files) and a fake gate. Identities, exits and
// addresses are fictitious. This is a simulation, not a real VM or device.
//
// A failed save is injected with a file size limit (RLIMIT_FSIZE) for the
// duration of one call: the settings file cannot be written ("file too
// large"), as on a full disk, while reads and the guest stand-in still work.
// It is a simulated write failure, not a real full disk.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/Lee-xeo/Claude-Cage/internal/cage"
)

const (
	r3NetDraft    = "6a7b8c9d0e1f2a3b4c5d6e70" // a sign-in not yet bound
	r3NetAccount  = "7c8d9e0f1a2b3c4d5e6f7a80" // a bound account
	r3NetProfile  = "9e0f1a2b3c4d5e6f7a8b9c01" // the browser environment under test
	r3NetProfile2 = "9e0f1a2b3c4d5e6f7a8b9c02" // another browser environment
)

type r3Net struct {
	t     *testing.T
	s     *Server
	g     *accountNetworkGuest
	x, y  string
	label map[string]string
}

func newR3Net(t *testing.T) *r3Net {
	t.Helper()
	g := newAccountNetworkGuest(t)
	s := testServer(t)
	stopAccountLinksAtEnd(t, s)
	markEnvironmentRunning(t, s)
	x := testAccountNode(t, s, 0)
	y := testAccountNode(t, s, 1)
	r3StartAccountGate(t, s, x, y)
	return &r3Net{t: t, s: s, g: g, x: x, y: y, label: map[string]string{x: "X", y: "Y", "": "-"}}
}

// r3StartAccountGate is startFakeAccountGate for several nodes.
func r3StartAccountGate(t *testing.T, s *Server, nodes ...string) {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "r3net-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	token, runID := strings.Repeat("c", 64), "test-run"
	allowed := map[string]bool{}
	for _, node := range nodes {
		allowed[node] = true
	}
	control, err := net.Listen("unix", filepath.Join(dir, "gate.sock"))
	if err != nil {
		t.Fatal(err)
	}
	gate := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var command struct {
			Action string `json:"action"`
			Node   string `json:"node"`
		}
		if r.Method != http.MethodPost || r.URL.Path != "/control" || r.Header.Get("Authorization") != "Bearer "+token ||
			json.NewDecoder(r.Body).Decode(&command) != nil || command.Action != "account-node" || !allowed[command.Node] {
			http.Error(w, `{"error":"denied"}`, http.StatusForbidden)
			return
		}
		_ = json.NewEncoder(w).Encode(cage.GateStatus{RunID: runID, Policy: cage.SafetyPolicyVersion})
	})}
	go func() { _ = gate.Serve(control) }()
	t.Cleanup(func() { _ = gate.Close() })
	if err := writePrivate(filepath.Join(s.instanceDir(), "cage-gate.json"), map[string]string{"socket": filepath.Join(dir, "gate.sock"), "token": token, "run_id": runID}); err != nil {
		t.Fatal(err)
	}
	for _, node := range nodes {
		ln, err := net.Listen("unix", filepath.Join(dir, "n-"+node))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ln.Close() })
		go func() {
			for {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				_ = conn.Close()
			}
		}()
	}
}

// open starts the relay of id on node, as opening a browser environment, a
// sign-in link or a Desktop does.
func (n *r3Net) open(id, node string) *accountNetworkLink {
	n.t.Helper()
	if err := n.s.ensureAccountNetwork(n.t.Context(), id, node); err != nil {
		n.t.Fatalf("start the relay of %s on %s: %v", id, n.label[node], err)
	}
	link := accountLink(n.s, id)
	if link == nil || link.node != node {
		n.t.Fatalf("no relay of %s on %s after starting it", id, n.label[node])
	}
	return link
}

// running reports the node of the running relay of id, if any.
func (n *r3Net) running(id string) (string, bool) {
	link := accountLink(n.s, id)
	if link == nil {
		return "", false
	}
	select {
	case <-link.done:
		return link.node, false
	default:
		return link.node, true
	}
}

func (n *r3Net) allowDeletes() {
	n.t.Helper()
	if err := os.Remove(filepath.Join(n.g.state, "refuse-delete")); err != nil && !os.IsNotExist(err) {
		n.t.Fatal(err)
	}
}

// withFailingWrites runs fn while no file of this process can grow beyond
// 32 bytes (RLIMIT_FSIZE; SIGXFSZ ignored), so writing a settings file fails
// with "file too large", as on a full disk, before the file is replaced.
// Reads, the guest stand-in's short records and every running relay are
// unaffected. Nothing may be logged inside fn: a log file would be cut too.
func (n *r3Net) withFailingWrites(fn func()) {
	n.t.Helper()
	// The stand-in appends two bytes per guest command to this record; start
	// it empty so that it stays below the limit.
	if err := os.Truncate(filepath.Join(n.g.state, "calls"), 0); err != nil && !os.IsNotExist(err) {
		n.t.Fatal(err)
	}
	var old syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &old); err != nil {
		n.t.Fatal(err)
	}
	limited := old
	limited.Cur = 32
	signal.Ignore(syscall.SIGXFSZ)
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &limited); err != nil {
		signal.Reset(syscall.SIGXFSZ)
		n.t.Fatal(err)
	}
	probe := writePrivate(filepath.Join(n.s.profile, "r3-write-probe.json"), strings.Repeat("x", 256))
	func() {
		defer func() {
			if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &old); err != nil {
				n.t.Error(err)
			}
			signal.Reset(syscall.SIGXFSZ)
		}()
		if probe != nil {
			fn()
		}
	}()
	if probe == nil {
		n.t.Fatal("the injected fault did not stop a settings write")
	}
}

func (n *r3Net) settingsFiles() string {
	n.t.Helper()
	var b bytes.Buffer
	for _, name := range []string{"claude-accounts.json", browserProfilesFilename} {
		data, err := os.ReadFile(filepath.Join(n.s.profile, name))
		if err != nil && !os.IsNotExist(err) {
			n.t.Fatal(err)
		}
		b.WriteString(name + "\n")
		b.Write(data)
	}
	return b.String()
}

func (n *r3Net) draftNode() string {
	n.t.Helper()
	list, err := n.s.loadClaudeAccounts()
	if err != nil {
		n.t.Fatal(err)
	}
	if list.PendingLogin != r3NetDraft {
		return "(no sign-in)"
	}
	return list.PendingProxyNode
}

func (n *r3Net) accountNode(id string) string {
	n.t.Helper()
	list, err := n.s.loadClaudeAccounts()
	if err != nil {
		n.t.Fatal(err)
	}
	if a := list.find(id); a != nil {
		return a.ProxyNodeID
	}
	return "(no account)"
}

func (n *r3Net) profileNode(id string) string {
	n.t.Helper()
	store, err := n.s.loadBrowserProfiles()
	if err != nil {
		n.t.Fatal(err)
	}
	if i := store.findIndex(id); i >= 0 {
		return store.Profiles[i].ProxyNodeID
	}
	return "(no profile)"
}

func (n *r3Net) saveProfiles(nodes map[string]string) {
	n.t.Helper()
	ids := make([]string, 0, len(nodes))
	for id := range nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	store := browserProfileStore{NextNumber: len(ids) + 1}
	for i, id := range ids {
		store.Profiles = append(store.Profiles, BrowserProfile{ID: id, Number: i + 1, Name: "环境 #" + strconv.Itoa(i+1), Group: defaultProfileGroup, ProxyNodeID: nodes[id]})
	}
	if err := n.s.saveBrowserProfiles(store); err != nil {
		n.t.Fatal(err)
	}
}

func (n *r3Net) putProfileExit(id, node string) (int, string) {
	w := browserProfileRequest(n.s, n.s.updateBrowserProfile, http.MethodPost, id, `{"name":"","proxy_node_id":"`+node+`"}`)
	return w.Code, strings.TrimSpace(w.Body.String())
}

// untouched checks that another account or browser environment kept its
// relay, its namespace and its exit.
type r3Bystander struct {
	name, id, node string
	link           *accountNetworkLink
	exit           func() string
}

func (n *r3Net) bystander(name, id, node string, exit func() string) r3Bystander {
	n.t.Helper()
	return r3Bystander{name: name, id: id, node: node, link: n.open(id, node), exit: exit}
}

func (n *r3Net) expectUntouched(b r3Bystander) {
	n.t.Helper()
	if got := accountLink(n.s, b.id); got != b.link {
		n.t.Errorf("%s 的中继被替换或移除", b.name)
	} else if _, running := n.running(b.id); !running {
		n.t.Errorf("%s 的中继被停止", b.name)
	}
	if !n.g.hasNamespace(b.id) {
		n.t.Errorf("%s 的命名空间被删除", b.name)
	}
	if got := b.exit(); got != b.node {
		n.t.Errorf("%s 的出口从 %s 变成 %s", b.name, n.label[b.node], n.label[got])
	}
}

// ---------------------------------------------------------------------------
// Group 1: the guest refuses to remove the namespace.

// A sign-in whose exit is cleared while the guest keeps its namespace: the
// exit stays, the message says so, the next sign-in step works again on the
// old exit, and a retry once the guest allows it finishes the change.
func TestR3NetCleanupRefusedPendingLogin(t *testing.T) {
	n := newR3Net(t)
	if err := n.s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{}, PendingLogin: r3NetDraft, PendingProxyNode: n.x}); err != nil {
		t.Fatal(err)
	}
	n.saveProfiles(map[string]string{r3NetProfile2: n.y})
	n.open(r3NetDraft, n.x)
	other := n.bystander("另一个浏览器环境", r3NetProfile2, n.y, func() string { return n.profileNode(r3NetProfile2) })
	files := n.settingsFiles()
	n.g.refuseDeletes(t)

	err := n.s.setLoginDraftNode(r3NetDraft, "")
	if err == nil || !strings.Contains(err.Error(), "暂未更改出口") {
		t.Fatalf("清除出口时客机拒绝删除命名空间，返回 %v，应提示暂未更改出口", err)
	}
	t.Logf("提示：%s", err)
	if n.settingsFiles() != files {
		t.Error("清理被拒后设置文件仍被改写")
	}
	if got := n.draftNode(); got != n.x {
		t.Errorf("清理被拒后待登录账号的出口变成 %s，应仍为 X", n.label[got])
	}
	if !n.g.hasNamespace(r3NetDraft) {
		t.Error("清理被拒后命名空间不在，与提示不符")
	}
	n.expectUntouched(other)
	node, running := n.running(r3NetDraft)
	t.Logf("清理被拒后原中继：运行=%t 出口=%s（登录未进行且账号无进程，停掉不影响正在用的东西）", running, n.label[node])

	n.open(r3NetDraft, n.x) // the next sign-in step
	if !n.g.hasNamespace(r3NetDraft) {
		t.Error("下一步登录重新启动中继后没有命名空间")
	}
	n.expectUntouched(other)

	n.allowDeletes()
	if err := n.s.setLoginDraftNode(r3NetDraft, ""); err != nil {
		t.Fatalf("客机允许后重试清除出口失败：%v", err)
	}
	if n.g.hasNamespace(r3NetDraft) || accountLink(n.s, r3NetDraft) != nil || n.draftNode() != "" {
		t.Error("重试成功后仍留有命名空间、中继或出口")
	}
	n.expectUntouched(other)
}

// A browser environment whose exit is cleared while the guest keeps its
// namespace. The handler answers that the exit is unchanged; the file
// agrees. The environment can be open (nothing in the handler waits for it
// to close), so its relay should still carry it on the unchanged exit.
func TestR3NetCleanupRefusedBrowserProfileExit(t *testing.T) {
	n := newR3Net(t)
	if err := n.s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{boundNetworkAccount(r3NetAccount, n.y)}}); err != nil {
		t.Fatal(err)
	}
	n.saveProfiles(map[string]string{r3NetProfile: n.x, r3NetProfile2: n.y})
	n.open(r3NetProfile, n.x) // the environment is open
	account := n.bystander("另一个账号", r3NetAccount, n.y, func() string { return n.accountNode(r3NetAccount) })
	other := n.bystander("另一个浏览器环境", r3NetProfile2, n.y, func() string { return n.profileNode(r3NetProfile2) })
	files := n.settingsFiles()
	n.g.refuseDeletes(t)

	code, body := n.putProfileExit(r3NetProfile, "")
	if code == http.StatusOK || !strings.Contains(body, "暂未更改出口") {
		t.Fatalf("清除出口时客机拒绝删除命名空间，返回 %d %q，应拒绝并提示暂未更改出口", code, body)
	}
	t.Logf("提示：%d %s", code, body)
	if n.settingsFiles() != files {
		t.Error("清理被拒后设置文件仍被改写")
	}
	if got := n.profileNode(r3NetProfile); got != n.x {
		t.Errorf("清理被拒后浏览器环境的出口变成 %s，应仍为 X", n.label[got])
	}
	if !n.g.hasNamespace(r3NetProfile) {
		t.Error("清理被拒后命名空间不在：客机会把这个环境当成走共享网络")
	}
	n.expectUntouched(account)
	n.expectUntouched(other)
	if node, running := n.running(r3NetProfile); !running || node != n.x {
		t.Errorf("清理被拒，配置和提示都说出口未改，但这个已打开的浏览器环境的中继已被停止（运行=%t）：重新打开前它用不了原出口。命名空间还在，所以连接会失败而不是改走共享出口", running)
	}

	n.open(r3NetProfile, n.x) // reopening it
	n.allowDeletes()
	if code, body := n.putProfileExit(r3NetProfile, ""); code != http.StatusOK {
		t.Fatalf("客机允许后重试清除出口失败：%d %s", code, body)
	}
	if n.g.hasNamespace(r3NetProfile) || accountLink(n.s, r3NetProfile) != nil || n.profileNode(r3NetProfile) != "" {
		t.Error("重试成功后仍留有命名空间、中继或出口")
	}
	n.expectUntouched(account)
	n.expectUntouched(other)
}

// Deleting a browser environment while the guest keeps its namespace: the
// environment stays listed with its exit and can be opened again.
func TestR3NetCleanupRefusedBrowserProfileDelete(t *testing.T) {
	n := newR3Net(t)
	if err := n.s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{boundNetworkAccount(r3NetAccount, n.y)}}); err != nil {
		t.Fatal(err)
	}
	n.saveProfiles(map[string]string{r3NetProfile: n.x, r3NetProfile2: n.y})
	n.open(r3NetProfile, n.x)
	account := n.bystander("另一个账号", r3NetAccount, n.y, func() string { return n.accountNode(r3NetAccount) })
	other := n.bystander("另一个浏览器环境", r3NetProfile2, n.y, func() string { return n.profileNode(r3NetProfile2) })
	files := n.settingsFiles()
	n.g.refuseDeletes(t)

	w := browserProfileRequest(n.s, n.s.deleteBrowserProfile, http.MethodDelete, r3NetProfile, "")
	if w.Code == http.StatusOK {
		t.Fatal("客机拒绝删除命名空间时浏览器环境仍被删除")
	}
	t.Logf("提示：%d %s", w.Code, strings.TrimSpace(w.Body.String()))
	if n.settingsFiles() != files {
		t.Error("删除被拒后设置文件仍被改写")
	}
	if got := n.profileNode(r3NetProfile); got != n.x {
		t.Errorf("删除被拒后浏览器环境的出口是 %s，应仍为 X", n.label[got])
	}
	n.expectUntouched(account)
	n.expectUntouched(other)
	_, running := n.running(r3NetProfile)
	t.Logf("删除被拒后原中继：运行=%t（删除流程在清理前就停掉中继；环境仍在列表中）", running)
	n.open(r3NetProfile, n.x) // it can still be opened
	n.expectUntouched(account)
	n.expectUntouched(other)
}

// A bound account's exit cleared, and the account deleted, while the guest
// keeps its namespace. Both need the account to be idle with its Desktop
// closed, so nothing uses its relay; the next use starts it again.
func TestR3NetCleanupRefusedBoundAccount(t *testing.T) {
	for _, action := range []string{"clear-exit", "delete"} {
		t.Run(action, func(t *testing.T) {
			n := newR3Net(t)
			if err := n.s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{boundNetworkAccount(r3NetAccount, n.x)}}); err != nil {
				t.Fatal(err)
			}
			n.saveProfiles(map[string]string{r3NetProfile2: n.y})
			n.open(r3NetAccount, n.x)
			other := n.bystander("另一个浏览器环境", r3NetProfile2, n.y, func() string { return n.profileNode(r3NetProfile2) })
			files := n.settingsFiles()
			n.g.refuseDeletes(t)

			var err error
			if action == "clear-exit" {
				// As the account handler does: change, then save only on success.
				list, loadErr := n.s.loadClaudeAccounts()
				if loadErr != nil {
					t.Fatal(loadErr)
				}
				empty := ""
				if err = n.s.setAccountNode(&list, claudeAccountInput{ID: r3NetAccount, Action: "update", ProxyNodeID: &empty}); err == nil {
					err = n.s.saveClaudeAccounts(list)
				}
			} else {
				_, err = n.s.deleteClaudeAccount(t.Context(), r3NetAccount)
			}
			if err == nil || !strings.Contains(err.Error(), "专属网络") {
				t.Fatalf("客机拒绝删除命名空间，返回 %v，应拒绝并说明", err)
			}
			t.Logf("提示：%s", err)
			if n.settingsFiles() != files {
				t.Error("被拒后设置文件仍被改写")
			}
			if got := n.accountNode(r3NetAccount); got != n.x {
				t.Errorf("被拒后账号出口是 %s，应仍为 X", n.label[got])
			}
			if !n.g.hasNamespace(r3NetAccount) {
				t.Error("被拒后命名空间不在")
			}
			n.expectUntouched(other)
			_, running := n.running(r3NetAccount)
			t.Logf("被拒后原中继：运行=%t（账号须无进程且 Desktop 已关）", running)
			n.open(r3NetAccount, n.x) // the next use
			n.expectUntouched(other)
		})
	}
}

// ---------------------------------------------------------------------------
// Group 2: the relay and the namespace change, then the save fails.

// A sign-in moved to another exit, or back to the shared network, when its
// settings cannot be written.
func TestR3NetSaveFailurePendingLogin(t *testing.T) {
	for _, target := range []string{"Y", "-"} {
		t.Run("X-to-"+target, func(t *testing.T) {
			n := newR3Net(t)
			node := map[string]string{"Y": n.y, "-": ""}[target]
			if err := n.s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{}, PendingLogin: r3NetDraft, PendingProxyNode: n.x}); err != nil {
				t.Fatal(err)
			}
			n.saveProfiles(map[string]string{r3NetProfile2: n.y})
			n.open(r3NetDraft, n.x)
			other := n.bystander("另一个浏览器环境", r3NetProfile2, n.y, func() string { return n.profileNode(r3NetProfile2) })
			files := n.settingsFiles()

			var err error
			n.withFailingWrites(func() { err = n.s.setLoginDraftNode(r3NetDraft, node) })
			if err == nil {
				t.Fatal("设置写不进去时改出口仍报告成功")
			}
			t.Logf("提示：%s", err)
			if n.settingsFiles() != files {
				t.Error("写入失败后设置文件被改写或损坏")
			}
			if got := n.draftNode(); got != n.x {
				t.Fatalf("写入失败后待登录账号的出口是 %s，应仍为 X", n.label[got])
			}
			if node, running := n.running(r3NetDraft); running && node != n.x {
				t.Errorf("写入失败后中继在 %s 上运行，配置却是 X", n.label[node])
			}
			n.expectUntouched(other)
			linkNode, running := n.running(r3NetDraft)
			t.Logf("写入失败后：中继运行=%t(%s) 命名空间=%t（登录未进行，停掉中继不影响正在用的东西）", running, n.label[linkNode], n.g.hasNamespace(r3NetDraft))

			// The old settings still work: the next sign-in step uses X.
			n.open(r3NetDraft, n.x)
			if !n.g.hasNamespace(r3NetDraft) {
				t.Error("恢复后原出口没有命名空间")
			}
			n.expectUntouched(other)
			// And the change can be made again.
			if err := n.s.setLoginDraftNode(r3NetDraft, node); err != nil {
				t.Fatalf("恢复写入后重试失败：%v", err)
			}
			if got := n.draftNode(); got != node {
				t.Errorf("重试后出口是 %s，应为 %s", n.label[got], target)
			}
			if _, running := n.running(r3NetDraft); running {
				t.Error("重试改出口后旧中继仍在运行")
			}
			if n.g.hasNamespace(r3NetDraft) != (node != "") {
				t.Errorf("重试后命名空间=%t，出口=%s", n.g.hasNamespace(r3NetDraft), target)
			}
			n.expectUntouched(other)
		})
	}
}

// A browser environment moved to another exit, or back to the shared
// network, when its settings cannot be written.
func TestR3NetSaveFailureBrowserProfile(t *testing.T) {
	for _, target := range []string{"Y", "-"} {
		t.Run("X-to-"+target, func(t *testing.T) {
			n := newR3Net(t)
			node := map[string]string{"Y": n.y, "-": ""}[target]
			if err := n.s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{boundNetworkAccount(r3NetAccount, n.y)}}); err != nil {
				t.Fatal(err)
			}
			n.saveProfiles(map[string]string{r3NetProfile: n.x, r3NetProfile2: n.x})
			n.open(r3NetProfile, n.x) // the environment is open
			account := n.bystander("另一个账号", r3NetAccount, n.y, func() string { return n.accountNode(r3NetAccount) })
			other := n.bystander("同一出口上的另一个浏览器环境", r3NetProfile2, n.x, func() string { return n.profileNode(r3NetProfile2) })
			files := n.settingsFiles()

			var code int
			var body string
			n.withFailingWrites(func() { code, body = n.putProfileExit(r3NetProfile, node) })
			if code == http.StatusOK {
				t.Fatal("设置写不进去时改出口仍报告成功")
			}
			t.Logf("提示：%d %s", code, body)
			if n.settingsFiles() != files {
				t.Error("写入失败后设置文件被改写或损坏")
			}
			if got := n.profileNode(r3NetProfile); got != n.x {
				t.Fatalf("写入失败后浏览器环境的出口是 %s，应仍为 X", n.label[got])
			}
			if node, running := n.running(r3NetProfile); running && node != n.x {
				t.Errorf("写入失败后中继在 %s 上运行，配置却是 X", n.label[node])
			}
			n.expectUntouched(account)
			n.expectUntouched(other)
			if linkNode, running := n.running(r3NetProfile); !running || linkNode != n.x || !n.g.hasNamespace(r3NetProfile) {
				t.Errorf("保存失败，配置仍是 X，但这个已打开的浏览器环境的中继已停（运行=%t）、命名空间=%t：重新打开前它用不了原出口", running, n.g.hasNamespace(r3NetProfile))
			}

			n.open(r3NetProfile, n.x) // reopening it uses the old settings
			if !n.g.hasNamespace(r3NetProfile) {
				t.Error("重新打开后原出口没有命名空间")
			}
			n.expectUntouched(account)
			n.expectUntouched(other)
			if code, body := n.putProfileExit(r3NetProfile, node); code != http.StatusOK {
				t.Fatalf("恢复写入后重试失败：%d %s", code, body)
			}
			if got := n.profileNode(r3NetProfile); got != node {
				t.Errorf("重试后出口是 %s，应为 %s", n.label[got], target)
			}
			if _, running := n.running(r3NetProfile); running {
				t.Error("重试改出口后旧中继仍在运行")
			}
			if n.g.hasNamespace(r3NetProfile) != (node != "") {
				t.Errorf("重试后命名空间=%t，出口=%s", n.g.hasNamespace(r3NetProfile), target)
			}
			n.expectUntouched(account)
			n.expectUntouched(other)
		})
	}
}

// ---------------------------------------------------------------------------
// Random order: exit changes of a sign-in and two browser environments,
// opens, and the two faults switched on and off at random.

type r3NetStep struct {
	Step    int    `json:"step"`
	Op      string `json:"op"`
	Subject string `json:"subject,omitempty"`
	Target  string `json:"target,omitempty"`
	Faults  string `json:"faults"`
	Result  string `json:"result"`
	After   string `json:"after"`
}

type r3NetViolation struct {
	Property string `json:"property"`
	Step     int    `json:"step"`
	Detail   string `json:"detail"`
}

type r3NetRun struct {
	Seed       int64            `json:"seed"`
	Version    string           `json:"version,omitempty"`
	Trace      []r3NetStep      `json:"trace"`
	Violations []r3NetViolation `json:"violations"`
	Notes      []string         `json:"notes,omitempty"`
	Replay     string           `json:"replay"`
}

type r3NetSubject struct {
	name, id string
	draft    bool
}

var r3NetSubjects = []r3NetSubject{
	{"sign-in", r3NetDraft, true},
	{"profile-1", r3NetProfile, false},
	{"profile-2", r3NetProfile2, false},
}

type r3NetView struct {
	files string
	exit  map[string]string
	ns    map[string]bool
	link  map[string]*accountNetworkLink
}

func (n *r3Net) view() r3NetView {
	v := r3NetView{files: n.settingsFiles(), exit: map[string]string{}, ns: map[string]bool{}, link: map[string]*accountNetworkLink{}}
	for _, sub := range r3NetSubjects {
		if sub.draft {
			v.exit[sub.id] = n.draftNode()
		} else {
			v.exit[sub.id] = n.profileNode(sub.id)
		}
		v.ns[sub.id] = n.g.hasNamespace(sub.id)
		if _, running := n.running(sub.id); running {
			v.link[sub.id] = accountLink(n.s, sub.id)
		}
	}
	return v
}

func (n *r3Net) describe(v r3NetView) string {
	parts := []string{}
	for _, sub := range r3NetSubjects {
		relay := "-"
		if l := v.link[sub.id]; l != nil {
			relay = n.label[l.node]
		}
		parts = append(parts, fmt.Sprintf("%s exit=%s ns=%t relay=%s", sub.name, n.label[v.exit[sub.id]], v.ns[sub.id], relay))
	}
	return strings.Join(parts, "; ")
}

func r3NetSequence(t *testing.T, seed int64, steps int) r3NetRun {
	n := newR3Net(t)
	run := r3NetRun{Seed: seed, Version: os.Getenv("HAVEN_R3_PR7_VERSION"), Violations: []r3NetViolation{}}
	run.Replay = fmt.Sprintf("HAVEN_R3_NET_SEED=%d HAVEN_R3_NET_RUNS=1 go test ./internal/workbench/ -run '^TestR3NetProperty' -count=1 -v", seed)
	if err := n.s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{}, PendingLogin: r3NetDraft, PendingProxyNode: n.x}); err != nil {
		t.Fatal(err)
	}
	n.saveProfiles(map[string]string{r3NetProfile: n.y, r3NetProfile2: ""})
	rng := rand.New(rand.NewSource(seed))
	refuse, saveFail := false, false
	nodes := []string{n.x, n.y, ""}
	violate := func(step int, property, detail string) {
		run.Violations = append(run.Violations, r3NetViolation{Property: property, Step: step, Detail: detail})
	}
	faults := func() string {
		f := []string{}
		if refuse {
			f = append(f, "refuse-delete")
		}
		if saveFail {
			f = append(f, "save-fails")
		}
		return strings.Join(f, ",")
	}
	for step := 1; step <= steps; step++ {
		before := n.view()
		rec := r3NetStep{Step: step, Faults: faults()}
		var sub r3NetSubject
		var opErr error
		switch k := rng.Intn(10); {
		case k < 4:
			sub = r3NetSubjects[rng.Intn(len(r3NetSubjects))]
			node := nodes[rng.Intn(len(nodes))]
			rec.Op, rec.Subject, rec.Target = "set-exit", sub.name, n.label[node]
			change := func() {
				if sub.draft {
					opErr = n.s.setLoginDraftNode(sub.id, node)
				} else if code, body := n.putProfileExit(sub.id, node); code != http.StatusOK {
					opErr = fmt.Errorf("%d %s", code, body)
				}
			}
			if saveFail {
				n.withFailingWrites(change)
			} else {
				change()
			}
		case k < 7:
			sub = r3NetSubjects[rng.Intn(len(r3NetSubjects))]
			rec.Op, rec.Subject = "open", sub.name
			if node := before.exit[sub.id]; node != "" {
				opErr = n.s.ensureAccountNetwork(t.Context(), sub.id, node)
				if opErr != nil {
					violate(step, "open-works", fmt.Sprintf("%s 按配置出口 %s 打开失败：%v", sub.name, n.label[node], opErr))
				}
			} else {
				rec.Result = "skipped: shared network"
			}
		case k < 8:
			rec.Op = "toggle-refuse-delete"
			refuse = !refuse
			if refuse {
				n.g.refuseDeletes(t)
			} else {
				n.allowDeletes()
			}
		default:
			rec.Op = "toggle-save-fails"
			saveFail = !saveFail
		}
		after := n.view()
		if rec.Result == "" {
			rec.Result = "ok"
			if opErr != nil {
				rec.Result = "error: " + opErr.Error()
			}
		}
		rec.After = n.describe(after)
		run.Trace = append(run.Trace, rec)

		for _, s := range r3NetSubjects {
			// Traffic leaves only through the exit in the settings.
			if l := after.link[s.id]; l != nil && l.node != after.exit[s.id] {
				violate(step, "relay-on-configured-exit", fmt.Sprintf("%s 的中继在 %s 上，配置是 %s", s.name, n.label[l.node], n.label[after.exit[s.id]]))
			}
			// A namespace outlives no exit: the guest would take it as one.
			if after.exit[s.id] == "" && after.ns[s.id] {
				violate(step, "no-namespace-without-exit", s.name+" 没有出口却留有命名空间")
			}
		}
		if opErr != nil && rec.Op == "set-exit" && after.files != before.files {
			violate(step, "refused-change-keeps-settings", rec.Subject+" 改出口失败，设置文件却变了")
		}
		if sub.id != "" {
			for _, s := range r3NetSubjects {
				if s.id == sub.id {
					continue
				}
				if before.exit[s.id] != after.exit[s.id] || before.ns[s.id] != after.ns[s.id] || before.link[s.id] != after.link[s.id] {
					violate(step, "others-untouched", fmt.Sprintf("对 %s 的操作改动了 %s", sub.name, s.name))
				}
			}
		}
		if opErr != nil && rec.Op == "set-exit" {
			if l := before.link[sub.id]; l != nil && l.node == after.exit[sub.id] && after.link[sub.id] != l {
				if sub.draft {
					run.Notes = append(run.Notes, fmt.Sprintf("step %d: 待登录账号改出口失败后中继被停（登录未进行，无人使用）", step))
				} else {
					violate(step, "failed-change-keeps-open-profile", fmt.Sprintf("%s 改出口失败（%s），配置仍为 %s，但已打开时的中继被停止", sub.name, rec.Result, n.label[after.exit[sub.id]]))
				}
			}
		}
	}

	// Settle: no faults; every configured exit opens; every exit clears.
	n.allowDeletes()
	for _, s := range r3NetSubjects {
		node := n.view().exit[s.id]
		if node == "" {
			continue
		}
		if err := n.s.ensureAccountNetwork(t.Context(), s.id, node); err != nil {
			violate(steps+1, "recovers", fmt.Sprintf("故障解除后 %s 按 %s 打开失败：%v", s.name, n.label[node], err))
		} else if !n.g.hasNamespace(s.id) {
			violate(steps+1, "recovers", s.name+" 打开后没有命名空间")
		}
	}
	for _, s := range r3NetSubjects {
		var err error
		if s.draft {
			err = n.s.setLoginDraftNode(s.id, "")
		} else if code, body := n.putProfileExit(s.id, ""); code != http.StatusOK {
			err = fmt.Errorf("%d %s", code, body)
		}
		if err != nil {
			violate(steps+2, "recovers", fmt.Sprintf("故障解除后清除 %s 的出口失败：%v", s.name, err))
		}
	}
	end := n.view()
	for _, s := range r3NetSubjects {
		if end.ns[s.id] || end.link[s.id] != nil || end.exit[s.id] != "" {
			violate(steps+2, "recovers", fmt.Sprintf("全部清除后 %s 仍有出口、命名空间或中继：%s", s.name, n.describe(end)))
		}
	}
	return run
}

var r3NetProperty struct {
	once sync.Once
	runs []r3NetRun
}

func r3NetRuns(t *testing.T) []r3NetRun {
	r3NetProperty.once.Do(func() {
		seed := int64(20261217)
		if v := os.Getenv("HAVEN_R3_NET_SEED"); v != "" {
			parsed, err := strconv.ParseInt(v, 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			seed = parsed
		}
		runs := 60
		if v := os.Getenv("HAVEN_R3_NET_RUNS"); v != "" {
			parsed, err := strconv.Atoi(v)
			if err != nil {
				t.Fatal(err)
			}
			runs = parsed
		}
		dir := os.Getenv("HAVEN_R3_PR7_FAILURE_DIR")
		for i := 0; i < runs; i++ {
			s := seed + int64(i)
			var run r3NetRun
			t.Run(fmt.Sprintf("seed-%d", s), func(t *testing.T) {
				run = r3NetSequence(t, s, 40)
			})
			r3NetProperty.runs = append(r3NetProperty.runs, run)
			if len(run.Violations) > 0 && dir != "" {
				data, _ := json.MarshalIndent(run, "", "  ")
				_ = os.MkdirAll(dir, 0o755)
				_ = os.WriteFile(filepath.Join(dir, fmt.Sprintf("net-seed-%d.json", s)), data, 0o644)
			}
		}
	})
	return r3NetProperty.runs
}

func r3NetExpect(t *testing.T, property string) {
	runs := r3NetRuns(t)
	failed, steps := 0, 0
	var first *r3NetViolation
	var firstSeed int64
	for _, run := range runs {
		steps += len(run.Trace)
		for i := range run.Violations {
			if run.Violations[i].Property == property {
				if first == nil {
					first, firstSeed = &run.Violations[i], run.Seed
				}
				failed++
				break
			}
		}
	}
	t.Logf("%d sequences, %d steps; %d sequences violated %s", len(runs), steps, failed, property)
	if first != nil {
		t.Errorf("%s: %d/%d sequences violated it; first: seed %d step %d: %s", property, failed, len(runs), firstSeed, first.Step, first.Detail)
	}
}

func TestR3NetPropertyRelayOnConfiguredExit(t *testing.T) {
	r3NetExpect(t, "relay-on-configured-exit")
}

func TestR3NetPropertyNoNamespaceWithoutExit(t *testing.T) {
	r3NetExpect(t, "no-namespace-without-exit")
}

func TestR3NetPropertyRefusedChangeKeepsSettings(t *testing.T) {
	r3NetExpect(t, "refused-change-keeps-settings")
}

func TestR3NetPropertyOthersUntouched(t *testing.T) {
	r3NetExpect(t, "others-untouched")
}

func TestR3NetPropertyOpenWorks(t *testing.T) {
	r3NetExpect(t, "open-works")
}

func TestR3NetPropertyRecovers(t *testing.T) {
	r3NetExpect(t, "recovers")
}

func TestR3NetPropertyFailedChangeKeepsOpenProfile(t *testing.T) {
	r3NetExpect(t, "failed-change-keeps-open-profile")
}
