package workbench

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"al.essio.dev/pkg/shellescape"
	"github.com/Lee-xeo/Claude-Cage/internal/cage"
	"github.com/Lee-xeo/Claude-Cage/internal/containerenv"
)

//go:embed linux-account-desktop.sh
var linuxAccountDesktop string

type desktopEntry struct {
	Generation     int    `json:"generation,omitempty"`
	AccountID      string `json:"account_id,omitempty"`
	ID             string `json:"id"`
	Number         uint32 `json:"number"`
	Label          string `json:"label"`
	Running        bool   `json:"running"`
	Dedicated      bool   `json:"dedicated"`
	BrowserProfile bool   `json:"browser_profile,omitempty"`
	AccountBound   bool   `json:"account_bound,omitempty"`
	ProxyNodeID    string `json:"proxy_node_id,omitempty"`
	BrowserOnly    bool   `json:"browser_only,omitempty"`
}

func (s *Server) accountDesktopsSupported() bool {
	return !containerenv.Configured(s.profile)
}

func (s *Server) accountDesktop(w http.ResponseWriter, r *http.Request) {
	id, action := r.PathValue("id"), r.PathValue("action")
	browser := action == "browser" || action == "browser-ip" || action == "browser-claude"
	if !validClaudeID(id) || !(r.Method == "GET" && (action == "vnc" || action == "vnc-credentials" || action == "clipboard" || action == "input") || r.Method == "POST" && (action == "start" || action == "stop" || action == "resize" || browser)) {
		http.NotFound(w, r)
		return
	}
	var size displaySize
	var scale string
	if action == "resize" {
		var ok bool
		if size, scale, ok = readDisplaySize(w, r); !ok {
			return
		}
	} else if r.Method == "POST" {
		var input struct{}
		if !readJSON(w, r, &input) {
			return
		}
	}
	if !s.accountDesktopsSupported() {
		http.Error(w, "此环境尚未支持独立 Desktop", http.StatusNotImplemented)
		return
	}
	if !s.vmRunning() {
		http.Error(w, "请先启动环境", 409)
		return
	}
	s.claudeAccounts.mu.Lock()
	list, err := s.loadClaudeAccounts()
	s.claudeAccounts.mu.Unlock()
	if err != nil {
		requestError(w, err)
		return
	}
	if !list.hasDesktop(id) {
		http.NotFound(w, r)
		return
	}
	run := "/run/desktop-" + id
	switch action {
	case "input":
		// The private HOME is chosen from the authorized instance, never from
		// input text. Its IBus socket is outside the service's private /tmp.
		s.streamDesktopCommand(w, r, `exec env HOME="$HOME/.local/share/desktop-profiles/`+id+`/home" /usr/local/libexec/native-input --relay`)
		return
	case "clipboard":
		s.sharedDesktopClipboard(w, r, id)
		return
	case "vnc":
		s.streamDesktopSocket(w, r, run+"/vnc.sock")
		return
	case "vnc-credentials":
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		// A session with a settings manager renders at the density its viewer
		// names. One started by an earlier version keeps 96 DPI: its viewer
		// sizes the display in CSS pixels.
		b, err := s.guest(ctx, "systemctl is-active --quiet desktop-"+id+".service && cat "+run+`/password && `+cage.NativeInputProbe(`$HOME/.local/share/desktop-profiles/`+id+`/home`)+` && if test -f `+run+`/xsettings.pid; then printf ' %s' "$(cat `+run+`/base-display-scale 2>/dev/null)"; fi`)
		reply, ok := accountDesktopCredentials(b)
		if err != nil || !ok {
			http.Error(w, "此 Desktop 尚未启动", 409)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonReply(w, reply)
		return
	case "resize":
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		output, err := s.guestQuick(ctx, accountDesktopResizeScript(id, size.Width, size.Height, scale))
		if err != nil {
			http.Error(w, "Desktop 画面尺寸未能调整", 502)
			return
		}
		displayResizeReply(w, size, scale, output)
		return
	}
	s.launchRequest(w, r, "desktop-instance-"+action, func() error {
		// Reload inside the job's operation lock. A draft can be removed or
		// its dedicated-network selection can change between admission and execution.
		s.claudeAccounts.mu.Lock()
		current, err := s.loadClaudeAccounts()
		if err != nil {
			s.claudeAccounts.mu.Unlock()
			return err
		}
		selected := current.desktopOwner(id)
		var owner claudeAccount
		if selected != nil {
			owner = *selected
		}
		s.claudeAccounts.mu.Unlock()
		if err != nil {
			return err
		}
		if selected == nil && current.PendingDesktop != id {
			return errors.New("Desktop 归属已变化，请刷新列表")
		}
		ctx := s.operationContext()
		if browser {
			page := ""
			if action == "browser-ip" {
				page = accountBrowserIPPage
			} else if action == "browser-claude" {
				page = accountBrowserClaudePage
			}
			return s.openAccountBrowserPage(ctx, owner, page)
		}
		return s.changeAccountDesktop(ctx, id, owner, action)
	})
}

// accountDesktopCredentials reads the password, whether native input is
// available and, for a session that follows its viewer, a space and the
// configured density.
func accountDesktopCredentials(b []byte) (map[string]any, bool) {
	if len(b) < 9 || (b[8] != '0' && b[8] != '1') || len(b) > 9 && b[9] != ' ' {
		return nil, false
	}
	dynamic, density := len(b) > 9, 1.0
	if dynamic {
		density = 2
		if strings.TrimSpace(string(b[10:])) == "1.5" {
			density = 1.5
		}
	}
	return map[string]any{"password": string(b[:8]), "native_input": b[8] == '1', "display_scale": density, "dynamic_scale": dynamic}, true
}

// The instance's X display is in its private /tmp and, with a dedicated
// network, in its own network namespace: the mode commands run in both, as
// the workspace user. id is a validated instance ID.
func accountDesktopResizeScript(id string, wid, hei int, scale string) string {
	run := "/run/desktop-" + id
	prelude := `pid=$(systemctl show --property=MainPID --value desktop-` + id + `.service)
test "${pid:-0}" -gt 1
display=$(cat ` + run + `/display)
case $display in ''|*[!0-9]*) exit 1 ;; esac
`
	enter := `sudo -n nsenter --target "$pid" --mount --net --setuid "$(id -u)" --setgid "$(id -g)" -- /usr/bin/env DISPLAY=":$display" XAUTHORITY=` + run + `/Xauthority /bin/bash -se`
	return displayResizeScript(run, prelude, "", enter, wid, hei, scale)
}

// Recheck a linked Code profile even when the desktop service is already
// active and the launch script would simply reconnect to it. New and
// Desktop-only accounts may not have a CLI login. The guest checks again
// before it applies any shared settings to a managed directory.
func (s *Server) checkDesktopCodeOwner(parent context.Context, a claudeAccount) error {
	if a.ID == "" {
		return nil
	}
	expected := a.subject()
	if (expected == "" && !a.browserDraft()) || !validClaudeGuestID(a.guestID()) {
		return errEnvironmentIdentity
	}
	if err := s.checkEnvironmentSubject(expected, false); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	// CodeUnlinked records the previous observation, not the current login.
	// Check the actual managed directory on reconnect as well as first launch.
	var reading claudeGuestSnapshot
	var err error
	if a.guestID() == "default" || s.claudeAccounts.probe != nil {
		reading, err = s.probeClaude(ctx, a.guestID())
	} else {
		reading, err = s.readClaudeGuestReport(ctx, a.guestID(), "exec /usr/local/libexec/claude-account desktop-snapshot "+a.guestID())
	}
	if err != nil || ctx.Err() != nil {
		return errors.New("无法核对此桌面的 Code 登录，请检查环境后重试。原登录资料已保留。")
	}
	if reading.LoggedIn && (expected == "" || reading.subject() != expected) {
		return errEnvironmentIdentity
	}
	return nil
}

// accountDesktopIdentity names, for a start, the account whose data, exit
// and link opener the Desktop keeps; every other account's are hidden from
// it. A Desktop not yet given an account keeps none.
func accountDesktopIdentity(account claudeAccount, starting bool) string {
	if !starting || !validClaudeID(account.ID) {
		return ""
	}
	return "CAGE_ACCOUNT_ID=" + account.ID + " "
}

// accountDesktopCommand runs linux-account-desktop.sh over SSH, with the
// isolation functions it applies to the Desktop's unit in front of it.
func accountDesktopCommand(envPrefix, instance, code, scope, profile, action, subject string) string {
	return fmt.Sprintf("exec env %s/bin/bash -c %s -- %s %s %s %s %s %s", envPrefix, shellescape.Quote(accountIsolationShell+linuxAccountDesktop), instance, code, scope, profile, action, shellescape.Quote(subject))
}

func (s *Server) changeAccountDesktop(parent context.Context, instance string, account claudeAccount, action string) error {
	if action == "start" || action == "browser" {
		if err := s.requireCurrentGuestComponents(); err != nil {
			return err
		}
		if err := s.allowEnvironmentDesktop(instance); err != nil {
			return err
		}
	}
	if action == "start" && account.guestID() != "default" {
		if err := s.checkDesktopCodeOwner(parent, account); err != nil {
			return err
		}
	}
	if s.desktopAction != nil {
		return s.desktopAction(parent, instance, account, action)
	}
	var err error
	scope := "stop"
	if action == "delete" {
		scope = "delete"
	}
	starting := action == "start" || action == "browser"
	var key []byte
	if starting {
		scope = "shared"
		if account.DesktopDedicatedNetwork {
			scope = "dedicated"
		}
		if account.ProxyNodeID != "" {
			if err = s.ensureAccountNetwork(parent, account.ID, account.ProxyNodeID); err != nil {
				return err
			}
			if account.BrowserProfile {
				if err = s.checkAccountBrowserNode(parent, account.ProxyNodeID); err != nil {
					return err
				}
			}
			scope = "node-" + account.ID
		}
		key, err = s.account.keyringKey("account/" + instance)
		if err != nil {
			return err
		}
		defer clear(key)
		support := cage.DesktopFileSupportScript() + cage.AccountBrowserSupportScript()
		if err = s.runDesktopScript("set -euo pipefail\n"+support, 20*time.Second); err != nil {
			return err
		}
	}
	code := account.guestID()
	if code == "" {
		code = "default"
	}
	if starting && action != "browser" && validClaudeID(instance) && s.hostToolsServing() {
		prep := fmt.Sprintf("umask 077\nmkdir -p \"$HOME/.local/share/desktop-profiles/%s/data\"", instance)
		if code == "default" {
			prep += fmt.Sprintf(" \"$HOME/.local/share/desktop-profiles/%s/code\"", instance)
		}
		if prepErr := s.runDesktopScript("set -euo pipefail\n"+prep+"\n", 15*time.Second); prepErr == nil {
			s.syncHostToolsConfigNow(parent)
		}
	}
	ctx, cancel := context.WithTimeout(parent, 100*time.Second)
	defer cancel()
	envPrefix := ""
	if starting && account.ProxyNodeID != "" {
		tz, lang := s.accountRegionOverrides(account.ProxyNodeID)
		if tz != "" {
			envPrefix += "CAGE_ACCOUNT_TZ=" + shellescape.Quote(tz) + " "
		}
		if lang != "" {
			envPrefix += "CAGE_ACCOUNT_LANGUAGE=" + shellescape.Quote(lang) + " "
		}
	}
	envPrefix += accountDesktopIdentity(account, starting)
	profile := "legacy"
	if account.BrowserProfile {
		profile = "persistent"
	}
	command := accountDesktopCommand(envPrefix, instance, code, scope, profile, action, account.subject())
	cmd := s.sshCommand(ctx, "-T", s.sshTarget(), "--", command)
	cmd.Stdin = bytes.NewReader(key)
	output, err := cmd.CombinedOutput()
	if err != nil {
		if action == "delete" {
			return errors.New("无法清理客机内的 Desktop 实例数据，暂未删除记录，请重试")
		}
		msg := "Desktop 操作失败，请确认已安装 Claude Desktop 并检查客机服务"
		if action == "browser" {
			msg = "账号浏览器未能打开，请检查 Chromium 和账号出口。"
		}
		if bytes.Contains(output, []byte("专属网络尚未就绪")) {
			msg = "此账号的专属网络尚未就绪"
		}
		return errors.New(msg)
	}
	if action == "start" {
		s.watchDesktopLogins()
	}
	return nil
}
