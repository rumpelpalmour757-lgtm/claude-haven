//go:build !windows

package workbench

import (
	"bufio"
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
	"sync/atomic"
	"testing"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/cage"
	"github.com/Lee-xeo/Claude-Cage/internal/managedproxy"
)

// accountNetworkStandIn answers, in place of the OpenSSH client, the guest
// commands that start, probe and remove account networks. The guest's
// account namespaces are files in $state/netns. A relay start records its
// arguments and its standard input, which is where the relay's token goes.
const accountNetworkStandIn = `printf '.\n' >>"$state/calls"
for remote; do :; done
case $remote in
*'ip netns exec net-'*' python3 '*)
  re='ip netns exec (net-[0-9a-f]{24}) '
  if [[ $remote =~ $re ]]; then : >"$state/netns/${BASH_REMATCH[1]}"; fi
  printf '%s\n' "$@" >"$state/relay-$$.args"
  printf 'ready 4242\n'
  exec cat >"$state/relay-$$.stdin"
  ;;
*'ip netns del '*)
  if [ -e "$state/refuse-delete" ]; then echo 'Cannot remove namespace' >&2; exit 1; fi
  re='ip netns del (net-[0-9a-f]{24})'
  if [[ $remote =~ $re ]]; then rm -f "$state/netns/${BASH_REMATCH[1]}"; fi
  exit 0
  ;;
*'ip netns pids '*)
  if [ -e "$state/busy" ]; then echo 9999; fi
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

// relayToken waits for the line the controller writes to the relay's
// standard input.
func (g *accountNetworkGuest) relayToken(t *testing.T, args string) string {
	t.Helper()
	path := strings.TrimSuffix(args, ".args") + ".stdin"
	deadline := time.Now().Add(5 * time.Second)
	for {
		data, _ := os.ReadFile(path)
		if line, _, ok := strings.Cut(string(data), "\n"); ok {
			return line
		}
		if time.Now().After(deadline) {
			t.Fatalf("the relay received no token on its standard input (%q)", data)
		}
		time.Sleep(20 * time.Millisecond)
	}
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
		if err := p.Import("second", "", []byte(`proxies: [{name: qb, type: socks5, server: 192.0.2.2, port: 2}]`), "second", 0, ""); err != nil {
			t.Fatal(err)
		}
		if err := p.Save(s.profile); err != nil {
			t.Fatal(err)
		}
	}
	return p.Sources[index].Nodes[0].ID
}

// fakeAccountExit is the host side of an account node: the Unix socket the
// gate prepares for it, answering every CONNECT with success.
type fakeAccountExit struct {
	connections atomic.Int32
	mu          sync.Mutex
	headers     []string
}

func (e *fakeAccountExit) lastHeader() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.headers) == 0 {
		return ""
	}
	return e.headers[len(e.headers)-1]
}

// startFakeAccountGate serves the environment's network gate control socket,
// which prepares node, and the node's socket beside it.
func startFakeAccountGate(t *testing.T, s *Server, node string) *fakeAccountExit {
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
	exit := &fakeAccountExit{}
	listener, err := net.Listen("unix", filepath.Join(dir, "n-"+node))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			exit.connections.Add(1)
			go func(conn net.Conn) {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
				reader := bufio.NewReader(conn)
				var header strings.Builder
				for {
					line, err := reader.ReadString('\n')
					if err != nil {
						return
					}
					header.WriteString(line)
					if strings.TrimRight(line, "\r\n") == "" {
						break
					}
				}
				exit.mu.Lock()
				exit.headers = append(exit.headers, header.String())
				exit.mu.Unlock()
				_, _ = io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n")
			}(conn)
		}
	}()
	return exit
}

// relayForward is the host side of the relay's SSH reverse forward.
func relayForward(t *testing.T, argsPath string) (remote, target string) {
	t.Helper()
	data, err := os.ReadFile(argsPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(data), "\n")
	for i, line := range lines {
		if line == "-R" && i+1 < len(lines) {
			remote, target, _ = strings.Cut(lines[i+1], ":")
			return remote, target
		}
	}
	t.Fatalf("the relay's SSH command has no reverse forward:\n%s", data)
	return "", ""
}

// proxyConnect asks the forward target for a tunnel, as a guest process that
// opened the relay's socket would, and returns the status line.
func proxyConnect(t *testing.T, target, token string) string {
	t.Helper()
	network := "unix"
	if host, _, err := net.SplitHostPort(target); err == nil && net.ParseIP(host) != nil {
		network = "tcp"
	}
	conn, err := net.DialTimeout(network, target, 3*time.Second)
	if err != nil {
		t.Fatalf("dial the forward target %s: %v", target, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	request := "CONNECT 192.0.2.10:443 HTTP/1.1\r\nHost: 192.0.2.10:443\r\n"
	if token != "" {
		request += "Proxy-Authorization: Bearer " + token + "\r\n"
	}
	if _, err := io.WriteString(conn, request+"\r\n"); err != nil {
		t.Fatalf("write to the forward target: %v", err)
	}
	status, _ := bufio.NewReader(conn).ReadString('\n')
	return status
}

// The guest side of an account's forward is a socket in the guest's shared
// /tmp, open to every process of the guest user, other accounts' terminals
// included. Only the relay, which receives the link's token on its standard
// input, may reach the account's exit through it, whatever the host OS.
func TestAccountRelayForwardAdmitsOnlyTheRelay(t *testing.T) {
	g := newAccountNetworkGuest(t)
	s := testServer(t)
	stopAccountLinksAtEnd(t, s)
	node := testAccountNode(t, s, 0)
	exit := startFakeAccountGate(t, s, node)
	id := "5f0c1e2d3b4a596877869504"
	if err := s.ensureAccountNetwork(t.Context(), id, node); err != nil {
		t.Fatal(err)
	}
	starts := g.relayStarts(t)
	if len(starts) != 1 {
		t.Fatalf("relay starts = %d, want 1", len(starts))
	}
	remote, target := relayForward(t, starts[0])
	if !strings.HasPrefix(remote, "/tmp/socket-") {
		t.Fatalf("unexpected guest socket %q", remote)
	}
	if status := proxyConnect(t, target, ""); exit.connections.Load() != 0 || !strings.HasPrefix(status, "HTTP/1.1 403 ") {
		t.Fatalf("a guest process without the relay's token reached the account's exit through %s (status %q, %d connections at the exit)", remote, status, exit.connections.Load())
	}
	if status := proxyConnect(t, target, "0123456789abcdef"); exit.connections.Load() != 0 || !strings.HasPrefix(status, "HTTP/1.1 403 ") {
		t.Fatalf("a wrong token reached the account's exit (status %q)", status)
	}
	args, err := os.ReadFile(starts[0])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(args), " --stdin-auth") {
		t.Fatal("the relay was not told to read its token")
	}
	token := g.relayToken(t, starts[0])
	if status := proxyConnect(t, target, token); !strings.HasPrefix(status, "HTTP/1.1 200 ") || exit.connections.Load() != 1 {
		t.Fatalf("the relay's own request did not reach the exit (status %q, %d connections)", status, exit.connections.Load())
	}
	if strings.Contains(strings.ToLower(exit.lastHeader()), "proxy-authorization") {
		t.Fatalf("the relay's token was passed on to the exit: %q", exit.lastHeader())
	}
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

// A deleted browser environment's namespace goes with it.
func TestDeletingBrowserProfileDropsItsNamespace(t *testing.T) {
	g := newAccountNetworkGuest(t)
	s := testServer(t)
	markEnvironmentRunning(t, s)
	id, node := "9e0f1a2b3c4d5e6f7a8b9c0d", strings.Repeat("b", 24)
	saveNetworkBrowserProfile(t, s, id, node)
	g.addNamespace(t, id)
	relay := watchAccountLink(s, id, node)
	if w := browserProfileRequest(s, s.deleteBrowserProfile, http.MethodDelete, id, ""); w.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if g.hasNamespace(id) || !relayStopped(relay) {
		t.Fatal("deleting the browser environment left its namespace or relay")
	}
}

// The profile stays when its namespace cannot be removed.
func TestDeletingBrowserProfileRefusedWhileNamespaceStays(t *testing.T) {
	g := newAccountNetworkGuest(t)
	s := testServer(t)
	markEnvironmentRunning(t, s)
	id, node := "9e0f1a2b3c4d5e6f7a8b9c0d", strings.Repeat("b", 24)
	saveNetworkBrowserProfile(t, s, id, node)
	g.addNamespace(t, id)
	g.refuseDeletes(t)
	if w := browserProfileRequest(s, s.deleteBrowserProfile, http.MethodDelete, id, ""); w.Code == http.StatusOK {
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
	id, old := "9e0f1a2b3c4d5e6f7a8b9c0d", strings.Repeat("b", 24)
	node := testAccountNode(t, s, 1)
	saveNetworkBrowserProfile(t, s, id, old)
	g.addNamespace(t, id)
	relay := watchAccountLink(s, id, old)
	if w := browserProfileRequest(s, s.updateBrowserProfile, http.MethodPost, id, `{"name":"","proxy_node_id":"`+node+`"}`); w.Code != http.StatusOK {
		t.Fatalf("update: %d %s", w.Code, w.Body)
	}
	if !relayStopped(relay) || !g.hasNamespace(id) {
		t.Fatal("moving the browser environment to another exit kept the old relay or removed its namespace")
	}
	relay = watchAccountLink(s, id, node)
	if w := browserProfileRequest(s, s.updateBrowserProfile, http.MethodPost, id, `{"name":""}`); w.Code != http.StatusOK {
		t.Fatalf("update: %d %s", w.Code, w.Body)
	}
	if g.hasNamespace(id) || !relayStopped(relay) {
		t.Fatal("clearing the browser environment's exit left its namespace or relay")
	}
	store, err := s.loadBrowserProfiles()
	if err != nil || store.findIndex(id) < 0 || store.Profiles[store.findIndex(id)].ProxyNodeID != "" {
		t.Fatalf("the browser environment kept its exit: %v", err)
	}
	g.addNamespace(t, id)
	g.refuseDeletes(t)
	saveNetworkBrowserProfile(t, s, id, node)
	if w := browserProfileRequest(s, s.updateBrowserProfile, http.MethodPost, id, `{"name":""}`); w.Code == http.StatusOK {
		t.Fatal("cleared the browser environment's exit with its namespace still in the guest")
	}
	if store, err := s.loadBrowserProfiles(); err != nil || store.findIndex(id) < 0 || store.Profiles[store.findIndex(id)].ProxyNodeID != node {
		t.Fatalf("the browser environment lost its exit although its namespace stayed: %v", err)
	}
}
