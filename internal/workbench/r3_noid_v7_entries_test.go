//go:build !windows

package workbench

// R3-7-NOID, seventh round, through the Desktop login watcher with the
// recording stand-in ssh of r3_noid_v3_entries_test.go (it runs nothing).

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Coordinator ruling 13.1 (independent review of a760d4c, major): the
// watcher's stop notice (R3-ONEENV-DESK, shown as the panel's login notice)
// is built from the refusal itself. After the pinned owner's card was
// deleted it says that the deletion did not release the pin and how the
// owner gets back in; while the card exists it gives the plain mismatch
// hint only.
func TestNoidV7DesktopWatcherStopNamesDeletionOnlyWithoutOwnerCard(t *testing.T) {
	for _, removed := range []bool{false, true} {
		name := "owner card present"
		if removed {
			name = "owner card deleted"
		}
		t.Run(name, func(t *testing.T) {
			home := noidHome(t)
			s, account, _ := noidEnvironment(t, home, "b", noidOwnerB)
			if removed {
				if _, err := s.deleteClaudeAccount(t.Context(), account.ID); err != nil {
					t.Fatal(err)
				}
			}
			state := noidV3DesktopGuest(t, s, noidOwnerA)
			s.watchDesktopLogins()
			deadline := time.Now().Add(15 * time.Second)
			for {
				if _, err := os.Stat(filepath.Join(state, "stopped")); err == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("the watcher did not stop the Desktop signed in to another identity")
				}
				time.Sleep(20 * time.Millisecond)
			}
			var notice string
			for time.Now().Before(deadline) {
				view, _, err := s.claudePanelView(t.Context())
				if err == nil && view.LoginNotice != "" {
					notice = view.LoginNotice
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			for _, part := range []string{"Desktop", errEnvironmentIdentity.Error()} {
				if !strings.Contains(notice, part) {
					t.Errorf("the stop notice does not say %q: %q", part, notice)
				}
			}
			for _, part := range []string{"删除账号不会解除", "重新登录原账号", "重新加入"} {
				if removed && !strings.Contains(notice, part) {
					t.Errorf("the owner's card was deleted, but the stop notice does not say %q: %q", part, notice)
				}
				if !removed && strings.Contains(notice, part) {
					t.Errorf("the owner's card exists, but the stop notice talks about a deleted account (%q): %q", part, notice)
				}
			}
		})
	}
}
