//go:build windows

package workbench

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
)

// Two real controller profiles in one disposable OS home. Only the observed
// sign-ins and content are synthetic. No external client or guest is started.
func TestWindowsABSwitchSoak(t *testing.T) {
	if os.Getenv("HAVEN_SWITCH_1000") != "1" {
		t.Skip("set HAVEN_SWITCH_1000=1 to exercise 1,000 controller handoffs")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	servers := []*Server{environmentFixture(t, home, "a"), environmentFixture(t, home, "b")}
	accounts := make([]claudeAccount, 2)
	records := make([]*mobileRecord, 2)
	files := make([]string, 2)
	markers := []string{"fixture-A", "fixture-B"}
	// Reuse both the visible filename and the session ID. The controller
	// profile must still decide which content each lookup can return.
	sharedID := uuid.NewString()
	for i, s := range servers {
		accounts[i] = enrollObserved(t, s, observedAccount(markers[i]+"@example.invalid"))
		if err := s.prepareEnvironment(); err != nil {
			t.Fatal(err)
		}
		root := s.environmentDir()
		files[i] = filepath.Join(root, "same-name.txt")
		if err := os.WriteFile(files[i], []byte(markers[i]), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.mobileCLI.create(s.profile, root, sharedID); err != nil {
			t.Fatal(err)
		}
		record, err := s.mobileCLI.record(s.profile, sharedID)
		if err != nil {
			t.Fatal(err)
		}
		record.Account = claudeSelection{ID: accounts[i].ID, GuestID: accounts[i].guestID(), Subject: accounts[i].subject()}
		record.Title, record.Launcher = markers[i], "claude"
		record.Turns = []mobileTurn{{Text: markers[i]}}
		record.Terminal, record.TerminalID, record.Connection = true, "same-terminal", uuid.NewString()
		if err := writePrivate(mobileRecordPath(s.profile, sharedID), record); err != nil {
			t.Fatal(err)
		}
		records[i] = record
	}
	if files[0] == files[1] || records[0].Connection == records[1].Connection || servers[0].session == servers[1].session {
		t.Fatal("controller fixture collision")
	}
	// In addition to isolated controllers, test the shared-controller
	// desktop broker: an inactive desktop's chooser must not follow focus.
	broker := standardFileServer(t)
	desktops := []string{fileDesktopA, fileDesktopB}
	to := [2]int{}
	for step := 1; step <= 1000; step++ {
		next := (step - 1) % 2
		old := 1 - next
		s, prev := servers[next], servers[old]
		reply := request(s, "GET", "/api/claude-accounts", "", "", true)
		var panel claudePanel
		if reply.Code != http.StatusOK || json.Unmarshal(reply.Body.Bytes(), &panel) != nil ||
			!panel.Isolated || len(panel.Accounts) != 1 || panel.Accounts[0].ID != accounts[next].ID {
			t.Fatalf("switch %d: wrong signed-in controller (%d)", step, reply.Code)
		}
		foreign := httptest.NewRequest("GET", s.origin+"/api/claude-accounts", nil)
		foreign.AddCookie(&http.Cookie{Name: s.cookieName(), Value: prev.session})
		denied := httptest.NewRecorder()
		s.handler().ServeHTTP(denied, foreign)
		if denied.Code != http.StatusUnauthorized {
			t.Fatalf("switch %d: prior session cookie returned %d", step, denied.Code)
		}
		record, err := s.mobileCLI.record(s.profile, sharedID)
		if err != nil || record.Title != markers[next] || len(record.Turns) != 1 ||
			record.Turns[0].Text != markers[next] || s.checkEnvironmentResume(record) != nil ||
			s.checkEnvironmentResume(records[old]) == nil {
			t.Fatalf("switch %d: invalid history binding", step)
		}
		tab := newTerminalSession(nil)
		tab.id, tab.sharedID, tab.connectionID = record.TerminalID, sharedID, records[old].Connection
		if s.checkTerminalReplay(tab) == nil {
			t.Fatalf("switch %d: stale terminal replay", step)
		}
		tab.connectionID = record.Connection
		if s.checkTerminalReplay(tab) != nil {
			t.Fatalf("switch %d: rejected own terminal replay", step)
		}
		if _, err := validateWorkspace(prev.environmentDir(), s.profile); err == nil {
			t.Fatalf("switch %d: sibling directory accepted", step)
		}
		clip := s.registerClipboardFiles([]string{files[next]}, "test")
		paths := s.clipboardFileSelection(clip).Paths
		if len(paths) != 1 || paths[0] != files[next] || len(prev.clipboardFileSelection(clip).Paths) != 0 {
			t.Fatalf("switch %d: clipboard file owner mismatch", step)
		}
		if data, err := os.ReadFile(paths[0]); err != nil || string(data) != markers[next] {
			t.Fatalf("switch %d: wrong file content", step)
		}
		s.releaseClipboardFiles(clip)
		if len(s.clipboardFileSelection(clip).Paths) != 0 ||
			request(s, "GET", "/api/clipboard", s.origin, "", true).Code != http.StatusForbidden {
			t.Fatalf("switch %d: stale selection or automatic clipboard sync", step)
		}
		id := uuid.NewString()
		if !broker.rememberDesktopFileOwner(id, desktops[old]) {
			t.Fatalf("switch %d: registration failed", step)
		}
		body := `{"target":"desktop","id":"` + id + `","desktop":"` + desktops[next] + `"}`
		if request(broker, "POST", "/api/input/files/finish", broker.origin, body, true).Code != http.StatusConflict {
			t.Fatalf("switch %d: foreign attachment accepted", step)
		}
		if owner, err := broker.desktopFileOwner(id, ""); err != nil || owner != desktops[old] {
			t.Fatalf("switch %d: attachment no longer routes to source", step)
		}
		to[next]++
	}
	if to != [2]int{500, 500} {
		t.Fatal("incomplete alternation")
	}
	t.Log(`HAVEN_CONTROLLER {"rounds":1000,"toA":500,"toB":500,"checksPerRound":["session-cookie","history","terminal-replay","workspace","clipboard-token","clipboard-sync","file-content","file-owner"],"syntheticSignIn":true}`)
}
