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
	mu       sync.Mutex
	wanted   bool
	requests uint64 // requests so far; a round answers those made before it
	running  bool
	failures int           // rounds in a row that failed
	delay    time.Duration // the pause after the latest round
	next     time.Time     // no round starts earlier
	wake     *time.Timer   // starts a round for a request that had to wait
}

// A relay restored now waits accountNetworkRestoreDelay before it can be
// restored again, so one that ends right after it starts is not restarted in
// a tight loop. Only rounds that fail in a row wait longer, up to
// accountNetworkRestoreMaxDelay.
const (
	accountNetworkRestoreDelay    = 2 * time.Second
	accountNetworkRestoreMaxDelay = 30 * time.Second
)

func accountNetworkRestoreBackoff(failures int) time.Duration {
	d := accountNetworkRestoreDelay
	for i := 1; i < failures && d < accountNetworkRestoreMaxDelay; i++ {
		d *= 2
	}
	return min(d, accountNetworkRestoreMaxDelay)
}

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
// Each request is answered by a round that starts after it, once the pause
// after the latest round has passed, whether or not the environment monitor
// calls again.
func (s *Server) requestAccountNetworkRestore() {
	r := &s.accountNetworks.restore
	r.mu.Lock()
	r.wanted = true
	r.requests++
	r.mu.Unlock()
	s.continueAccountNetworkRestore()
	r.mu.Lock()
	// A round that is running answers it when it ends.
	if r.wanted && !r.running && time.Now().Before(r.next) {
		s.wakeAccountNetworkRestoreLocked()
	}
	r.mu.Unlock()
}

// wakeAccountNetworkRestoreLocked continues the restore once its pause has
// passed. The caller holds the restore's lock.
func (s *Server) wakeAccountNetworkRestoreLocked() {
	r := &s.accountNetworks.restore
	if r.wake != nil {
		return
	}
	r.wake = time.AfterFunc(time.Until(r.next), func() {
		r.mu.Lock()
		r.wake = nil
		r.mu.Unlock()
		s.continueAccountNetworkRestore()
	})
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
	if !r.wanted || r.running || time.Now().Before(r.next) {
		r.mu.Unlock()
		return
	}
	ctx, done, err := s.beginActivity(context.Background())
	if err != nil {
		r.mu.Unlock()
		return
	}
	r.running = true
	answering := r.requests
	r.mu.Unlock()
	go func() {
		defer done()
		needed, failed := s.restoreAccountNetworks(ctx)
		r.mu.Lock()
		defer r.mu.Unlock()
		r.running = false
		// A relay can end after this round looked at its namespace; its
		// request needs another round.
		requested := r.requests != answering
		switch {
		case failed > 0:
			r.failures++
			r.delay = accountNetworkRestoreBackoff(r.failures)
			r.wanted = true
		case needed > 0:
			r.failures, r.delay = 0, accountNetworkRestoreDelay
			r.wanted = requested
		default:
			r.failures, r.delay = 0, 0
			r.wanted = requested
		}
		r.next = time.Now().Add(r.delay)
		if requested {
			s.wakeAccountNetworkRestoreLocked()
		}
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
