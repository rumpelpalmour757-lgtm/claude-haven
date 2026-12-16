//go:build linux

package cage

// Round-3 historical reproduction, group E: F3 at runtime. On Linux and
// macOS hosts the guest end of an account's exit relay is the sshd reverse
// forward /tmp/socket-<random>, which leads straight to the host's per-node
// socket n-<node>. That socket serves DNS and CONNECT with no credential; the
// only barrier is file ownership. In the guest the forward belongs to the VM
// user, and every account terminal runs as that same user (setpriv to
// SUDO_UID) with the guest /tmp shared. The fixed behaviour asserted here: a
// process of another identity in the VM cannot use the exit through it.
//
// What is real: the host node listener (nodeListeners.prepare and its
// handler), its Egress, and two Linux processes with separate network
// namespaces and user IDs. What stands in: the managed proxy core (a local
// SOCKS5 exit that records targets and echoes bytes, reaching nothing) and
// sshd's reverse forward (a socket created and owned the way sshd does,
// relaying to the host socket). Node, account and user IDs are fictitious.

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Lee-xeo/Claude-Cage/internal/exitpolicy"
	"github.com/Lee-xeo/Claude-Cage/internal/guestprofile"
	"github.com/Lee-xeo/Claude-Cage/internal/managedproxy"
)

// r3heExit stands in for the managed proxy core: a SOCKS5 server that takes
// any username and password, records each CONNECT target, answers success
// and echoes what it receives.
type r3heExit struct {
	mu      sync.Mutex
	targets []string
	port    int
}

func (e *r3heExit) seen() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.targets...)
}

func r3heStartExit(t *testing.T) *r3heExit {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	e := &r3heExit{port: l.Addr().(*net.TCPAddr).Port}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go e.serve(c)
		}
	}()
	return e
}

func (e *r3heExit) serve(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	head := make([]byte, 2)
	if _, err := io.ReadFull(r, head); err != nil || head[0] != 5 {
		return
	}
	methods := make([]byte, head[1])
	if _, err := io.ReadFull(r, methods); err != nil {
		return
	}
	c.Write([]byte{5, 2})
	sub := make([]byte, 2)
	if _, err := io.ReadFull(r, sub); err != nil {
		return
	}
	user := make([]byte, sub[1])
	io.ReadFull(r, user)
	plen := make([]byte, 1)
	io.ReadFull(r, plen)
	pass := make([]byte, plen[0])
	io.ReadFull(r, pass)
	c.Write([]byte{1, 0})
	req := make([]byte, 4)
	if _, err := io.ReadFull(r, req); err != nil || req[1] != 1 {
		return
	}
	var host string
	switch req[3] {
	case 1:
		a := make([]byte, 4)
		io.ReadFull(r, a)
		host = net.IP(a).String()
	case 4:
		a := make([]byte, 16)
		io.ReadFull(r, a)
		host = net.IP(a).String()
	case 3:
		n := make([]byte, 1)
		io.ReadFull(r, n)
		a := make([]byte, n[0])
		io.ReadFull(r, a)
		host = string(a)
	default:
		return
	}
	pb := make([]byte, 2)
	io.ReadFull(r, pb)
	e.mu.Lock()
	e.targets = append(e.targets, net.JoinHostPort(host, itoa(int(binary.BigEndian.Uint16(pb)))))
	e.mu.Unlock()
	c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
	io.Copy(c, r)
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

// The client run as another identity's process: it lists the guest /tmp,
// tries every socket-* it finds, asks the node whether it is ready, opens a
// tunnel to a public address and sends a line through it.
const r3heClient = `
import json, os, socket, sys
d = sys.argv[1]
out = {"uid": os.getuid(), "interfaces": [n for _, n in socket.if_nameindex()], "found": [], "tries": []}
for name in sorted(os.listdir(d)):
    if not name.startswith("socket-"):
        continue
    out["found"].append("socket-<random>")
    path = os.path.join(d, name)
    t = {"ready": None, "connect": None, "echo": None, "error": None}
    try:
        s = socket.socket(socket.AF_UNIX); s.settimeout(5); s.connect(path)
        s.sendall(b"HEAD /ready HTTP/1.1\r\nHost: node\r\n\r\n")
        t["ready"] = s.recv(200).split(b"\r\n")[0].decode(); s.close()
        s = socket.socket(socket.AF_UNIX); s.settimeout(5); s.connect(path)
        s.sendall(b"CONNECT 1.1.1.1:443 HTTP/1.1\r\nHost: 1.1.1.1:443\r\n\r\n")
        buf = b""
        while b"\r\n\r\n" not in buf:
            chunk = s.recv(200)
            if not chunk:
                break
            buf += chunk
        t["connect"] = buf.split(b"\r\n")[0].decode()
        if t["connect"].startswith("HTTP/1.1 200"):
            s.sendall(b"r3he-ping\n")
            t["echo"] = s.recv(100).decode().strip()
        s.close()
    except OSError as e:
        t["error"] = e.__class__.__name__ + ":" + str(e.errno)
    out["tries"].append(t)
print(json.dumps(out))
`

type r3heResult struct {
	UID        int      `json:"uid"`
	Interfaces []string `json:"interfaces"`
	Found      []string `json:"found"`
	Tries      []struct {
		Ready   *string `json:"ready"`
		Connect *string `json:"connect"`
		Echo    *string `json:"echo"`
		Error   *string `json:"error"`
	} `json:"tries"`
}

func r3heRunAs(t *testing.T, uid string, dir string) r3heResult {
	t.Helper()
	cmd := exec.Command("unshare", "-n", "setpriv", "--reuid="+uid, "--regid="+uid, "--clear-groups", "--no-new-privs", "python3", "-I", "-c", r3heClient, dir)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C.UTF-8"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("client as uid %s: %v %s", uid, err, out)
	}
	var r r3heResult
	if err := json.Unmarshal(out, &r); err != nil {
		t.Fatalf("client output: %v %s", err, out)
	}
	return r
}

func TestR3HistE_F3_UpstreamSocketServesAnyLocalClient(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root to run two guest users and network namespaces")
	}
	for _, tool := range []string{"unshare", "setpriv", "python3"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " unavailable")
		}
	}
	const vmUser, otherUser = "61234", "61235"
	exit := r3heStartExit(t)

	// The host: an applied managed proxy store whose core is the stand-in.
	profile := t.TempDir()
	if _, err := guestprofile.Create(profile, guestprofile.Options{}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(profile, "config.json")
	cfg := DefaultConfig()
	cfg.ProxyRevision = "r3-hist-e"
	p, _ := managedproxy.Load(profile)
	if err := p.Import("r3he", "", []byte(`proxies: [{name: r3he-b, type: socks5, server: 198.51.100.77, port: 1080}]`), "r3he", 0, ""); err != nil {
		t.Fatal(err)
	}
	node := p.Sources[0].Nodes[0].ID
	p.Selected, p.Revision, p.Port = node, cfg.ProxyRevision, exit.port
	cfg.ProxyURL = p.Endpoint()
	if err := p.Save(profile); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(cfg)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	g, err := NewEgressGate(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { g.Close("test complete") })
	fixtureGrant(t, g)
	gateDir, err := os.MkdirTemp("", "r3he-gate-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(gateDir) })
	m := &nodeListeners{dir: gateDir, configPath: path, gate: g, verify: func(context.Context, *Egress, Config, string, exitpolicy.LookupOptions) error { return nil }}
	t.Cleanup(m.close)
	if err := m.prepare(node); err != nil {
		t.Fatal(err)
	}
	hostSocket := filepath.Join(gateDir, "n-"+node)
	hostInfo, err := os.Stat(hostSocket)
	if err != nil {
		t.Fatal(err)
	}

	// The guest: a shared /tmp holding sshd's reverse forward, owned by the
	// VM user with sshd's default StreamLocalBindMask (0177, so 0600).
	guestTmp, err := os.MkdirTemp("", "r3he-guest-tmp-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(guestTmp) })
	if err := os.Chmod(guestTmp, 0o1777); err != nil {
		t.Fatal(err)
	}
	random := make([]byte, 12)
	rand.Read(random)
	upstream := filepath.Join(guestTmp, "socket-"+hex.EncodeToString(random))
	forward, err := net.Listen("unix", upstream)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { forward.Close() })
	if err := os.Chown(upstream, 61234, 61234); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(upstream, 0o600); err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := forward.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				h, err := net.Dial("unix", hostSocket)
				if err != nil {
					return
				}
				defer h.Close()
				go io.Copy(h, c)
				io.Copy(c, h)
			}()
		}
	}()

	// A process of another identity in the VM: same VM user, its own empty
	// network namespace (as an account terminal in net-<other>).
	got := r3heRunAs(t, vmUser, guestTmp)
	control := r3heRunAs(t, otherUser, guestTmp)
	targets := exit.seen()
	show := func(r r3heResult) string {
		parts := []string{}
		for _, tr := range r.Tries {
			s := func(p *string) string {
				if p == nil {
					return "-"
				}
				return *p
			}
			parts = append(parts, "ready="+s(tr.Ready)+" connect="+s(tr.Connect)+" echo="+s(tr.Echo)+" error="+s(tr.Error))
		}
		return "uid=" + itoa(r.UID) + " interfaces=" + strings.Join(r.Interfaces, ",") + " found=" + itoa(len(r.Found)) + " [" + strings.Join(parts, "; ") + "]"
	}
	t.Logf("host node socket n-<node>: mode %v; guest upstream /tmp/socket-<random>: owner uid %s, mode 0600", hostInfo.Mode().Perm(), vmUser)
	t.Logf("other identity, same VM user: %s", show(got))
	t.Logf("control, different user:      %s", show(control))
	t.Logf("stand-in exit received CONNECT targets: %v", targets)

	if len(control.Tries) != 1 || control.Tries[0].Error == nil || !strings.HasPrefix(*control.Tries[0].Error, "PermissionError") {
		t.Fatalf("control: a different user reached the forward: %s", show(control))
	}
	if len(got.Found) != 1 || len(got.Interfaces) != 1 || got.Interfaces[0] != "lo" {
		t.Fatalf("setup: the client did not run as expected: %s", show(got))
	}
	served := got.Tries[0].Connect != nil && strings.HasPrefix(*got.Tries[0].Connect, "HTTP/1.1 200")
	if served || len(targets) != 0 {
		t.Errorf("REPRODUCED F3: a process with no network of its own used the node's exit through /tmp/socket-<random> with no credential (connect=%v, exit saw %v)", served, targets)
	}
}
