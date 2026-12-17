package workbench

import (
	"strings"
	"testing"

	"github.com/Lee-xeo/Claude-Cage/internal/diagnostics"
	"github.com/Lee-xeo/Claude-Cage/internal/exitpolicy"
)

func TestWave16DiagnosticCodePreservedOAuthCodeRedacted(t *testing.T) {
	if got := diagnostics.Redact("operation=/audit result=deferred code=browser_control_timeout tab_open=true"); !strings.Contains(got, "code=browser_control_timeout") {
		t.Fatalf("fixed diagnostic code redacted: %s", got)
	}
	if got := diagnostics.Redact("https://x.test/cb?code=AbC123secret"); strings.Contains(got, "AbC123secret") {
		t.Fatalf("oauth code leaked: %s", got)
	}
}

func TestWave16ExitPolicyCaseAndBoundConflict(t *testing.T) {
	a := exitpolicy.Policy{Mode: "dynamic", Scope: "city", CountryCode: "us", Region: "California", City: "Los Angeles"}
	b := exitpolicy.Policy{Mode: "dynamic", Scope: "city", CountryCode: "US", Region: "california", City: "los angeles"}
	if !a.Equal(b) {
		t.Fatalf("case variants not equivalent: %+v vs %+v", a.Normalized(), b.Normalized())
	}
	if a.Normalized().Region != "California" {
		t.Fatalf("display case lost: %+v", a.Normalized())
	}
	req := exitpolicy.Policy{Mode: "dynamic", Scope: "city", CountryCode: "US"}
	bound := exitpolicy.Policy{Mode: "dynamic", Scope: "city", CountryCode: "JP", Region: "Tokyo", City: "Tokyo"}
	if !exitpolicy.BoundConflicts(req, bound) {
		t.Fatal("bound overriding explicit country not detected")
	}
}
