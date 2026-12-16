//go:build !windows

package workbench

// Round-3 historical reproduction tests, group E (F3 forward target, F6
// stale account namespaces, and whether the relay restore added after
// 5e531de brings back a removed account's relay). Each test asserts the
// behaviour the acceptance report expects once the finding is fixed; a
// failure marked REPRODUCED means the finding still holds at this commit.
//
// The guest is a stand-in: an OpenSSH client fixture that answers the
// workbench's guest scripts and records which of them ran. Accounts, nodes
// and identities are fictitious. No network is contacted.

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"al.essio.dev/pkg/shellescape"
	"github.com/Lee-xeo/Claude-Cage/internal/cage"
	"github.com/Lee-xeo/Claude-Cage/internal/managedproxy"
)

type r3heGuest struct {
	state   string
	gateDir string
}

// r3heNewGuest installs the stand-in OpenSSH client and gate. The client
// classifies each guest script it is asked to run, appends one line per call
// to "calls", and keeps each relay session open until the test drops it.
func r3heNewGuest(t *testing.T, s *Server) *r3heGuest {
	t.Helper()
	h := newFakeSSHHost(t)
	g := &r3heGuest{state: t.TempDir()}
	script := "#!" + h.bash + "\nstate=" + shellescape.Quote(g.state) + `
all="$*"
note() { printf '%s\n' "$1" >>"$state/calls"; }
case "$all" in
*"netns exec net-"*)
  id=${all#*netns exec net-}; id=${id:0:24}
  [ -e "$state/end" ] && exit 255
  n=$(( $(cat "$state/relays" 2>/dev/null || echo 0) + 1 ))
  echo "$n" >"$state/relays"
  printf '%s\n' "$@" >"$state/relay-$n.args"
  first=; IFS= read -r -t 1 first || :
  printf '%s' "$first" >"$state/relay-$n.stdin"
  note "relay $n net-$id"
  echo "ready $((4240 + n))"
  until [ -e "$state/drop-$n" ] || [ -e "$state/end" ]; do sleep 0.05; done
  exit 255 ;;
*"for ns in /run/netns/net-"*)
  note "restore-probe"
  [ -e "$state/end" ] || cat "$state/namespaces" 2>/dev/null ;;
*"ip netns del net-"*)
  id=${all#*ip netns del net-}; id=${id:0:24}
  note "netns-del net-$id" ;;
*"ip netns pids net-"*)
  id=${all#*ip netns pids net-}; id=${id:0:24}
  note "idle-check net-$id"
  cat "$state/pids-$id" 2>/dev/null ;;
*"systemctl show --property=ActiveState --value "*)
  note "desktop-state"
  echo inactive ;;
*)
  note "other" ;;
esac
exit 0
`
	h.dir(t, "usr/bin")
	client := h.path("usr/bin/ssh")
	if err := os.WriteFile(client, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(client, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := sshExecutable(); got != client {
		t.Fatalf("setup: sshExecutable() = %q, want the fixture client", got)
	}
	dir, err := os.MkdirTemp("", "r3he-gate-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	g.gateDir = dir
	socket := filepath.Join(dir, "control")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("e", 64)
	gate := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/control" || r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, `{"error":"refused"}`, http.StatusForbidden)
			return
		}
		_ = json.NewEncoder(w).Encode(cage.GateStatus{RunID: "fixture-run", Policy: cage.SafetyPolicyVersion})
	})}
	go func() { _ = gate.Serve(listener) }()
	t.Cleanup(func() { _ = gate.Close() })
	if err := os.MkdirAll(s.instanceDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writePrivate(filepath.Join(s.instanceDir(), "cage-gate.json"), map[string]string{"socket": socket, "token": token, "run_id": "fixture-run"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.WriteFile(filepath.Join(g.state, "end"), nil, 0o600) })
	return g
}

func (g *r3heGuest) write(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(g.state, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (g *r3heGuest) read(name string) string {
	data, _ := os.ReadFile(filepath.Join(g.state, name))
	return string(data)
}

func (g *r3heGuest) calls() []string {
	return strings.Fields(strings.ReplaceAll(strings.TrimSpace(g.read("calls")), " ", "_"))
}

func (g *r3heGuest) has(call string) bool {
	for _, c := range g.calls() {
		if c == strings.ReplaceAll(call, " ", "_") {
			return true
		}
	}
	return false
}

// relaysFor counts relay sessions started for namespace net-<id>.
func (g *r3heGuest) relaysFor(id string) int {
	n := 0
	for _, c := range g.calls() {
		if strings.HasPrefix(c, "relay_") && strings.HasSuffix(c, "_net-"+id) {
			n++
		}
	}
	return n
}

// relayNumber is the number of the latest relay session for net-<id>.
func (g *r3heGuest) relayNumber(id string) int {
	n := 0
	for _, c := range g.calls() {
		if strings.HasPrefix(c, "relay_") && strings.HasSuffix(c, "_net-"+id) {
			n, _ = strconv.Atoi(strings.Split(c, "_")[1])
		}
	}
	return n
}

func (g *r3heGuest) waitFor(t *testing.T, timeout time.Duration, ok func() bool) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !ok() {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(20 * time.Millisecond)
	}
	return true
}

// r3heLogCalls prints the guest calls with fixture IDs shortened.
func (g *r3heGuest) logCalls(t *testing.T, names map[string]string) {
	t.Helper()
	out := []string{}
	for _, c := range g.calls() {
		for id, name := range names {
			c = strings.ReplaceAll(c, id, name)
		}
		out = append(out, c)
	}
	t.Logf("guest calls: %s", strings.Join(out, " "))
}

func r3heLinked(s *Server, id string) (bool, string) {
	m := &s.accountNetworks
	m.mu.Lock()
	defer m.mu.Unlock()
	link := m.links[id]
	if link == nil {
		return false, ""
	}
	select {
	case <-link.done:
		return false, link.node
	default:
		return true, link.node
	}
}

// r3heNodes returns the fixture's first node and a second node added to the
// managed proxy store (both fictitious, never contacted).
func r3heNodes(t *testing.T, s *Server) (string, string) {
	t.Helper()
	store, err := managedproxy.Load(s.profile)
	if err != nil {
		t.Fatal(err)
	}
	first := store.Sources[0].Nodes[0].ID
	if err := store.Import("r3he-second", "", []byte(`proxies: [{name: second, type: socks5, server: 198.51.100.77, port: 1080}]`), "second", 0, ""); err != nil {
		t.Fatal(err)
	}
	second := ""
	for _, source := range store.Sources {
		for _, n := range source.Nodes {
			if n.ID != first {
				second = n.ID
			}
		}
	}
	if second == "" {
		t.Fatal("setup: second node missing")
	}
	if err := store.Save(s.profile); err != nil {
		t.Fatal(err)
	}
	return first, second
}

func r3heReady(t *testing.T, s *Server) {
	t.Helper()
	s.mu.Lock()
	s.ready = true
	s.mu.Unlock()
	t.Cleanup(func() { s.beginClose(); s.activities.Wait() })
}

const (
	r3heAccountA = "aaaaaaaaaaaaaaaaaaaaaaa1"
	r3heAccountB = "bbbbbbbbbbbbbbbbbbbbbbb2"
	r3heDraft    = "ddddddddddddddddddddddd3"
)

var r3heNames = map[string]string{r3heAccountA: "<A>", r3heAccountB: "<B>", r3heDraft: "<draft>"}

// r3heAccount is a fictitious Claude account. One without an email is an
// account browser that was added but never signed in (the only kind of
// unbound account an environment accepts at this commit).
func r3heAccount(id, email, node string) claudeAccount {
	a := claudeAccount{ID: id, Source: "managed", Status: "ready", Label: "fixture " + id[:4], Enabled: true, ProxyNodeID: node}
	if email != "" {
		a.Email, a.Organization = email, "11111111-2222-4333-8444-555555555555"
	} else {
		// An account browser carries its own Desktop instance, which takes
		// the environment's only Desktop slot (see r3heList).
		a.BrowserProfile, a.DesktopInstanceID = true, "cccccccccccccccccccccc0"+id[23:]
	}
	return a
}

// r3heList holds the environment's one account. An account browser takes
// the only Desktop slot, so the implicit default Desktop is marked removed.
func r3heList(accounts ...claudeAccount) claudeAccountList {
	list := claudeAccountList{Accounts: []claudeAccount{}}
	for _, a := range accounts {
		list.Accounts = append(list.Accounts, a)
		if a.DesktopInstanceID != "" {
			list.DefaultDesktopRemoved = true
		}
	}
	return list
}

// r3heBrowserEnvironment saves a fictitious browser environment with its own
// exit. Browser environments share the VM with the environment's account
// and get their own net-<id> namespace and relay.
func r3heBrowserEnvironment(t *testing.T, s *Server, id, node string) {
	t.Helper()
	if err := s.saveBrowserProfiles(browserProfileStore{NextNumber: 2, Profiles: []BrowserProfile{{ID: id, Number: 1, Name: "fixture browser", Group: "fixture", ProxyNodeID: node}}}); err != nil {
		t.Fatal(err)
	}
}

// F3 (runtime, host side): on Linux and macOS the workbench reverse-forwards
// the account node's raw host socket into the guest's shared /tmp and starts
// the relay without any credential; only Windows puts an authenticating
// bridge in between (--stdin-auth). The fixed behaviour asserted here: the
// forwarded upstream requires a credential the relay presents.
// The companion test internal/cage TestR3HistE_F3_UpstreamSocketServesAnyLocalClient
// shows what that raw socket serves to a client from another namespace.
func TestR3HistE_F3_RelayForwardTargetRequiresCredential(t *testing.T) {
	s := transferMountServer(t, true, "current")
	g := r3heNewGuest(t, s)
	node, _ := r3heNodes(t, s)
	if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{r3heAccount(r3heAccountB, "b@example.invalid", node)}}); err != nil {
		t.Fatal(err)
	}
	if err := s.ensureAccountNetwork(t.Context(), r3heAccountB, node); err != nil {
		t.Fatal(err)
	}
	args := strings.Split(strings.TrimSpace(g.read("relay-1.args")), "\n")
	forward := ""
	for i, a := range args {
		if a == "-R" && i+1 < len(args) {
			forward = args[i+1]
		}
	}
	remote, target, _ := strings.Cut(forward, ":")
	stdin := g.read("relay-1.stdin")
	command := args[len(args)-1]
	stdinAuth := strings.Contains(command, "--stdin-auth")
	rawNodeSocket := filepath.Join(g.gateDir, "n-"+node)
	shownTarget := strings.ReplaceAll(strings.ReplaceAll(target, g.gateDir, "<gate-dir>"), node, "<node>")
	t.Logf("relay forward: remote=%s target=%s raw-node-socket=%t relay --stdin-auth=%t credential-on-stdin=%t",
		strings.Replace(remote, remote[min(len(remote), len("/tmp/socket-")):], "<random>", 1), shownTarget, target == rawNodeSocket, stdinAuth, stdin != "")
	if forward == "" || !strings.HasPrefix(remote, "/tmp/socket-") {
		t.Fatalf("setup: unexpected relay forward %q", forward)
	}
	if target == rawNodeSocket || !stdinAuth || stdin == "" {
		t.Errorf("REPRODUCED F3: the guest upstream %s forwards to the node's raw host socket with no credential (target=%s, --stdin-auth=%t)",
			"/tmp/socket-<random>", shownTarget, stdinAuth)
	}
}

// Control for the F6 harness: clearing an account's exit is the one path
// that removes net-<id>; the stand-in guest must see it.
func TestR3HistE_F6_Control_ClearExitRemovesNamespace(t *testing.T) {
	s := transferMountServer(t, true, "current")
	g := r3heNewGuest(t, s)
	node, _ := r3heNodes(t, s)
	if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{r3heAccount(r3heAccountA, "a@example.invalid", node)}}); err != nil {
		t.Fatal(err)
	}
	if err := s.ensureAccountNetwork(t.Context(), r3heAccountA, node); err != nil {
		t.Fatal(err)
	}
	w := request(s, "POST", "/api/claude-accounts", s.origin, `{"action":"update","id":"`+r3heAccountA+`","proxy_node_id":""}`, true)
	linked, _ := r3heLinked(s, r3heAccountA)
	g.logCalls(t, r3heNames)
	t.Logf("clear exit: http=%d relay-linked=%t", w.Code, linked)
	if w.Code != 200 || linked || !g.has("netns-del net-"+r3heAccountA) {
		t.Fatalf("control: clearing the exit did not stop the relay and remove net-<A> (http %d)", w.Code)
	}
}

// F6: deleting an account (and withdrawing an unbound one) stops the relay
// but leaves net-<id> in the guest. The fixed behaviour: the namespace goes.
func TestR3HistE_F6_RemovedAccountNamespaceIsDeleted(t *testing.T) {
	for _, c := range []struct{ name, action, email string }{
		{"delete", "delete", "a@example.invalid"},
		{"cancel_unbound", "cancel", ""},
		{"delete_browser_environment", "browser-delete", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := transferMountServer(t, true, "current")
			g := r3heNewGuest(t, s)
			node, _ := r3heNodes(t, s)
			if c.action == "browser-delete" {
				r3heBrowserEnvironment(t, s, r3heAccountA, node)
			} else if err := s.saveClaudeAccounts(r3heList(r3heAccount(r3heAccountA, c.email, node))); err != nil {
				t.Fatal(err)
			}
			if err := s.ensureAccountNetwork(t.Context(), r3heAccountA, node); err != nil {
				t.Fatal(err)
			}
			var code int
			var body string
			gone := false
			if c.action == "browser-delete" {
				w := request(s, "DELETE", "/api/browser-profiles/"+r3heAccountA, s.origin, "", true)
				code, body = w.Code, w.Body.String()
				store, _ := s.loadBrowserProfiles()
				gone = store.findIndex(r3heAccountA) < 0
			} else {
				w := request(s, "POST", "/api/claude-accounts", s.origin, `{"action":"`+c.action+`","id":"`+r3heAccountA+`"}`, true)
				code, body = w.Code, w.Body.String()
				list, _ := s.loadClaudeAccounts()
				gone = list.find(r3heAccountA) == nil
			}
			linked, _ := r3heLinked(s, r3heAccountA)
			g.logCalls(t, r3heNames)
			t.Logf("%s: http=%d owner-removed=%t relay-linked=%t namespace-deleted=%t",
				c.action, code, gone, linked, g.has("netns-del net-"+r3heAccountA))
			if code != 200 || !gone {
				t.Fatalf("setup: %s did not remove the owner: %d %s", c.action, code, strings.TrimSpace(body))
			}
			if linked {
				t.Errorf("the removed account's relay is still linked")
			}
			if !g.has("netns-del net-" + r3heAccountA) {
				t.Errorf("REPRODUCED F6: %s stops the relay but leaves net-<A> in the guest", c.action)
			}
		})
	}
}

// F6: changing a pending sign-in's exit neither stops its relay nor removes
// net-<draft>. The guest opener takes an existing namespace as "this account
// has its own exit", so the sign-in keeps going to the old one. The fixed
// behaviour: the old relay is stopped and the namespace removed.
func TestR3HistE_F6_LoginDraftExitChangeClearsNamespace(t *testing.T) {
	for _, c := range []struct{ name, to string }{{"cleared", "none"}, {"switched", "second"}} {
		t.Run(c.name, func(t *testing.T) {
			s := transferMountServer(t, true, "current")
			g := r3heNewGuest(t, s)
			first, second := r3heNodes(t, s)
			to := ""
			if c.to == "second" {
				to = second
			}
			if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{}, PendingLogin: r3heDraft, PendingProxyNode: first}); err != nil {
				t.Fatal(err)
			}
			if err := s.ensureAccountNetwork(t.Context(), r3heDraft, first); err != nil {
				t.Fatal(err)
			}
			err := s.setLoginDraftNode(r3heDraft, to)
			list, _ := s.loadClaudeAccounts()
			linked, linkedNode := r3heLinked(s, r3heDraft)
			g.logCalls(t, r3heNames)
			t.Logf("draft exit first->%s: err=%v saved-node-changed=%t old-relay-still-linked=%t namespace-deleted=%t",
				c.to, err, list.PendingProxyNode == to, linked && linkedNode == first, g.has("netns-del net-"+r3heDraft))
			if err != nil || list.PendingProxyNode != to {
				t.Fatalf("setup: the draft exit was not changed: %v", err)
			}
			if linked && linkedNode == first {
				t.Errorf("REPRODUCED F6: the draft's relay on its previous exit keeps running after the exit changed")
			}
			if !g.has("netns-del net-" + r3heDraft) {
				t.Errorf("REPRODUCED F6: changing the draft exit leaves net-<draft> in the guest")
			}
		})
	}
}

// 56265a5 restores relays for namespaces that still hold processes. A
// namespace whose owner was removed (account deleted while the controller
// did not see the VM running, unbound account browser withdrawn, or a
// pending sign-in that ended) must not get a relay back, and no other
// owner's exit may be attached to it. A live browser environment B, which
// shares the VM with the account, is the control that the restore actually
// ran in this harness. On 5e531de there is no restore, so nothing comes back
// either way and the control is not reached.
func TestR3HistE_F6_RemovedOwnerRelayNotRestored(t *testing.T) {
	for _, c := range []string{"delete_unseen_vm", "cancel_unbound", "draft_ended"} {
		t.Run(c, func(t *testing.T) {
			s := transferMountServer(t, true, "current")
			g := r3heNewGuest(t, s)
			node, second := r3heNodes(t, s)
			list := r3heList()
			removed := r3heAccountA
			switch c {
			case "delete_unseen_vm":
				list = r3heList(r3heAccount(r3heAccountA, "a@example.invalid", node))
			case "cancel_unbound":
				list = r3heList(r3heAccount(r3heAccountA, "", node))
			case "draft_ended":
				removed = r3heDraft
				list.PendingLogin, list.PendingProxyNode = r3heDraft, node
			}
			if err := s.saveClaudeAccounts(list); err != nil {
				t.Fatal(err)
			}
			r3heBrowserEnvironment(t, s, r3heAccountB, second)
			r3heReady(t, s)
			if err := s.ensureAccountNetwork(t.Context(), removed, node); err != nil {
				t.Fatal(err)
			}
			if err := s.ensureAccountNetwork(t.Context(), r3heAccountB, second); err != nil {
				t.Fatal(err)
			}
			// Both namespaces keep a process: the removed owner's a leftover.
			g.write(t, "namespaces", removed+" 7001\n"+r3heAccountB+" 7002\n")
			switch c {
			case "delete_unseen_vm":
				running := filepath.Join(s.instanceDir(), "cage-running.json")
				saved, err := os.ReadFile(running)
				if err != nil {
					t.Fatal(err)
				}
				_ = os.Remove(running)
				w := request(s, "POST", "/api/claude-accounts", s.origin, `{"action":"delete","id":"`+removed+`"}`, true)
				if err := os.WriteFile(running, saved, 0o600); err != nil {
					t.Fatal(err)
				}
				if w.Code != 200 {
					t.Fatalf("setup: delete failed: %d %s", w.Code, w.Body.String())
				}
			case "cancel_unbound":
				w := request(s, "POST", "/api/claude-accounts", s.origin, `{"action":"cancel","id":"`+removed+`"}`, true)
				if w.Code != 200 {
					t.Fatalf("setup: cancel failed: %d %s", w.Code, w.Body.String())
				}
			case "draft_ended":
				// What runClaudeRefresh does when a sign-in ends unfinished.
				s.claudeAccounts.mu.Lock()
				l, err := s.loadClaudeAccounts()
				if err == nil {
					l.PendingLogin, l.PendingProxyNode = "", ""
					err = s.saveClaudeAccounts(l)
				}
				s.claudeAccounts.mu.Unlock()
				if err != nil {
					t.Fatal(err)
				}
				s.stopAccountNetworkLink(removed)
			}
			if got, _ := s.loadClaudeAccounts(); got.find(removed) != nil || got.PendingLogin == removed {
				t.Fatal("setup: owner not removed")
			}
			removedBefore := g.relaysFor(removed)
			// B's relay connection drops, as after sleep or a network change.
			g.write(t, "drop-"+strconv.Itoa(g.relayNumber(r3heAccountB)), "")
			probed := g.waitFor(t, 5*time.Second, func() bool { return g.has("restore-probe") })
			restoredB := probed && g.waitFor(t, 10*time.Second, func() bool { return g.relaysFor(r3heAccountB) >= 2 })
			// Let any further restore attempt for the removed namespace land.
			last := len(g.calls())
			for quiet := 0; quiet < 20; quiet++ {
				time.Sleep(100 * time.Millisecond)
				if n := len(g.calls()); n != last {
					last, quiet = n, 0
				}
			}
			removedAfter := g.relaysFor(removed)
			linked, linkedNode := r3heLinked(s, removed)
			g.logCalls(t, map[string]string{r3heAccountA: "<A>", r3heAccountB: "<B>", r3heDraft: "<draft>"})
			t.Logf("%s: restore-probe-ran=%t live-B-relay-restored=%t removed-owner relays before=%d after=%d linked=%t linked-node-is-B's=%t namespace-deleted=%t",
				c, probed, restoredB, removedBefore, removedAfter, linked, linked && linkedNode == second, g.has("netns-del net-"+removed))
			if probed && !restoredB {
				t.Fatalf("control: the restore ran but did not bring back the live browser environment's relay")
			}
			if removedAfter != removedBefore || linked {
				t.Errorf("NEW: the relay of a removed owner's namespace came back (%s): relays %d -> %d, linked=%t node-is-another-owner's=%t",
					c, removedBefore, removedAfter, linked, linked && linkedNode == second)
			}
		})
	}
}
