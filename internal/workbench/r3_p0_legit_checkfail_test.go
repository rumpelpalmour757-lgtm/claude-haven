package workbench

// Round 3, P0-1 R3-7-NOID, independent test (test code only, never merged):
// an environment with no bound account whose default login check does not
// answer. Added at the coordinator's request after Code's note on its fix:
// for the main environment, or an independent environment before its first
// join, a failed or timed-out default login check now stops the new-task
// entry (it used to start plain claude), while the new-terminal entry does no
// check. This file records the two entries side by side.
//
// Requirements used:
//   - 3: a stop is acceptable only with a hint a person can act on
//     ("allowed-or-hint": either it starts, or it stops with such a hint).
//   - 5: normal startup is not affected: once the check answers again, the
//     next launch starts ("allowed").
// The login is always the environment's own legitimate default account.

import (
	"context"
	"errors"
	"testing"
	"time"
)

// The login check hangs until the product gives up on it, as when the guest
// is too busy to answer. The product has its own limit (8 s at 5e531de); the
// 60 s limit here only keeps a product without one from hanging the test.
func r3LegitSlowLogin(s *Server) {
	s.claudeAccounts.probe = func(ctx context.Context, _ string) (claudeGuestSnapshot, error) {
		select {
		case <-ctx.Done():
			return claudeGuestSnapshot{}, ctx.Err()
		case <-time.After(60 * time.Second):
			return claudeGuestSnapshot{}, errors.New("r3 test: the product did not give up on the login check within 60 s")
		}
	}
}

func TestR3P0LegitCheckFails(t *testing.T) {
	p := r3LegitIdentities()
	environments := []struct {
		item, name string
		setup      func(*testing.T, string) *Server
		login      claudeGuestSnapshot
	}{
		{"4", "main environment, default login", r3LegitMainEnvironment, p.main},
		{"1", "independent environment before its first join, owner's login", r3LegitAccountEnvironment, p.owner},
	}
	checks := []struct {
		name string
		fail func(*Server)
	}{
		{"login check fails", func(s *Server) { r3LegitLogin(s, nil) }},
		{"login check times out", r3LegitSlowLogin},
	}
	for _, env := range environments {
		for _, check := range checks {
			for _, entry := range []string{"task", "terminal"} {
				label := "item" + env.item + "/" + env.name + ", " + check.name
				t.Run(entry+"/"+label, func(t *testing.T) {
					if entry == "terminal" && r3LegitTerminal == nil {
						t.Logf("R3LEGIT entry=terminal case=%s outcome=not-covered", label)
						t.Skip("new-terminal entry needs the Unix stand-in ssh and PTY; not covered on this platform")
					}
					home := r3LegitHome(t)
					t.Setenv("HOME", home)
					t.Setenv("USERPROFILE", home)
					s := env.setup(t, home)
					launch := func() r3LegitOutcome {
						if entry == "task" {
							return r3LegitTask(t, s)
						}
						return r3LegitTerminal(t, s)
					}
					want := env.login.subject()

					check.fail(s)
					started := time.Now()
					first := launch()
					t.Logf("R3LEGIT-CHECKFAIL entry=%s case=%s took=%s", entry, label, time.Since(started).Round(100*time.Millisecond))
					r3LegitCheck(t, label, first, r3LegitExpect{"allowed-or-hint", want}, p, s, home)

					// The check answers again (the guest is no longer busy): the
					// next launch is a normal one.
					r3LegitLogin(s, &env.login)
					second := launch()
					r3LegitCheck(t, label+", then the check answers again", second, r3LegitExpect{"allowed", want}, p, s, home)
				})
			}
		}
	}
}
