package workbench

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Lee-xeo/Claude-Cage/internal/cage"
)

// The first CLI login and the first unassigned Desktop each reserve a slot.
// Whichever comes second must fail without changing the first reservation.
func TestAccountEnvironmentFirstReservations(t *testing.T) {
	for _, cliFirst := range []bool{false, true} {
		s := environmentFixture(t, t.TempDir(), "a")
		cli := func() error { _, err := s.selectClaudeAccount("", true, ""); return err }
		desktop := func() error {
			list, err := s.loadClaudeAccounts()
			if err != nil {
				return err
			}
			// Only the historical numbered-only layout has a spare slot.
			list.DefaultDesktopRemoved = true
			if _, err = list.createDesktop(""); err != nil {
				return err
			}
			return s.saveClaudeAccounts(list)
		}
		first, second := cli, desktop
		if !cliFirst {
			first, second = second, first
		}
		if err := first(); err != nil {
			t.Fatal(err)
		}
		before, err := s.loadClaudeAccounts()
		if err != nil {
			t.Fatal(err)
		}
		if err = second(); !errors.Is(err, errEnvironmentShared) {
			t.Errorf("CLI first %t: accepted second enrollment: %v", cliFirst, err)
		}
		after, err := s.loadClaudeAccounts()
		if err != nil || before.PendingLogin != after.PendingLogin || before.PendingDesktop != after.PendingDesktop {
			t.Errorf("CLI first %t: first reservation changed: %v", cliFirst, err)
		}
	}
}

func TestAccountEnvironmentTransferBoundaries(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	a, b := environmentFixture(t, home, "a"), environmentFixture(t, home, "b")
	for _, profile := range []string{a.profile, b.profile, filepath.Join(home, ".nativecage"), filepath.Join(home, ".<wsl-user>-cage")} {
		if err := os.MkdirAll(filepath.Join(cage.DefaultEnvironmentDir(profile), "child"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, s := range []*Server{a, b} {
		own := cage.DefaultEnvironmentDir(s.profile)
		if _, err := validateWorkspace(own, s.profile); err != nil {
			t.Fatalf("refused own transfer directory: %v", err)
		}
		for _, profile := range []string{a.profile, b.profile, filepath.Join(home, ".nativecage"), filepath.Join(home, ".<wsl-user>-cage")} {
			if profile == s.profile {
				continue
			}
			for _, dir := range []string{profile, cage.DefaultEnvironmentDir(profile), filepath.Join(cage.DefaultEnvironmentDir(profile), "child")} {
				if _, err := validateWorkspace(dir, s.profile); err == nil {
					t.Errorf("allowed %s", dir)
				}
				alias := filepath.Join(t.TempDir(), "alias")
				if os.Symlink(dir, alias) == nil {
					if _, err := validateWorkspace(alias, s.profile); err == nil {
						t.Errorf("allowed alias to %s", dir)
					}
				}
			}
		}
	}
	if err := writePrivate(filepath.Join(a.profile, "environment.json"), cage.EnvironmentRecord{Directory: cage.DefaultEnvironmentDir(b.profile)}); err != nil {
		t.Fatal(err)
	}
	if _, err := cage.LoadEnvironmentRecord(a.profile); err == nil || cage.EnvironmentDir(a.profile) != cage.DefaultEnvironmentDir(a.profile) || a.prepareEnvironment() == nil {
		t.Error("accepted a foreign transfer record")
	}
}

// Exhaust the structural choices separately from identity validation. Larger
// cardinalities all fail the same check, including the maximum representable int.
func TestAccountEnvironmentSlotProperty(t *testing.T) {
	for _, n := range []int{0, 1, 2, 3, 1000, int(^uint(0) >> 1)} {
		for flags := 0; flags < 4; flags++ {
			allowed := n <= 1 && (flags&1)+(flags>>1) <= 1-n
			if singleEnvironmentSlot(n, flags&1 != 0, flags&2 != 0) != allowed {
				t.Fatalf("count %d flags %d", n, flags)
			}
		}
	}
	s := environmentFixture(t, t.TempDir(), "a")
	acct := enrollObserved(t, s, observedAccount("first@example.invalid"))
	for count := 0; count <= 2; count++ {
		for mask := 0; mask < 32; mask++ {
			list := claudeAccountList{Accounts: []claudeAccount{acct, acct}[:count]}
			if mask&1 != 0 {
				list.PendingLogin = "login"
			}
			if mask&2 != 0 {
				list.PendingDesktop = "desktop"
			}
			if mask&4 != 0 {
				list.Scheduling.SwitchPolicy = "allow"
			}
			if mask&8 != 0 && count > 0 {
				list.Accounts[0].HandoffGroup = "group"
			}
			allowed := count+(mask&1)+((mask>>1)&1) <= 1 && mask&2 == 0 && mask&4 == 0 && (count == 0 || mask&8 == 0)
			err := s.checkEnvironmentAccounts(&list, mask&16 != 0)
			if (err == nil) != allowed || (allowed && list.Scheduling.SwitchPolicy != "wait") || (!allowed && !errors.Is(err, errEnvironmentShared)) {
				t.Fatalf("count %d mask %05b error %v", count, mask, err)
			}
		}
	}
}

// Check all short sequences of bind / inspect / clear against the persisted
// owner file. Failure or removing the card must never unpin an identity.
func TestAccountEnvironmentOwnerTransitions(t *testing.T) {
	const steps = 3
	ids := []string{observedAccount("a@example.invalid").subject(), observedAccount("b@example.invalid").subject()}
	for seq := 0; seq < 5*5*5; seq++ {
		s := environmentFixture(t, t.TempDir(), "a")
		owner := ""
		actions := seq
		for step := 0; step < steps; step++ {
			action := actions % 5
			actions /= 5
			subject, bind := ids[action%2], action < 2
			var err error
			if action == 4 {
				subject = ""
				err = s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{}})
			} else {
				err = s.checkEnvironmentSubject(subject, bind)
			}
			reject := subject != "" && owner != "" && subject != owner
			if (reject && !errors.Is(err, errEnvironmentIdentity)) || (!reject && err != nil) {
				t.Fatalf("sequence %d at %d: %v", seq, step, err)
			}
			if !reject && bind && subject != "" {
				owner = subject
			}
			data, err := os.ReadFile(filepath.Join(s.profile, "account-owner.json"))
			var stored environmentOwner
			if owner == "" {
				if !os.IsNotExist(err) {
					t.Fatalf("sequence %d: unexpected pin", seq)
				}
			} else if err != nil || json.Unmarshal(data, &stored) != nil || stored.Subject != owner || stored.ID != filepath.Base(s.profile) {
				t.Fatalf("sequence %d at %d changed owner", seq, step)
			}
		}
	}
}
