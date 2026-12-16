//go:build !windows

package workbench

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

// accountRelayGuest stands in for the guest end of account relays. Its SSH
// client keeps each relay running until the test drops it, as a lost
// connection would, and lists the processes that use account namespaces.
// Its gate prepares any node.
type accountRelayGuest struct{ state string }

func newAccountRelayGuest(t *testing.T, h *fakeSSHHost, s *Server) *accountRelayGuest {
	t.Helper()
	g := &accountRelayGuest{state: t.TempDir()}
	script := "#!" + h.bash + "\nstate=" + shellescape.Quote(g.state) + `
case "$*" in
*"netns exec net-"*)
  [ -e "$state/end" ] && exit 255
  n=$(( $(cat "$state/relays" 2>/dev/null || echo 0) + 1 ))
  echo "$n" >"$state/relays"
  echo "ready $((4240 + n))"
  until [ -e "$state/drop-$n" ] || [ -e "$state/end" ]; do sleep 0.05; done
  exit 255 ;;
*"ip netns pids"*)
  echo probe >>"$state/probes"
  [ -e "$state/end" ] || cat "$state/namespaces" 2>/dev/null ;;
*components.updating*)
  cat "$state/snapshot" ;;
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
		t.Fatalf("sshExecutable() = %q, want the fixture client", got)
	}
	// Unix socket paths are short on macOS; keep the gate's out of TempDir.
	dir, err := os.MkdirTemp("", "gate")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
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

func (g *accountRelayGuest) write(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(g.state, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (g *accountRelayGuest) count(name string) int {
	data, _ := os.ReadFile(filepath.Join(g.state, name))
	if name == "relays" {
		n, _ := strconv.Atoi(strings.TrimSpace(string(data)))
		return n
	}
	return strings.Count(string(data), "\n")
}

// waitFor waits until the guest has seen at least n of name: started relays
// or namespace probes.
func (g *accountRelayGuest) waitFor(t *testing.T, name string, n int, why string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for g.count(name) < n {
		if time.Now().After(deadline) {
			t.Fatalf("%s: the guest saw %d %s, want %d", why, g.count(name), name, n)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func saveAccountWithExit(t *testing.T, s *Server) (id, node string) {
	t.Helper()
	store, err := managedproxy.Load(s.profile)
	if err != nil {
		t.Fatal(err)
	}
	id, node = strings.Repeat("a", 24), store.Sources[0].Nodes[0].ID
	account := claudeAccount{ID: id, Source: "managed", Status: "ready", Email: "relay@example.org", Organization: "11111111-2222-4333-8444-555555555555", ProxyNodeID: node}
	if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{account}}); err != nil {
		t.Fatal(err)
	}
	return id, node
}

func readyForAccountRelays(t *testing.T, s *Server) {
	t.Helper()
	s.mu.Lock()
	s.ready = true
	s.mu.Unlock()
	t.Cleanup(func() { s.beginClose(); s.activities.Wait() })
}

// An account's Desktop and terminals keep running in its namespace when the
// SSH connection carrying its relay drops, as after sleep or a network
// change. The relay must come back without the user reopening anything.
func TestAccountRelayReturnsWhileItsNamespaceIsInUse(t *testing.T) {
	h := newFakeSSHHost(t)
	s := testServer(t)
	guest := newAccountRelayGuest(t, h, s)
	id, node := saveAccountWithExit(t, s)
	guest.write(t, "namespaces", id+" 5151\n")
	readyForAccountRelays(t, s)
	if err := s.ensureAccountNetwork(t.Context(), id, node); err != nil {
		t.Fatal(err)
	}
	guest.waitFor(t, "relays", 1, "opening the account network")
	guest.write(t, "drop-1", "")
	guest.waitFor(t, "relays", 2, "after the relay's connection dropped")
}

// A relay that ends with nothing left in its namespace, or for a namespace
// no account or browser environment is bound to any more, stays down.
func TestAccountRelayStaysDownWithoutBoundProcesses(t *testing.T) {
	h := newFakeSSHHost(t)
	s := testServer(t)
	guest := newAccountRelayGuest(t, h, s)
	id, node := saveAccountWithExit(t, s)
	guest.write(t, "namespaces", strings.Repeat("b", 24)+" 6161\n")
	readyForAccountRelays(t, s)
	if err := s.ensureAccountNetwork(t.Context(), id, node); err != nil {
		t.Fatal(err)
	}
	guest.waitFor(t, "relays", 1, "opening the account network")
	guest.write(t, "drop-1", "")
	guest.waitFor(t, "probes", 1, "after the relay ended")
	// The check must conclude that nothing needs a relay, not be cut short.
	r := &s.accountNetworks.restore
	deadline := time.Now().Add(15 * time.Second)
	for {
		r.mu.Lock()
		settled := !r.running && !r.wanted
		r.mu.Unlock()
		if settled {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the restore check did not conclude")
		}
		time.Sleep(20 * time.Millisecond)
	}
	s.beginClose()
	s.activities.Wait()
	if got := guest.count("relays"); got != 1 {
		t.Fatalf("%d relays started, want only the first", got)
	}
}

// After a controller restart the guest still runs account Desktops in their
// namespaces, but their relays ended with the previous controller.
func TestAttachRestoresRelaysForNamespacesInUse(t *testing.T) {
	h := newFakeSSHHost(t)
	s := transferMountServer(t, true, "current")
	guest := newAccountRelayGuest(t, h, s)
	manifest, err := json.Marshal(cage.RequiredGuestManifest())
	if err != nil {
		t.Fatal(err)
	}
	guest.write(t, "snapshot", "{\"token\":\"guest-token\"}\nvnc-secret\n"+string(manifest)+"\n")
	id, _ := saveAccountWithExit(t, s)
	guest.write(t, "namespaces", id+" 5151\n")
	installMockBrowserTransport(s, func(*http.Request) (*http.Response, error) { return okHealthResponse(), nil })
	s.desktopDisplayUpdate = func(bool) error { return nil }
	t.Cleanup(func() { s.beginClose(); s.activities.Wait() })
	if err := s.attach(); err != nil {
		t.Fatal(err)
	}
	guest.waitFor(t, "relays", 1, "after attaching to a running guest")
}
