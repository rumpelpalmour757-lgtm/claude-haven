package workbench

import (
	"testing"

	"github.com/Lee-xeo/Claude-Cage/internal/exitpolicy"
)

func TestWave19StoppingLinkNotReusable(t *testing.T) {
	done := make(chan struct{})
	m := &accountNetworks{links: map[string]*accountNetworkLink{
		"k": {node: "n1", owner: "profile", done: done, stopping: true},
	}}
	if link, reusable := m.reusableLink("k", "n1", "profile"); reusable || link == nil {
		t.Fatalf("stopping link reported reusable: link=%v reusable=%v", link, reusable)
	}
	m.links["k"].stopping = false
	if _, reusable := m.reusableLink("k", "n1", "profile"); !reusable {
		t.Fatal("healthy same-node link not reusable")
	}
	close(done)
	if _, reusable := m.reusableLink("k", "n1", "profile"); reusable {
		t.Fatal("dead link reported reusable")
	}
}

func TestWave19RunningUnboundProfilePolicyConflict(t *testing.T) {
	jp := exitpolicy.Policy{Mode: "dynamic", Scope: "country", CountryCode: "JP"}
	us := exitpolicy.Policy{Mode: "dynamic", Scope: "country", CountryCode: "US"}
	profiles := []BrowserProfile{
		{ID: "aaaaaaaaaaaaaaaaaaaaaaaa", Name: "running-jp", ExitPolicy: &jp},
		{ID: "bbbbbbbbbbbbbbbbbbbbbbbb", Name: "closed-jp", ExitPolicy: &jp},
		{ID: "cccccccccccccccccccccccc", Name: "bound-jp", ProxyNodeID: "dddddddddddddddddddddddd", ExitPolicy: &jp},
		{ID: "eeeeeeeeeeeeeeeeeeeeeeee", Name: "running-free"},
	}
	running := map[string]guestProfileRuntime{
		"aaaaaaaaaaaaaaaaaaaaaaaa": {Running: true},
		"cccccccccccccccccccccccc": {Running: true},
		"eeeeeeeeeeeeeeeeeeeeeeee": {Running: true},
	}
	got := runningUnboundPolicyConflicts(profiles, running, us)
	if len(got) != 1 || got[0] != "running-jp" {
		t.Fatalf("conflicts = %v, want [running-jp]", got)
	}
	if got := runningUnboundPolicyConflicts(profiles, running, jp); len(got) != 0 {
		t.Fatalf("matching policy conflicts = %v", got)
	}
}
