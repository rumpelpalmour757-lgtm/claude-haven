package workbench

import (
	_ "embed"
	"errors"
)

// account-confine.py runs as root inside an account command's fresh mount
// namespace, after the service sockets are masked: it hides every other
// account's data, Desktop runtime folders and opener, then starts the command
// in a private PID namespace. See the file for what stays visible.
//
//go:embed account-confine.py
var accountConfineHelper string

// account-isolation.sh gives a Desktop of one account the same private view
// through its unit's properties. Its functions are sent in front of the
// Desktop scripts, so a guest whose components predate it applies them too.
//
//go:embed account-isolation.sh
var accountIsolationShell string

// accountScope is what one account's confined command still sees of the
// guest besides the shared files: its Claude profile, its own Desktop's
// runtime folder and the link opener socket of its account.
type accountScope struct {
	Account string
	Profile string
	Desktop string
}

var errAccountScope = errors.New("Claude 账号 ID 无效")

func (a claudeAccount) confinement() (accountScope, error) {
	scope := accountScope{Account: a.ID, Profile: a.guestID()}
	if validClaudeID(a.DesktopInstanceID) {
		scope.Desktop = a.DesktopInstanceID
	}
	if !validClaudeID(scope.Account) || !validClaudeGuestID(scope.Profile) {
		return accountScope{}, errAccountScope
	}
	return scope, nil
}

// accountGroup names the group that only one account's commands and
// Desktops carry. The account's opener folder belongs to it, so no other
// process of the shared work user can reach that account's link opener.
func accountGroup(id string) string { return "wbacct-" + id }

// accountGroupSetup makes the account's group when it is missing, as root,
// and leaves its number in account_gid. A concurrent start may make it first.
func accountGroupSetup(id string) string {
	group := accountGroup(id)
	return "getent group " + group + " >/dev/null || groupadd --system " + group + " >/dev/null 2>&1 || getent group " + group + " >/dev/null\n" +
		"account_gid=$(getent group " + group + " | cut -d: -f3)\n"
}

// enter hands the rest of its line, the privilege drop and the command, to
// the helper. The helper's source travels with the command, so a guest whose
// components predate it is confined all the same. Its exit status, and every
// signal the session sends, pass through. The command starts with the
// account's group, which the privilege drop keeps.
func (c accountScope) enter() string {
	args := `--uid "$SUDO_UID" --gid "$SUDO_GID" --group "$account_gid" --account ` + c.Account + " --profile " + c.Profile
	if c.Desktop != "" {
		args += " --desktop " + c.Desktop
	}
	return accountGroupSetup(c.Account) + "account_confine=$(cat <<'ACCOUNT_CONFINE'\n" + accountConfineHelper + "\nACCOUNT_CONFINE\n)\n" +
		`exec python3 -I -c "$account_confine" ` + args + " -- "
}

// confinedAccountCommand runs a command of an account without an exit of its
// own: the shared network, but the same private views as an account with one.
func confinedAccountCommand(a claudeAccount, command string) (string, error) {
	scope, err := a.confinement()
	if err != nil {
		return "", err
	}
	return wrapAccountNamespace("unshare -m", "", command, scope), nil
}
