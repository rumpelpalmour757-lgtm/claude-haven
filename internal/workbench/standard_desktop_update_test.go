package workbench

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestStandardDesktopUpdate(t *testing.T) {
	a, b, c := strings.Repeat("a", 24), strings.Repeat("b", 24), strings.Repeat("c", 24)
	first, second := observedAccount("first@example.invalid"), observedAccount("second@example.invalid")
	setup := func(t *testing.T) (*Server, *[]string) {
		t.Helper()
		s := testServer(t)
		if err := s.enableStandardDesktops(); err != nil {
			t.Fatal(err)
		}
		list := claudeAccountList{Accounts: []claudeAccount{
			{ID: a, Source: "managed", Email: first.Email, Organization: first.Organization, DesktopInstanceID: "default"},
			{ID: b, Source: "managed", Email: second.Email, Organization: second.Organization, DesktopInstanceID: b},
			{ID: c, Source: "managed", Email: "third@example.invalid", Organization: "test", DesktopInstanceID: c, BrowserProfile: true},
		}}
		if err := s.saveClaudeAccounts(list); err != nil {
			t.Fatal(err)
		}
		s.claudeAccounts.probe = func(_ context.Context, guest string) (claudeGuestSnapshot, error) {
			if guest != b {
				t.Fatal("unexpected Code directory", guest)
			}
			return second, nil
		}
		var trace []string
		s.desktopAction = func(_ context.Context, id string, owner claudeAccount, action string) error {
			if action == "start" && (owner.ID != b || owner.subject() != second.subject()) {
				t.Fatal("restarted with wrong account", id, owner.ID)
			}
			trace = append(trace, action+":"+id)
			return nil
		}
		s.claudeDesktopHooks = &claudeDesktopTestHooks{
			inspect: func(context.Context) (map[string]desktopObservation, error) {
				return map[string]desktopObservation{
					"default": {Running: true, Identity: &first},
					b:         {Running: true, Identity: &second},
					c:         {Running: true, BrowserOnly: true},
				}, nil
			},
			stopDefault:  func(context.Context) error { trace = append(trace, "stop:default"); return nil },
			startDefault: func() error { trace = append(trace, "start:default"); return nil },
			maintenance:  func(context.Context, string) error { trace = append(trace, "install"); return nil },
		}
		return s, &trace
	}
	stopped := func(context.Context) (map[string]desktopObservation, error) {
		return map[string]desktopObservation{}, nil
	}
	t.Run("reopen-only-active-desktops-with-their-own-accounts", func(t *testing.T) {
		s, trace := setup(t)
		if err := s.updateClaudeDesktop(); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(*trace, []string{"stop:" + b, "stop:default", "install", "start:default", "start:" + b}) {
			t.Fatal(*trace)
		}
	})
	t.Run("wrong-identity-blocks-before-any-stop", func(t *testing.T) {
		s, trace := setup(t)
		s.claudeDesktopHooks.inspect = func(context.Context) (map[string]desktopObservation, error) {
			return map[string]desktopObservation{"default": {Running: true, Identity: &first}, b: {Running: true, Identity: &first}}, nil
		}
		if err := s.updateClaudeDesktop(); !errors.Is(err, errStandardIdentity) || len(*trace) > 0 {
			t.Fatal(*trace, err)
		}
	})
	t.Run("stop-failure-rolls-back-only-closed-windows", func(t *testing.T) {
		s, trace := setup(t)
		failure := errors.New("still running")
		s.claudeDesktopHooks.stopDefault = func(context.Context) error { return failure }
		if err := s.updateClaudeDesktop(); !errors.Is(err, failure) {
			t.Fatal(err)
		}
		if !slices.Equal(*trace, []string{"stop:" + b, "start:" + b}) {
			t.Fatal(*trace)
		}
		s.claudeDesktopHooks.inspect = stopped
		*trace = nil
		if err := s.updateClaudeDesktop(); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(*trace, []string{"install"}) {
			t.Fatal(*trace)
		}
	})
	t.Run("deleted-window-not-recreated-on-retry", func(t *testing.T) {
		s, trace := setup(t)
		install := s.claudeDesktopHooks.maintenance
		failure := errors.New("offline")
		s.claudeDesktopHooks.maintenance = func(context.Context, string) error { return failure }
		if err := s.updateClaudeDesktop(); !errors.Is(err, failure) {
			t.Fatal(err)
		}
		path := filepath.Join(s.instanceDir(), "claude-desktop-update.json")
		data, err := os.ReadFile(path)
		if err != nil || strings.Contains(string(data), "@") || !strings.Contains(string(data), b) {
			t.Fatal("invalid recovery journal", err)
		}
		list, err := s.loadClaudeAccounts()
		if err != nil || !list.deleteDesktop(b) {
			t.Fatal("unable to remove desktop", err)
		}
		if err = s.saveClaudeAccounts(list); err != nil {
			t.Fatal(err)
		}
		s.claudeDesktopHooks.inspect = stopped
		s.claudeDesktopHooks.maintenance = install
		*trace = nil
		if err := s.updateClaudeDesktop(); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(*trace, []string{"install", "start:default"}) {
			t.Fatal(*trace)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("old recovery persisted", err)
		}
	})
	t.Run("retry-only-window-that-could-not-reopen", func(t *testing.T) {
		s, trace := setup(t)
		act := s.desktopAction
		failure := errors.New("display timeout")
		s.desktopAction = func(ctx context.Context, id string, owner claudeAccount, action string) error {
			if action == "start" && id == b {
				return failure
			}
			return act(ctx, id, owner, action)
		}
		if err := s.updateClaudeDesktop(); !errors.Is(err, failure) {
			t.Fatal(err)
		}
		s.claudeDesktopHooks.inspect = stopped
		s.desktopAction = act
		*trace = nil
		if err := s.updateClaudeDesktop(); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(*trace, []string{"install", "start:" + b}) {
			t.Fatal(*trace)
		}
	})
}
