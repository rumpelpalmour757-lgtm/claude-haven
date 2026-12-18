package workbench

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func v2EnvInt(name string, fallback int) int {
	raw := os.Getenv(name)
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}

func v2SubmitNativeConn(t *testing.T, s *Server, conn, marker string) string {
	t.Helper()
	payload := `{"connection_id":"` + conn + `","request":{"action":"clipboardWrite","text":"` + marker + `"}}`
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

func v2ClaimNativeConn(t *testing.T, s *Server, proof, conn string) *agentNativeItem {
	t.Helper()
	w := trustedDesktopRequest(t, s, http.MethodGet, "/api/agent/native?consumer=window&connection="+conn, "", map[string]string{"X-Cage-Agent-Window": proof})
	if w.Code != http.StatusOK {
		t.Fatalf("claim %s: %d %s", conn, w.Code, w.Body.String())
	}
	if strings.TrimSpace(w.Body.String()) == "{}" {
		return nil
	}
	var got agentNativeItem
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode claim %s: %v %s", conn, err, w.Body.String())
	}
	return &got
}

func v2QueueCounts(s *Server) (total, pending int) {
	s.agentNativeQueue.mu.Lock()
	defer s.agentNativeQueue.mu.Unlock()
	for _, item := range s.agentNativeQueue.items {
		total++
		if item.Status == "pending" || item.Status == "running" {
			pending++
		}
	}
	return
}

// Real local account state transitions. Each round uses the shipped lock and
// unlock paths and the persisted account file; no wall-clock sleeps are used.
func TestV2AcctStateSwitchStress(t *testing.T) {
	rounds := v2EnvInt("V2_STATE_ROUNDS", 5000)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	s := environmentFixture(t, home, "stress")
	attachPersistedAccount(t, s, "V2_STATE_SWITCH", "v2-stress-pass-12345")

	for i := 0; i < rounds; i++ {
		s.account.lock()
		if s.account.view().Unlocked {
			t.Fatalf("round %d remained unlocked after lock", i)
		}
		if err := s.account.unlock("v2-stress-pass-12345"); err != nil {
			t.Fatalf("round %d unlock: %v", i, err)
		}
		if !s.account.view().Unlocked {
			t.Fatalf("round %d did not unlock", i)
		}
	}
	t.Logf("V2_STATE_ROUNDS=%d transitions=%d", rounds, rounds*2)
}

// Each heavy round crosses the HTTP boundary, the persisted account and the
// native queue: claim on A, stale epoch on A, fresh B claim/complete, and a
// late A receipt that must not revive old work.
func TestV2AcctHeavyIntegrationStress(t *testing.T) {
	rounds := v2EnvInt("V2_HEAVY_ROUNDS", 1000)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	a := environmentFixture(t, home, "heavy-a")
	b := environmentFixture(t, home, "heavy-b")
	attachPersistedAccount(t, a, "V2_HEAVY_A", "v2-heavy-a-pass-12345")
	attachPersistedAccount(t, b, "V2_HEAVY_B", "v2-heavy-b-pass-12345")
	proofA := v2RegisterWindow(t, a)
	proofB := v2RegisterWindow(t, b)

	for i := 0; i < rounds; i++ {
		aID := v2SubmitNative(t, a, fmt.Sprintf("A_HEAVY_%d", i))
		bID := v2SubmitNative(t, b, fmt.Sprintf("B_HEAVY_%d", i))
		gotA := v2ClaimNative(t, a, proofA)
		if gotA == nil || gotA.ID != aID {
			t.Fatalf("round %d A claim: %+v want %s", i, gotA, aID)
		}
		if w := request(a, "POST", "/api/account/lock", a.origin, `{}`, true); w.Code != http.StatusOK {
			t.Fatalf("round %d lock A: %d %s", i, w.Code, w.Body.String())
		}
		lockedClaim := trustedDesktopRequest(t, a, http.MethodGet, "/api/agent/native?consumer=window&connection=local", "", map[string]string{"X-Cage-Agent-Window": proofA})
		if lockedClaim.Code != http.StatusLocked {
			t.Fatalf("round %d locked A claim not blocked: %d %s", i, lockedClaim.Code, lockedClaim.Body.String())
		}
		gotB := v2ClaimNative(t, b, proofB)
		if gotB == nil || gotB.ID != bID {
			t.Fatalf("round %d B claim: %+v want %s", i, gotB, bID)
		}
		if w := trustedDesktopRequest(t, b, http.MethodPost, "/api/agent/native/"+bID+"/complete", `{"result":{"marker":"B_HEAVY_DONE"}}`, map[string]string{"X-Cage-Agent-Window": proofB}); w.Code != http.StatusOK {
			t.Fatalf("round %d B complete: %d %s", i, w.Code, w.Body.String())
		}
		if w := request(a, "POST", "/api/account/unlock", a.origin, `{"password":"v2-heavy-a-pass-12345"}`, true); w.Code != http.StatusOK {
			t.Fatalf("round %d unlock A: %d %s", i, w.Code, w.Body.String())
		}
		if w := trustedDesktopRequest(t, a, http.MethodPost, "/api/agent/native/"+aID+"/complete", `{"result":{"marker":"A_HEAVY_LATE"}}`, map[string]string{"X-Cage-Agent-Window": proofA}); w.Code != http.StatusOK {
			t.Fatalf("round %d late A ack: %d %s", i, w.Code, w.Body.String())
		}
		proofANew := v2RegisterWindow(t, a)
		if w := trustedDesktopRequest(t, a, http.MethodGet, "/api/agent/native/"+aID, "", nil); w.Code != http.StatusGone || strings.Contains(w.Body.String(), "A_HEAVY_LATE") {
			t.Fatalf("round %d old A item revived: %d %s", i, w.Code, w.Body.String())
		}
		if got := v2ClaimNative(t, a, proofANew); got != nil {
			t.Fatalf("round %d stale A claim after unlock: %+v", i, got)
		}
		proofA = proofANew
	}
	t.Logf("V2_HEAVY_ROUNDS=%d", rounds)
}

// Concurrent queue admissions at 1/2/4/8 workers. The shipped queue has no
// configurable hard cap in this revision, so the before/after queue depth is
// recorded and every admitted item must remain account-local.
func TestV2AcctConcurrentQueueSafety(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	s := environmentFixture(t, home, "concurrent")
	attachPersistedAccount(t, s, "V2_CONCURRENT", "v2-concurrent-pass-12345")
	for _, workers := range []int{1, 2, 4, 8} {
		t.Run(fmt.Sprintf("workers_%d", workers), func(t *testing.T) {
			beforeTotal, beforePending := v2QueueCounts(s)
			var wg sync.WaitGroup
			errs := make(chan error, workers)
			for w := 0; w < workers; w++ {
				wg.Add(1)
				go func(w int) {
					defer wg.Done()
					conn := fmt.Sprintf("conn-%d", w)
					proof := v2RegisterWindow(t, s)
					for i := 0; i < 4; i++ {
						id := v2SubmitNativeConn(t, s, conn, fmt.Sprintf("C_W%d_%d", w, i))
						got := v2ClaimNativeConn(t, s, proof, conn)
						if got == nil || got.ID != id {
							errs <- fmt.Errorf("worker %d item %d claim mismatch", w, i)
							return
						}
						done := trustedDesktopRequest(t, s, http.MethodPost, "/api/agent/native/"+id+"/complete", `{"result":{"marker":"C_DONE"}}`, map[string]string{"X-Cage-Agent-Window": proof})
						if done.Code != http.StatusOK {
							errs <- fmt.Errorf("worker %d item %d complete %d", w, i, done.Code)
							return
						}
					}
				}(w)
			}
			wg.Wait()
			close(errs)
			for err := range errs {
				t.Error(err)
			}
			afterTotal, afterPending := v2QueueCounts(s)
			t.Logf("workers=%d total_before=%d total_after=%d pending_before=%d pending_after=%d", workers, beforeTotal, afterTotal, beforePending, afterPending)
		})
	}
}
