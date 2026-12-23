package workbench

import (
	"bufio"
	"bytes"
	"context"
	"crypto/subtle"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"net"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"al.essio.dev/pkg/shellescape"
	"github.com/Lee-xeo/Claude-Cage/internal/cage"
	"github.com/Lee-xeo/Claude-Cage/internal/diagnostics"
	"github.com/Lee-xeo/Claude-Cage/internal/managedproxy"
)

//go:embed account-network.sh
var setupAccountNetwork string

//go:embed account-relay.py
var accountRelay string

type accountNetworkLink struct {
	pid    int
	node   string
	owner  string
	done   chan struct{}
	cancel context.CancelFunc
	// stopping marks a link whose relay was cancelled but has not exited
	// yet. It stays in the map (the done goroutine deletes it on exit) so
	// a later ensure waits for the ports instead of reusing a dying link
	// or racing a fresh relay onto them.
	stopping bool
}

// reusableLink returns the current link for key and whether ensure may
// reuse it as-is: same node, compatible owner, not stopping, not dead.
func (m *accountNetworks) reusableLink(key, node, owner string) (*accountNetworkLink, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	old := m.links[key]
	if old == nil || old.node != node || (old.owner != "" && old.owner != owner) || old.stopping {
		return old, false
	}
	select {
	case <-old.done:
		return old, false
	default:
		return old, true
	}
}

func (m *accountNetworks) markStopping(link *accountNetworkLink) {
	m.mu.Lock()
	link.stopping = true
	m.mu.Unlock()
}

type accountNetworks struct {
	mu    sync.Mutex
	links map[string]*accountNetworkLink
	lanes map[string]*accountNetworkLane
	// stopGen increments on every stop; ensure captures it under the
	// lane and refuses to install a link a concurrent stop targeted.
	stopGen map[string]uint64
}

type accountNetworkLane struct {
	sem  chan struct{}
	refs int
}

// acquireLane serializes ensure/stop/check per route key only: a slow
// ensure for one profile/account must not freeze unrelated keys (the
// old single mu held across prepare+SSH+25s ready wait did exactly
// that, including no-proxy profiles via linkActive/stop). Same-key
// stop stays in-lane so re-ensure cannot race the old relay's ports.
func (m *accountNetworks) acquireLane(ctx context.Context, key string) (func(), error) {
	m.mu.Lock()
	if m.lanes == nil {
		m.lanes = map[string]*accountNetworkLane{}
	}
	lane := m.lanes[key]
	if lane == nil {
		lane = &accountNetworkLane{sem: make(chan struct{}, 1)}
		lane.sem <- struct{}{}
		m.lanes[key] = lane
	}
	lane.refs++
	m.mu.Unlock()
	select {
	case <-lane.sem:
	case <-ctx.Done():
		m.mu.Lock()
		lane.refs--
		if lane.refs == 0 {
			delete(m.lanes, key)
		}
		m.mu.Unlock()
		return nil, ctx.Err()
	}
	return func() {
		lane.sem <- struct{}{}
		m.mu.Lock()
		lane.refs--
		if lane.refs == 0 {
			delete(m.lanes, key)
		}
		m.mu.Unlock()
	}, nil
}

var (
	errUnsupportedAccountNetwork = errors.New("当前环境不支持这个账号出口")
	errAccountRouteFailed        = errors.New("账号专属网络启动失败，已阻止回落到环境出口")
)

type accountRouteError struct {
	message string
	cause   error
}

func (e *accountRouteError) Error() string { return e.message }
func (e *accountRouteError) Unwrap() error { return e.cause }
func (e *accountRouteError) Is(target error) bool {
	return target == errAccountRouteFailed
}

type limitedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if rem := b.max - b.buf.Len(); rem > 0 {
		if len(p) > rem {
			b.buf.Write(p[:rem])
		} else {
			b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// accountNetworkBridge bridges an authenticated loopback TCP listener to a
// local Unix domain socket on Windows, where Win32-OpenSSH cannot dial local
// AF_UNIX sockets in -R reverse forwards. Every connection must present the
// per-link bearer token in Proxy-Authorization before any bytes reach target.
type accountNetworkBridge struct {
	ln    net.Listener
	token string
	mu    sync.Mutex
	conns map[net.Conn]struct{}
}

func startAccountNetworkBridge(target string) (*accountNetworkBridge, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	b := &accountNetworkBridge{
		ln:    ln,
		token: randomToken(),
		conns: map[net.Conn]struct{}{},
	}
	go b.serve(target)
	return b, nil
}

func (b *accountNetworkBridge) addr() string { return b.ln.Addr().String() }

func (b *accountNetworkBridge) close() {
	_ = b.ln.Close()
	b.mu.Lock()
	for c := range b.conns {
		_ = c.Close()
	}
	b.mu.Unlock()
}

func (b *accountNetworkBridge) track(c net.Conn) {
	b.mu.Lock()
	b.conns[c] = struct{}{}
	b.mu.Unlock()
}

func (b *accountNetworkBridge) untrack(c net.Conn) {
	b.mu.Lock()
	delete(b.conns, c)
	b.mu.Unlock()
}

func (b *accountNetworkBridge) serve(target string) {
	for {
		client, err := b.ln.Accept()
		if err != nil {
			return
		}
		b.track(client)
		go func(c net.Conn) {
			defer func() {
				b.untrack(c)
				_ = c.Close()
			}()
			b.handle(c, target)
		}(client)
	}
}

func (b *accountNetworkBridge) handle(client net.Conn, target string) {
	_ = client.SetReadDeadline(time.Now().Add(5 * time.Second))
	reader := bufio.NewReaderSize(client, 8192)
	var cleaned bytes.Buffer
	total := 0
	authorized := false
	wantHeader := "Bearer " + b.token
	for i := 0; ; i++ {
		line, err := reader.ReadSlice('\n')
		if err != nil {
			return
		}
		total += len(line)
		if total > 4096 {
			return
		}
		trimmed := strings.TrimRight(string(line), "\r\n")
		if trimmed == "" {
			cleaned.Write(line)
			break
		}
		if i > 0 {
			if colon := strings.IndexByte(trimmed, ':'); colon > 0 && strings.EqualFold(strings.TrimSpace(trimmed[:colon]), "Proxy-Authorization") {
				got := strings.TrimSpace(trimmed[colon+1:])
				if subtle.ConstantTimeCompare([]byte(got), []byte(wantHeader)) == 1 {
					authorized = true
				}
				continue
			}
		}
		cleaned.Write(line)
	}
	if !authorized {
		_, _ = client.Write([]byte("HTTP/1.1 403 Forbidden\r\nConnection: close\r\n\r\n"))
		return
	}
	_ = client.SetReadDeadline(time.Time{})
	upstream, err := net.DialTimeout("unix", target, 5*time.Second)
	if err != nil {
		_, _ = client.Write([]byte("HTTP/1.1 502 Bad Gateway\r\nConnection: close\r\n\r\n"))
		return
	}
	b.track(upstream)
	defer func() {
		b.untrack(upstream)
		_ = upstream.Close()
	}()
	if _, err := upstream.Write(cleaned.Bytes()); err != nil {
		return
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = io.Copy(upstream, reader)
		if cw, ok := upstream.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		}
	}()
	_, _ = io.Copy(client, upstream)
	if cw, ok := client.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
	}
	<-done
}

// Guest profile IDs can outlive registry IDs after recovery. The default
// profile can represent different subscriptions, so match its known subject.
func (s *Server) boundGuestAccount(id, subject string) (*claudeAccount, error) {
	// Recovery can already hold the account mutex. The registry is replaced atomically.
	list, err := s.loadClaudeAccounts()
	if err != nil {
		return nil, err
	}
	if id != "" && id == list.PendingLogin && list.PendingProxyNode != "" {
		if !s.accountDesktopsSupported() {
			return nil, errUnsupportedAccountNetwork
		}
		return &claudeAccount{ID: id, ProxyNodeID: list.PendingProxyNode}, nil
	}
	for i := range list.Accounts {
		a := &list.Accounts[i]
		if a.guestID() == id && a.ProxyNodeID != "" && (id != "default" || subject == "" || claudeIdentityHash(a.Email, a.Organization) == subject) {
			if !s.accountDesktopsSupported() {
				return nil, errUnsupportedAccountNetwork
			}
			return a, nil
		}
	}
	return nil, nil
}

func (s *Server) ensureAccountNetwork(ctx context.Context, id, node string) error {
	return s.ensureAccountNetworkKind(ctx, id, node, "account")
}

// routeKey namespaces profile routes (prof-<id>) away from account routes
// (bare <id>, the pre-existing namespace persisted in guest units/markers),
// so a same-id account and profile each keep their own egress link/netns.
func routeKey(owner, id string) string {
	if owner == "profile" {
		return "prof-" + id
	}
	return id
}

func (s *Server) ensureAccountNetworkKind(ctx context.Context, id, node, owner string) error {
	key := routeKey(owner, id)
	if !validClaudeID(id) || !validClaudeID(node) || !s.accountDesktopsSupported() {
		return errUnsupportedAccountNetwork
	}
	if err := s.validateAccountNode(node); err != nil {
		return err
	}
	m := &s.accountNetworks
	releaseLane, err := m.acquireLane(ctx, key)
	if err != nil {
		return err
	}
	defer releaseLane()
	m.mu.Lock()
	ensureGen := m.stopGen[key]
	m.mu.Unlock()
	gate, err := cage.OpenGateClient(s.instanceDir())
	if err != nil {
		return err
	}
	target, err := gate.PrepareAccountNode(ctx, node)
	if err != nil {
		diagnostics.Log("warn", "account-network", fmt.Sprintf("prepare node failed err=%v", err))
		return &accountRouteError{
			message: "账号节点尚未就绪，请更新 Cage 环境并应用代理配置",
			cause:   err,
		}
	}
	// Prepare ran above even for a reusable link: refresh() may have
	// dropped the gate-side route listener, and skipping prepare left
	// the profile permanently fake-alive. Prepare is idempotent when
	// the revision is unchanged.
	if _, reusable := m.reusableLink(key, node, owner); reusable {
		return nil
	}
	m.mu.Lock()
	old := m.links[key]
	m.mu.Unlock()
	if old != nil {
		select {
		case <-old.done:
		default:
			if old.owner != "" && old.owner != owner {
				return errors.New("该出口标识正被另一类环境使用，已拒绝共用")
			}
			m.markStopping(old)
			old.cancel()
			// Hard bound: a wedged relay must not pin the lane forever
			// for lifetime-ctx callers.
			select {
			case <-old.done:
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(10 * time.Second):
				return errors.New("旧出口通道未能及时停止，请重试")
			}
		}
	}
	ns := "net-" + key
	remote := "/tmp/socket-" + randomToken()[:24]
	forwardTarget := target
	relayFlags := ""
	var bridge *accountNetworkBridge
	if runtime.GOOS == "windows" {
		bridge, err = startAccountNetworkBridge(target)
		if err != nil {
			diagnostics.Log("warn", "account-network", fmt.Sprintf("windows bridge listen failed err=%v", err))
			return &accountRouteError{
				message: "账号专属网络本地中继启动失败，已阻止回落到环境出口",
				cause:   err,
			}
		}
		forwardTarget = bridge.addr()
		relayFlags = " --stdin-auth"
	}
	relayArgs := remote + " /run/account-routes/" + key + "/browser.sock " + hostToolsSocket + " " + strconv.Itoa(hostToolsPort) + relayFlags
	cmdline := "set -eu; sudo /bin/bash -c " + shellescape.Quote(setupAccountNetwork) + " -- " + key +
		"; exec sudo ip netns exec " + ns + " setpriv --reuid=\"$(id -u)\" --regid=\"$(id -g)\" --init-groups python3 -I -c " + shellescape.Quote(accountRelay) + " " + relayArgs
	life, cancel := context.WithCancel(s.lifetimeContext())
	cmd := s.sshCommandWithForwarding(life, "-T", "-o", "ExitOnForwardFailure=yes", "-R", remote+":"+forwardTarget, s.sshTarget(), "--", "/bin/bash -c "+shellescape.Quote(cmdline))
	stderr := &limitedBuffer{max: 2048}
	cmd.Stderr = stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		if bridge != nil {
			bridge.close()
		}
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		cancel()
		if bridge != nil {
			bridge.close()
		}
		return err
	}
	startedAt := time.Now()
	if err = cmd.Start(); err != nil {
		cancel()
		in.Close()
		if bridge != nil {
			bridge.close()
		}
		diagnostics.Log("warn", "account-network", fmt.Sprintf("ssh start failed err=%v", err))
		return &accountRouteError{
			message: "账号专属网络启动失败，已阻止回落到环境出口",
			cause:   err,
		}
	}
	if bridge != nil {
		if _, writeErr := io.WriteString(in, bridge.token+"\n"); writeErr != nil {
			cancel()
			in.Close()
			bridge.close()
			_ = cmd.Wait()
			diagnostics.Log("warn", "account-network", fmt.Sprintf("relay auth write failed err=%v", writeErr))
			return &accountRouteError{
				message: "账号专属网络启动失败，已阻止回落到环境出口",
				cause:   writeErr,
			}
		}
	}
	link := &accountNetworkLink{node: node, owner: owner, done: make(chan struct{}), cancel: cancel}
	type readySignal struct {
		pid     int
		readErr error
	}
	ready := make(chan readySignal, 1)
	waitDone := make(chan error, 1)
	go func() {
		reader := bufio.NewReader(out)
		line, readErr := reader.ReadString('\n')
		prefix, ok := strings.CutPrefix(strings.TrimSpace(line), "ready ")
		pid := 0
		if ok {
			pid, _ = strconv.Atoi(prefix)
		}
		ready <- readySignal{pid: pid, readErr: readErr}
		io.Copy(io.Discard, reader)
		waitErr := cmd.Wait()
		waitDone <- waitErr
		in.Close()
		cancel()
		if bridge != nil {
			bridge.close()
		}
		close(link.done)
		m.mu.Lock()
		if m.links[key] == link {
			delete(m.links, key)
		}
		m.mu.Unlock()
	}()
	timer := time.NewTimer(25 * time.Second)
	defer timer.Stop()
	var failStage string
	var cause error
	select {
	case sig := <-ready:
		if sig.pid > 0 {
			select {
			case <-link.done:
				failStage = "handshake"
				cause = errors.New("relay exited immediately after ready")
				break
			default:
			}
			if failStage != "" {
				break
			}
			link.pid = sig.pid
			m.mu.Lock()
			if m.stopGen[key] != ensureGen {
				// A stop raced this ensure and already returned (or is
				// queued): installing would leak the egress link.
				link.stopping = true
				if m.links == nil {
					m.links = map[string]*accountNetworkLink{}
				}
				if m.links[key] == nil {
					m.links[key] = link
				}
				m.mu.Unlock()
				cancel()
				return errors.New("account network stopped during ensure")
			}
			if m.links == nil {
				m.links = map[string]*accountNetworkLink{}
			}
			m.links[key] = link
			m.mu.Unlock()
			return nil
		}
		failStage = "handshake"
		cause = sig.readErr
	case <-ctx.Done():
		failStage = "canceled"
		cause = ctx.Err()
	case <-timer.C:
		failStage = "timeout"
		cause = context.DeadlineExceeded
	}
	m.markStopping(link)
	m.mu.Lock()
	if m.links == nil {
		m.links = map[string]*accountNetworkLink{}
	}
	if m.links[key] == nil {
		m.links[key] = link
	}
	m.mu.Unlock()
	cancel()
	in.Close()
	if bridge != nil {
		bridge.close()
	}
	var waitErr error
	select {
	case waitErr = <-waitDone:
	case <-time.After(1 * time.Second):
	}
	exitCode := -1
	var exitErr *exec.ExitError
	if errors.As(waitErr, &exitErr) {
		exitCode = exitErr.ExitCode()
	}
	if cause == nil {
		cause = waitErr
	}
	stderrSummary := sanitizeAccountNetworkStderr(stderr.String())
	diagnostics.Log("warn", "account-network", fmt.Sprintf(
		"stage=%s elapsed_ms=%d exit=%d err=%v stderr=%q",
		failStage, time.Since(startedAt).Milliseconds(), exitCode, cause, stderrSummary,
	))
	msg := "账号专属网络启动失败，已阻止回落到环境出口"
	switch failStage {
	case "timeout":
		msg += "（等待客机专属通道就绪超时）"
	case "canceled":
		msg += "（请求已取消）"
	default:
		if exitCode >= 0 {
			msg += fmt.Sprintf("（SSH 通道退出码 %d）", exitCode)
		}
	}
	return &accountRouteError{message: msg, cause: cause}
}

func sanitizeAccountNetworkStderr(raw string) string {
	lines := strings.FieldsFunc(raw, func(r rune) bool { return r == '\r' || r == '\n' })
	var kept []string
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		// Keep short diagnostic lines; avoid echoing full filesystem paths or tokens.
		if len(line) > 160 {
			line = line[:160] + "..."
		}
		kept = append(kept, line)
		if len(kept) >= 4 {
			break
		}
	}
	return strings.Join(kept, " | ")
}

func (s *Server) accountForRoute(id string) (claudeAccount, error) {
	if id == "" {
		return claudeAccount{}, nil
	}
	s.claudeAccounts.mu.Lock()
	defer s.claudeAccounts.mu.Unlock()
	list, err := s.loadClaudeAccounts()
	if err != nil {
		return claudeAccount{}, err
	}
	a := list.find(id)
	if a == nil {
		if list.PendingLogin != id {
			return claudeAccount{}, errors.New("账号记录已变化，请重新选择账号")
		}
		return claudeAccount{ID: id, ProxyNodeID: list.PendingProxyNode}, nil
	}
	return *a, nil
}

// Namespace entry happens outside the interactive shell and the Claude runner,
// preserving PTYs, supervision and the official CLI's complete process tree.
func (s *Server) routeAccountCommand(ctx context.Context, id, command string) (string, error) {
	a, err := s.accountForRoute(id)
	if err != nil {
		return "", err
	}
	if a.BrowserProfile {
		command = "export LOGIN_OWNER=" + a.DesktopInstanceID + " ACCOUNT_BROWSER=" + accountBrowserOpener + "; " + command
	} else if a.Source != "" {
		command = "export LOGIN_OWNER=" + a.ID + "; " + command
	}
	if a.ProxyNodeID == "" {
		return command, nil
	}
	return s.routeSelected(ctx, a, command)
}

func (s *Server) routeSelected(ctx context.Context, a claudeAccount, command string) (string, error) {
	if err := s.ensureAccountNetwork(ctx, a.ID, a.ProxyNodeID); err != nil {
		return "", err
	}
	opener := "/usr/local/lib/account-routes/" + a.ID + "/open"
	regionExports, setup := "", ""
	if tz, _ := s.accountRegionOverrides(a.ProxyNodeID); tz != "" {
		regionExports = " TZ=" + shellescape.Quote(tz)
		setup = accountTimezoneEnvironment(tz)
	}
	return wrapAccountNamespace("ip netns exec net-"+a.ID+" unshare -m", setup, "export ACCOUNT_BROWSER="+opener+" BROWSER="+opener+regionExports+"; "+command), nil
}

// Every login shell resets TZ from the guest environment file. Inside the
// account's private mount namespace that file is replaced by a copy carrying
// the node timezone, so nested login shells and tmux windows keep it without
// another variable in the user's environment. A failure keeps the
// environment's timezone rather than blocking the command.
func accountTimezoneEnvironment(tz string) string {
	return `environment=/etc/workbench/environment
if [ ! -f "$environment" ] && [ -f /etc/claude-cage/environment ]; then
  environment=/etc/claude-cage/environment
fi
if [ -f "$environment" ] && account_environment=$(mktemp /run/account-environment.XXXXXX); then
  { grep -v '^TZ=' "$environment" || [ $? -eq 1 ]; } >"$account_environment" &&
    printf 'TZ=%s\n' ` + shellescape.Quote(tz) + ` >>"$account_environment" &&
    chown --reference="$environment" "$account_environment" &&
    chmod --reference="$environment" "$account_environment" &&
    mount --bind "$account_environment" "$environment" || true
  rm -f "$account_environment"
fi
unset environment account_environment`
}

// Each of these reaches a service that resolves names or starts programs
// outside the account's network namespace: the host resolvers, the system and
// user buses, the user's service manager and container engines. The browser
// sockets of every account's route stay out of reach as well; nothing inside a
// namespace uses them.
//
// The masks keep ordinary programs on the account's own exit. They do not stop
// a program that sets out to leave: it runs as the same Linux user as programs
// outside, so it can find the unmasked sockets through /proc/<pid>/root of one
// of them, or change a file such as ~/.bashrc that a shell outside runs later.
// Closing that needs a separate Linux user for each account.
//
// A mask over a single socket also ends when the service outside creates that
// socket again, and one that does not exist yet cannot be masked. The user's
// runtime folder is therefore replaced as a whole, and commands with an exit
// of their own leave the container engines' groups as well. The resolvers and
// the system bus have no such second barrier.
const accountNamespaceMaskSockets = `set -eu
mount --make-rprivate /
for endpoint in /run/systemd/resolve/io.systemd.Resolve /run/nscd/socket /run/dbus/system_bus_socket \
    /run/docker.sock /var/run/docker.sock /run/podman/podman.sock; do
  if [ -S "$endpoint" ]; then mount --bind /dev/null "$endpoint"; fi
done
if [ -n "${SUDO_UID:-}" ] && [ -d "/run/user/$SUDO_UID" ] &&
    ! mount -t tmpfs -o "mode=0700,uid=$SUDO_UID,gid=${SUDO_GID:-$SUDO_UID},size=10%" tmpfs "/run/user/$SUDO_UID"; then
  for endpoint in "/run/user/$SUDO_UID/bus" "/run/user/$SUDO_UID/systemd/private" \
      "/run/user/$SUDO_UID/docker.sock" "/run/user/$SUDO_UID/podman/podman.sock"; do
    if [ -S "$endpoint" ]; then mount --bind /dev/null "$endpoint"; fi
  done
fi
if [ -d /run/account-routes ]; then mount -t tmpfs -o mode=0755,size=16k tmpfs /run/account-routes; fi`

// Root on the container engine's side of its socket is outside the namespace.
// Without the group, a socket the masks do not cover refuses the command, and
// no-new-privs keeps it from joining the group again.
const accountNamespaceGroups = `account_groups=
for gid in $(id -G -- "$SUDO_USER"); do
  case "$(getent group "$gid" | cut -d: -f1)" in
    docker|podman) ;;
    *) account_groups="${account_groups:+$account_groups,}$gid" ;;
  esac
done`

const accountNamespaceRunPayload = `script=$ROUTE_COMMAND; unset ROUTE_COMMAND SUDO_COMMAND SUDO_UID SUDO_GID SUDO_USER; exec /bin/bash -c "$script"`

// No shell supplied by the caller runs before setpriv drops root privileges.
// Used for persistent root-owned account namespaces (`ip netns exec net-<id>`)
// which inherently require passwordless sudo / CAP_SYS_ADMIN in the guest.
// setup runs as root inside the new namespace before privileges are dropped.
func wrapAccountNamespace(namespace, setup, command string) string {
	if setup != "" {
		setup += "\n"
	}
	// no-new-privs keeps sudo and setuid programs started in the namespace from
	// leaving it, as NoNewPrivileges does for account desktops. A program that
	// reaches a service outside is not bound by it; see the masks above.
	enter := accountNamespaceMaskSockets + "\n" + setup + accountNamespaceGroups + "\n" + `exec setpriv --reuid="$SUDO_UID" --regid="$SUDO_GID" --groups="${account_groups:-$SUDO_GID}" --no-new-privs /bin/bash -c '` + accountNamespaceRunPayload + `'`
	return "exec env ROUTE_COMMAND=" + shellescape.Quote(command) + " sudo -n --preserve-env=ROUTE_COMMAND,HOME,USER,LOGNAME,TERM " + namespace + " /bin/bash -c " + shellescape.Quote(enter)
}

// wrapOfflineAccountNamespace isolates local identity discovery in an empty
// network namespace and private mount namespace (masking host resolver/IPC
// sockets) without sending traffic. It prefers privileged `unshare -nm`
// (dropping back to the invoking UID via setpriv) when available, and falls
// back to unprivileged `unshare -Urnm` without setpriv in non-root guests
// where `unshare -nm` returns EPERM (#814). It never falls back to running
// unisolated.
func wrapOfflineAccountNamespace(command string) string {
	enterPrivileged := accountNamespaceMaskSockets + "\n" + `exec setpriv --reuid="$SUDO_UID" --regid="$SUDO_GID" --init-groups /bin/bash -c '` + accountNamespaceRunPayload + `'`
	enterDirect := accountNamespaceMaskSockets + "\n" + accountNamespaceRunPayload
	probePrivileged := `set -eu; mount --make-rprivate /; exec setpriv --reuid="$SUDO_UID" --regid="$SUDO_GID" --init-groups true`
	return "ROUTE_COMMAND=" + shellescape.Quote(command) + "; export ROUTE_COMMAND\n" +
		"if [ \"$(id -u)\" -eq 0 ] && unshare -nm /bin/bash -c 'set -eu; mount --make-rprivate /' 2>/dev/null; then\n" +
		"  exec unshare -nm /bin/bash -c " + shellescape.Quote(enterDirect) + "\n" +
		"fi\n" +
		"if command -v sudo >/dev/null 2>&1 && sudo -n --preserve-env=ROUTE_COMMAND,HOME,USER,LOGNAME,TERM unshare -nm /bin/bash -c " + shellescape.Quote(probePrivileged) + " 2>/dev/null; then\n" +
		"  exec sudo -n --preserve-env=ROUTE_COMMAND,HOME,USER,LOGNAME,TERM unshare -nm /bin/bash -c " + shellescape.Quote(enterPrivileged) + "\n" +
		"fi\n" +
		"exec unshare -Urnm /bin/bash -c " + shellescape.Quote(enterDirect)
}

func (s *Server) setLoginDraftNode(id, node string) error {
	m := &s.claudeAccounts
	m.mu.Lock()
	defer m.mu.Unlock()
	list, err := s.loadClaudeAccounts()
	if err != nil {
		return err
	}
	if id == "" || list.PendingLogin != id {
		return errors.New("新增账号授权已结束，请刷新")
	}
	if node != "" {
		if err := s.validateAccountNode(node); err != nil {
			return err
		}
	}
	if node == list.PendingProxyNode {
		return nil
	}
	if s.claudeLoginActive(id) {
		return errors.New("已有授权正在进行，请先完成或取消")
	}
	oldNode := list.PendingProxyNode
	if oldNode != "" && node == "" && s.accountDesktopsSupported() && s.vmRunning() {
		// As for a bound account: back on the shared network, the
		// sign-in's namespace would keep its links on the old exit.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := s.checkAccountNetworkIdle(ctx, id, "无法确认账号进程状态，暂未更改出口", "该账号仍有后台进程，请结束后再切换出口"); err != nil {
			return err
		}
		if err := s.dropAccountNetwork(ctx, id); err != nil {
			return errors.New("无法移除该账号的专属网络，暂未更改出口")
		}
	}
	list.PendingProxyNode = node
	if err := s.saveClaudeAccounts(list); err != nil {
		return err
	}
	if oldNode != "" {
		s.stopAccountNetworkLink(id)
	}
	return nil
}

func (s *Server) validateAccountNode(node string) error {
	store, err := managedproxy.Load(s.profile)
	if err != nil {
		// Load errors embed host filesystem paths; never return them to
		// the frontend. The raw error stays in the diagnostic log.
		diagnostics.Log("warn", "account-network", fmt.Sprintf("validate node load failed err=%v", err))
		return errors.New("代理节点配置未能读取，请重试")
	}
	if !validClaudeID(node) {
		return errors.New("代理节点无效，请重新选择")
	}
	if _, err = store.NodeEndpoint(node); err != nil {
		if errors.Is(err, managedproxy.ErrLocalProxyNode) {
			return err
		}
		diagnostics.Log("warn", "account-network", fmt.Sprintf("validate node endpoint failed err=%v", err))
		return errors.New("代理节点无效，请重新选择")
	}
	return nil
}

// The caller holds the operation and account locks, also used by terminal admission.
func (s *Server) setAccountNode(list *claudeAccountList, in claudeAccountInput) error {
	a := list.find(in.ID)
	if a == nil || in.Action != "update" || !s.accountDesktopsSupported() {
		return errors.New("当前环境不支持账号出口")
	}
	node := *in.ProxyNodeID
	if node != "" {
		if err := s.validateAccountNode(node); err != nil {
			return err
		}
	}
	if node == a.ProxyNodeID && !a.DesktopDedicatedNetwork {
		return nil
	}
	for _, t := range s.terminals.snapshot() {
		if t["claude_account_id"] == a.ID && t["closed"] == false {
			return errors.New("请先关闭该账号的终端，再切换出口")
		}
	}
	if s.mobileCLI.activeAccounts()[a.ID] > 0 {
		return errors.New("请等待该账号的手机任务结束后再切换出口")
	}
	if s.vmRunning() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		stopped, err := s.accountDesktopsStopped(ctx, list, a)
		if err != nil {
			return errors.New("无法确认账号 Desktop 状态，暂未更改出口")
		}
		if !stopped {
			if a.BrowserProfile {
				return errors.New("请先关闭账号浏览器和 Desktop。")
			}
			return errors.New("请先关闭该账号的 Desktop，再切换出口")
		}
		if a.ProxyNodeID != "" {
			if err := s.checkAccountNetworkIdle(ctx, a.ID, "无法确认账号进程状态，暂未更改出口", "该账号仍有后台进程，请结束后再切换出口"); err != nil {
				return err
			}
			if node == "" {
				// The guest's desktop opener takes an existing namespace as the
				// account still having its own exit and keeps sending its
				// sign-in there. Without a node the account is back on the
				// shared network, so the old relay and namespace must go.
				if err := s.dropAccountNetwork(ctx, a.ID); err != nil {
					return errors.New("无法移除该账号的专属网络，暂未更改出口")
				}
			}
		}
	}
	oldNode := a.ProxyNodeID
	a.ProxyNodeID = node
	a.DesktopDedicatedNetwork = false
	if oldNode != "" && oldNode != node {
		// Caller saves after; idle was verified above, tear the old
		// egress down now instead of leaking relay+netns indefinitely
		// (profile update already did this; account side was missing).
		s.stopAccountNetworkLink(a.ID)
	}
	return nil
}

func (s *Server) accountDesktopsStopped(ctx context.Context, list *claudeAccountList, a *claudeAccount) (bool, error) {
	id := a.DesktopInstanceID
	if id == "" {
		id = a.ID // Directories created by earlier workbenches.
	}
	units := []string{"desktop-" + id + ".service"}
	if id == "default" {
		units[0] = "desktop-session.service"
	} else if list.RestoredDefault != nil && list.RestoredDefault.AccountID == a.ID {
		units = append(units, "desktop-session.service")
	}
	for _, unit := range units {
		state, err := s.guest(ctx, "systemctl show --property=ActiveState --value "+unit)
		if err != nil {
			return false, err
		}
		switch strings.TrimSpace(string(state)) {
		case "inactive", "failed":
		default:
			return false, nil
		}
	}
	return true, nil
}

func (s *Server) checkAccountNetworkIdle(ctx context.Context, id, probeErrMsg, busyErrMsg string) error {
	m := &s.accountNetworks
	// In-lane: check must observe ensure settled, else a concurrent
	// ensure can install a link after the idle verdict (stale pass).
	releaseLane, err := m.acquireLane(ctx, id)
	if err != nil {
		return errors.New(probeErrMsg)
	}
	defer releaseLane()
	m.mu.Lock()
	relayPID := 0
	if link := m.links[id]; link != nil && !link.stopping {
		// A stopping link's relay is dying; exempting its pid let idle
		// checks pass while the relay still held the namespace.
		select {
		case <-link.done:
		default:
			relayPID = link.pid
		}
	}
	m.mu.Unlock()
	ns := "net-" + id
	pids, err := s.guest(ctx, "if test -e /run/netns/"+ns+"; then sudo ip netns pids "+ns+"; fi")
	if err != nil {
		return errors.New(probeErrMsg)
	}
	for _, pid := range strings.Fields(string(pids)) {
		if pid != strconv.Itoa(relayPID) {
			return errors.New(busyErrMsg)
		}
	}
	return nil
}

func (s *Server) dropAccountNetwork(ctx context.Context, id string) error {
	return s.dropAccountNetworkKind(ctx, id, "account")
}

// Hold the same per-route lane as ensure until the guest removes the
// namespace. An account and a profile can have identical raw IDs.
func (s *Server) dropAccountNetworkKind(ctx context.Context, id, owner string) error {
	if !validClaudeID(id) || (owner != "account" && owner != "profile") {
		return errUnsupportedAccountNetwork
	}
	key := routeKey(owner, id)
	m := &s.accountNetworks
	releaseLane, err := m.acquireLane(ctx, key)
	if err != nil {
		return err
	}
	defer releaseLane()
	m.mu.Lock()
	link := m.links[key]
	if link != nil {
		if link.owner != "" && link.owner != owner {
			m.mu.Unlock()
			return errUnsupportedAccountNetwork
		}
		link.stopping = true
	}
	m.mu.Unlock()
	if link != nil {
		if link.cancel != nil {
			link.cancel()
		}
		if link.done != nil {
			select {
			case <-link.done:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		m.mu.Lock()
		if m.links[key] == link {
			delete(m.links, key)
		}
		m.mu.Unlock()
	}
	ns := "net-" + key
	_, err = s.guest(ctx, "if test -e /run/netns/"+ns+"; then sudo ip netns del "+ns+"; fi")
	return err
}

// dropLeftoverAccountNetworks removes the namespaces of accounts that have no
// exit of their own. Controllers before this one left them behind when an exit
// was cleared, and a component update keeps the environment running, so the
// updated opener would refuse those accounts' links until a restart. One still
// in use, or one the guest does not remove, stays until then.
func (s *Server) dropLeftoverAccountNetworks(parent context.Context) {
	if !s.accountDesktopsSupported() || !s.vmRunning() {
		return
	}
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	found, err := s.guest(ctx, "for entry in /run/netns/net-*; do if test -e \"$entry\"; then echo \"${entry##*/net-}\"; fi; done")
	if err != nil {
		diagnostics.Log("warn", "account-network", fmt.Sprintf("list namespaces failed err=%v", err))
		return
	}
	left := strings.Fields(string(found))
	if len(left) == 0 {
		return
	}
	s.claudeAccounts.mu.Lock()
	defer s.claudeAccounts.mu.Unlock()
	list, err := s.loadClaudeAccounts()
	if err != nil {
		return
	}
	for _, id := range left {
		a := list.find(id)
		if a == nil || a.ProxyNodeID != "" {
			continue
		}
		err := s.checkAccountNetworkIdle(ctx, id, "namespace state unknown", "namespace in use")
		if err == nil {
			err = s.dropAccountNetwork(ctx, id)
		}
		if err != nil {
			diagnostics.Log("warn", "account-network", fmt.Sprintf("leftover namespace kept err=%v", err))
		}
	}
}

func (s *Server) stopAccountNetworkLink(id string) {
	s.stopAccountNetworkLinkKind(id, "account")
}

func (s *Server) stopAccountNetworkLinkKind(id, owner string) {
	m := &s.accountNetworks
	key := routeKey(owner, id)
	// Mark stopping and cancel before queueing for the lane: callers
	// often hold the accounts lock, and an unbounded lane wait behind
	// queued ensures froze the whole account table. Cancellation does
	// not need the lane; the lane only confirms port drain, bounded.
	m.mu.Lock()
	if m.stopGen == nil {
		m.stopGen = map[string]uint64{}
	}
	m.stopGen[key]++
	link := m.links[key]
	if link != nil && link.owner != "" && link.owner != owner {
		link = nil // never tear down the other owner's link
	} else if link != nil {
		// Keep the entry until done closes (its goroutine deletes it):
		// deleting now let an immediate re-ensure race the dying
		// relay's ports after the bounded wait below timed out.
		link.stopping = true
	}
	m.mu.Unlock()
	if link != nil && link.cancel != nil {
		link.cancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	releaseLane, err := m.acquireLane(ctx, key)
	if err != nil {
		// Link already cancelling; a later ensure waits on its done
		// (bounded) before reusing ports.
		return
	}
	defer releaseLane()
	// Re-read: ensure may have installed a fresh link while stop
	// waited for the lane; cancelling only the snapshot leaked it.
	m.mu.Lock()
	var fresh *accountNetworkLink
	if cur := m.links[key]; cur != nil && cur != link && (cur.owner == "" || cur.owner == owner) {
		cur.stopping = true
		fresh = cur
	}
	m.mu.Unlock()
	if fresh != nil && fresh.cancel != nil {
		fresh.cancel()
		if link == nil {
			link = fresh
		}
	}
	if link != nil && link.done != nil {
		select {
		case <-link.done:
		case <-time.After(3 * time.Second):
		}
	}
}
