package workbench

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"

	"github.com/Lee-xeo/Claude-Cage/internal/remotehost"
)

// The desktop listener has no localAccount. An authenticated controller keeps
// this response open for exactly one unlock epoch. A closed stream, controller
// disconnect, or changed selection ends the corresponding desktop request.
const gatewayEpochHeader = "X-Cage-Access-Epoch"

// The internal epoch check authenticates the gateway itself, but may only
// grant access within the original caller's view of the account.
const gatewayBrowserHeader = "X-Cage-Browser-View"

type gatewayEpochKey struct{}

func (s *Server) gatewayAccess(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || s.account == nil || !s.hasPluginControlView(r) || requestInitiator(r) == jobInitiatorAgent {
		http.Error(w, "需要桌面控制器授权", http.StatusForbidden)
		return
	}
	epoch, _ := r.Context().Value(accountEpochKey{}).(context.Context)
	s.account.mu.Lock()
	desktopOnly := s.account.trustedSession && r.Header.Get(gatewayBrowserHeader) == "1"
	if desktopOnly || epoch == nil || epoch != s.account.epoch || epoch.Err() != nil || len(s.account.key) != 32 || s.account.vaultLease == "" {
		s.account.mu.Unlock()
		http.Error(w, "账户已锁定", http.StatusLocked)
		return
	}
	// Only an opaque identifier crosses the process boundary. The vault
	// lease itself stays in the controller and the identifier grants no access.
	marker := sha256.Sum256([]byte("desktop access epoch\x00" + s.account.vaultLease))
	s.account.mu.Unlock()
	w.Header().Set(gatewayEpochHeader, hex.EncodeToString(marker[:]))
	w.Header().Set("Content-Type", "text/plain")
	if err := http.NewResponseController(w).Flush(); err != nil {
		return
	}
	<-r.Context().Done()
}

func (s *Server) enforceGatewayAccess(w http.ResponseWriter, r *http.Request, session *remotehost.Session) (*http.Request, func(), bool) {
	if session == nil && s.remote != nil {
		id := requestConnection(r)
		if id == "" {
			id = s.remote.context().ConnectionID
		}
		if desktop := s.remote.desktop; desktop != nil {
			session, _, _ = desktop.acquire(id)
		} else if s.remote.isRemote() {
			session, _ = s.remote.manager.Acquire(id)
		}
	}
	if session == nil || session.Client == nil || session.Context == nil || session.Context.Err() != nil {
		http.Error(w, "请先连接当前工作环境", http.StatusConflict)
		return r, nil, true
	}
	ctx, cancel := context.WithCancel(r.Context())
	stop := context.AfterFunc(session.Context, cancel)
	cleanup := func() { stop(); cancel() }
	// Do not forward any window cookies or headers. The selected controller
	// session owns its own cookie jar and rejects redirects.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, session.Origin+"/api/gateway-access", nil)
	var resp *http.Response
	if err == nil {
		if s.remote != nil && s.remote.desktop != nil && !s.hasTrustedView(r) {
			req.Header.Set(gatewayBrowserHeader, "1")
		}
		resp, err = session.Client.Do(req)
	}
	if err != nil {
		cleanup()
		http.Error(w, "无法确认当前账户状态，请重新连接", http.StatusServiceUnavailable)
		return r, nil, true
	}
	marker := resp.Header.Get(gatewayEpochHeader)
	decoded, err := hex.DecodeString(marker)
	if resp.StatusCode != http.StatusOK || err != nil || len(decoded) != sha256.Size || resp.ContentLength == 0 || ctx.Err() != nil {
		cleanup()
		resp.Body.Close()
		if resp.StatusCode == http.StatusLocked {
			http.Error(w, "账户已锁定，请先登录", http.StatusLocked)
		} else {
			http.Error(w, "无法确认账户状态，请更新并重新连接控制器", http.StatusServiceUnavailable)
		}
		return r, nil, true
	}
	go func() {
		defer resp.Body.Close()
		var one [1]byte
		_, _ = resp.Body.Read(one[:])
		cancel()
	}()
	return r.WithContext(context.WithValue(ctx, gatewayEpochKey{}, marker)), cleanup, false
}
