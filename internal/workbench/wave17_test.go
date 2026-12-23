package workbench

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/diagnostics"
	"github.com/Lee-xeo/Claude-Cage/internal/exitpolicy"
)

func TestWave17BoundConflictsExtraFields(t *testing.T) {
	req := exitpolicy.Policy{Mode: "dynamic", Scope: "country", CountryCode: "US"}
	bound := exitpolicy.Policy{Mode: "dynamic", Scope: "country", CountryCode: "US", Region: "Tokyo", City: "Tokyo", IP: "8.8.8.8"}
	if !exitpolicy.BoundConflicts(req, bound) {
		t.Fatal("bound with out-of-scope region/city/ip not detected")
	}
	okReq := exitpolicy.Policy{Mode: "dynamic", Scope: "city", CountryCode: "US"}
	okBound := exitpolicy.Policy{Mode: "dynamic", Scope: "city", CountryCode: "US", Region: "california", City: "los angeles"}
	if exitpolicy.BoundConflicts(okReq, okBound) {
		t.Fatal("legit city bound flagged")
	}
}

func TestWave17RedactSnakeCaseSecretCode(t *testing.T) {
	if got := diagnostics.Redact("cb?code=my_oauth_secret_value"); strings.Contains(got, "my_oauth_secret_value") {
		t.Fatalf("snake_case oauth code leaked: %s", got)
	}
	if got := diagnostics.Redact("code=browser_control_timeout"); !strings.Contains(got, "code=browser_control_timeout") {
		t.Fatalf("known diagnostic code redacted: %s", got)
	}
}

func TestWave17AccountNetworkLanePerKey(t *testing.T) {
	m := &accountNetworks{}
	releaseA, err := m.acquireLane(context.Background(), "prof-a")
	if err != nil {
		t.Fatal(err)
	}
	// Different key must not block behind a held lane.
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	releaseB, err := m.acquireLane(ctx, "prof-b")
	if err != nil {
		t.Fatalf("unrelated key blocked: %v", err)
	}
	releaseB()
	// Same key waits and respects ctx.
	ctx2, cancel2 := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel2()
	if _, err := m.acquireLane(ctx2, "prof-a"); err == nil {
		t.Fatal("same key acquired while held")
	}
	releaseA()
	releaseA2, err := m.acquireLane(context.Background(), "prof-a")
	if err != nil {
		t.Fatal(err)
	}
	releaseA2()
	if len(m.lanes) != 0 {
		t.Fatalf("lanes leaked: %d", len(m.lanes))
	}
}
