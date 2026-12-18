package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// V2 line-specific tests. They use the shipped workbench server, account
// store, environment pins and native queue. No fake implementation replaces
// product logic; only official-client identity probes and wall-clock-free
// ordering are controlled.

func v2RegisterWindow(t *testing.T, s *Server) string {
	t.Helper()
	w := request(s, "POST", "/api/agent/native/window", s.origin, `{"ticket":"`+s.issueTicket()+`"}`, true)
	if w.Code != http.StatusOK {
		t.Fatalf("window register: %d %s", w.Code, w.Body.String())
	}
	var out struct {
		Proof string `json:"window_proof"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.Proof == "" {
		t.Fatalf("window proof: %v %s", err, w.Body.String())
	}
	return out.Proof
}

func v2SubmitNative(t *testing.T, s *Server, marker string) string {
	t.Helper()
	payload := `{"connection_id":"local","request":{"action":"clipboardWrite","text":"` + marker + `"}}`
	w := trustedDesktopRequest(t, s, http.MethodPost, "/api/agent/native", payload, nil)
	if w.Code != http.StatusAccepted {
		t.Fatalf("submit %s: %d %s", marker, w.Code, w.Body.String())
	}
	var item agentNativeItem
	if err := json.Unmarshal(w.Body.Bytes(), &item); err != nil || item.ID == "" {
		t.Fatalf("decode %s: %v %s", marker, err, w.Body.String())
	}
	return item.ID
}

func v2ClaimNative(t *testing.T, s *Server, proof string) *agentNativeItem {
	t.Helper()
	w := trustedDesktopRequest(t, s, http.MethodGet, "/api/agent/native?consumer=window&connection=local", "", map[string]string{"X-Cage-Agent-Window": proof})
	if w.Code != http.StatusOK {
		t.Fatalf("claim: %d %s", w.Code, w.Body.String())
	}
	if strings.TrimSpace(w.Body.String()) == "{}" {
		return nil
	}
	var got agentNativeItem
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode claim: %v %s", err, w.Body.String())
	}
	return &got
}

func TestV2AcctMissingUnknownForeignCardGuardAndRestore(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	b := environmentFixture(t, home, "b")
	loginB := observedAccount("b-v2-line@example.invalid")
	enrollObserved(t, b, loginB)
	attachPersistedAccount(t, b, "B_V2_LINE", "b-v2-line-pass-12345")

	ownerPath := filepath.Join(b.profile, "account-owner.json")
	cardPath := filepath.Join(b.profile, "claude-accounts.json")
	envPath := filepath.Join(b.profile, "account-environment.json")
	originalCard, err := os.ReadFile(cardPath)
	if err != nil {
		t.Fatal(err)
	}
	originalOwner, err := os.ReadFile(ownerPath)
	if err != nil {
		t.Fatal(err)
	}
	originalEnv, err := os.ReadFile(envPath)
	if err != nil {
		t.Fatal(err)
	}
	a := environmentFixture(t, home, "a")
	enrollObserved(t, a, observedAccount("a-v2-line@example.invalid"))
	foreignCard, err := os.ReadFile(filepath.Join(a.profile, "claude-accounts.json"))
	if err != nil {
		t.Fatal(err)
	}
	foreignOwner, err := os.ReadFile(filepath.Join(a.profile, "account-owner.json"))
	if err != nil {
		t.Fatal(err)
	}
	foreignEnv, err := os.ReadFile(filepath.Join(a.profile, "account-environment.json"))
	if err != nil {
		t.Fatal(err)
	}

	restore := func() {
		if err := os.WriteFile(cardPath, originalCard, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(ownerPath, originalOwner, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(envPath, originalEnv, 0600); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("card_missing", func(t *testing.T) {
		restore()
		if err := os.Remove(ownerPath); err != nil {
			t.Fatal(err)
		}
		if _, err := b.loadClaudeAccounts(); !errors.Is(err, errEnvironmentDamaged) {
			t.Fatalf("missing owner pin accepted: %v", err)
		}
	})

	t.Run("identity_unknown", func(t *testing.T) {
		restore()
		list, err := b.loadClaudeAccounts()
		if err != nil || len(list.Accounts) != 1 {
			t.Fatalf("baseline B card unavailable: %+v %v", list, err)
		}
		loginID := list.Accounts[0].ID
		unknown := observedAccount("unknown-v2-line@example.invalid")
		b.claudeAccounts.probe = func(context.Context, string) (claudeGuestSnapshot, error) { return unknown, nil }
		if _, err := b.selectClaudeAccount(loginID, true, ""); err == nil {
			t.Fatal("unknown identity was accepted for an existing card")
		}
		if err := b.confirmClaudeLogin(t.Context(), loginID); !errors.Is(err, errEnvironmentIdentity) {
			t.Fatalf("unknown identity accepted at confirm: %v", err)
		}
		var started []string
		b.desktopAction = func(_ context.Context, id string, _ claudeAccount, action string) error {
			started = append(started, id+":"+action)
			return nil
		}
		observed := map[string]desktopObservation{loginID: {Running: true, Identity: &unknown}}
		if err := b.reconcileDesktops(t.Context(), observed); !errors.Is(err, errEnvironmentIdentity) {
			t.Fatalf("unknown desktop adopted: %v", err)
		}
		for _, action := range started {
			if strings.Contains(action, ":start") || strings.Contains(action, ":open") {
				t.Fatalf("unexpected launch for unknown identity: %s", action)
			}
		}
	})

	t.Run("identity_becomes_A", func(t *testing.T) {
		restore()
		if err := os.WriteFile(cardPath, foreignCard, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(ownerPath, foreignOwner, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(envPath, foreignEnv, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := b.loadClaudeAccounts(); err == nil {
			t.Fatal("A's card accepted in B's environment")
		}
	})

	restore()
	list, err := b.loadClaudeAccounts()
	if err != nil || len(list.Accounts) != 1 || list.Accounts[0].subject() != loginB.subject() {
		t.Fatalf("B did not restore after legal rejoin: %+v %v", list, err)
	}
	if err := b.account.unlock("b-v2-line-pass-12345"); err != nil {
		t.Fatalf("B unlock after restore: %v", err)
	}
	if !b.account.view().Unlocked {
		t.Fatal("B workspace did not recover")
	}
}

func TestV2AcctMarkerOrderIsolationAcrossAB(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	categories := []string{"task", "file", "download", "link", "auth", "cache", "timer", "notice", "progress"}
	for _, order := range []string{"A_first", "B_first"} {
		t.Run(order, func(t *testing.T) {
			a := environmentFixture(t, home+"/"+order, "a")
			b := environmentFixture(t, home+"/"+order, "b")
			enrollObserved(t, a, observedAccount("a-"+order+"@example.invalid"))
			enrollObserved(t, b, observedAccount("b-"+order+"@example.invalid"))
			attachPersistedAccount(t, a, "A_"+order, "a-v2-line-pass-12345")
			attachPersistedAccount(t, b, "B_"+order, "b-v2-line-pass-12345")

			proofAOld := v2RegisterWindow(t, a)
			proofB := v2RegisterWindow(t, b)
			idsA := map[string]string{}
			idsB := map[string]string{}
			submit := func(s *Server, ids map[string]string, prefix string) {
				for _, category := range categories {
					marker := prefix + "_" + category + "_MARKER_20261218"
					ids[category] = v2SubmitNative(t, s, marker)
				}
			}
			if order == "A_first" {
				submit(a, idsA, "A_ONLY")
				submit(b, idsB, "B_ONLY")
			} else {
				submit(b, idsB, "B_ONLY")
				submit(a, idsA, "A_ONLY")
			}

			// Old A window claims A-side work before A's epoch ends. B claims
			// its own work, then completes it after A's late state change.
			for _, category := range categories {
				got := v2ClaimNative(t, a, proofAOld)
				if got == nil || got.ID != idsA[category] {
					t.Fatalf("A old claim %s: %+v", category, got)
				}
			}

			w := request(a, "POST", "/api/account/lock", a.origin, `{}`, true)
			if w.Code != http.StatusOK {
				t.Fatalf("lock A: %d %s", w.Code, w.Body.String())
			}
			if w := request(a, "POST", "/api/account/unlock", a.origin, `{"password":"a-v2-line-pass-12345"}`, true); w.Code != http.StatusOK {
				t.Fatalf("re-unlock A: %d %s", w.Code, w.Body.String())
			}

			proofANew := v2RegisterWindow(t, a)
			if got := v2ClaimNative(t, a, proofANew); got != nil {
				t.Fatalf("new A window received stale work: %+v", got)
			}
			for _, category := range categories {
				got := v2ClaimNative(t, b, proofB)
				if got == nil || got.ID != idsB[category] {
					t.Fatalf("B claim %s disrupted: %+v", category, got)
				}
				body := `{"result":{"marker":"B_DONE_` + category + `_20261218"}}`
				comp := trustedDesktopRequest(t, b, http.MethodPost, "/api/agent/native/"+got.ID+"/complete", body, map[string]string{"X-Cage-Agent-Window": proofB})
				if comp.Code != http.StatusOK {
					t.Fatalf("B complete %s: %d %s", category, comp.Code, comp.Body.String())
				}
				read := trustedDesktopRequest(t, b, http.MethodGet, "/api/agent/native/"+got.ID, "", nil)
				text := read.Body.String()
				if read.Code != http.StatusOK || !strings.Contains(text, "B_DONE_"+category) {
					t.Fatalf("B result %s missing: %d %s", category, read.Code, text)
				}
				if strings.Contains(text, "A_ONLY") {
					t.Fatalf("A marker leaked into B result %s: %s", category, text)
				}
			}

			// A late success receipt from the old window must be acknowledged
			// but must not revive the old item or expose its marker.
			for _, category := range categories {
				late := trustedDesktopRequest(t, a, http.MethodPost, "/api/agent/native/"+idsA[category]+"/complete", `{"result":{"marker":"A_LATE_20261218"}}`, map[string]string{"X-Cage-Agent-Window": proofAOld})
				if late.Code != http.StatusOK {
					t.Fatalf("late A receipt %s: %d %s", category, late.Code, late.Body.String())
				}
				read := trustedDesktopRequest(t, a, http.MethodGet, "/api/agent/native/"+idsA[category], "", nil)
				if read.Code != http.StatusGone || strings.Contains(read.Body.String(), "A_LATE_20261218") {
					t.Fatalf("late A receipt revived %s: %d %s", category, read.Code, read.Body.String())
				}
			}
		})
	}
}
