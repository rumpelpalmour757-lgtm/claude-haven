package main

import (
	"io"
	"strings"
	"testing"
	"time"
)

// Deliver one menu response per read. A switch must happen after the live
// check returns, not during it, even when the UI buffers its input.
type uiScriptReader struct {
	lines  []string
	before func(string)
}

func (r *uiScriptReader) Read(p []byte) (int, error) {
	if len(r.lines) == 0 {
		return 0, io.EOF
	}
	line := r.lines[0]
	if len(p) < len(line)+1 {
		return 0, io.ErrShortBuffer
	}
	r.before(line)
	r.lines = r.lines[1:]
	return copy(p, line+"\n"), nil
}

func TestUIReportKeepsOnlyCurrentAccountSample(t *testing.T) {
	// Account and network are synthetic. Run the menu and both report
	// renderers without checking real user folders, ACLs or network access.
	const sample = "SAMPLE-FROM-A"
	const private = "LOCAL-ONLY-A"
	a := session{home: "workA", id: "uidA", standard: true}
	b := session{home: "workB", id: "uidB", standard: true}
	for _, tc := range []struct {
		name            string
		next            session
		precheck, reset bool
		age             time.Duration
		wantSample      bool
	}{
		{name: "first_action_switch", next: b},
		{name: "same_directory_new_id", next: session{home: a.home, id: b.id, standard: true}},
		{name: "same_id_new_directory", next: session{home: b.home, id: a.id, standard: true}},
		{name: "switch_after_role_check", next: b, precheck: true},
		{name: "reset", next: a, reset: true},
		{name: "fresh_same_account", next: a, age: 9 * time.Minute, wantSample: true},
		{name: "expired_same_account", next: a, age: 10 * time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			current := a
			now := time.Unix(1700000000, 0)
			net := makeUIStubNetwork(1, "unchanged")
			lines := []string{"9"}
			if tc.precheck {
				lines = []string{"20", "9"}
			}
			if tc.reset {
				lines = append(lines, "7")
			}
			lines = append(lines, "6", ownerLabel("FixtureOwner"), "1", "0")
			reader := &uiScriptReader{lines: lines, before: func(line string) {
				if line == "6" {
					current = tc.next
					now = now.Add(tc.age)
				}
			}}
			samples, exports := 0, 0
			newUIApp(reader, io.Discard, uiHooks{
				getenv:         func(string) string { return "" },
				now:            func() time.Time { return now },
				account:        func() (string, string, bool, error) { return current.home, current.id, current.standard, nil },
				validateSess:   func(session) error { return nil },
				roleOf:         func(session) roleStatus { return roleWork },
				currentNetwork: func() observedNetwork { return net },
				checkWorkspace: func(s session, owner string, create bool) (verdict, error) {
					if s != tc.next || owner != "FixtureOwner" || create {
						t.Fatal("unexpected workspace or write request")
					}
					return verdict{standard: true, separate: true, blocked: true, control: true}, nil
				},
				manualLive: func(q *inspection, _ askUser) {
					if current != a {
						t.Fatal("wrong account at sample time")
					}
					samples++
					q.observe(net, now)
					q.live, q.liveAt = HealthResult{Local: private, Share: sample}, now
				},
				exportReport: func(q inspection, home string, v verdict, at time.Time, _ func(string)) error {
					exports++
					if home != tc.next.home {
						t.Fatal("report targeted the wrong directory")
					}
					for kind, body := range map[string]string{"html": uiRenderReportHTML(q, v, at), "text": uiRenderReportShare(q, v, at)} {
						if !strings.Contains(body, "本次权限复查") || strings.Contains(body, private) {
							t.Errorf("%s report empty or contains private data", kind)
						}
						if got := strings.Contains(body, sample); got != tc.wantSample {
							t.Errorf("%s includes A sample = %v, want %v", kind, got, tc.wantSample)
						}
					}
					return nil
				},
			}).run()
			if samples != 1 || exports != 1 {
				t.Fatalf("samples=%d exports=%d, want one each", samples, exports)
			}
		})
	}
}

// A check can wait for confirmation or a slow external tool. If the user
// changes during that interval, switching back before export must not revive it.
func TestUIAccountChangeDuringSample(t *testing.T) {
	a := session{home: "workA", id: "uidA", standard: true}
	net := makeUIStubNetwork(1, "stable")
	now := time.Unix(1700000000, 0)
	for _, action := range []string{"9", "10"} {
		for _, change := range []string{"stable", "other-id", "other-home", "privilege", "unknown", "failed"} {
			t.Run(action+"/"+change, func(t *testing.T) {
				current := a
				var failure error
				count := 0
				sample := func(q *inspection) {
					count++
					q.observe(net, now)
					if action == "9" {
						q.live, q.liveAt = HealthResult{Share: "SAMPLE"}, now
					} else {
						q.kit, q.kitAt = "SAMPLE", now
					}
					switch change {
					case "other-id":
						current.id = "uidB"
					case "other-home":
						current.home = "workB"
					case "privilege":
						current.standard = false
					case "unknown":
						current.id = ""
					case "failed":
						failure = io.ErrUnexpectedEOF
					}
				}
				app := newUIApp(strings.NewReader(action+"\n0\n"), io.Discard, uiHooks{
					getenv:         func(string) string { return "" },
					account:        func() (string, string, bool, error) { return current.home, current.id, current.standard, failure },
					validateSess:   func(session) error { return nil },
					roleOf:         func(session) roleStatus { return roleWork },
					checkWorkspace: func(session, string, bool) (verdict, error) { return verdict{true, true, true, true, false}, nil },
					manualLive:     func(q *inspection, _ askUser) { sample(q) },
					advancedKit:    func(q *inspection, _ string, _ askUser) { sample(q) },
				})
				app.syncAccount(a)
				app.owner = "FixtureOwner"
				app.run()
				got := strings.Contains(uiRenderReportShare(app.q, verdict{}, now), "SAMPLE")
				if count != 1 || got != (change == "stable") {
					t.Fatalf("sample calls=%d, report includes sample=%t", count, got)
				}
			})
		}
	}
}

func TestUIReportRechecksExportBoundary(t *testing.T) {
	for _, tc := range []struct {
		name       string
		wait, scan time.Duration
		missing    bool
		wantExport bool
		wantSample bool
	}{
		{name: "no_interface_at_either_check", missing: true},
		{name: "stale_preview", wait: 10 * time.Minute},
		{name: "clock_rollback", wait: -time.Second},
		{name: "sample_expires_during_recheck", scan: 2 * time.Second, wantExport: true},
		{name: "fresh_preview_and_sample", wantExport: true, wantSample: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Unix(1700000000, 0)
			net := makeUIStubNetwork(1, "stable")
			if tc.missing {
				net.interfaces = [32]byte{}
			}
			reader := &uiScriptReader{
				lines: []string{"9", "6", ownerLabel("FixtureOwner"), "1", "0"},
				before: func(line string) {
					switch line {
					case "6":
						now = now.Add(10*time.Minute - time.Second)
					case "1":
						now = now.Add(tc.wait)
					}
				},
			}
			checks, exports := 0, 0
			newUIApp(reader, io.Discard, uiHooks{
				getenv:         func(string) string { return "" },
				now:            func() time.Time { return now },
				account:        func() (string, string, bool, error) { return "workA", "uidA", true, nil },
				validateSess:   func(session) error { return nil },
				roleOf:         func(session) roleStatus { return roleWork },
				currentNetwork: func() observedNetwork { return net },
				checkWorkspace: func(session, string, bool) (verdict, error) {
					checks++
					if checks == 2 {
						now = now.Add(tc.scan)
					}
					return verdict{standard: true, separate: true, blocked: true, control: true}, nil
				},
				manualLive: func(q *inspection, _ askUser) {
					q.observe(net, now)
					q.live, q.liveAt = HealthResult{Share: "BOUNDARY-SAMPLE"}, now
				},
				exportReport: func(q inspection, _ string, v verdict, at time.Time, _ func(string)) error {
					exports++
					if !at.Equal(now) || checks != 2 {
						t.Error("export used the time before the final workspace check")
					}
					for _, body := range []string{uiRenderReportHTML(q, v, at), uiRenderReportShare(q, v, at)} {
						if strings.Contains(body, "BOUNDARY-SAMPLE") != tc.wantSample {
							t.Errorf("unexpected historical sample, want present=%v", tc.wantSample)
						}
					}
					return nil
				},
			}).run()
			if checks == 0 || (exports == 1) != tc.wantExport || exports > 1 {
				t.Fatalf("workspace checks=%d exports=%d, want export=%v", checks, exports, tc.wantExport)
			}
		})
	}
}
