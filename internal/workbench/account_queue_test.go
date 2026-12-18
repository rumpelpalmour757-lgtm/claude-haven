package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/remotehost"
	"github.com/Lee-xeo/Claude-Cage/internal/vm"
)

const (
	queueProbeURL = "/api/account-queue/probe"
	queueStopURL  = "/api/account-queue/stop"
)

func queueDecode(t *testing.T, w *httptest.ResponseRecorder, state string) queueResult {
	t.Helper()
	var reply queueResult
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &reply) != nil || reply.State != state {
		t.Fatalf("want %s, got %d %s", state, w.Code, w.Body)
	}
	return reply
}

func queueProbeTest(t *testing.T, s *Server, state string) string {
	t.Helper()
	reply := queueDecode(t, standardRequest(s, "POST", queueProbeURL, "{}"), state)
	if (state == "idle" || state == "review") != (reply.Ticket != "") {
		t.Fatalf("unexpected ticket for %s", state)
	}
	return reply.Ticket
}

func queueStopBody(ticket string, confirmed bool) string {
	return fmt.Sprintf(`{"ticket":%q,"confirmed":%t}`, ticket, confirmed)
}

func queueLiveFixture(t *testing.T, state string) (*Server, *atomic.Int32) {
	t.Helper()
	s := environmentFixture(t, t.TempDir(), "a")
	s.ready = true
	var calls atomic.Int32
	s.accountQueue.vmProbe = func(context.Context) (string, error) {
		if calls.Load() > 0 {
			return "", nil
		}
		return "guest/1", nil
	}
	s.accountQueue.guestProbe = func(context.Context) queueResult {
		return queueResult{State: state, boot: "a", desktop: "d"}
	}
	s.deviceReset.stopEnv = func() error {
		calls.Add(1)
		s.mu.Lock()
		s.ready = false
		s.mu.Unlock()
		return nil
	}
	t.Cleanup(func() { s.jobs.close() })
	return s, &calls
}

func TestAccountQueueVMRequiresMatchingEvidence(t *testing.T) {
	live := &vm.Instance{Name: "guest", Status: vm.Running}
	id := []string{"guest/32"}
	for _, tt := range []struct {
		name     string
		machines []*vm.Instance
		owners   []string
		want     string
		fail     bool
	}{
		{"not installed", nil, nil, "", false},
		{"off", []*vm.Instance{{Name: "guest", Status: vm.Stopped}}, nil, "", false},
		{"attached", []*vm.Instance{live}, id, id[0], false},
		{"missing record", []*vm.Instance{live}, nil, "", true},
		{"missing guest", nil, id, "", true},
		{"wrong owner", []*vm.Instance{live}, []string{"other/12"}, "", true},
		{"two owners", []*vm.Instance{live}, []string{id[0], "base-building/33"}, "", true},
		{"orphan", []*vm.Instance{{Status: vm.Stopped, Orphaned: true}}, nil, "", true},
		{"broken", []*vm.Instance{{Status: vm.Broken}}, nil, "", true},
		{"building", []*vm.Instance{{Name: "base-building", Status: vm.Running}}, id, "", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := queueVMOwner(tt.machines, tt.owners, "guest")
			if (err != nil) != tt.fail || got != tt.want {
				t.Fatalf("%q, %v", got, err)
			}
		})
	}
}

func TestAccountQueueProtectsMainAndUnavailableEnvironments(t *testing.T) {
	main := testServer(t)
	queueProbeTest(t, main, "stopped")
	main.accountQueue.vmProbe = func(context.Context) (string, error) { return "guest/1", nil }
	queueProbeTest(t, main, "busy")
	if w := standardRequest(main, "POST", queueStopURL, "{}"); w.Code != 403 {
		t.Fatal(w.Code, w.Body)
	}
	s, _ := queueLiveFixture(t, "idle")
	if w := request(s, "POST", queueProbeURL, s.origin, "{}", true); w.Code != 403 {
		t.Fatal(w.Code, w.Body)
	}
	if w := standardRequest(s, "POST", queueProbeURL, `{"confirmed":true}`); w.Code != 400 {
		t.Fatal(w.Code, w.Body)
	}
	s.ready = false
	queueProbeTest(t, s, "unknown")
	s.accountQueue.vmProbe = nil
	queueProbeTest(t, s, "stopped")
	if err := os.Remove(filepath.Join(s.profile, "account-environment.json")); err != nil {
		t.Fatal(err)
	}
	queueProbeTest(t, s, "unknown")
	s.account.lock()
	if w := standardRequest(s, "POST", queueProbeURL, "{}"); w.Code != 423 {
		t.Fatal(w.Code, w.Body)
	}
	for _, path := range []string{queueProbeURL, queueStopURL} {
		_, err := AgentRequest(context.Background(), "", AgentTarget{}, "POST", path, nil, "", "")
		var ae *AgentError
		if !errors.As(err, &ae) || ae.Code != "native_transport_required" {
			t.Fatal(err)
		}
	}
}

func TestAccountQueueGatewayDoesNotLendBrowserTrustedCookies(t *testing.T) {
	controller, calls := queueLiveFixture(t, "idle")
	ln := httptest.NewUnstartedServer(controller.handler())
	controller.origin = "http://" + ln.Listener.Addr().String()
	ln.Start()
	defer ln.Close()
	u, err := url.Parse(controller.origin)
	if err != nil {
		t.Fatal(err)
	}
	jar, _ := cookiejar.New(nil)
	jar.SetCookies(u, []*http.Cookie{
		{Name: controller.cookieName(), Value: controller.currentSession()},
		{Name: controller.cookieName() + "-desktop", Value: trustedViewProof(controller.token)},
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	session, err := remotehost.LocalSession(ctx, controller.origin, remotehost.PublicManifest{}, jar, (&net.Dialer{}).DialContext)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	gateway, _ := gatewayFixture(t)
	gateway.desktopEntry = true
	d := gateway.remote.desktop
	d.active = &desktopTarget{id: d.generation, mode: "local", ctx: ctx, cancel: cancel, session: session}
	call := func(path, body, initiator, id string, trusted bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", gateway.origin+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", gateway.origin)
		r.Header.Set(connectionHeader, id)
		r.Header.Set(jobInitiatorHeader, initiator)
		r.AddCookie(&http.Cookie{Name: gateway.cookieName(), Value: gateway.session})
		if trusted {
			r.AddCookie(&http.Cookie{Name: gateway.cookieName() + "-desktop", Value: trustedViewProof(gateway.token)})
		}
		w := httptest.NewRecorder()
		gateway.handler().ServeHTTP(w, r)
		return w
	}
	for _, path := range []string{queueProbeURL, queueStopURL} {
		if w := call(path, "{}", "", d.generation, false); w.Code != 403 {
			t.Fatal("browser", w.Code, w.Body)
		}
		if w := call(path, "{}", jobInitiatorAgent, d.generation, true); w.Code != 403 {
			t.Fatal("agent", w.Code, w.Body)
		}
		if w := call(path, "{}", "", "stale", true); w.Code != 409 {
			t.Fatal("stale", w.Code, w.Body)
		}
		d.active.mode = "remote"
		if w := call(path, "{}", "", d.generation, true); w.Code != 403 {
			t.Fatal("remote", w.Code, w.Body)
		}
		d.active.mode = "local"
	}
	ticket := queueDecode(t, call(queueProbeURL, "{}", "", d.generation, true), "idle").Ticket
	queueDecode(t, call(queueStopURL, queueStopBody(ticket, false), "", d.generation, true), "stopped")
	if calls.Load() != 1 {
		t.Fatal(calls.Load())
	}
}

func TestAccountQueueSingleUseConfirmationAndRecheck(t *testing.T) {
	s, calls := queueLiveFixture(t, "review")
	stop := func(ticket string, confirm bool, want string) {
		t.Helper()
		queueDecode(t, standardRequest(s, "POST", queueStopURL, queueStopBody(ticket, confirm)), want)
	}
	ticket := queueProbeTest(t, s, "review")
	stop(ticket, false, "review")
	stop(ticket, true, "unknown")
	ticket = queueProbeTest(t, s, "review")
	s.accountQueue.ticket.until = time.Now().Add(-time.Second)
	stop(ticket, true, "unknown")
	ticket = queueProbeTest(t, s, "review")
	s.rotateSession(nil)
	stop(ticket, true, "unknown")
	ticket = queueProbeTest(t, s, "review")
	s.account.lock()
	s.account.setKey(make([]byte, 32))
	stop(ticket, true, "unknown")
	ticket = queueProbeTest(t, s, "review")
	s.setJobForTest(Job{ID: "fresh", Kind: "start", Running: true})
	stop(ticket, true, "busy")
	if !s.jobs.snapshot().Running {
		t.Fatal("queue cancelled another job")
	}
	s.setJobForTest(Job{})
	stop(ticket, true, "unknown")
	ticket = queueProbeTest(t, s, "review")
	s.accountQueue.guestProbe = func(context.Context) queueResult { return queueResult{State: "review", boot: "new", desktop: "d"} }
	stop(ticket, true, "unknown")
	ticket = queueProbeTest(t, s, "review")
	s.accountQueue.guestProbe = func(context.Context) queueResult { return queueUnknown("disconnected") }
	stop(ticket, true, "unknown")
	if calls.Load() != 0 {
		t.Fatal("stopped despite refusal")
	}
	s.accountQueue.guestProbe = func(context.Context) queueResult { return queueResult{State: "review", boot: "new", desktop: "d"} }
	ticket = queueProbeTest(t, s, "review")
	stop(ticket, true, "stopped")
	stop(ticket, true, "unknown")
	if calls.Load() != 1 {
		t.Fatal(calls.Load())
	}
}

func TestAccountQueueHostActivityNeverConfirmsThrough(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(*Server)
	}{
		{"terminal", func(s *Server) { s.terminals.sessions = map[string]*terminalSession{"t": {}} }},
		{"mobile command", func(s *Server) {
			s.mobileCLI.active = map[string]*mobileRun{"m": {record: &mobileRecord{}, cancel: func() {}}}
		}},
		{"mobile screen", func(s *Server) { s.phones.desktop.session = &phoneSurfaceSession{ctx: context.Background()} }},
		{"desktop operation", func(s *Server) { s.desktopAppOps.ops = map[string]*desktopAppOp{"a": {running: true}} }},
		{"host CLI", func(s *Server) { s.hostCLIUses = map[*hostCLIUse]bool{{}: true} }},
		{"microphone", func(s *Server) { s.audioInputClients = 1 }},
		{"transfer", func(s *Server) { s.accountQueue.work.RLock() }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, calls := queueLiveFixture(t, "idle")
			ticket := queueProbeTest(t, s, "idle")
			tt.run(s)
			queueDecode(t, standardRequest(s, "POST", queueStopURL, queueStopBody(ticket, true)), "busy")
			queueProbeTest(t, s, "busy")
			if calls.Load() != 0 {
				t.Fatal(calls.Load())
			}
		})
	}
}

func TestAccountQueueStopWaitsAndVerifiesLima(t *testing.T) {
	s, _ := queueLiveFixture(t, "idle")
	entered, finish := make(chan struct{}), make(chan struct{})
	s.deviceReset.stopEnv = func() error { close(entered); <-finish; return nil }
	ticket := queueProbeTest(t, s, "idle")
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- standardRequest(s, "POST", queueStopURL, queueStopBody(ticket, false)) }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		close(finish)
		t.Fatal("stop did not start")
	}
	w := standardRequest(s, "POST", "/api/start", "{}")
	close(finish)
	if w.Code != 409 || !strings.Contains(w.Body.String(), "安全停机") {
		t.Fatal(w.Code, w.Body)
	}
	queueDecode(t, <-done, "unknown") // the mock backend still reports the same VM
}

func TestAccountQueueGuestEvidence(t *testing.T) {
	for _, tt := range []struct{ name, mutate, want string }{
		{"no work", "", "idle"},
		{"desktop", "desktop", "review"},
		{"open site", "page", "review"},
		{"login", "login", "busy"},
		{"approval", "approval", "busy"},
		{"terminal", "terminal", "busy"},
		{"download", "download", "busy"},
		{"upload", "upload", "busy"},
		{"ambiguous", "unknown", "unknown"},
		{"missing tasks", "missing", "unknown"},
		{"missing transfers", "transfers", "unknown"},
		{"missing browser state", "tabs", "unknown"},
		{"unknown download", "unexpected", "unknown"},
		{"desktop transition", "transition", "unknown"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var activity queueActivity
			var browser, desktop queueFiles
			for raw, target := range map[string]any{
				`{"bootId":"current","tasks":[],"terminals":[],"unknown":false,"desktops":{}}`:             &activity,
				`{"uploads":[],"downloads":[{"state":"saved"}],"tabs":[{"id":"tab","url":"about:blank"}]}`: &browser,
				`{"uploads":[],"downloads":[],"available":false}`:                                          &desktop,
			} {
				if err := json.Unmarshal([]byte(raw), target); err != nil {
					t.Fatal(err)
				}
			}
			switch tt.mutate {
			case "desktop":
				activity.Desktops["desktop-session.service"] = "id"
				desktop.Available = nil
			case "page":
				browser.Tabs[0].URL = "https://example.com"
			case "login":
				browser.Tabs[0].Login = true
			case "approval":
				activity.Tasks = []json.RawMessage{json.RawMessage(`{"state":"approval"}`)}
			case "terminal":
				activity.Terminals = []json.RawMessage{json.RawMessage(`{}`)}
			case "download":
				desktop.Downloads = []browserDownloadInfo{{State: "saving"}}
			case "upload":
				browser.Uploads = []json.RawMessage{json.RawMessage(`{}`)}
			case "unknown":
				*activity.Unknown = true
			case "missing":
				activity.Tasks = nil
			case "transfers":
				browser.Downloads = nil
			case "tabs":
				browser.Tabs = nil
			case "unexpected":
				browser.Downloads[0].State = "unrecognized"
			case "transition":
				activity.Desktops["desktop-session.service"] = "id"
			}
			if got := queueActivityView(activity, browser, desktop, "default"); got.State != tt.want {
				t.Fatal(got)
			}
		})
	}
}

func TestAccountQueueCLIOnlyWithRemovedDesktop(t *testing.T) {
	s := environmentFixture(t, t.TempDir(), "b")
	list := claudeAccountList{Accounts: []claudeAccount{{ID: strings.Repeat("b", 24), Source: "managed", Email: "cli@example.test"}}, DefaultDesktopRemoved: true}
	if err := s.saveClaudeAccounts(list); err != nil {
		t.Fatal(err)
	}
	var activity queueActivity
	var browser queueFiles
	if err := json.Unmarshal([]byte(`{"bootId":"guest","tasks":[],"terminals":[],"unknown":false,"desktops":{}}`), &activity); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(`{"uploads":[],"downloads":[],"tabs":[]}`), &browser); err != nil {
		t.Fatal(err)
	}
	if result := s.queueDesktopActivity(t.Context(), activity, browser); result.State != "idle" {
		t.Fatal(result)
	}
	activity.Desktops["desktop-session.service"] = "orphan"
	if result := s.queueDesktopActivity(t.Context(), activity, browser); result.State != "unknown" {
		t.Fatal(result)
	}
}
