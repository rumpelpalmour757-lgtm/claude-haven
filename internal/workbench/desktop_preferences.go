package workbench

import (
	"net/http"
	"slices"

	"al.essio.dev/pkg/shellescape"
)

type desktopPreferences struct {
	Language string `json:"language"`
	Timezone string `json:"timezone"`
	Scale    string `json:"scale"`
}

func (p desktopPreferences) valid() bool {
	return slices.Contains([]string{"", "zh-CN", "zh-TW", "en-US", "ja-JP"}, p.Language) &&
		slices.Contains([]string{"", "Asia/Macau", "Asia/Taipei", "Asia/Shanghai", "Asia/Hong_Kong", "Asia/Singapore", "Asia/Tokyo", "UTC", "America/New_York", "Europe/London"}, p.Timezone) &&
		slices.Contains([]string{"", "1", "1.5", "2"}, p.Scale)
}

func (s *Server) desktopPreferences(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.standardAccess(r) {
		http.Error(w, "请从本机工作台设置桌面", http.StatusForbidden)
		return
	}
	id := r.PathValue("id")
	if !validClaudeID(id) {
		http.NotFound(w, r)
		return
	}
	var p desktopPreferences
	if r.Method == http.MethodPut {
		if !readJSON(w, r, &p) {
			return
		}
		if !p.valid() {
			http.Error(w, "请选择支持的语言、时区和缩放", http.StatusBadRequest)
			return
		}
	}
	s.claudeAccounts.mu.Lock()
	defer s.claudeAccounts.mu.Unlock()
	list, err := s.loadClaudeAccounts()
	if err != nil {
		requestError(w, err)
		return
	}
	if !list.Standard || !list.hasDesktop(id) {
		http.NotFound(w, r)
		return
	}
	if r.Method == http.MethodPut {
		if list.DesktopPreferences == nil {
			list.DesktopPreferences = map[string]desktopPreferences{}
		}
		list.DesktopPreferences[id] = p
		if err := s.saveClaudeAccounts(list); err != nil {
			requestError(w, err)
			return
		}
	}
	jsonReply(w, list.DesktopPreferences[id])
}

// Resolve overrides against the current instance, not the last focused pane.
func (s *Server) desktopLaunchPreferences(id string, a claudeAccount) (desktopPreferences, error) {
	var p desktopPreferences
	if s.standardDesktops() {
		s.claudeAccounts.mu.Lock()
		l, err := s.loadClaudeAccounts()
		s.claudeAccounts.mu.Unlock()
		if err != nil {
			return p, err
		}
		if !l.Standard || !l.hasDesktop(id) {
			return p, errStandardIdentity
		}
		owner := l.desktopOwner(id)
		if owner == nil && (l.PendingDesktop != id || a.ID != "") || owner != nil && (owner.ID != a.ID || owner.subject() != a.subject() || owner.guestID() != a.guestID() || owner.ProxyNodeID != a.ProxyNodeID) {
			return p, errStandardIdentity
		}
		p = l.DesktopPreferences[id]
	}
	if a.ProxyNodeID != "" {
		tz, lang := s.accountRegionOverrides(a.ProxyNodeID)
		if p.Timezone == "" {
			p.Timezone = tz
		}
		if p.Language == "" {
			p.Language = lang
		}
	}
	return p, nil
}

func (p desktopPreferences) envPrefix() string {
	env := ""
	if p.Timezone != "" {
		env += "CAGE_ACCOUNT_TZ=" + shellescape.Quote(p.Timezone) + " "
	}
	if p.Language != "" {
		env += "CAGE_ACCOUNT_LANGUAGE=" + shellescape.Quote(p.Language) + " "
	}
	if p.Scale != "" {
		env += "CAGE_ACCOUNT_SCALE=" + shellescape.Quote(p.Scale) + " "
	}
	return env
}
