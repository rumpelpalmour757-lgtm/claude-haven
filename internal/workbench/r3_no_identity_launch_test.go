package workbench

// Round 3 (test only): a new task in an account environment whose own
// account was deleted while the login directory holds another identity.
//
// Found by TestR3CrossModuleProperty (class 新任务未校验身份就启动). This is
// the deterministic form. r3LaunchSelection calls the same product functions,
// in the same order, as prepareMobileLaunch (mobile_cli.go) does for a new
// conversation before it builds the command; the VM, SSH and project share
// it also needs are left out. Business code is not changed.

import (
	"context"
	"strings"
	"testing"
)

// prepareMobileLaunch, new conversation with launcher "claude": the scheduled
// account, or, when there is none, the default login it detects.
func r3LaunchSelection(s *Server) (claudeSelection, []string, error, error) {
	selection, err := s.selectTerminalClaudeAccount("claude", "", false, "")
	if err != nil {
		return selection, nil, err, nil
	}
	var inspectErr error
	if selection.ID == "" {
		if epoch, ok := s.account.access(); ok {
			status, _, ierr := s.inspectClaudeDefault(epoch, true)
			inspectErr = ierr
			if ierr == nil && status.subject() != "" {
				selection = claudeSelection{GuestID: "default", Subject: status.subject()}
			}
		}
	}
	prefix, err := mobileLaunchArgs("claude", selection)
	if err != nil {
		return selection, nil, err, inspectErr
	}
	return selection, mobileIdentityCommand(prefix, []string{"--session-id", "00000000-0000-4000-8000-000000000000"}), nil, inspectErr
}

// The command without the embedded wrapper source, and with subjects masked.
func r3CommandShape(command []string) string {
	parts := make([]string, 0, len(command))
	for _, part := range command {
		switch {
		case strings.Contains(part, "\n"):
			parts = append(parts, "<wrapper source>")
		case strings.HasPrefix(part, "ACCOUNT_SUBJECT="):
			parts = append(parts, "ACCOUNT_SUBJECT=<subject>")
		default:
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, " ")
}

func r3SubjectChecked(command []string, subject string) bool {
	for _, part := range command {
		if part == "ACCOUNT_SUBJECT="+subject {
			return true
		}
	}
	return false
}

// r3FixtureRefusal reports an error that stops a launch for a reason that
// has nothing to do with identity: the project folder is not accepted. Such an
// error must not count as the identity refusal the tests look for (on macOS
// the temporary folder is reached through a symbolic link, and before the
// fixture used the product's own folder check every terminal failed here and
// the two refusal cases passed by accident).
func r3FixtureRefusal(err error) bool {
	if err == nil {
		return false
	}
	for _, text := range []string{"请先通过打开项目添加该文件夹", "无法读取项目列表", "项目路径无效", "项目目录不存在或无法访问", "项目目录无法访问", "请选择一个项目文件夹"} {
		if strings.Contains(err.Error(), text) {
			return true
		}
	}
	return false
}

// r3AcceptedWorkspace makes the fixture's project folder the one the product
// itself would record when a project is opened (validateWorkspace resolves
// symbolic links), and fails the test as a fixture problem if the product
// does not accept it.
func r3AcceptedWorkspace(t *testing.T, s *Server, dir string) string {
	t.Helper()
	resolved, err := validateWorkspace(dir, s.profile)
	if err != nil {
		t.Fatalf("fixture: project folder not valid: %v", err)
	}
	s.mu.Lock()
	s.preferences.Workspace = resolved
	s.mu.Unlock()
	if _, err := s.projectWorkspace(resolved); err != nil {
		t.Fatalf("fixture: project folder not accepted: %v", err)
	}
	return resolved
}

func TestR3NoIdentityLaunchAfterDelete(t *testing.T) {
	owner := observedAccount("r3-owner-b@example.invalid")
	other := observedAccount("r3-owner-a@example.invalid")
	stranger := observedAccount("r3-stranger-c@example.invalid")
	for _, tc := range []struct {
		name    string
		deleted bool
		joined  bool
		login   claudeGuestSnapshot
		// want: "refused" (no launch), "checked" (launch carries the
		// environment owner's subject for the guest-side check).
		want string
	}{
		{"control/account kept, not joined, login holds A", false, false, other, "refused-or-checked"},
		{"control/account kept and joined, login holds A", false, true, other, "refused-or-checked"},
		{"control/account deleted, login holds own B", true, false, owner, "checked"},
		{"account deleted, login holds the other environment's owner A", true, false, other, "refused-or-checked"},
		{"account deleted, login holds stranger C", true, false, stranger, "refused-or-checked"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			s := environmentFixture(t, home, "b")
			account := enrollObserved(t, s, owner)
			if tc.joined {
				if err := s.joinClaudeDefault(t.Context(), owner.subject()); err != nil {
					t.Fatal(err)
				}
			}
			if tc.deleted {
				if _, err := s.deleteClaudeAccount(t.Context(), account.ID); err != nil {
					t.Fatalf("delete: %v", err)
				}
			}
			login := tc.login
			s.claudeAccounts.probe = func(context.Context, string) (claudeGuestSnapshot, error) { return login, nil }

			sel, command, err, inspectErr := r3LaunchSelection(s)
			t.Logf("selection=%+v launch error=%v default-login check=%v", sel, err, inspectErr)
			t.Logf("guest command: %s", r3CommandShape(command))
			if r3FixtureRefusal(err) {
				t.Fatalf("fixture: launch stopped for a reason unrelated to identity: %v", err)
			}
			refused := err != nil
			checked := !refused && r3SubjectChecked(command, owner.subject())
			switch tc.want {
			case "refused":
				if !refused {
					t.Errorf("expected the launch to be refused")
				}
			case "checked":
				if !checked {
					t.Errorf("expected the launch to carry the owner's subject for the guest check")
				}
			default:
				if !refused && !checked {
					t.Errorf("new task starts on the login directory's identity with no subject check, although the default-login check reported: %v", inspectErr)
				}
			}
		})
	}
}
