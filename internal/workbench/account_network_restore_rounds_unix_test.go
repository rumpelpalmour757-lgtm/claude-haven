//go:build !windows

package workbench

// Restore rounds for account relays, on the simulated guest of
// r3_relay_restore_unix_test.go: no real VM, network or sleep.

import (
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// restoreSettled waits until no round runs and none is wanted.
func restoreSettled(t *testing.T, s *Server, within time.Duration) {
	t.Helper()
	r := &s.accountNetworks.restore
	deadline := time.Now().Add(within)
	for {
		r.mu.Lock()
		settled := !r.running && !r.wanted
		r.mu.Unlock()
		if settled {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the restore did not settle")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// roundDone waits until a round has started and ended after the guest saw
// more than probes namespace checks.
func roundDone(t *testing.T, s *Server, g *r3RelayGuest, probes int) {
	t.Helper()
	r := &s.accountNetworks.restore
	deadline := time.Now().Add(15 * time.Second)
	for {
		r.mu.Lock()
		running := r.running
		r.mu.Unlock()
		if !running && (&accountRelayGuest{state: g.state}).count("probes") > probes {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("no restore round ran")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// waitLinkGone waits until the controller has seen relay n of namespace id end.
func waitLinkGone(t *testing.T, s *Server, id string, n int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if r3Links(s)[id] != n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the controller did not see the relay end")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func waitLinkLive(t *testing.T, s *Server, id string, within time.Duration) bool {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		if _, ok := r3Links(s)[id]; ok {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A relay that ends while a round runs asks for a restore of its own. That
// request is answered by the restore itself, not only by a later environment
// monitor round: unlike TestR3RelayDroppedDuringRestoreComesBack, which this
// follows, nothing else calls it here.
func TestRelayRestoreRequestDuringRoundIsAnsweredWithoutMonitor(t *testing.T) {
	h := newFakeSSHHost(t)
	s := testServer(t)
	g := newR3RelayGuest(t, h, s)
	nodes := r3Nodes(t, s, g)
	a, b, c := strings.Repeat("a", 24), strings.Repeat("b", 24), strings.Repeat("c", 24)
	g.ids[a], g.ids[b], g.ids[c] = "alice-test", "browser-1", "browser-2"
	owners := r3Owners{accounts: map[string]string{a: nodes[0]}, profiles: map[string]string{b: nodes[1], c: nodes[2]}}
	r3SaveOwners(t, s, owners)
	g.inUse(t, b, a, c) // the round looks at browser-1 first
	readyForAccountRelays(t, s)
	for _, id := range []string{a, b, c} {
		if err := s.ensureAccountNetwork(t.Context(), id, owners.node(id)); err != nil {
			t.Fatal(err)
		}
	}
	links := r3Links(s)
	g.touch(t, "hold-start")
	g.touch(t, "drop-"+strconv.Itoa(links[a]))
	g.touch(t, "drop-"+strconv.Itoa(links[c]))
	if !r3WaitFile(t, g, "waiting-4", 15*time.Second) {
		t.Fatal("no restore round started")
	}
	// browser-1 ends while the round restores alice-test. The controller
	// sees that only once the relay it is starting is ready: the round holds
	// the relay table meanwhile.
	g.touch(t, "drop-"+strconv.Itoa(links[b]))
	time.Sleep(300 * time.Millisecond)
	g.touch(t, "go-4")
	r3WaitFile(t, g, "waiting-5", 15*time.Second)
	time.Sleep(500 * time.Millisecond)
	g.remove("hold-start")
	for _, id := range []string{a, c, b} {
		if !waitLinkLive(t, s, id, 10*time.Second) {
			t.Fatalf("%s is in use and has had no relay for 10 s without a monitor round; relays started: %+v", g.name(id), g.started())
		}
	}
	restoreSettled(t, s, 15*time.Second)
	if got := len(g.started()); got != 6 {
		t.Fatalf("%d relays started, want 6: %+v", got, g.started())
	}
}

// A relay that drops again and again, each time restored at once, keeps the
// short pause: only rounds that fail in a row wait longer.
func TestRelayRestoreBackoffResetsAfterSuccess(t *testing.T) {
	h := newFakeSSHHost(t)
	s := testServer(t)
	g := newR3RelayGuest(t, h, s)
	nodes := r3Nodes(t, s, g)
	a := strings.Repeat("a", 24)
	g.ids[a] = "alice-test"
	r3SaveOwners(t, s, r3Owners{accounts: map[string]string{a: nodes[0]}})
	g.inUse(t, a)
	readyForAccountRelays(t, s)
	if err := s.ensureAccountNetwork(t.Context(), a, nodes[0]); err != nil {
		t.Fatal(err)
	}
	r3Monitor(t, s, 100*time.Millisecond)
	r := &s.accountNetworks.restore
	for i := 1; i <= 4; i++ {
		live := r3Links(s)[a]
		g.touch(t, "drop-"+strconv.Itoa(live))
		waitLinkGone(t, s, a, live)
		if !waitLinkLive(t, s, a, 15*time.Second) {
			t.Fatalf("drop %d: no relay came back", i)
		}
		restoreSettled(t, s, 15*time.Second)
		r.mu.Lock()
		delay := r.delay
		r.mu.Unlock()
		if delay != accountNetworkRestoreDelay {
			t.Fatalf("after successful restore %d the pause is %v, want %v", i, delay, accountNetworkRestoreDelay)
		}
	}
}

// Rounds that fail in a row wait twice as long each time, up to a low cap;
// one that succeeds starts the count again.
func TestRelayRestoreFailureBackoffIsBoundedAndResets(t *testing.T) {
	if accountNetworkRestoreMaxDelay > 30*time.Second {
		t.Fatalf("the longest pause between failed restores is %v, want at most 30s", accountNetworkRestoreMaxDelay)
	}
	h := newFakeSSHHost(t)
	s := testServer(t)
	g := newR3RelayGuest(t, h, s)
	nodes := r3Nodes(t, s, g)
	a := strings.Repeat("a", 24)
	g.ids[a] = "alice-test"
	r3SaveOwners(t, s, r3Owners{accounts: map[string]string{a: nodes[0]}})
	g.inUse(t, a)
	readyForAccountRelays(t, s)
	r := &s.accountNetworks.restore
	probes := 0
	// round runs one round now, skipping the pause the last one set.
	round := func() time.Duration {
		r.mu.Lock()
		r.wanted, r.next = true, time.Now().Add(-time.Millisecond)
		r.mu.Unlock()
		s.continueAccountNetworkRestore()
		roundDone(t, s, g, probes)
		probes++
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.delay
	}
	g.touch(t, "probe-fail")
	want := accountNetworkRestoreDelay
	for i := 1; i <= 7; i++ {
		if got := round(); got != want {
			t.Fatalf("after %d failed rounds the pause is %v, want %v", i, got, want)
		}
		want = min(2*want, accountNetworkRestoreMaxDelay)
	}
	g.remove("probe-fail")
	if got := round(); got != accountNetworkRestoreDelay {
		t.Fatalf("after a successful restore the pause is %v, want %v", got, accountNetworkRestoreDelay)
	}
	if !waitLinkLive(t, s, a, 5*time.Second) {
		t.Fatal("alice-test was not restored")
	}
	g.touch(t, "probe-fail")
	if got := round(); got != accountNetworkRestoreDelay {
		t.Fatalf("the first failure after a success waits %v, want %v", got, accountNetworkRestoreDelay)
	}
}

// While the guest cannot be checked, a monitor that asks every 50 ms does
// not make the restore try more often than its pauses allow.
func TestRelayRestoreFailuresAreSpacedOut(t *testing.T) {
	h := newFakeSSHHost(t)
	s := testServer(t)
	g := newR3RelayGuest(t, h, s)
	nodes := r3Nodes(t, s, g)
	a := strings.Repeat("a", 24)
	g.ids[a] = "alice-test"
	r3SaveOwners(t, s, r3Owners{accounts: map[string]string{a: nodes[0]}})
	g.inUse(t, a)
	readyForAccountRelays(t, s)
	g.touch(t, "probe-fail")
	s.requestAccountNetworkRestore()
	r3Monitor(t, s, 50*time.Millisecond)
	time.Sleep(7 * time.Second)
	// Attempts at 0, 2 and 6 s.
	if got := (&accountRelayGuest{state: g.state}).count("probes"); got < 2 || got > 3 {
		t.Fatalf("the guest was checked %d times in 7 s, want 2 or 3", got)
	}
}

// Each namespace in use gets its relay through its own owner's current exit
// node. Namespaces nothing uses, no one owns, or whose browser environment
// was removed get none. An environment holds one Claude account; browser
// environments have namespaces of their own.
func TestRelayRestoreFollowsOwnersOnly(t *testing.T) {
	h := newFakeSSHHost(t)
	s := testServer(t)
	g := newR3RelayGuest(t, h, s)
	nodes := r3Nodes(t, s, g)
	alice, bob, idle, nobody, removed := strings.Repeat("a", 24), strings.Repeat("b", 24), strings.Repeat("c", 24), strings.Repeat("d", 24), strings.Repeat("e", 24)
	g.ids[alice], g.ids[bob], g.ids[idle], g.ids[nobody], g.ids[removed] = "alice-test", "bob-test", "idle-browser", "unowned", "removed"
	owners := r3Owners{
		accounts: map[string]string{alice: nodes[0]},
		profiles: map[string]string{bob: nodes[1], idle: nodes[2], removed: nodes[0]},
	}
	r3SaveOwners(t, s, owners)
	g.inUse(t, alice, bob, nobody, removed)
	readyForAccountRelays(t, s)
	for _, id := range []string{alice, bob, idle, removed} {
		if err := s.ensureAccountNetwork(t.Context(), id, owners.node(id)); err != nil {
			t.Fatal(err)
		}
	}
	before := len(g.started())
	// bob-test's browser environment now uses another exit; removed's is
	// deleted.
	owners.profiles[bob] = nodes[2]
	delete(owners.profiles, removed)
	r3SaveOwners(t, s, owners)
	r3Monitor(t, s, 200*time.Millisecond)
	links := r3Links(s)
	for _, id := range []string{alice, bob, idle, removed} {
		g.touch(t, "drop-"+strconv.Itoa(links[id]))
	}
	for _, id := range []string{alice, bob} {
		if !waitLinkLive(t, s, id, 15*time.Second) {
			t.Fatalf("%s was not restored", g.name(id))
		}
	}
	restoreSettled(t, s, 15*time.Second)
	time.Sleep(500 * time.Millisecond)
	got := map[string]string{}
	for _, r := range g.started()[before:] {
		if _, dup := got[r.ID]; dup {
			t.Errorf("a second relay started for %s", r.ID)
		}
		got[r.ID] = r.Node
	}
	if got["alice-test"] != "X" || got["bob-test"] != "Z" {
		t.Errorf("restored relays %v, want alice-test through X and bob-test through its new exit Z", got)
	}
	for _, name := range []string{"idle-browser", "unowned", "removed"} {
		if _, ok := got[name]; ok {
			t.Errorf("a relay was restored for %s", name)
		}
	}
}

// Many requests at once, and the user opening the same account meanwhile,
// leave one relay per namespace.
func TestRelayRestoreStartsNoDuplicates(t *testing.T) {
	h := newFakeSSHHost(t)
	s := testServer(t)
	g := newR3RelayGuest(t, h, s)
	nodes := r3Nodes(t, s, g)
	a := strings.Repeat("a", 24)
	g.ids[a] = "alice-test"
	r3SaveOwners(t, s, r3Owners{accounts: map[string]string{a: nodes[0]}})
	g.inUse(t, a)
	readyForAccountRelays(t, s)
	if err := s.ensureAccountNetwork(t.Context(), a, nodes[0]); err != nil {
		t.Fatal(err)
	}
	g.touch(t, "drop-1")
	waitLinkGone(t, s, a, 1)
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() { defer wg.Done(); s.requestAccountNetworkRestore() }()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := s.ensureAccountNetwork(t.Context(), a, nodes[0]); err != nil {
			t.Error(err)
		}
	}()
	wg.Wait()
	if !waitLinkLive(t, s, a, 10*time.Second) {
		t.Fatal("alice-test has no relay")
	}
	restoreSettled(t, s, 15*time.Second)
	if got := len(g.started()); got != 2 {
		t.Fatalf("%d relays started, want 2: %+v", got, g.started())
	}
}

// Stopping the service in the middle of a round ends it: no round is left
// marked as running and none starts afterwards.
func TestRelayRestoreShutdownLeavesNoRoundRunning(t *testing.T) {
	h := newFakeSSHHost(t)
	s := testServer(t)
	g := newR3RelayGuest(t, h, s)
	nodes := r3Nodes(t, s, g)
	a := strings.Repeat("a", 24)
	g.ids[a] = "alice-test"
	r3SaveOwners(t, s, r3Owners{accounts: map[string]string{a: nodes[0]}})
	g.inUse(t, a)
	readyForAccountRelays(t, s)
	if err := s.ensureAccountNetwork(t.Context(), a, nodes[0]); err != nil {
		t.Fatal(err)
	}
	g.touch(t, "hold-start")
	g.touch(t, "drop-1")
	if !r3WaitFile(t, g, "waiting-2", 15*time.Second) {
		t.Fatal("no restore round started")
	}
	stopped := make(chan struct{})
	go func() { s.beginClose(); s.activities.Wait(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(15 * time.Second):
		t.Fatal("the round in progress did not end on shutdown")
	}
	r := &s.accountNetworks.restore
	r.mu.Lock()
	running := r.running
	r.mu.Unlock()
	if running {
		t.Fatal("a restore round is still marked as running after shutdown")
	}
	g.remove("hold-start")
	s.requestAccountNetworkRestore()
	time.Sleep(3 * time.Second)
	if got := len(g.started()); got != 2 {
		t.Fatalf("%d relays started after shutdown, want none beyond the 2 before", got)
	}
}
