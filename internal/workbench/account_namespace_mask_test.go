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
	if !strings.Contains(wrapped, `--init-groups --no-new-privs /bin/bash`) {
		t.Fatalf("setpriv keeps the ability to gain privileges:\n%s", wrapped)
	}
}

// The offline identity probe runs the same masks; sudo started inside it must
// not leave them either (L11). Every privileged setpriv, including the probe
// that decides whether the privileged path is used, sets no-new-privs.
func TestOfflineAccountNamespaceDropsPrivilegesForGood(t *testing.T) {
	wrapped := wrapOfflineAccountNamespace("true")
	if n := strings.Count(wrapped, "setpriv "); n < 2 {
		t.Fatalf("expected the probe and the payload to drop privileges, found %d setpriv:\n%s", n, wrapped)
	}
	for rest := wrapped; ; {
		at := strings.Index(rest, "setpriv ")
		if at < 0 {
			break
		}
		rest = rest[at+len("setpriv "):]
		end := strings.IndexAny(rest, "\n'")
		if end < 0 {
			end = len(rest)
		}
		if call := rest[:end]; !strings.Contains(call, "--init-groups --no-new-privs ") {
			t.Fatalf("setpriv keeps the ability to gain privileges: setpriv %s\n%s", call, wrapped)
		}
	}
}
