package workbench

import (
	"context"
	"testing"
	"time"
)

func TestWave24StopCancelsLinkInstalledWhileWaitingLane(t *testing.T) {
	s := &Server{}
	id := "0123456789abcdef01234567"
	key := routeKey("profile", id)
	release, err := s.accountNetworks.acquireLane(context.Background(), key)
	if err != nil { t.Fatal(err) }
	done := make(chan struct{})
	go func() { s.stopAccountNetworkLinkKind(id, "profile"); close(done) }()
	time.Sleep(50 * time.Millisecond) // stop snapshots nil, blocks on lane
	cancelled := false
	linkDone := make(chan struct{})
	s.accountNetworks.mu.Lock()
	if s.accountNetworks.links == nil { s.accountNetworks.links = map[string]*accountNetworkLink{} }
	s.accountNetworks.links[key] = &accountNetworkLink{owner: "profile", done: linkDone, cancel: func() { cancelled = true; close(linkDone) }}
	s.accountNetworks.mu.Unlock()
	release()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("stop hung")
	}
	if !cancelled { t.Fatal("link installed while stop waited for lane was not cancelled") }
}
