package workbench

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/Lee-xeo/Claude-Cage/internal/cage"
	"github.com/Lee-xeo/Claude-Cage/internal/containerenv"
)

// Browser ownership is assigned by the local workload controller. A desktop
// gateway must respect the selected workload's policy, even on Windows.
const (
	browserOwnerMain     = "main"
	browserOwnerLauncher = "launcher"
)

var errSingleBrowser = errors.New("请在主环境的浏览器中打开网页。账号环境只保留登录授权和项目编辑器。")

func browserOwnerFor(platform, profile string, workload bool) string {
	if platform != "windows" || !workload || containerenv.Configured(profile) {
		return ""
	}
	if cage.IsAccountEnvironment(profile) {
		return browserOwnerLauncher
	}
	return browserOwnerMain
}

func (s *Server) singleBrowser() bool    { return s.browserOwner != "" }
func (s *Server) delegatedBrowser() bool { return s.browserOwner == browserOwnerLauncher }

// Editor, display and temporary sign-in sessions still use the browser
// transport in an isolated guest. Ordinary pages belong to the main guest.
func (s *Server) browserActionAllowed(action string, input *browserInput) bool {
	if !s.delegatedBrowser() {
		return true
	}
	switch action {
	case "new":
		return input != nil && (claudeAuthorizationURL(input.URL) || input.Incognito && validTailnetAuthURL(input.URL))
	case "navigate", "cookies", "history", "settings", "extensions", "internal-page":
		return false
	}
	return true
}

func (s *Server) allowsBrowserLinks(r *http.Request) bool {
	return s.singleBrowser() && s.standardAccess(r) && requestInitiator(r) == jobInitiatorDesktop
}

// Also filter snapshots from guests that predate the ownership policy.
// Never touch existing files or delete an old browser profile.
func (s *Server) visibleBrowserTabs(state map[string]json.RawMessage, tabs []map[string]json.RawMessage) ([]map[string]json.RawMessage, bool) {
	if !s.singleBrowser() {
		return tabs, false
	}
	changed := len(state["profiles"]) > 0 && string(state["profiles"]) != "[]"
	if changed {
		state["profiles"] = json.RawMessage("[]")
	}
	visible := tabs[:0]
	for _, tab := range tabs {
		if len(tab["profile_id"]) > 0 && string(tab["profile_id"]) != `""` ||
			s.delegatedBrowser() && string(tab["login"]) != "true" && string(tab["kind"]) != `"editor"` {
			if string(tab["id"]) == string(state["active"]) {
				state["active"] = json.RawMessage(`""`)
				state["back"], state["forward"] = json.RawMessage("false"), json.RawMessage("false")
			}
			state["split"] = json.RawMessage("null")
			changed = true
			continue
		}
		visible = append(visible, tab)
	}
	return visible, changed
}
