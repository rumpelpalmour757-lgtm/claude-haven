package workbench

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func pickerTestServer(t *testing.T) *Server {
	t.Helper()
	s := testServer(t)
	s.instanceID = randomToken()
	s.token = randomToken()
	err := s.saveClaudeAccounts(claudeAccountList{
		DefaultDesktopRemoved: true,
		Accounts: []claudeAccount{
			{ID: strings.Repeat("a", 24), Number: 2, Label: "same label", Email: "picker@example.invalid", DesktopInstanceID: randomToken()[:24]},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	s.desktopAction = func(_ context.Context, id string, a claudeAccount, action string) error {
		if action != "start" || id != a.DesktopInstanceID {
			return errors.New("wrong desktop")
		}
		return nil
	}
	return s
}

func pickerGet(t *testing.T, s *Server) pickerView {
	t.Helper()
	w := request(s, "GET", "/api/desktop-picker", s.origin, "", true)
	var v pickerView
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" ||
		json.Unmarshal(w.Body.Bytes(), &v) != nil || len(v.Revision) != 64 || strings.Contains(w.Body.String(), "account_id") {
		t.Fatalf("picker: %d %s", w.Code, w.Body.String())
	}
	return v
}

func TestDesktopPickerTwoProfilesAndRestart(t *testing.T) {
	a, b := pickerTestServer(t), pickerTestServer(t)
	first, second := pickerGet(t, a), pickerGet(t, b)
	if len(first.Rows) != 1 || len(second.Rows) != 1 || first.Rows[0].ID == second.Rows[0].ID || first.Last != "" || first.Revision == second.Revision {
		t.Fatal(first, second)
	}
	registry := filepath.Join(a.profile, "claude-accounts.json")
	before, err := os.ReadFile(registry)
	if err != nil {
		t.Fatal(err)
	}
	x, y := first.Rows[0].ID, second.Rows[0].ID
	if err = a.startPickedDesktop(x, second.Revision); !errors.Is(err, errPickerChanged) {
		t.Fatal("cross-profile revision", err)
	}
	if err = a.startPickedDesktop(y, first.Revision); !errors.Is(err, errPickerChanged) {
		t.Fatal("foreign desktop", err)
	}
	if err = a.startPickedDesktop(x, first.Revision); err != nil {
		t.Fatal(err)
	}
	if pickerGet(t, b).Last != "" {
		t.Fatal("selection leaked")
	}
	if err = a.startPickedDesktop(x, first.Revision); !errors.Is(err, errPickerChanged) {
		t.Fatal("stale selection", err)
	}
	if err = b.startPickedDesktop(y, second.Revision); err != nil {
		t.Fatal(err)
	}
	a.token, b.token = randomToken(), randomToken()
	if pickerGet(t, a).Last != x || pickerGet(t, b).Last != y {
		t.Fatal("reopened wrong desktop")
	}
	after, err := os.ReadFile(registry)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("picker rewrote account data")
	}
	data, err := os.ReadFile(filepath.Join(a.pickerDir(), "row-catalog.dat"))
	if err != nil || bytes.Contains(data, []byte("same label")) || bytes.Contains(data, []byte(a.token)) {
		t.Fatal("unexpected mirror content", err)
	}
	if err = os.WriteFile(filepath.Join(b.pickerDir(), "row-catalog.dat"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if w := request(b, "GET", "/api/desktop-picker", b.origin, "", true); w.Code != http.StatusConflict {
		t.Fatal("accepted foreign selection file", w.Code)
	}
	if w := request(b, "GET", "/api/desktop-instances", b.origin, "", true); w.Code != 200 {
		t.Fatal("corrupt mirror broke original list", w.Code)
	}
}

func TestDesktopPickerBoundaryAndJob(t *testing.T) {
	s := pickerTestServer(t)
	v := pickerGet(t, s)
	id := v.Rows[0].ID
	prefix := "/api/desktop-picker/"
	body := `{"revision":"` + v.Revision + `"}`
	for _, tc := range []struct {
		method, path, origin, body string
		auth                       bool
		want                       int
	}{
		{"GET", "/api/desktop-picker", s.origin, "", false, 401},
		{"POST", prefix + id, s.origin, body, false, 401},
		{"POST", prefix + id, "https://example.org", body, true, 403},
		{"POST", prefix + "broken", s.origin, body, true, 404},
		{"POST", prefix + id, s.origin, `{"revision":"no","profile":"other"}`, true, 400},
		{"POST", prefix + id, s.origin, body, true, 409},
	} {
		if w := request(s, tc.method, tc.path, tc.origin, tc.body, tc.auth); w.Code != tc.want {
			t.Fatalf("%s: %d want %d", tc.path, w.Code, tc.want)
		}
	}
	markTestVMRunning(t, s)
	w := request(s, "POST", prefix+id, s.origin, body, true)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	job := awaitJobIdle(t, &s.jobs)
	if job.Error != "" || job.Canceled || job.Target != id || pickerGet(t, s).Last != id {
		t.Fatalf("job %+v", job)
	}
}

func TestDesktopPickerRechecksAndOnlyRemembersSuccess(t *testing.T) {
	s := pickerTestServer(t)
	v := pickerGet(t, s)
	id := v.Rows[0].ID
	calls := 0
	s.desktopAction = func(_ context.Context, _ string, _ claudeAccount, _ string) error {
		calls++
		if calls == 1 {
			return errors.New("could not start")
		}
		list, err := s.loadClaudeAccounts()
		if err != nil {
			return err
		}
		if _, err = list.renameDesktop(id, "renamed"); err != nil {
			return err
		}
		return s.saveClaudeAccounts(list)
	}
	for _, target := range []string{strings.Repeat("a", 24), strings.Repeat("f", 24), "bad", id, id, id} {
		if err := s.startPickedDesktop(target, v.Revision); err == nil {
			t.Fatal("unexpected start", target)
		}
	}
	if calls != 2 || pickerGet(t, s).Last != "" {
		t.Fatal("failed or stale action committed", calls)
	}
}
