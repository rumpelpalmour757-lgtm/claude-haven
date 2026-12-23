package workbench

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The wrapper's sudo keeps its caller's environment and names who called it.
const accountNamespaceFakeSudo = `
while [ $# -gt 0 ]; do
  case "$1" in -n|--preserve-env=*) shift ;; *) break ;; esac
done
export SUDO_UID=65534 SUDO_GID=65534 SUDO_USER=guest SUDO_COMMAND=probe
exec "$@"`

func fakeEngineGroups(t *testing.T, dir string) {
	t.Helper()
	writeFakeTool(t, dir, "sudo", accountNamespaceFakeSudo)
	writeFakeTool(t, dir, "id", `if [ "$1" = -G ]; then echo 65534 4242 4343 4444; else exec /usr/bin/id "$@"; fi`)
	writeFakeTool(t, dir, "getent", `
case "$*" in
  "group 65534") echo "nogroup:x:65534:" ;;
  "group 4242") echo "docker:x:4242:guest" ;;
  "group 4343") echo "podman:x:4343:guest" ;;
  "group 4444") echo "workbench-open:x:4444:guest" ;;
  *) exit 2 ;;
esac`)
}

// A masked socket shows again once the engine is installed or creates its
// socket anew, so the engine's group must not enter the namespace either.
func TestAccountNamespaceLeavesContainerEngineGroups(t *testing.T) {
	dir := t.TempDir()
	trace := filepath.Join(dir, "groups")
	fakeEngineGroups(t, dir)
	writeFakeTool(t, dir, "mount", "exit 0")
	writeFakeTool(t, dir, "setpriv", `
for option; do case "$option" in --groups=*|--init-groups|--no-new-privs) echo "$option" >>"`+trace+`" ;; esac; done
while [ "$1" != /bin/bash ]; do shift; done
exec "$@"`)
	cmd := exec.Command("/bin/bash", "--noprofile", "--norc", "-c", wrapAccountNamespace("env", "", "echo ran"))
	cmd.Env = []string{"PATH=" + dir + ":/usr/bin:/bin", "HOME=" + dir}
	out, err := cmd.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "ran" {
		t.Fatalf("wrapper: %v\n%s", err, out)
	}
	groups, err := os.ReadFile(trace)
	if err != nil || string(groups) != "--groups=65534,4444\n--no-new-privs\n" {
		t.Fatalf("setpriv options: %v\n%s", err, groups)
	}
}

// The same against real sockets that are created again while the terminal is
// open: the engine's own, and one in the user's runtime folder.
func TestAccountNamespaceRefusesRecreatedEngineSockets(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("entering a mount namespace with other groups needs root")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed")
	}
	if out, err := exec.Command("unshare", "-m", "true").CombinedOutput(); err != nil {
		t.Skipf("no mount namespace here: %v %s", err, out)
	}
	// Other users must be able to reach the stand-ins.
	dir, err := os.MkdirTemp("/tmp", "engine-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	fakeEngineGroups(t, dir)
	probe := filepath.Join(dir, "probe.py")
	if err := os.WriteFile(probe, []byte(`import os, socket, sys, time
PATHS = ["/run/docker.sock", "/run/user/65534/docker.sock"]
def listen(path, group):
    if os.path.lexists(path): os.unlink(path)
    s = socket.socket(socket.AF_UNIX); s.bind(path); s.listen(8)
    os.chown(path, 0 if group == 4242 else 65534, group); os.chmod(path, 0o660)
    return s
if sys.argv[1] == "outside":
    os.makedirs("/run/user/65534"); os.chown("/run/user/65534", 65534, 65534)
    held = [listen(PATHS[0], 4242), listen(PATHS[1], 65534)]
    import subprocess
    child = subprocess.Popen(sys.argv[2:])
    while not os.path.exists("/run/shared/entered"):
        if child.poll() is not None: sys.exit("the namespace ended early")
        time.sleep(.02)
    held += [listen(PATHS[0], 4242), listen(PATHS[1], 65534)]
    open("/run/shared/again", "w").close()
    sys.exit(child.wait())
def reach(moment):
    for path in PATHS:
        s = socket.socket(socket.AF_UNIX)
        try: s.connect(path); print(moment, path, "REACHED")
        except OSError: print(moment, path, "refused")
reach("entry")
open("/run/shared/entered", "w").close()
while not os.path.exists("/run/shared/again"): time.sleep(.02)
reach("again")
`), 0o644); err != nil {
		t.Fatal(err)
	}
	run := func(inside string) string {
		t.Helper()
		// A folder of its own stands in for /run; the caller's stays untouched.
		script := `set -eu
mount --make-rprivate /
mount -t tmpfs tmpfs /run
mkdir -m 0777 /run/shared
exec "$@"`
		cmd := exec.Command("unshare", "-m", "/bin/bash", "-c", script, "--", python, "-I", probe, "outside", "/bin/bash", "-c", inside)
		cmd.Env = []string{"PATH=" + dir + ":/usr/local/bin:/usr/bin:/bin", "HOME=" + dir}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return string(out)
	}
	command := python + " -I " + probe + " inside"
	// The stand-ins are reachable for a member of the engine's group outside.
	if out := run("exec setpriv --reuid=65534 --regid=65534 --groups=65534,4242 " + command); strings.Count(out, "REACHED") != 4 {
		t.Fatalf("the stand-in sockets do not work:\n%s", out)
	}
	if out := run(wrapAccountNamespace("unshare -m", "", command)); strings.Count(out, "refused") != 4 {
		t.Fatalf("a container engine outside the namespace is reachable:\n%s", out)
	}
}
