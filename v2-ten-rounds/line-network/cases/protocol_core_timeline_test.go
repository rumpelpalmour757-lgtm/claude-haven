package managedproxy

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

// TestCoreCarriesEveryProtocolTimeline is a test-only observer for the same
// real-core path as TestCoreCarriesEveryProtocol. It keeps the production
// importer/runtime/API untouched and adds monotonic timeline events plus an
// independent loopback target-hit counter.
func TestCoreCarriesEveryProtocolTimeline(t *testing.T) {
	if os.Getenv("CAGE_PROXY_INTEGRATION") != "1" {
		t.Skip("requires a test binary beside the bundled Mihomo")
	}
	if os.Getenv("CAGE_TIMELINE") != "1" {
		t.Skip("timeline observer is opt-in")
	}
	start := time.Now()
	tl := func(format string, args ...any) {
		prefix := []any{time.Since(start).Milliseconds()}
		t.Logf("timeline_ms=%d "+format, append(prefix, args...)...)
	}
	core, err := CorePath()
	if err != nil {
		t.Fatal(err)
	}
	var targetHits atomic.Int64
	var lastTarget atomic.Int64
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := targetHits.Add(1)
		lastTarget.Store(time.Since(start).Milliseconds())
		t.Logf("timeline_ms=%d target_request #%d method=%s uri=%s", time.Since(start).Milliseconds(), n, r.Method, r.URL.RequestURI())
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(func() {
		tl("cleanup target_close hits=%d last_target_ms=%d", targetHits.Load(), lastTarget.Load())
		target.Close()
	})
	borrowed := httptest.NewUnstartedServer(http.NotFoundHandler())
	borrowed.EnableHTTP2 = true
	borrowed.Config.ErrorLog = log.New(io.Discard, "", 0)
	borrowed.StartTLS()
	t.Cleanup(func() {
		tl("cleanup borrowed_tls_close")
		borrowed.Close()
	})

	serverDir := t.TempDir()
	writeProtocolCertificate(t, serverDir)
	ports := map[string]int{}
	var reservations []func()
	listeners := []map[string]any{}
	for _, c := range protocolCases {
		port, release := reserveTestMixedPort(t)
		reservations = append(reservations, release)
		ports[c.name] = port
		listener := map[string]any{}
		if err := yaml.Unmarshal([]byte(strings.ReplaceAll(c.listener, "REALITY_DEST", borrowed.Listener.Addr().String())), &listener); err != nil {
			t.Fatal(c.name, err)
		}
		listener["name"], listener["listen"], listener["port"] = c.name, "127.0.0.1", ports[c.name]
		listeners = append(listeners, listener)
	}
	serverConfig, err := yaml.Marshal(map[string]any{"mode": "rule", "ipv6": false, "log-level": "debug", "listeners": listeners, "rules": []string{"MATCH,DIRECT"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, release := range reservations {
		release()
	}
	tl("server_config_ready listeners=%d", len(listeners))
	serverLog := startProtocolCore(t, core, serverDir, serverConfig)
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("protocol server log:\n%s", protocolLogTail(serverLog))
		}
	})
	tl("server_core_started")
	waitTimeline(t, "server listeners", start, func() bool {
		output, _ := os.ReadFile(serverLog)
		for _, c := range protocolCases {
			if !strings.Contains(string(output), "["+c.name+"] proxy listening at") {
				return false
			}
		}
		return true
	})
	tl("server_listeners_ready")

	profile := t.TempDir()
	s, err := Load(profile)
	if err != nil {
		t.Fatal(err)
	}
	nodes := map[string]string{}
	for i, c := range protocolCases {
		node := strings.ReplaceAll(c.node, "PORT", fmt.Sprint(ports[c.name]))
		if err := s.Import(c.name, "", []byte(node), c.name, 0, ""); err != nil {
			t.Fatal(c.name, err)
		}
		nodes[c.name] = s.Sources[i].Nodes[0].ID
	}
	s.Selected, s.Port = nodes[protocolCases[0].name], 0
	prepareCoreSocket(t, profile)
	raw, err := s.Runtime(profile)
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if err := yaml.Unmarshal(raw, &config); err != nil {
		t.Fatal(err)
	}
	for _, proxy := range config["proxies"].([]any) {
		proxy.(map[string]any)["server"] = "127.0.0.1"
	}
	if raw, err = yaml.Marshal(config); err != nil {
		t.Fatal(err)
	}
	clientLog := startProtocolCore(t, core, Dir(profile), raw)
	tl("client_core_started")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	waitTimeline(t, "generated configuration", start, func() bool {
		return API(ctx, profile, "GET", "/proxies/"+Group, nil, nil) == nil
	})
	tl("group_query_ready group=%s", Group)

	parallel := os.Getenv("CAGE_TIMELINE_PARALLEL") == "1"
	one := os.Getenv("CAGE_TIMELINE_ONE") == "1"
	rounds := 2
	if raw := os.Getenv("CAGE_TIMELINE_ROUNDS"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			rounds = parsed
		}
	}
	if one {
		rounds = 1
	}
	for round := 1; round <= rounds; round++ {
		label := "cold"
		if round > 1 {
			label = "ready"
		}
		for _, c := range protocolCases {
			name := c.name
			if one && name != protocolCases[0].name {
				continue
			}
			t.Run(name+"_"+label, func(t *testing.T) {
				if parallel {
					t.Parallel()
				}
				subCtx, subCancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer subCancel()
				before := targetHits.Load()
				var result struct {
					Delay int `json:"delay"`
				}
				targetURL := target.URL + "?case=" + url.QueryEscape(name) + "&round=" + label
				tl("delay_request case=%s round=%s node=%s target=%s", name, label, nodes[name], targetURL)
				err := API(subCtx, profile, "GET", "/proxies/"+nodes[name]+"/delay?timeout=5000&url="+url.QueryEscape(targetURL), nil, &result)
				after := targetHits.Load()
				status := "pass"
				if err != nil || result.Delay <= 0 {
					status = "fail"
				}
				tl("delay_result case=%s round=%s status=%s delay=%d err=%v target_before=%d target_after=%d", name, label, status, result.Delay, err, before, after)
				if status == "fail" {
					t.Errorf("the bundled core did not carry a request: %v\nclient:\n%s\nserver:\n%s", err, protocolLogTail(clientLog), protocolLogTail(serverLog))
				}
			})
		}
	}
	tl("suite_end hits=%d", targetHits.Load())
}

func waitTimeline(t *testing.T, what string, start time.Time, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	last := time.Since(start).Milliseconds()
	for !ready() {
		now := time.Since(start).Milliseconds()
		if now-last >= 250 {
			t.Logf("timeline_ms=%d waiting=%s", now, what)
			last = now
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for " + what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
