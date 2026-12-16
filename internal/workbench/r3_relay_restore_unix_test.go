//go:build !windows

package workbench

// Copied unchanged from the independent test branch test/r3-relay-restore,
// commit dd174c165dee34af245be81e442db322e260d4d5, as regression tests.
//
// Independent R3 checks of the account relay restore (56265a5; its tests are
// bb1f9eb). The fixture is Code's fake guest with three additions: each relay
// records its command line, so a test sees which namespace and exit node it
// serves; a relay can be held before it reports ready; the namespace probe
// can be made to fail. Relays are simulated: no real guest, no real network,
// no machine sleep. Each test logs one "R3RESULT" line.

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"al.essio.dev/pkg/shellescape"
	"github.com/Lee-xeo/Claude-Cage/internal/managedproxy"
)

type r3RelayGuest struct {
	state string
	ids   map[string]string // namespace id -> short name, for reports
	nodes map[string]string // node id -> short name
}

func newR3RelayGuest(t *testing.T, h *fakeSSHHost, s *Server) *r3RelayGuest {
	t.Helper()
	base := newAccountRelayGuest(t, h, s)
	g := &r3RelayGuest{state: base.state, ids: map[string]string{}, nodes: map[string]string{}}
	script := "#!" + h.bash + "\nstate=" + shellescape.Quote(g.state) + `
case "$*" in
*"netns exec net-"*)
  [ -e "$state/end" ] && exit 255
  n=$(( $(cat "$state/relays" 2>/dev/null || echo 0) + 1 ))
  echo "$n" >"$state/relays"
  printf '%s\n' "$*" >"$state/args-$n"
  if [ -e "$state/hold-start" ]; then
    : >"$state/waiting-$n"
    until [ -e "$state/go-$n" ] || [ ! -e "$state/hold-start" ] || [ -e "$state/end" ]; do sleep 0.02; done
  fi
  [ -e "$state/fail-start" ] && exit 255
  echo "ready $((4240 + n))"
  until [ -e "$state/drop-$n" ] || [ -e "$state/end" ]; do sleep 0.05; done
  exit 255 ;;
*"ip netns pids"*)
  echo probe >>"$state/probes"
  [ -e "$state/probe-fail" ] && exit 255
  [ -e "$state/end" ] || cat "$state/namespaces" 2>/dev/null ;;
*components.updating*)
  cat "$state/snapshot" ;;
esac
exit 0
`
	if err := os.WriteFile(h.path("usr/bin/ssh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return g
}

func (g *r3RelayGuest) touch(t *testing.T, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(g.state, name), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}
func (g *r3RelayGuest) remove(name string) { _ = os.Remove(filepath.Join(g.state, name)) }
func (g *r3RelayGuest) exists(name string) bool {
	_, err := os.Stat(filepath.Join(g.state, name))
	return err == nil
}

func (g *r3RelayGuest) inUse(t *testing.T, ids ...string) {
	t.Helper()
	var b strings.Builder
	for i, id := range ids {
		fmt.Fprintf(&b, "%s %d\n", id, 5000+i)
	}
	if err := os.WriteFile(filepath.Join(g.state, "namespaces"), []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
}

type r3Relay struct {
	N    int    `json:"n"`
	ID   string `json:"namespace"`
	Node string `json:"node"`
}

var (
	r3RelayNamespace = regexp.MustCompile(`netns exec net-([0-9a-f]{24})`)
	r3RelayNode      = regexp.MustCompile(`/n-([0-9a-f]{24})\b`)
)

// started lists every relay the guest has started, oldest first.
func (g *r3RelayGuest) started() []r3Relay {
	var relays []r3Relay
	for n := 1; ; n++ {
		data, err := os.ReadFile(filepath.Join(g.state, "args-"+strconv.Itoa(n)))
		if err != nil {
			return relays
		}
		r := r3Relay{N: n}
		if m := r3RelayNamespace.FindStringSubmatch(string(data)); m != nil {
			r.ID = g.name(m[1])
		}
		if m := r3RelayNode.FindStringSubmatch(string(data)); m != nil {
			r.Node = g.nodeName(m[1])
		}
		relays = append(relays, r)
	}
}
func (g *r3RelayGuest) name(id string) string {
	if n := g.ids[id]; n != "" {
		return n
	}
	return "unknown"
}
func (g *r3RelayGuest) nodeName(id string) string {
	if n := g.nodes[id]; n != "" {
		return n
	}
	return "unknown"
}

// r3Nodes adds three exit nodes to the fixture's proxy store.
func r3Nodes(t *testing.T, s *Server, g *r3RelayGuest) []string {
	t.Helper()
	p, err := managedproxy.Load(s.profile)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Import("r3", "", []byte(`proxies: [{name: r3x, type: socks5, server: 192.0.2.11, port: 1}, {name: r3y, type: socks5, server: 192.0.2.12, port: 1}, {name: r3z, type: socks5, server: 192.0.2.13, port: 1}]`), "r3source", 0, ""); err != nil {
		t.Fatal(err)
	}
	if err := p.Save(s.profile); err != nil {
		t.Fatal(err)
	}
	var nodes []string
	for _, src := range p.Sources {
		if src.ID != "r3source" {
			continue
		}
		for i, n := range src.Nodes {
			nodes = append(nodes, n.ID)
			g.nodes[n.ID] = string(rune('X' + i))
		}
	}
	if len(nodes) != 3 {
		t.Fatalf("expected 3 nodes, got %d", len(nodes))
	}
	return nodes
}

type r3Owners struct {
	accounts map[string]string // claude account id -> node
	pending  string            // pending sign-in id
	pendNode string
	profiles map[string]string // browser environment id -> node
}

func (o r3Owners) node(id string) string {
	if n, ok := o.accounts[id]; ok {
		return n
	}
	if id == o.pending && id != "" {
		return o.pendNode
	}
	return o.profiles[id]
}

func r3SaveOwners(t *testing.T, s *Server, o r3Owners) {
	t.Helper()
	list := claudeAccountList{Accounts: []claudeAccount{}}
	ids := make([]string, 0, len(o.accounts))
	for id := range o.accounts {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for i, id := range ids {
		list.Accounts = append(list.Accounts, claudeAccount{ID: id, Source: "managed", Status: "ready", Email: fmt.Sprintf("r3-%d@example.org", i),
			Organization: "11111111-2222-4333-8444-555555555555", ProxyNodeID: o.accounts[id]})
	}
	list.PendingLogin, list.PendingProxyNode = o.pending, o.pendNode
	s.claudeAccounts.mu.Lock()
	err := s.saveClaudeAccounts(list)
	s.claudeAccounts.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	store := browserProfileStore{NextNumber: 1}
	i := 0
	for id, node := range o.profiles {
		i++
		store.Profiles = append(store.Profiles, BrowserProfile{ID: id, Number: i, Name: fmt.Sprintf("R3 %d", i), ProxyNodeID: node, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	}
	s.browserProfiles.mu.Lock()
	err = s.saveBrowserProfiles(store)
	s.browserProfiles.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
}

// r3Links returns the live relay of each namespace as the controller sees it.
func r3Links(s *Server) map[string]int {
	m := &s.accountNetworks
	m.mu.Lock()
	defer m.mu.Unlock()
	live := map[string]int{}
	for id, link := range m.links {
		select {
		case <-link.done:
		default:
			live[id] = link.pid - 4240
		}
	}
	return live
}

// r3Monitor calls the restore hook the environment monitor calls on each
// healthy round, every interval, until the test ends.
func r3Monitor(t *testing.T, s *Server, interval time.Duration) {
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				s.continueAccountNetworkRestore()
			}
		}
	}()
	t.Cleanup(func() { close(stop); <-done })
}

func r3WaitFile(t *testing.T, g *r3RelayGuest, name string, within time.Duration) bool {
	t.Helper()
	deadline := time.Now().Add(within)
	for !g.exists(name) {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(20 * time.Millisecond)
	}
	return true
}

func r3Report(t *testing.T, result map[string]any) {
	t.Helper()
	result["test"] = t.Name()
	result["environment"] = "simulated guest (fake ssh), no real VM, network or sleep"
	b, _ := json.Marshal(result)
	t.Logf("R3RESULT %s", b)
}

// After sleep or a network change every relay's connection ends, at slightly
// different times. A relay that ends while a restore round is still starting
// another relay, after that round already looked at it, must still come back.
func TestR3RelayDroppedDuringRestoreComesBack(t *testing.T) {
	h := newFakeSSHHost(t)
	s := testServer(t)
	g := newR3RelayGuest(t, h, s)
	nodes := r3Nodes(t, s, g)
	// One Claude account per environment; browser environments have their own
	// namespaces too.
	a, b, c := strings.Repeat("a", 24), strings.Repeat("b", 24), strings.Repeat("c", 24)
	g.ids[a], g.ids[b], g.ids[c] = "account", "browser-1", "browser-2"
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
	r3Monitor(t, s, time.Second)

	g.touch(t, "hold-start")
	g.touch(t, "drop-"+strconv.Itoa(links[a])) // the account and browser-2 end first
	g.touch(t, "drop-"+strconv.Itoa(links[c]))
	if !r3WaitFile(t, g, "waiting-4", 15*time.Second) {
		t.Fatal("no restore round started")
	}
	g.touch(t, "drop-"+strconv.Itoa(links[b])) // browser-1 ends while the round restores the account
	time.Sleep(300 * time.Millisecond)
	g.touch(t, "go-4")
	r3WaitFile(t, g, "waiting-5", 15*time.Second)
	time.Sleep(500 * time.Millisecond)
	g.remove("hold-start")

	deadline := time.Now().Add(25 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := r3Links(s)[b]; ok {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	live := r3Links(s)
	started := g.started()
	r3Report(t, map[string]any{"relays_started": started, "live_after_25s": map[string]bool{"account": live[a] > 0, "browser-1": live[b] > 0, "browser-2": live[c] > 0}})
	for _, id := range []string{a, b, c} {
		if live[id] == 0 {
			t.Errorf("namespace %s is in use but has had no relay for 25 s (monitor checking every second)", g.name(id))
		}
	}
}

// Randomised sequences over the three kinds of owner (a Claude account or a
// pending sign-in, and two browser environments). Invariants after each
// step settles: every namespace in use whose owner is known has exactly one
// live relay, through the owner's current exit node; a namespace no one owns
// gets none; a namespace not in use gets no new relay from the restore.
func TestR3RelayRestorePropertySequences(t *testing.T) {
	seeds := []int64{1, 2, 3}
	if v := os.Getenv("R3_RELAY_SEEDS"); v != "" {
		seeds = nil
		for _, f := range strings.Split(v, ",") {
			if n, err := strconv.ParseInt(strings.TrimSpace(f), 10, 64); err == nil {
				seeds = append(seeds, n)
			}
		}
	}
	steps := 12
	if v, err := strconv.Atoi(os.Getenv("R3_RELAY_STEPS")); err == nil && v > 0 {
		steps = v
	}
	for _, seed := range seeds {
		t.Run(fmt.Sprintf("seed-%d", seed), func(t *testing.T) { r3RelaySequence(t, seed, steps) })
	}
}

func r3RelaySequence(t *testing.T, seed int64, steps int) {
	rng := rand.New(rand.NewSource(seed))
	h := newFakeSSHHost(t)
	s := testServer(t)
	g := newR3RelayGuest(t, h, s)
	nodes := r3Nodes(t, s, g)
	// An environment holds one Claude account or, before it exists, one
	// pending sign-in: odd seeds use an account, even seeds a sign-in.
	first, prof1, prof2, nobody := strings.Repeat("a", 24), strings.Repeat("b", 24), strings.Repeat("e", 24), strings.Repeat("f", 24)
	g.ids[prof1], g.ids[prof2], g.ids[nobody] = "browser-1", "browser-2", "unowned"
	owners := r3Owners{accounts: map[string]string{}, profiles: map[string]string{prof1: nodes[1], prof2: nodes[1]}}
	if seed%2 != 0 {
		g.ids[first] = "account"
		owners.accounts[first] = nodes[0]
	} else {
		g.ids[first] = "pending-login"
		owners.pending, owners.pendNode = first, nodes[2]
	}
	r3SaveOwners(t, s, owners)
	owned := []string{first, prof1, prof2}
	inUse := map[string]bool{nobody: true}
	writeInUse := func() {
		var ids []string
		for _, id := range append(append([]string{}, owned...), nobody) {
			if inUse[id] {
				ids = append(ids, id)
			}
		}
		g.inUse(t, ids...)
	}
	writeInUse()
	readyForAccountRelays(t, s)
	r3Monitor(t, s, 5*time.Second) // the environment monitor's real cadence

	type step struct {
		Op      string  `json:"op"`
		Target  string  `json:"target,omitempty"`
		Settled bool    `json:"settled"`
		Seconds float64 `json:"seconds"`
		Problem string  `json:"problem,omitempty"`
	}
	var log []step
	var problems []string
	idleSince := map[string]int{} // relays already started when a namespace went idle
	check := func() string {
		live := r3Links(s)
		var bad []string
		for _, id := range owned {
			if !inUse[id] {
				continue
			}
			n, ok := live[id]
			if !ok {
				bad = append(bad, g.name(id)+" has no relay")
				continue
			}
			for _, r := range g.started() {
				if r.N == n && r.Node != g.nodeName(owners.node(id)) {
					bad = append(bad, fmt.Sprintf("%s relays through %s, owner now uses %s", g.name(id), r.Node, g.nodeName(owners.node(id))))
				}
			}
		}
		for _, r := range g.started() {
			if r.ID == "unowned" {
				bad = append(bad, "a relay started for the unowned namespace")
			}
			for _, id := range owned {
				if g.name(id) == r.ID && !inUse[id] && r.N > idleSince[id] {
					bad = append(bad, fmt.Sprintf("relay %d started for idle %s", r.N, r.ID))
				}
			}
		}
		sort.Strings(bad)
		return strings.Join(bad, "; ")
	}
	// gone waits until the controller has seen the given relays end, so a
	// check right after a drop does not pass on a relay that is ending.
	gone := func(ns ...int) {
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			still := false
			for _, n := range r3Links(s) {
				for _, m := range ns {
					still = still || n == m
				}
			}
			if !still {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	settle := func(op, target string) {
		begin := time.Now()
		problem := ""
		for {
			problem = check()
			if problem == "" || time.Since(begin) > 75*time.Second {
				break
			}
			time.Sleep(250 * time.Millisecond)
		}
		st := step{Op: op, Target: g.name(target), Settled: problem == "", Seconds: time.Since(begin).Seconds(), Problem: problem}
		if target == "" {
			st.Target = ""
		}
		log = append(log, st)
		if problem != "" {
			problems = append(problems, fmt.Sprintf("after %s %s: %s", op, st.Target, problem))
		}
	}
	open := func(id string) {
		inUse[id] = true
		writeInUse()
		if err := s.ensureAccountNetwork(t.Context(), id, owners.node(id)); err != nil {
			t.Fatalf("opening %s: %v", g.name(id), err)
		}
	}
	for _, id := range owned {
		if rng.Intn(2) == 0 {
			open(id)
		}
	}
	settle("start", "")
	for i := 0; i < steps; i++ {
		live := r3Links(s)
		var liveIDs []string
		for id := range live {
			liveIDs = append(liveIDs, id)
		}
		sort.Strings(liveIDs)
		target := owned[rng.Intn(len(owned))]
		switch k := rng.Intn(10); {
		case k < 4 && len(liveIDs) > 0: // one relay's connection ends
			id := liveIDs[rng.Intn(len(liveIDs))]
			g.touch(t, "drop-"+strconv.Itoa(live[id]))
			gone(live[id])
			settle("drop", id)
		case k < 5 && len(liveIDs) > 0: // every connection ends, as after sleep
			var ns []int
			for _, id := range liveIDs {
				g.touch(t, "drop-"+strconv.Itoa(live[id]))
				ns = append(ns, live[id])
				time.Sleep(time.Duration(rng.Intn(400)) * time.Millisecond)
			}
			gone(ns...)
			settle("drop-all", "")
		case k < 6: // the guest is unreachable for a while, then everything ends
			g.touch(t, "probe-fail")
			g.touch(t, "fail-start")
			var ns []int
			for _, id := range liveIDs {
				g.touch(t, "drop-"+strconv.Itoa(live[id]))
				ns = append(ns, live[id])
			}
			gone(ns...)
			time.Sleep(time.Duration(2+rng.Intn(6)) * time.Second)
			g.remove("probe-fail")
			g.remove("fail-start")
			settle("unreachable-then-back", "")
		case k < 7: // the controller attaches again
			s.requestAccountNetworkRestore()
			settle("attach", "")
		case k < 8 && !inUse[target]: // the owner opens its Desktop or browser
			open(target)
			settle("open", target)
		case k < 9 && inUse[target]: // everything in the namespace exits
			inUse[target] = false
			idleSince[target] = len(g.started())
			writeInUse()
			settle("idle", target)
		default: // an idle owner changes its exit node, as the product allows
			if inUse[target] {
				continue
			}
			next := nodes[rng.Intn(len(nodes))]
			switch {
			case owners.accounts[target] != "":
				owners.accounts[target] = next
			case target == owners.pending:
				owners.pendNode = next
			default:
				owners.profiles[target] = next
			}
			r3SaveOwners(t, s, owners)
			settle("change-node", target)
		}
	}
	started := g.started()
	var slowest float64
	for _, st := range log {
		slowest = max(slowest, st.Seconds)
	}
	r3Report(t, map[string]any{"seed": seed, "steps": log, "relays_started": len(started), "slowest_settle_seconds": slowest, "problems": problems})
	for _, p := range problems {
		t.Errorf("seed %d %s", seed, p)
	}
}
