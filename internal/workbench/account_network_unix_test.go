//go:build !windows

package workbench

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/cage"
	"github.com/Lee-xeo/Claude-Cage/internal/managedproxy"
)

// accountNetworkStandIn answers, in place of the OpenSSH client, the guest
// commands that start, probe and remove account networks. The guest's
// account namespaces are files in $state/netns. A relay start records its
// arguments.
const accountNetworkStandIn = `printf '.\n' >>"$state/calls"
for remote; do :; done
case $remote in
*'ip netns exec net-'*' python3 '*)
  re='ip netns exec (net-(prof-)?[0-9a-f]{24}) '
  if [[ $remote =~ $re ]]; then : >"$state/netns/${BASH_REMATCH[1]}"; fi
  printf '%s\n' "$@" >"$state/relay-$$.args"
  printf 'ready 4242\n'
  exec cat >/dev/null
  ;;
*'ip netns del '*)
  if [ -e "$state/refuse-delete" ]; then echo 'Cannot remove namespace' >&2; exit 1; fi
  re='ip netns del (net-(prof-)?[0-9a-f]{24})'
  if [[ $remote =~ $re ]]; then rm -f "$state/netns/${BASH_REMATCH[1]}"; fi
  exit 0
  ;;
*'ip netns pids '*)
  if [ -e "$state/busy" ]; then echo 9999; fi
  exit 0
  ;;
*'for entry in /run/netns/net-*'*)
  for entry in "$state"/netns/net-*; do if [ -e "$entry" ]; then echo "${entry##*/net-}"; fi; done
  exit 0
  ;;
*'systemctl show --property=ActiveState --value '*)
  echo inactive
  exit 0
  ;;
*'/usr/local/libexec/claude-account discard-login '*)
  exit 0
  ;;
esac
printf '%s\n' "$remote" >>"$state/unexpected"
exit 97
`

type accountNetworkGuest struct {
	state string
}

func newAccountNetworkGuest(t *testing.T) *accountNetworkGuest {
	t.Helper()
	h := newFakeSSHHost(t)
	g := &accountNetworkGuest{state: t.TempDir()}
	if err := os.Mkdir(filepath.Join(g.state, "netns"), 0o700); err != nil {
		t.Fatal(err)
	}
	h.dir(t, "usr/bin")
	script := "#!" + h.bash + "\nstate='" + g.state + "'\n" + accountNetworkStandIn
	if err := os.WriteFile(h.path("usr/bin/ssh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(h.path("usr/bin/ssh"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if data, err := os.ReadFile(filepath.Join(g.state, "unexpected")); err == nil {
			t.Errorf("unexpected guest commands:\n%s", data)
		}
	})
	return g
}

func (g *accountNetworkGuest) addNamespace(t *testing.T, id string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(g.state, "netns", "net-"+id), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (g *accountNetworkGuest) hasNamespace(id string) bool {
	_, err := os.Stat(filepath.Join(g.state, "netns", "net-"+id))
	return err == nil
}

func (g *accountNetworkGuest) refuseDeletes(t *testing.T) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(g.state, "refuse-delete"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (g *accountNetworkGuest) calls() int {
	data, _ := os.ReadFile(filepath.Join(g.state, "calls"))
	return strings.Count(string(data), ".")
}

// relayStarts returns the recorded arguments of each relay start.
func (g *accountNetworkGuest) relayStarts(t *testing.T) []string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(g.state, "relay-*.args"))
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(paths)
	return paths
}

// stopAccountLinksAtEnd ends every relay the test started and waits for it.
func stopAccountLinksAtEnd(t *testing.T, s *Server) {
	t.Helper()
	t.Cleanup(func() {
		m := &s.accountNetworks
		m.mu.Lock()
		links := maps.Clone(m.links)
		m.mu.Unlock()
		for id, link := range links {
			s.stopAccountNetworkLink(id)
			select {
			case <-link.done:
			case <-time.After(10 * time.Second):
				t.Errorf("relay of %s did not stop", id)
			}
		}
	})
}

// testAccountNode returns a node of the test server's proxy store; index 1
// adds a second one.
func testAccountNode(t *testing.T, s *Server, index int) string {
	t.Helper()
	p, err := managedproxy.Load(s.profile)
	if err != nil {
		t.Fatal(err)
	}
	if index > 0 && len(p.Sources) < 2 {
		if err := p.Import("second", "", []byte(`proxies: [{name: qb, type: socks5, server: 203.0.113.9, port: 2}]`), "second", 0, ""); err != nil {
			t.Fatal(err)
		}
		if err := p.Save(s.profile); err != nil {
			t.Fatal(err)
		}
	}
	return p.Sources[index].Nodes[0].ID
}

// startFakeAccountGate serves the environment's network gate control socket,
// which prepares node, and the node's socket beside it.
func startFakeAccountGate(t *testing.T, s *Server, node string) {
	t.Helper()
	// macOS limits Unix socket paths to 104 bytes; t.TempDir() is too deep.
	dir, err := os.MkdirTemp("/tmp", "anet-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	token, runID := strings.Repeat("c", 64), "test-run"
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
			json.NewDecoder(r.Body).Decode(&command) != nil || command.Action != "account-node" || command.Node != node {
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
	listener, err := net.Listen("unix", filepath.Join(dir, "n-"+node))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
}

func markEnvironmentRunning(t *testing.T, s *Server) {
	t.Helper()
	if err := writePrivate(filepath.Join(s.instanceDir(), "cage-running.json"), map[string]int{"pid": os.Getpid()}); err != nil {
		t.Fatal(err)
	}
}

// watchAccountLink stands in for a running relay of id. The returned channel
// closes when the controller stops it.
func watchAccountLink(s *Server, id, node string) <-chan struct{} {
	done := make(chan struct{})
	var once sync.Once
	m := &s.accountNetworks
	m.mu.Lock()
	if m.links == nil {
		m.links = map[string]*accountNetworkLink{}
	}
	m.links[id] = &accountNetworkLink{pid: 4242, node: node, done: done, cancel: func() { once.Do(func() { close(done) }) }}
	m.mu.Unlock()
	return done
}

func relayStopped(link <-chan struct{}) bool {
	select {
	case <-link:
		return true
	default:
		return false
	}
}

func accountLink(s *Server, id string) *accountNetworkLink {
	s.accountNetworks.mu.Lock()
	defer s.accountNetworks.mu.Unlock()
	return s.accountNetworks.links[id]
}

// A sign-in whose exit is cleared goes back to the shared network. Its relay
// and namespace go, and choosing an exit again starts a relay whose setup
// creates the namespace again.
func TestLoginDraftExitClearedDropsNamespaceAndStartsAgain(t *testing.T) {
	g := newAccountNetworkGuest(t)
	s := testServer(t)
	stopAccountLinksAtEnd(t, s)
	markEnvironmentRunning(t, s)
	node := testAccountNode(t, s, 0)
	startFakeAccountGate(t, s, node)
	draft := "6a7b8c9d0e1f2a3b4c5d6e7f"
	if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{}, PendingLogin: draft, PendingProxyNode: node}); err != nil {
		t.Fatal(err)
	}
	if err := s.ensureAccountNetwork(t.Context(), draft, node); err != nil {
		t.Fatal(err)
	}
	if !g.hasNamespace(draft) {
		t.Fatal("the relay's setup did not create the namespace")
	}
	if err := s.setLoginDraftNode(draft, ""); err != nil {
		t.Fatal(err)
	}
	if g.hasNamespace(draft) {
		t.Fatal("clearing the sign-in's exit left its namespace, which the guest's link opener takes as an exit of its own")
	}
	if accountLink(s, draft) != nil {
		t.Fatal("clearing the sign-in's exit left its relay running")
	}
	if list, err := s.loadClaudeAccounts(); err != nil || list.PendingProxyNode != "" {
		t.Fatalf("the sign-in kept its exit: %q %v", list.PendingProxyNode, err)
	}
	if err := s.setLoginDraftNode(draft, node); err != nil {
		t.Fatal(err)
	}
	if err := s.ensureAccountNetwork(t.Context(), draft, node); err != nil {
		t.Fatal(err)
	}
	if starts := g.relayStarts(t); len(starts) != 2 || !g.hasNamespace(draft) {
		t.Fatalf("the exit chosen again did not start a relay that sets up the namespace (starts %d, namespace %t)", len(starts), g.hasNamespace(draft))
	}
}

// A sign-in moved to another exit sends nothing more through the old one.
// Its namespace stays: the sign-in still has an exit of its own.
func TestLoginDraftExitChangedStopsOldRelay(t *testing.T) {
	g := newAccountNetworkGuest(t)
	s := testServer(t)
	markEnvironmentRunning(t, s)
	draft, old := "6a7b8c9d0e1f2a3b4c5d6e7f", strings.Repeat("b", 24)
	node := testAccountNode(t, s, 1)
	if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{}, PendingLogin: draft, PendingProxyNode: old}); err != nil {
		t.Fatal(err)
	}
	g.addNamespace(t, draft)
	relay := watchAccountLink(s, draft, old)
	if err := s.setLoginDraftNode(draft, node); err != nil {
		t.Fatal(err)
	}
	if !relayStopped(relay) {
		t.Fatal("the relay on the sign-in's previous exit kept running")
	}
	if !g.hasNamespace(draft) {
		t.Fatal("the sign-in's namespace was removed although it still has an exit")
	}
	if list, err := s.loadClaudeAccounts(); err != nil || list.PendingProxyNode != node {
		t.Fatalf("the sign-in did not move to the new exit: %q %v", list.PendingProxyNode, err)
	}
}

// As for an account's exit, a namespace that cannot be removed keeps the
// sign-in's exit, so the guest and the controller do not disagree.
func TestLoginDraftExitClearRefusedWhileNamespaceStays(t *testing.T) {
	g := newAccountNetworkGuest(t)
	s := testServer(t)
	markEnvironmentRunning(t, s)
	draft, old := "6a7b8c9d0e1f2a3b4c5d6e7f", strings.Repeat("b", 24)
	if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{}, PendingLogin: draft, PendingProxyNode: old}); err != nil {
		t.Fatal(err)
	}
	g.addNamespace(t, draft)
	g.refuseDeletes(t)
	if err := s.setLoginDraftNode(draft, ""); err == nil || !strings.Contains(err.Error(), "专属网络") {
		t.Fatalf("clearing the exit with the namespace still in the guest: %v", err)
	}
	if list, err := s.loadClaudeAccounts(); err != nil || list.PendingProxyNode != old {
		t.Fatalf("the sign-in lost its exit although its namespace stayed: %q %v", list.PendingProxyNode, err)
	}
}

func boundNetworkAccount(id, node string) claudeAccount {
	return claudeAccount{ID: id, Source: "managed", Label: "工作", Status: "ready", Enabled: true, Email: "work@example.org", Organization: "org-example", ProxyNodeID: node}
}

// A deleted account has no exit; its namespace must not stay behind.
func TestDeletingAccountDropsItsNamespace(t *testing.T) {
	g := newAccountNetworkGuest(t)
	s := testServer(t)
	markEnvironmentRunning(t, s)
	id, node := "7c8d9e0f1a2b3c4d5e6f7a8b", strings.Repeat("b", 24)
	if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{boundNetworkAccount(id, node)}}); err != nil {
		t.Fatal(err)
	}
	g.addNamespace(t, id)
	relay := watchAccountLink(s, id, node)
	list, err := s.deleteClaudeAccount(t.Context(), id)
	if err != nil || list.find(id) != nil {
		t.Fatalf("delete: %v", err)
	}
	if g.hasNamespace(id) {
		t.Fatal("deleting the account left its namespace in the guest")
	}
	if !relayStopped(relay) {
		t.Fatal("deleting the account left its relay running")
	}
}

// The account stays, with its exit, when its namespace cannot be removed.
// The message says how to delete it anyway: a stopped environment has no
// namespaces left.
func TestDeletingAccountRefusedWhileNamespaceStays(t *testing.T) {
	g := newAccountNetworkGuest(t)
	s := testServer(t)
	markEnvironmentRunning(t, s)
	id, node := "7c8d9e0f1a2b3c4d5e6f7a8b", strings.Repeat("b", 24)
	if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{boundNetworkAccount(id, node)}}); err != nil {
		t.Fatal(err)
	}
	g.addNamespace(t, id)
	g.refuseDeletes(t)
	if _, err := s.deleteClaudeAccount(t.Context(), id); err == nil || !strings.Contains(err.Error(), "停止环境") {
		t.Fatalf("delete with the namespace still in the guest: %v", err)
	}
	if list, err := s.loadClaudeAccounts(); err != nil || list.find(id) == nil || list.find(id).ProxyNodeID != node {
		t.Fatalf("the account or its exit was removed although its namespace stayed: %v", err)
	}
}

// With the environment stopped, the guest has no namespaces and deletion
// does not wait for it.
func TestDeletingAccountInStoppedEnvironmentNeedsNoGuest(t *testing.T) {
	g := newAccountNetworkGuest(t)
	s := testServer(t)
	id, node := "7c8d9e0f1a2b3c4d5e6f7a8b", strings.Repeat("b", 24)
	if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{boundNetworkAccount(id, node)}}); err != nil {
		t.Fatal(err)
	}
	g.refuseDeletes(t)
	list, err := s.deleteClaudeAccount(t.Context(), id)
	if err != nil || list.find(id) != nil {
		t.Fatalf("delete with the environment stopped: %v", err)
	}
	if calls := g.calls(); calls != 0 {
		t.Fatalf("deletion with the environment stopped ran %d guest commands", calls)
	}
}

// Undoing an unbound account with an exit removes its namespace as well.
func TestCancellingAccountDraftDropsItsNamespace(t *testing.T) {
	g := newAccountNetworkGuest(t)
	s := testServer(t)
	markEnvironmentRunning(t, s)
	s.claudeAccounts.discardProfile = func(context.Context, string) error { return nil }
	draft, node := "8d9e0f1a2b3c4d5e6f7a8b9c", strings.Repeat("b", 24)
	list := claudeAccountList{DefaultDesktopRemoved: true, Accounts: []claudeAccount{{ID: draft, BrowserProfile: true, DesktopInstanceID: draft, Label: "新账号", Status: "pending", Enabled: true, ProxyNodeID: node}}}
	if err := s.saveClaudeAccounts(list); err != nil {
		t.Fatal(err)
	}
	g.addNamespace(t, draft)
	relay := watchAccountLink(s, draft, node)
	if _, err := s.cancelClaudeDraft(draft); err != nil {
		t.Fatal(err)
	}
	if g.hasNamespace(draft) {
		t.Fatal("undoing the account left its namespace in the guest")
	}
	if !relayStopped(relay) {
		t.Fatal("undoing the account left its relay running")
	}
}

// Moving an account to another exit stops the relay on the old one; clearing
// it removes the namespace, as before.
func TestAccountExitChangeStopsOldRelayAndClearDropsNamespace(t *testing.T) {
	g := newAccountNetworkGuest(t)
	s := testServer(t)
	markEnvironmentRunning(t, s)
	id, old := "7c8d9e0f1a2b3c4d5e6f7a8b", strings.Repeat("b", 24)
	node := testAccountNode(t, s, 1)
	if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{boundNetworkAccount(id, old)}}); err != nil {
		t.Fatal(err)
	}
	g.addNamespace(t, id)
	relay := watchAccountLink(s, id, old)
	list, err := s.loadClaudeAccounts()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.setAccountNode(&list, claudeAccountInput{ID: id, Action: "update", ProxyNodeID: &node}); err != nil {
		t.Fatal(err)
	}
	if !relayStopped(relay) {
		t.Fatal("the relay on the account's previous exit kept running")
	}
	if !g.hasNamespace(id) || list.find(id).ProxyNodeID != node {
		t.Fatal("moving the account to another exit removed its namespace or kept the old exit")
	}
	relay = watchAccountLink(s, id, node)
	empty := ""
	if err := s.setAccountNode(&list, claudeAccountInput{ID: id, Action: "update", ProxyNodeID: &empty}); err != nil {
		t.Fatal(err)
	}
	if g.hasNamespace(id) || !relayStopped(relay) || list.find(id).ProxyNodeID != "" {
		t.Fatal("clearing the account's exit left its namespace or relay")
	}
}

func saveNetworkBrowserProfile(t *testing.T, s *Server, id, node string) {
	t.Helper()
	store := browserProfileStore{NextNumber: 2, Profiles: []BrowserProfile{{ID: id, Number: 1, Name: "环境 #1", Group: defaultProfileGroup, ProxyNodeID: node}}}
	if err := s.saveBrowserProfiles(store); err != nil {
		t.Fatal(err)
	}
}

func browserProfileRequest(s *Server, handler func(http.ResponseWriter, *http.Request), method, id, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "/api/browser-profiles/"+id, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.SetPathValue("id", id)
	w := httptest.NewRecorder()
	handler(w, r)
	return w
}

func serveStoppedBrowserProfile(t *testing.T, s *Server) {
	t.Helper()
	s.ready, s.credentials.Token = true, "token"
	s.browserControl = browserClientForTest(t, s, browserTransport(func(r *http.Request) (*http.Response, error) {
		reply := `{"profiles":[]}`
		switch r.URL.Path {
		case "/profile-list":
		case "/profile-delete":
			reply = `{"ok":true}`
		default:
			t.Errorf("unexpected guest request %s", r.URL.Path)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(reply)), Request: r}, nil
	}))
}

func guardOtherNetworks(t *testing.T, g *accountNetworkGuest, s *Server, id, node string) {
	t.Helper()
	for _, key := range []string{id, "prof-" + strings.Repeat("e", 24)} {
		g.addNamespace(t, key)
		relay := watchAccountLink(s, key, node)
		t.Cleanup(func() {
			if !g.hasNamespace(key) || relayStopped(relay) {
				t.Errorf("profile operation affected unrelated network net-%s", key)
			}
		})
	}
}

// A deleted browser environment's namespace goes with it.
func TestDeletingBrowserProfileDropsItsNamespace(t *testing.T) {
	g := newAccountNetworkGuest(t)
	s := testServer(t)
	markEnvironmentRunning(t, s)
	serveStoppedBrowserProfile(t, s)
	id, node := "9e0f1a2b3c4d5e6f7a8b9c0d", testAccountNode(t, s, 0)
	saveNetworkBrowserProfile(t, s, id, node)
	guardOtherNetworks(t, g, s, id, node)
	startFakeAccountGate(t, s, node)
	defer s.stopAccountNetworkLinkKind(id, "profile")
	if err := s.ensureAccountNetworkKind(t.Context(), id, node, "profile"); err != nil {
		t.Fatal(err)
	}
	link := accountLink(s, "prof-"+id)
	if link == nil || !g.hasNamespace("prof-"+id) {
		t.Fatal("profile creation did not use net-prof-<id>")
	}
	relay := link.done
	if w := browserProfileRequest(s, s.deleteBrowserProfile, http.MethodDelete, id, ""); w.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if g.hasNamespace("prof-"+id) || !relayStopped(relay) {
		t.Fatal("deleting the browser environment left its namespace or relay")
	}
}

// The profile stays when its namespace cannot be removed.
func TestDeletingBrowserProfileRefusedWhileNamespaceStays(t *testing.T) {
	g := newAccountNetworkGuest(t)
	s := testServer(t)
	markEnvironmentRunning(t, s)
	serveStoppedBrowserProfile(t, s)
	id, node := "9e0f1a2b3c4d5e6f7a8b9c0d", strings.Repeat("b", 24)
	saveNetworkBrowserProfile(t, s, id, node)
	g.addNamespace(t, "prof-"+id)
	g.refuseDeletes(t)
	if w := browserProfileRequest(s, s.deleteBrowserProfile, http.MethodDelete, id, ""); w.Code != http.StatusConflict {
		t.Fatal("deleted the browser environment with its namespace still in the guest")
	}
	store, err := s.loadBrowserProfiles()
	if err != nil || store.findIndex(id) < 0 {
		t.Fatalf("the browser environment was removed although its namespace stayed: %v", err)
	}
}

// A browser environment moved to another exit stops using the old one at
// once; one whose exit is cleared loses its namespace.
func TestBrowserProfileExitChangeStopsOldRelayAndClearDropsNamespace(t *testing.T) {
	g := newAccountNetworkGuest(t)
	s := testServer(t)
	markEnvironmentRunning(t, s)
	serveStoppedBrowserProfile(t, s)
	id, old := "9e0f1a2b3c4d5e6f7a8b9c0d", strings.Repeat("b", 24)
	node := testAccountNode(t, s, 1)
	guardOtherNetworks(t, g, s, id, old)
	saveNetworkBrowserProfile(t, s, id, old)
	g.addNamespace(t, "prof-"+id)
	relay := watchAccountLink(s, "prof-"+id, old)
	if w := browserProfileRequest(s, s.updateBrowserProfile, http.MethodPost, id, `{"name":"","proxy_node_id":"`+node+`"}`); w.Code != http.StatusOK {
		t.Fatalf("update: %d %s", w.Code, w.Body)
	}
	if !relayStopped(relay) || !g.hasNamespace("prof-"+id) {
		t.Fatal("moving the browser environment to another exit kept the old relay or removed its namespace")
	}
	relay = watchAccountLink(s, "prof-"+id, node)
	if w := browserProfileRequest(s, s.updateBrowserProfile, http.MethodPost, id, `{"name":""}`); w.Code != http.StatusOK {
		t.Fatalf("update: %d %s", w.Code, w.Body)
	}
	if g.hasNamespace("prof-"+id) || !relayStopped(relay) {
		t.Fatal("clearing the browser environment's exit left its namespace or relay")
	}
	store, err := s.loadBrowserProfiles()
	if err != nil || store.findIndex(id) < 0 || store.Profiles[store.findIndex(id)].ProxyNodeID != "" {
		t.Fatalf("the browser environment kept its exit: %v", err)
	}
	g.addNamespace(t, "prof-"+id)
	g.refuseDeletes(t)
	saveNetworkBrowserProfile(t, s, id, node)
	if w := browserProfileRequest(s, s.updateBrowserProfile, http.MethodPost, id, `{"name":""}`); w.Code != http.StatusConflict {
		t.Fatal("cleared the browser environment's exit with its namespace still in the guest")
	}
	if store, err := s.loadBrowserProfiles(); err != nil || store.findIndex(id) < 0 || store.Profiles[store.findIndex(id)].ProxyNodeID != node {
		t.Fatalf("the browser environment lost its exit although its namespace stayed: %v", err)
	}
}

// An open browser environment keeps its exit, relay and namespace until it is
// closed; its other settings can still be saved.
func TestBrowserProfileExitChangeRefusedWhileOpen(t *testing.T) {
	g := newAccountNetworkGuest(t)
	s := testServer(t)
	id, old := "9e0f1a2b3c4d5e6f7a8b9c0d", strings.Repeat("b", 24)
	node := testAccountNode(t, s, 1)
	s.ready, s.credentials.Token = true, "token"
	reply, status := "", http.StatusOK
	s.browserControl = browserClientForTest(t, s, browserTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/profile-list" {
			t.Errorf("unexpected guest request %s", r.URL.Path)
		}
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(reply)), Request: r}, nil
	}))
	open := `{"profiles":[{"id":"` + id + `","running":true,"tab_count":1}]}`
	change := func(to string) int {
		return browserProfileRequest(s, s.updateBrowserProfile, http.MethodPost, id, `{"name":"","notes":"saved","proxy_node_id":"`+to+`"}`).Code
	}
	exit := func() BrowserProfile {
		store, err := s.loadBrowserProfiles()
		if err != nil || store.findIndex(id) < 0 {
			t.Fatalf("the browser environment is gone: %v", err)
		}
		return store.Profiles[store.findIndex(id)]
	}
	saveNetworkBrowserProfile(t, s, id, old)
	g.addNamespace(t, "prof-"+id)
	relay := watchAccountLink(s, "prof-"+id, old)
	guardOtherNetworks(t, g, s, id, old)
	// A lost VM record and an unavailable profile list must leave both
	// the profile relay and the same-ID account untouched.
	status = http.StatusServiceUnavailable
	if code := change(""); code != http.StatusConflict || relayStopped(relay) || !g.hasNamespace("prof-"+id) || exit().ProxyNodeID != old {
		t.Fatalf("unknown guest state allowed exit cleanup: %d", code)
	}
	markEnvironmentRunning(t, s)
	for _, c := range []struct {
		name, reply string
		status      int
	}{{"open", open, http.StatusOK}, {"unknown", `{"error":"failed"}`, http.StatusInternalServerError}, {"unreadable", "not json", http.StatusOK}} {
		reply, status = c.reply, c.status
		for _, to := range []string{node, ""} {
			if code := change(to); code != http.StatusConflict {
				t.Fatalf("%s, exit %q: got %d, want %d", c.name, to, code, http.StatusConflict)
			}
			if relayStopped(relay) || !g.hasNamespace("prof-"+id) || exit().ProxyNodeID != old || exit().Notes != "" {
				t.Fatalf("%s, exit %q: a refused change took effect", c.name, to)
			}
		}
	}
	// Giving an open environment its first exit waits as well.
	reply, status = open, http.StatusOK
	saveNetworkBrowserProfile(t, s, id, "")
	if code := change(node); code != http.StatusConflict || exit().ProxyNodeID != "" {
		t.Fatalf("an open environment got its first exit: %d", code)
	}
	saveNetworkBrowserProfile(t, s, id, node)
	if code := change(node); code != http.StatusOK || exit().Notes != "saved" || relayStopped(relay) {
		t.Fatalf("other settings of an open environment were not saved: %d", code)
	}
	reply = `{"profiles":[]}`
	if code := change(""); code != http.StatusOK || !relayStopped(relay) || g.hasNamespace("prof-"+id) || exit().ProxyNodeID != "" {
		t.Fatalf("a closed environment's exit was not cleared: %d", code)
	}
}

// A namespace an earlier version left behind goes with the component update,
// which keeps the environment running. An account with an exit keeps its own.
func TestComponentUpdateDropsLeftoverNamespaces(t *testing.T) {
	g := newAccountNetworkGuest(t)
	s := testServer(t)
	markEnvironmentRunning(t, s)
	cleared, routed := "7c8d9e0f1a2b3c4d5e6f7a8b", "8d9e0f1a2b3c4d5e6f7a8b9c"
	other := boundNetworkAccount(routed, strings.Repeat("b", 24))
	other.Email, other.Organization = "other@example.org", "org-other"
	if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{boundNetworkAccount(cleared, ""), other}}); err != nil {
		t.Fatal(err)
	}
	g.addNamespace(t, cleared)
	g.addNamespace(t, routed)
	if err := os.WriteFile(filepath.Join(g.state, "busy"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	s.dropLeftoverAccountNetworks(t.Context())
	if !g.hasNamespace(cleared) {
		t.Fatal("removed a namespace that a process still runs in")
	}
	if err := os.Remove(filepath.Join(g.state, "busy")); err != nil {
		t.Fatal(err)
	}
	s.dropLeftoverAccountNetworks(t.Context())
	if g.hasNamespace(cleared) || !g.hasNamespace(routed) {
		t.Fatal("kept the leftover namespace, or removed that of an account with an exit")
	}
}
