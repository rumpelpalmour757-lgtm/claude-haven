package workbench

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/diagnostics"
)

// An account's Desktop, terminals and Claude sessions run in its network
// namespace and reach the account's exit only through its relay. The relay's
// SSH session can end while they keep running: the connection to the guest
// drops after sleep or a network change, or the controller restarts while
// the guest keeps running. Without a relay they have no DNS and no route out,
// so relays come back for namespaces still in use, as the host tools relay
// does. A namespace that nothing uses, or that no account, sign-in or
// browser environment owns any more, is left alone.
type accountNetworkRestore struct {
	mu      sync.Mutex
	wanted  bool
	running bool
	delay   time.Duration // the pause after the latest attempt
	next    time.Time     // no attempt starts earlier
}

const (
	accountNetworkRestoreDelay    = 2 * time.Second
	accountNetworkRestoreMaxDelay = time.Minute
)

// accountNamespacesInUse prints each account namespace that holds processes
// as its ID followed by their PIDs.
const accountNamespacesInUse = `for ns in /run/netns/net-*; do
  [ -e "$ns" ] || continue
  pids=$(sudo ip netns pids "${ns##*/}") || continue
  if [ -n "$pids" ]; then printf '%s %s\n' "${ns##*/net-}" "$(printf '%s ' $pids)"; fi
done
exit 0`

// requestAccountNetworkRestore asks for the relays of namespaces in use: after
// attaching to the environment, and when a relay ended without being stopped.
func (s *Server) requestAccountNetworkRestore() {
	r := &s.accountNetworks.restore
	r.mu.Lock()
	r.wanted = true
	r.mu.Unlock()
	s.continueAccountNetworkRestore()
}

// continueAccountNetworkRestore starts a pending restore once its pause has
// passed. The environment monitor calls it on each healthy round, so a restore
// that failed is tried again while the environment is reachable.
func (s *Server) continueAccountNetworkRestore() {
	if s.clientOnly || !s.accountDesktopsSupported() {
		return
	}
	r := &s.accountNetworks.restore
	r.mu.Lock()
	now := time.Now()
	if !r.wanted || r.running || now.Before(r.next) {
		r.mu.Unlock()
		return
	}
	// Only attempts in quick succession wait longer and longer.
	if now.Sub(r.next) > accountNetworkRestoreMaxDelay {
		r.delay = 0
	}
	ctx, done, err := s.beginActivity(context.Background())
	if err != nil {
		r.mu.Unlock()
		return
	}
	r.running = true
	r.mu.Unlock()
	go func() {
		defer done()
		needed, failed := s.restoreAccountNetworks(ctx)
		r.mu.Lock()
		defer r.mu.Unlock()
		r.running = false
		if needed == 0 && failed == 0 {
			r.wanted, r.delay, r.next = false, 0, time.Time{}
			return
		}
		// A relay that keeps ending right after it starts must not be
		// restarted in a tight loop.
		r.wanted = failed > 0
		r.delay = min(max(2*r.delay, accountNetworkRestoreDelay), accountNetworkRestoreMaxDelay)
		r.next = time.Now().Add(r.delay)
	}()
}

// restoreAccountNetworks starts a relay for each namespace in use that has
// none. It reports how many relays were needed and how many of them, or the
// check itself, failed.
func (s *Server) restoreAccountNetworks(ctx context.Context) (needed, failed int) {
	s.mu.Lock()
	ready := s.ready
	s.mu.Unlock()
	if !ready {
		return 0, 1 // Attaching asks again.
	}
	probe, cancel := context.WithTimeout(ctx, 10*time.Second)
	out, err := s.guest(probe, accountNamespacesInUse)
	cancel()
	if err != nil {
		if ctx.Err() == nil {
			diagnostics.Log("warn", "account-network", fmt.Sprintf("restore check failed err=%v", err))
		}
		return 0, 1
	}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || !validClaudeID(fields[0]) || s.accountNetworkLinked(fields[0]) {
			continue
		}
		id := fields[0]
		node := s.accountNetworkNode(id)
		if node == "" {
			continue
		}
		needed++
		if err := s.ensureAccountNetwork(ctx, id, node); err != nil {
			failed++
			if ctx.Err() == nil {
				diagnostics.Log("warn", "account-network", fmt.Sprintf("restore failed err=%v", err))
			}
			continue
		}
		diagnostics.Log("info", "account-network", "relay restored for a namespace in use")
	}
	return needed, failed
}

func (s *Server) accountNetworkLinked(id string) bool {
	m := &s.accountNetworks
	m.mu.Lock()
	defer m.mu.Unlock()
	link := m.links[id]
	if link == nil {
		return false
	}
	select {
	case <-link.done:
		return false
	default:
		return true
	}
}

// accountNetworkNode returns the exit node of the account, pending sign-in or
// browser environment that owns namespace id, or "" when none does now.
func (s *Server) accountNetworkNode(id string) string {
	s.claudeAccounts.mu.Lock()
	list, err := s.loadClaudeAccounts()
	s.claudeAccounts.mu.Unlock()
	if err != nil {
		return ""
	}
	if a := list.find(id); a != nil {
		return a.ProxyNodeID
	}
	if list.PendingLogin == id {
		return list.PendingProxyNode
	}
	s.browserProfiles.mu.Lock()
	store, err := s.loadBrowserProfiles()
	s.browserProfiles.mu.Unlock()
	if err != nil {
		return ""
	}
	if i := store.findIndex(id); i >= 0 {
		return store.Profiles[i].ProxyNodeID
	}
	return ""
}
