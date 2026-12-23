package workbench

import (
	"strings"
	"testing"
)

// A command in an account's namespace cannot reach a service that starts
// programs or resolves names outside it, nor another account's browser socket.
func TestAccountNamespaceMasksServicesOutsideTheNamespace(t *testing.T) {
	wrapped := wrapAccountNamespace("ip netns exec net-a unshare -m", "", "true")
	drop := strings.Index(wrapped, "setpriv")
	if drop < 0 {
		t.Fatalf("no privilege drop:\n%s", wrapped)
	}
	for _, mask := range []string{
		"/run/dbus/system_bus_socket",
		"/run/docker.sock",
		"/var/run/docker.sock",
		"/run/podman/podman.sock",
		`tmpfs "/run/user/$SUDO_UID"`,
		`/run/user/$SUDO_UID/bus`,
		`/run/user/$SUDO_UID/systemd/private`,
		`/run/user/$SUDO_UID/docker.sock`,
		"mount -t tmpfs -o mode=0755,size=16k tmpfs /run/account-routes",
	} {
		at := strings.Index(wrapped, mask)
		if at < 0 || at > drop {
			t.Errorf("%s is not masked before privileges drop:\n%s", mask, wrapped)
		}
	}
	// The opener and host tool sockets are how the namespace reaches the
	// browser and the computer on purpose.
	for _, kept := range []string{"/run/workbench-browser", "/run/host-tools"} {
		if strings.Contains(accountNamespaceMaskSockets, kept) {
			t.Errorf("%s must stay reachable", kept)
		}
	}
}

// sudo inside an account's namespace could enter another namespace again.
func TestAccountNamespaceDropsPrivilegesForGood(t *testing.T) {
	wrapped := wrapAccountNamespace("ip netns exec net-a unshare -m", "", "true")
	if !strings.Contains(wrapped, `--groups="${account_groups:-$SUDO_GID}" --no-new-privs /bin/bash`) {
		t.Fatalf("setpriv keeps the ability to gain privileges:\n%s", wrapped)
	}
}
