package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/guestprofile"
)

// queryGuestProfiles reports ok=false when the guest could not be
// queried at all, so callers can tell "guest unreachable" apart from
// "no profile running" instead of silently treating every profile as
// stopped (and, on open, tearing down a live profile's egress link).
func (s *Server) queryGuestProfiles(ctx context.Context) (map[string]guestProfileRuntime, bool) {
	result := map[string]guestProfileRuntime{}
	s.mu.Lock()
	ready, token := s.ready, s.credentials.Token
	s.mu.Unlock()
	if !ready || token == "" {
		return result, false
	}
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	data, err := s.guestAPI(probeCtx, token, http.MethodPost, "/profile-list", []byte("{}"))
	if err != nil {
		return result, false
	}
	// Missing or null status fields must not decode as a stopped profile.
	type listedProfile struct {
		guestProfileRuntime
		Running  *bool `json:"running"`
		TabCount *int  `json:"tab_count"`
	}
	var payload struct {
		Profiles []listedProfile `json:"profiles"`
	}
	if json.Unmarshal(data, &payload) != nil || payload.Profiles == nil || len(payload.Profiles) > 512 {
		return result, false
	}
	for _, row := range payload.Profiles {
		// Validate before display sanitization can normalize inconsistent counts.
		if row.Running == nil || row.TabCount == nil || *row.TabCount < 0 || *row.Running != (*row.TabCount > 0) {
			return map[string]guestProfileRuntime{}, false
		}
		item := row.guestProfileRuntime
		item.Running, item.TabCount = *row.Running, *row.TabCount
		sanitizeGuestRuntime(&item)
		if !validGuestRuntime(item, false) {
			return map[string]guestProfileRuntime{}, false
		}
		if _, dup := result[item.ID]; dup {
			return map[string]guestProfileRuntime{}, false
		}
		result[item.ID] = item
	}
	return result, true
}

func sensitiveParamName(name string) bool {
	decoded := name
	for i := 0; i < 2; i++ {
		if u, err := url.QueryUnescape(decoded); err == nil {
			decoded = u
		} else {
			break
		}
	}
	decoded = strings.ToLower(decoded)
	// Token-boundary match: author/barcode/state-code paths must not be
	// treated as auth/code params, while client_secret/private_key hit.
	tokens := strings.FieldsFunc(decoded, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	})
	for _, tok := range tokens {
		switch tok {
		case "password", "passwd", "pass", "pwd", "secret", "token", "auth", "session", "code", "state", "credential", "credentials", "key", "apikey":
			return true
		}
	}
	return false
}

func stripSensitiveParams(raw string) string {
	stripParams := func(params string) string {
		kept := []string{}
		for _, kv := range strings.Split(params, "&") {
			name := kv
			if i := strings.Index(kv, "="); i >= 0 {
				name = kv[:i]
			}
			if kv != "" && !sensitiveParamName(name) {
				kept = append(kept, kv)
			}
		}
		return strings.Join(kept, "&")
	}
	base, frag := raw, ""
	hasFrag := false
	if i := strings.Index(raw, "#"); i >= 0 {
		base, frag, hasFrag = raw[:i], raw[i+1:], true
	}
	// Only the query string is parameters; path/host are never stripped.
	if q := strings.Index(base, "?"); q >= 0 {
		kept := stripParams(base[q+1:])
		if kept == "" {
			base = base[:q]
		} else {
			base = base[:q+1] + kept
		}
	}
	if hasFrag {
		// Fragment params only when it looks like params (a=b or ?a=b);
		// plain anchors like #section-code stay.
		if strings.HasPrefix(frag, "/") || strings.Contains(frag, "?") {
			if q := strings.Index(frag, "?"); q >= 0 {
				kept := stripParams(frag[q+1:])
				if kept == "" {
					frag = frag[:q]
				} else {
					frag = frag[:q+1] + kept
				}
			}
		} else if strings.Contains(frag, "=") {
			frag = stripParams(frag)
		}
		if frag != "" {
			return base + "#" + frag
		}
	}
	return base
}

func sanitizeGuestRuntime(item *guestProfileRuntime) {
	// Display-only fields must not poison the whole table: one tab on a
	// data:/chrome:// page or with a >4096 URL previously marked every
	// profile not-running. Clear/clamp those fields; identity and
	// consistency checks in validGuestRuntime still fail closed.
	if len(item.ActiveURL) > 4096 || (item.ActiveURL != "" && !(strings.HasPrefix(item.ActiveURL, "https://") || strings.HasPrefix(item.ActiveURL, "http://") || strings.HasPrefix(item.ActiveURL, "about:"))) {
		item.ActiveURL = ""
	}
	if item.CookieCount < 0 {
		item.CookieCount = 0
	}
	if item.DroppedPartitionedCookies < 0 {
		item.DroppedPartitionedCookies = 0
	}
	if item.TabCount < 0 {
		item.TabCount = 0
	}
	if item.CookieCount > 100000 {
		item.CookieCount = 100000
	}
	if item.DroppedPartitionedCookies > 100000 {
		item.DroppedPartitionedCookies = 100000
	}
	for _, f := range []*string{&item.CookieSaveError, &item.SessionOverrideError, &item.NavigationError, &item.DownloadsReason} {
		if len(*f) > 1024 {
			*f = (*f)[:1024]
		}
	}
	if len(item.CookieSaveErrorCode) > 64 {
		item.CookieSaveErrorCode = item.CookieSaveErrorCode[:64]
	}
	if item.RouteID != "" && item.RouteID != item.ID && item.RouteID != "prof-"+item.ID {
		item.RouteID = ""
	}
	// >256 tabs must not poison the whole table: clamp display list.
	if item.TabIDs != nil {
		seen := map[string]bool{}
		cleaned := item.TabIDs[:0]
		for _, tabID := range item.TabIDs {
			if tabID != "" && len(tabID) <= 256 && !seen[tabID] {
				seen[tabID] = true
				cleaned = append(cleaned, tabID)
			}
		}
		item.TabIDs = cleaned
	}
	if len(item.TabIDs) > 256 {
		item.TabIDs = item.TabIDs[:256]
	}
	if item.TabIDs != nil && item.TabCount != len(item.TabIDs) {
		// Display list is authoritative for clamping; a mismatched count
		// must not poison the whole table.
		item.TabCount = len(item.TabIDs)
	}
	if item.TabCount > 256 {
		item.TabCount = 256
	}
	if item.ActiveTabID != "" && item.TabIDs != nil {
		found := false
		for _, id := range item.TabIDs {
			if id == item.ActiveTabID {
				found = true
			}
		}
		if !found {
			item.ActiveTabID = ""
		}
	}
	if item.TabIDs == nil {
		if item.Running && item.TabCount == 0 {
			item.TabCount = 1
		}
		if !item.Running {
			item.TabCount = 0
		}
	}
	if len(item.ActiveTabID) > 256 {
		item.ActiveTabID = ""
	}
	if item.ActiveURL != "" {
		if i := strings.Index(item.ActiveURL, "://"); i >= 0 {
			rest := item.ActiveURL[i+3:]
			if at := strings.LastIndex(rest, "@"); at >= 0 && (strings.Index(rest, "/") < 0 || at < strings.Index(rest, "/")) {
				item.ActiveURL = item.ActiveURL[:i+3] + rest[at+1:]
			}
		}
		item.ActiveURL = stripSensitiveParams(item.ActiveURL)
	}
	if len(item.Timezone) > 64 {
		item.Timezone = ""
	}
	if len(item.Language) > 64 {
		item.Language = ""
	}
	if len(item.Locale) > 64 || (item.Locale != "" && !accountLanguagePattern.MatchString(item.Locale)) {
		item.Locale = ""
	}
}

func validGuestRuntime(item guestProfileRuntime, requireDownloads bool) bool {
	if !validClaudeID(item.ID) || item.TabCount < 0 || item.TabCount > 256 || item.CookieCount < 0 || item.CookieCount > 100000 || item.DroppedPartitionedCookies < 0 || item.DroppedPartitionedCookies > 100000 {
		return false
	}
	if item.Running != (item.TabCount > 0) {
		return false
	}
	if item.TabIDs != nil {
		if len(item.TabIDs) != item.TabCount {
			return false
		}
		seen := map[string]bool{}
		for _, tabID := range item.TabIDs {
			if tabID == "" || len(tabID) > 256 || seen[tabID] {
				return false
			}
			seen[tabID] = true
		}
		if item.ActiveTabID != "" && !seen[item.ActiveTabID] {
			return false
		}
	}
	if item.ActiveURL != "" && (len(item.ActiveURL) > 4096 || !(strings.HasPrefix(item.ActiveURL, "https://") || strings.HasPrefix(item.ActiveURL, "http://") || strings.HasPrefix(item.ActiveURL, "about:"))) {
		return false
	}
	for _, text := range []string{item.CookieSaveError, item.SessionOverrideError, item.NavigationError, item.DownloadsReason} {
		if len(text) > 1024 {
			return false
		}
	}
	if len(item.CookieSaveErrorCode) > 64 {
		return false
	}
	if item.DownloadsIsolated != nil && item.DownloadsDenied != nil && *item.DownloadsIsolated && *item.DownloadsDenied {
		return false
	}
	if requireDownloads && (item.DownloadsIsolated == nil || item.DownloadsDenied == nil || (!*item.DownloadsIsolated && !*item.DownloadsDenied)) {
		return false
	}
	return true
}

func (s *Server) listBrowserProfiles(w http.ResponseWriter, r *http.Request) {
	s.browserProfiles.mu.Lock()
	if r.Context().Err() != nil {
		s.browserProfiles.mu.Unlock()
		http.Error(w, "请求已取消，请重试", http.StatusConflict)
		return
	}
	store, err := s.loadBrowserProfiles()
	s.browserProfiles.mu.Unlock()
	if err != nil {
		requestError(w, err)
		return
	}

	nodes, nodeByID := s.proxyNodeCatalog()
	runtimeMap, runtimeOK := s.queryGuestProfiles(r.Context())

	s.mu.Lock()
	ready := s.ready
	var defaultExit *Location
	if s.location != nil {
		copyLoc := *s.location
		defaultExit = &copyLoc
	}
	s.mu.Unlock()

	groups := []string{defaultProfileGroup}
	views := make([]browserProfileView, 0, len(store.Profiles))
	for _, p := range store.Profiles {
		if p.Group != "" && !slices.Contains(groups, p.Group) {
			groups = append(groups, p.Group)
		}
		view := browserProfileView{BrowserProfile: p}
		if rt, ok := runtimeMap[p.ID]; ok {
			view.Running = rt.Running
			view.TabCount = rt.TabCount
			view.TabIDs = rt.TabIDs
			view.ActiveTabID = rt.ActiveTabID
			view.ActiveURL = rt.ActiveURL
			view.CookieCount = rt.CookieCount
			// Actual guest-applied region, which may lag the configured
			// timezone/language until the profile is reopened; without
			// this the list reported the new config as already in effect.
			view.RuntimeTimezone = rt.Timezone
			view.RuntimeLanguage = rt.Language
			view.RuntimeLocale = rt.Locale
			view.CookieSaveError = rt.CookieSaveError
			view.SessionOverrideError = rt.SessionOverrideError
			view.NavigationError = rt.NavigationError
			view.DroppedPartitionedCookies = rt.DroppedPartitionedCookies
			view.DownloadsIsolated = rt.DownloadsIsolated
			view.DownloadsDenied = rt.DownloadsDenied
			view.DownloadsReason = rt.DownloadsReason
			view.CookieSaveErrorCode = rt.CookieSaveErrorCode
		}
		if view.Running && p.ExitPolicy != nil {
			if effective, effErr := s.effectiveExitPolicy(p); effErr != nil || !p.ExitPolicy.Equal(effective) {
				warning := "档案出口策略与当前节点/全局出口不一致，运行中的连接可能已走错出口；请关闭档案并核对代理设置"
				if view.SessionOverrideError == "" {
					view.SessionOverrideError = warning
				} else if !strings.Contains(view.SessionOverrideError, warning) {
					view.SessionOverrideError += "；" + warning
				}
			}
		}
		if view.Running {
			// Region is resolved only at open; a global/node switch does
			// not replay it, so flag runtime lagging the current exit
			// instead of silently showing the new region as in effect.
			wantTZ, wantLang := s.resolveProfileRegion(p)
			// Empty<->non-empty is also a mismatch: opened while location
			// was unknown (runtime empty, host region) then exit detected,
			// or override left after switching to an exit with no
			// suggestion. Requiring both non-empty hid both directions.
			// Manual edits while running lag too (wave47), and auto
			// that cannot resolve (want empty) silently falls back to
			// the host region: both must warn, not just auto lag.
			if wantTZ != view.RuntimeTimezone || wantLang != view.RuntimeLanguage ||
				(p.AutoTimezone && wantTZ == "") || (p.AutoLanguage && wantLang == "") {
				warning := "档案时区/语言与当前出口不一致（切换节点后未自动更新）；请关闭并重新打开档案"
				if view.SessionOverrideError == "" {
					view.SessionOverrideError = warning
				} else if !strings.Contains(view.SessionOverrideError, warning) {
					view.SessionOverrideError += "；" + warning
				}
			}
		}
		if p.ProxyNodeID != "" {
			if summary, ok := nodeByID[p.ProxyNodeID]; ok {
				copySummary := summary
				view.Proxy = &copySummary
			} else {
				view.Proxy = &browserProfileProxySummary{
					NodeID:    p.ProxyNodeID,
					NodeName:  "节点已移除",
					Available: false,
				}
			}
		}
		views = append(views, view)
	}

	gp, _ := guestprofile.Load(s.profile)
	jsonReply(w, struct {
		Profiles           []browserProfileView         `json:"profiles"`
		Groups             []string                     `json:"groups"`
		ProxyNodes         []browserProfileProxySummary `json:"proxy_nodes"`
		DefaultExit        *Location                    `json:"default_exit,omitempty"`
		AudioModels        []guestprofile.AudioModel    `json:"audio_models"`
		GuestProfile       *guestprofile.Profile        `json:"guest_profile,omitempty"`
		Ready              bool                         `json:"ready"`
		RuntimeUnavailable bool                         `json:"runtime_unavailable,omitempty"`
		MultiExitSupported bool                         `json:"multi_exit_supported"`
	}{
		Profiles:           views,
		Groups:             groups,
		ProxyNodes:         nodes,
		DefaultExit:        defaultExit,
		AudioModels:        guestprofile.AudioModels(),
		GuestProfile:       gp,
		Ready:              ready,
		RuntimeUnavailable: ready && !runtimeOK,
		MultiExitSupported: s.accountDesktopsSupported(),
	})
}

// validateProfileExitPolicy rejects an invalid exit policy before it is
// persisted: loadBrowserProfiles refuses the whole store when any stored
// policy is invalid, so accepting one here would lock out every profile,
// including repairing the offending one through the API.
func validateProfileExitPolicy(in *browserProfileInput) error {
	if in.ExitPolicy == nil {
		return nil
	}
	if err := in.ExitPolicy.Validate(); err != nil {
		return err
	}
	normalized := in.ExitPolicy.Normalized()
	in.ExitPolicy = &normalized
	return nil
}

func (s *Server) createBrowserProfile(w http.ResponseWriter, r *http.Request) {
	var in browserProfileInput
	if !readJSON(w, r, &in) {
		return
	}
	if in.ProxyNodeID != "" {
		if err := s.validateAccountNode(in.ProxyNodeID); err != nil {
			requestError(w, err)
			return
		}
	}
	if err := validateProfileExitPolicy(&in); err != nil {
		requestError(w, err)
		return
	}

	s.browserProfiles.mu.Lock()
	if r.Context().Err() != nil {
		s.browserProfiles.mu.Unlock()
		http.Error(w, "请求已取消，请重试", http.StatusConflict)
		return
	}
	defer s.browserProfiles.mu.Unlock()
	store, err := s.loadBrowserProfiles()
	if err != nil {
		requestError(w, err)
		return
	}
	if len(store.Profiles) >= maxBrowserProfiles {
		requestError(w, errors.New("浏览器环境数量已达到上限（256）"))
		return
	}
	id, err := profileRandomHex(12)
	if err != nil {
		requestError(w, err)
		return
	}
	for store.findIndex(id) >= 0 {
		id, err = profileRandomHex(12)
		if err != nil {
			requestError(w, err)
			return
		}
	}
	number := store.NextNumber
	name, err := normalizeProfileName(in.Name, number)
	if err != nil {
		requestError(w, err)
		return
	}
	group, err := normalizeProfileGroup(in.Group)
	if err != nil {
		requestError(w, err)
		return
	}
	tags, err := normalizeProfileTags(in.Tags)
	if err != nil {
		requestError(w, err)
		return
	}
	notes, err := normalizeProfileNotes(in.Notes)
	if err != nil {
		requestError(w, err)
		return
	}
	urls, err := normalizeStartupURLs(in.StartupURLs)
	if err != nil {
		requestError(w, err)
		return
	}
	autoTZ := true
	if in.AutoTimezone != nil {
		autoTZ = *in.AutoTimezone
	}
	autoLang := true
	if in.AutoLanguage != nil {
		autoLang = *in.AutoLanguage
	}
	tz, locale, lang, err := normalizeProfileRegion(autoTZ, autoLang, in.Timezone, in.Locale, in.BrowserLanguage)
	if err != nil {
		requestError(w, err)
		return
	}
	baseFP, err := randomBrowserFingerprint(nil)
	if err != nil {
		requestError(w, err)
		return
	}
	fp, err := normalizeFingerprint(in.Fingerprint, baseFP)
	if err != nil {
		requestError(w, err)
		return
	}

	now := time.Now().UTC()
	profile := BrowserProfile{
		ID:              id,
		Number:          number,
		Name:            name,
		Group:           group,
		Tags:            tags,
		Notes:           notes,
		ProxyNodeID:     in.ProxyNodeID,
		ExitPolicy:      in.ExitPolicy,
		AutoTimezone:    autoTZ,
		AutoLanguage:    autoLang,
		Timezone:        tz,
		Locale:          locale,
		BrowserLanguage: lang,
		StartupURLs:     urls,
		Fingerprint:     fp,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	store.NextNumber = number + 1
	store.Profiles = append(store.Profiles, profile)
	if err := s.saveBrowserProfiles(store); err != nil {
		requestError(w, errors.New("宿主档案保存失败，请重试"))
		return
	}
	jsonReply(w, profile)
}

func (s *Server) updateBrowserProfile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validClaudeID(id) {
		http.Error(w, "浏览器环境标识无效", http.StatusBadRequest)
		return
	}
	var in browserProfileInput
	if !readJSON(w, r, &in) {
		return
	}
	if in.ProxyNodeID != "" {
		if err := s.validateAccountNode(in.ProxyNodeID); err != nil {
			requestError(w, err)
			return
		}
	}
	if err := validateProfileExitPolicy(&in); err != nil {
		requestError(w, err)
		return
	}

	unlockLane, laneErr := s.browserProfiles.lockLane(r.Context(), id)
	if laneErr != nil {
		http.Error(w, "浏览器档案操作进行中，请稍后重试", http.StatusConflict)
		return
	}
	defer unlockLane()
	if r.Context().Err() != nil {
		http.Error(w, "请求已取消，请重试", http.StatusConflict)
		return
	}
	s.browserProfiles.mu.Lock()
	store, err := s.loadBrowserProfiles()
	s.browserProfiles.mu.Unlock()
	if err != nil {
		requestError(w, err)
		return
	}
	idx := store.findIndex(id)
	if idx < 0 {
		http.Error(w, "未找到指定的浏览器环境", http.StatusNotFound)
		return
	}
	p := store.Profiles[idx]
	policyChanged := (p.ExitPolicy == nil) != (in.ExitPolicy == nil) ||
		(p.ExitPolicy != nil && in.ExitPolicy != nil && !p.ExitPolicy.Equal(*in.ExitPolicy))
	if in.ProxyNodeID != p.ProxyNodeID || policyChanged {
		runtimeMap, runtimeOK := s.queryGuestProfiles(r.Context())
		// A missing VM record does not prove that guest windows have closed.
		if !runtimeOK {
			http.Error(w, "无法确认浏览器环境是否在运行，暂未更改出口，请在连接恢复后重试", http.StatusConflict)
			return
		}
		if runtimeMap[id].Running {
			http.Error(w, "浏览器环境运行中不能更换出口节点或出口策略，请先关闭后再修改", http.StatusConflict)
			return
		}
	}
	name, err := normalizeProfileName(in.Name, p.Number)
	if err != nil {
		requestError(w, err)
		return
	}
	group, err := normalizeProfileGroup(in.Group)
	if err != nil {
		requestError(w, err)
		return
	}
	tags, err := normalizeProfileTags(in.Tags)
	if err != nil {
		requestError(w, err)
		return
	}
	notes, err := normalizeProfileNotes(in.Notes)
	if err != nil {
		requestError(w, err)
		return
	}
	urls, err := normalizeStartupURLs(in.StartupURLs)
	if err != nil {
		requestError(w, err)
		return
	}
	autoTZ := p.AutoTimezone
	if in.AutoTimezone != nil {
		autoTZ = *in.AutoTimezone
	}
	autoLang := p.AutoLanguage
	if in.AutoLanguage != nil {
		autoLang = *in.AutoLanguage
	}
	tz, locale, lang, err := normalizeProfileRegion(autoTZ, autoLang, in.Timezone, in.Locale, in.BrowserLanguage)
	if err != nil {
		requestError(w, err)
		return
	}
	fp, err := normalizeFingerprint(in.Fingerprint, p.Fingerprint)
	if err != nil {
		requestError(w, err)
		return
	}

	if in.ProxyNodeID != p.ProxyNodeID && p.ProxyNodeID != "" {
		if in.ProxyNodeID == "" {
			if err := s.dropBrowserProfileNetwork(r.Context(), id); err != nil {
				http.Error(w, "无法移除浏览器环境的专属网络，暂未更改出口", http.StatusConflict)
				return
			}
		} else {
			s.stopAccountNetworkLinkKind(id, "profile")
		}
	}
	p.Name = name
	p.Group = group
	p.Tags = tags
	p.Notes = notes
	p.ProxyNodeID = in.ProxyNodeID
	p.ExitPolicy = in.ExitPolicy
	p.AutoTimezone = autoTZ
	p.AutoLanguage = autoLang
	p.Timezone = tz
	p.Locale = locale
	p.BrowserLanguage = lang
	p.StartupURLs = urls
	p.Fingerprint = fp
	p.UpdatedAt = time.Now().UTC()
	s.browserProfiles.mu.Lock()
	fresh, loadErr := s.loadBrowserProfiles()
	if loadErr == nil {
		if freshIdx := fresh.findIndex(id); freshIdx >= 0 {
			p.LastOpenedAt = fresh.Profiles[freshIdx].LastOpenedAt
			fresh.Profiles[freshIdx] = p
			loadErr = s.saveBrowserProfiles(fresh)
		} else {
			loadErr = errors.New("profile gone")
		}
	}
	s.browserProfiles.mu.Unlock()
	if loadErr != nil {
		requestError(w, errors.New("宿主档案保存失败，请重试"))
		return
	}
	jsonReply(w, p)
}

func (s *Server) cloneBrowserProfile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validClaudeID(id) {
		http.Error(w, "浏览器环境标识无效", http.StatusBadRequest)
		return
	}
	s.browserProfiles.mu.Lock()
	if r.Context().Err() != nil {
		s.browserProfiles.mu.Unlock()
		http.Error(w, "请求已取消，请重试", http.StatusConflict)
		return
	}
	defer s.browserProfiles.mu.Unlock()
	store, err := s.loadBrowserProfiles()
	if err != nil {
		requestError(w, err)
		return
	}
	if len(store.Profiles) >= maxBrowserProfiles {
		requestError(w, errors.New("浏览器环境数量已达到上限（256）"))
		return
	}
	idx := store.findIndex(id)
	if idx < 0 {
		http.Error(w, "未找到指定的浏览器环境", http.StatusNotFound)
		return
	}
	src := store.Profiles[idx]
	newID, err := profileRandomHex(12)
	if err != nil {
		requestError(w, err)
		return
	}
	for store.findIndex(newID) >= 0 {
		newID, err = profileRandomHex(12)
		if err != nil {
			requestError(w, err)
			return
		}
	}
	rotatedFP, err := randomBrowserFingerprint(&src.Fingerprint)
	if err != nil {
		requestError(w, err)
		return
	}
	// Preserve explicit visual/privacy preferences while giving the clone a fresh device identity.
	rotatedFP.GraphicsBackend = src.Fingerprint.GraphicsBackend
	rotatedFP.WebGL = src.Fingerprint.WebGL
	rotatedFP.Canvas = src.Fingerprint.Canvas
	rotatedFP.WebRTCPolicy = src.Fingerprint.WebRTCPolicy
	rotatedFP.DisplayScale = src.Fingerprint.DisplayScale

	cloneName := strings.TrimSpace(src.Name) + " (副本)"
	if len([]rune(cloneName)) > 64 {
		runes := []rune(src.Name)
		if len(runes) > 58 {
			runes = runes[:58]
		}
		cloneName = string(runes) + " (副本)"
	}

	now := time.Now().UTC()
	cloned := BrowserProfile{
		ID:              newID,
		Number:          store.NextNumber,
		Name:            cloneName,
		Group:           src.Group,
		Tags:            append([]string(nil), src.Tags...),
		Notes:           src.Notes,
		ProxyNodeID:     src.ProxyNodeID,
		ExitPolicy:      src.ExitPolicy,
		AutoTimezone:    src.AutoTimezone,
		AutoLanguage:    src.AutoLanguage,
		Timezone:        src.Timezone,
		Locale:          src.Locale,
		BrowserLanguage: src.BrowserLanguage,
		StartupURLs:     append([]string(nil), src.StartupURLs...),
		Fingerprint:     rotatedFP,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	store.NextNumber++
	store.Profiles = append(store.Profiles, cloned)
	if err := s.saveBrowserProfiles(store); err != nil {
		requestError(w, errors.New("宿主档案保存失败，请重试"))
		return
	}
	jsonReply(w, cloned)
}

func validGuestOK(data []byte) bool {
	var payload struct {
		OK *bool `json:"ok"`
	}
	return json.Unmarshal(data, &payload) == nil && payload.OK != nil && *payload.OK
}

// guestCloseConfirmed reports whether a guest profile-close reply proves
// the window is gone: ok:true, or the closed-but-save-failed error.
// Anything else (close failure, timeout, malformed) is not proof.
func guestCloseConfirmed(data []byte, err error) bool {
	if err != nil {
		return strings.Contains(err.Error(), "已关闭")
	}
	return validGuestOK(data)
}

// compensateFailedProfileOpen closes a guest window that may have opened
// despite a host-side error/validation failure, so it cannot keep running
// without its egress link. Only for profiles not running before the attempt.
// Returns whether closure was confirmed; callers must keep the egress
// link when it was not, or the still-running window falls back to the
// default exit with no warning (wave46).
func (s *Server) compensateFailedProfileOpen(r *http.Request, token, id string, wasRunning bool, routeID string) bool {
	// No dedicated egress: closing a possibly-live window protects nothing.
	if wasRunning || routeID == "" {
		return true
	}
	payload, _ := json.Marshal(map[string]string{"id": id})
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 15*time.Second)
	defer cancel()
	data, err := s.guestAPI(ctx, token, http.MethodPost, "/profile-close", payload)
	if !guestCloseConfirmed(data, err) {
		log.Printf("compensate close unconfirmed for profile %s; keeping egress link", id)
		return false
	}
	return true
}

func (s *Server) openBrowserProfile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validClaudeID(id) {
		http.Error(w, "浏览器环境标识无效", http.StatusBadRequest)
		return
	}
	// Hold this profile's lane across open so concurrent close/delete/
	// update of the SAME profile cannot tear down the egress link or
	// resurrect a deleted profile; other profiles proceed in parallel.
	unlockLane, laneErr := s.browserProfiles.lockLane(r.Context(), id)
	if laneErr != nil {
		http.Error(w, "浏览器档案操作进行中，请稍后重试", http.StatusConflict)
		return
	}
	defer unlockLane()
	if r.Context().Err() != nil {
		http.Error(w, "请求已取消，请重试", http.StatusConflict)
		return
	}
	// Grab ready/token only after the lane: queueing behind a slow
	// same-profile op must not execute with a pre-queue stale token.
	s.mu.Lock()
	ready, token, prefs := s.ready, s.credentials.Token, s.preferences
	s.mu.Unlock()
	if !ready || token == "" {
		http.Error(w, "环境尚未就绪，请先启动隔离环境后再打开浏览器档案", http.StatusConflict)
		return
	}
	s.browserProfiles.mu.Lock()
	store, err := s.loadBrowserProfiles()
	s.browserProfiles.mu.Unlock()
	if err != nil {
		requestError(w, err)
		return
	}
	idx := store.findIndex(id)
	if idx < 0 {
		http.Error(w, "未找到指定的浏览器环境", http.StatusNotFound)
		return
	}
	p := store.Profiles[idx]

	if p.ExitPolicy != nil {
		effective, effErr := s.effectiveExitPolicy(p)
		if effErr != nil || !p.ExitPolicy.Equal(effective) {
			http.Error(w, "档案出口策略与节点/全局出口策略不一致，已拒绝打开以免静默走错出口；请先在代理设置中把节点策略改成与档案一致，或清除档案出口策略", http.StatusConflict)
			return
		}
	}
	routeID := ""
	// Remember whether this profile was already running (or already had a
	// network link) before this open attempt: a failed re-open must not
	// tear down the dedicated egress of a profile that is still running.
	wasRunning := false
	hadNetworkLink := false
	{
		runtimeMap, runtimeOK := s.queryGuestProfiles(r.Context())
		// Query failure must not read as "not running": conservatively
		// assume it may be running so a failed re-open never tears down
		// the egress link of a live window.
		wasRunning = !runtimeOK || runtimeMap[id].Running
		hadNetworkLink = s.accountNetworkLinkActive(id)
	}
	if p.ProxyNodeID != "" {
		if !s.accountDesktopsSupported() {
			http.Error(w, "当前环境版本不支持多环境独立出口，请先更新客机组件", http.StatusNotImplemented)
			return
		}
		if err := s.ensureAccountNetworkKind(r.Context(), p.ID, p.ProxyNodeID, "profile"); err != nil {
			requestError(w, err)
			return
		}
		routeID = routeKey("profile", p.ID)
	}

	tz, lang := s.resolveProfileRegion(p)
	// Auto language: stale manual locale must not leak into guest
	// (it resurfaces when exit country is unknown) (wave29).
	openLocale := p.Locale
	if p.AutoLanguage {
		openLocale = ""
	}
	startupURLs := p.StartupURLs
	if len(startupURLs) == 0 {
		startupURLs = []string{browserHomeURL(prefs)}
	}

	reqBody, err := json.Marshal(map[string]any{
		"id":               p.ID,
		"number":           p.Number,
		"name":             p.Name,
		"route":            routeID,
		"timezone":         tz,
		"locale":           openLocale,
		"browser_language": lang,
		"startup_urls":     startupURLs,
		"viewport": map[string]any{
			"width":  p.Fingerprint.BrowserWidth,
			"height": p.Fingerprint.BrowserHeight,
			"scale":  p.Fingerprint.DisplayScale,
		},
		"webrtc_policy": p.Fingerprint.WebRTCPolicy,
	})
	if err != nil {
		requestError(w, err)
		return
	}

	releaseTabOpen := s.beginBrowserTabOpen()
	defer releaseTabOpen()
	rawRuntime, err := s.guestAPI(r.Context(), token, http.MethodPost, "/profile-open", reqBody)
	if err != nil {
		confirmedClosed := s.compensateFailedProfileOpen(r, token, p.ID, wasRunning, routeID)
		if confirmedClosed && routeID != "" && !hadNetworkLink && !wasRunning {
			s.stopAccountNetworkLinkKind(p.ID, "profile")
		}
		requestError(w, err)
		return
	}

	var openRuntime struct {
		guestProfileRuntime
		TabID  string `json:"tab_id,omitempty"`
		Reused bool   `json:"reused,omitempty"`
	}
	if json.Unmarshal(rawRuntime, &openRuntime) != nil || openRuntime.ID != id || !openRuntime.Running || openRuntime.TabID == "" || len(openRuntime.TabID) > 256 || openRuntime.RouteID != routeID || !func() bool {
		sanitizeGuestRuntime(&openRuntime.guestProfileRuntime)
		return validGuestRuntime(openRuntime.guestProfileRuntime, true)
	}() {
		confirmedClosed := s.compensateFailedProfileOpen(r, token, p.ID, wasRunning, routeID)
		if confirmedClosed && routeID != "" && !hadNetworkLink && !wasRunning {
			s.stopAccountNetworkLinkKind(p.ID, "profile")
		}
		requestError(w, errors.New("客机返回的浏览器档案状态无效，请重试"))
		return
	}
	now := time.Now().UTC()
	s.browserProfiles.mu.Lock()
	if freshStore, loadErr := s.loadBrowserProfiles(); loadErr == nil {
		if freshIdx := freshStore.findIndex(id); freshIdx >= 0 {
			freshStore.Profiles[freshIdx].LastOpenedAt = &now
			_ = s.saveBrowserProfiles(freshStore)
			p = freshStore.Profiles[freshIdx]
		}
	}
	s.browserProfiles.mu.Unlock()
	runtimeState := openRuntime
	jsonReply(w, map[string]any{
		"profile": p,
		"runtime": runtimeState,
	})
}

func (s *Server) closeBrowserProfile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validClaudeID(id) {
		http.Error(w, "浏览器环境标识无效", http.StatusBadRequest)
		return
	}
	unlockLane, laneErr := s.browserProfiles.lockLane(r.Context(), id)
	if laneErr != nil {
		http.Error(w, "浏览器档案操作进行中，请稍后重试", http.StatusConflict)
		return
	}
	defer unlockLane()
	if r.Context().Err() != nil {
		http.Error(w, "请求已取消，请重试", http.StatusConflict)
		return
	}
	s.browserProfiles.mu.Lock()
	store, storeErr := s.loadBrowserProfiles()
	s.browserProfiles.mu.Unlock()
	if storeErr != nil {
		requestError(w, storeErr)
		return
	}
	if store.findIndex(id) < 0 {
		http.Error(w, "未找到指定的浏览器环境", http.StatusNotFound)
		return
	}
	token := s.guestProfileReady(w, "关闭浏览器档案")
	if token == "" {
		return
	}
	payload, _ := json.Marshal(map[string]string{"id": id})
	data, err := s.guestAPI(r.Context(), token, http.MethodPost, "/profile-close", payload)
	if err != nil {
		if strings.Contains(err.Error(), "已关闭") {
			s.stopAccountNetworkLinkKind(id, "profile")
		}
		requestError(w, err)
		return
	}
	if !validGuestOK(data) {
		requestError(w, errors.New("客机返回的浏览器档案关闭结果无效，请重试"))
		return
	}
	s.stopAccountNetworkLinkKind(id, "profile")
	jsonReply(w, map[string]any{"ok": true, "id": id})
}

// accountNetworkLinkActive reports whether a dedicated egress link for id
// exists and has not finished shutting down.
func (s *Server) accountNetworkLinkActive(id string) bool {
	m := &s.accountNetworks
	m.mu.Lock()
	defer m.mu.Unlock()
	link := m.links[routeKey("profile", id)]
	if link == nil || link.stopping {
		// A dying link is not a pre-existing healthy link: reporting it
		// active made open-failure compensation skip stopping the fresh
		// link ensure built, leaking egress.
		return false
	}
	select {
	case <-link.done:
		return false
	default:
		return true
	}
}

// guestProfileReady returns the guest token, or writes a conflict response
// and returns "" when the guest is not ready. Destructive profile
// operations must not proceed while the guest is down: clearing only the
// host record would orphan the encrypted cookies and downloads in the
// guest (and a rotation would resurrect the old identity on next open).
func (s *Server) guestProfileReady(w http.ResponseWriter, action string) string {
	s.mu.Lock()
	ready, token := s.ready, s.credentials.Token
	s.mu.Unlock()
	if !ready || token == "" {
		http.Error(w, "环境尚未就绪，请先启动隔离环境后再"+action+"，以免客机数据残留", http.StatusConflict)
		return ""
	}
	return token
}

func (s *Server) rotateBrowserProfile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validClaudeID(id) {
		http.Error(w, "浏览器环境标识无效", http.StatusBadRequest)
		return
	}

	// Validate the host record before touching the guest, and hold the
	// profile lane across the whole operation so the record cannot change
	// underneath the guest-side wipe.
	unlockLane, laneErr := s.browserProfiles.lockLane(r.Context(), id)
	if laneErr != nil {
		http.Error(w, "浏览器档案操作进行中，请稍后重试", http.StatusConflict)
		return
	}
	defer unlockLane()
	if r.Context().Err() != nil {
		http.Error(w, "请求已取消，请重试", http.StatusConflict)
		return
	}
	// Token after lane: queued ops must not run with stale token.
	token := s.guestProfileReady(w, "轮换浏览器档案")
	if token == "" {
		return
	}
	s.browserProfiles.mu.Lock()
	store, err := s.loadBrowserProfiles()
	s.browserProfiles.mu.Unlock()
	if err != nil {
		requestError(w, err)
		return
	}
	idx := store.findIndex(id)
	if idx < 0 {
		http.Error(w, "未找到指定的浏览器环境", http.StatusNotFound)
		return
	}
	p := store.Profiles[idx]
	nextFP, err := randomBrowserFingerprint(&p.Fingerprint)
	if err != nil {
		requestError(w, err)
		return
	}
	// Preserve user's explicit WebGL/Canvas/WebRTC/Graphics/Scale policy during identity rotation.
	nextFP.GraphicsBackend = p.Fingerprint.GraphicsBackend
	nextFP.WebGL = p.Fingerprint.WebGL
	nextFP.Canvas = p.Fingerprint.Canvas
	nextFP.WebRTCPolicy = p.Fingerprint.WebRTCPolicy
	nextFP.DisplayScale = p.Fingerprint.DisplayScale

	payload, _ := json.Marshal(map[string]string{"id": id})
	data, err := s.guestAPI(r.Context(), token, http.MethodPost, "/profile-rotate", payload)
	if err != nil {
		requestError(w, err)
		return
	}
	if !validGuestOK(data) {
		requestError(w, errors.New("客机返回的浏览器档案轮换结果无效，请重试"))
		return
	}
	s.stopAccountNetworkLinkKind(id, "profile")

	p.Fingerprint = nextFP
	p.RotationCount++
	p.UpdatedAt = time.Now().UTC()
	s.browserProfiles.mu.Lock()
	fresh, loadErr := s.loadBrowserProfiles()
	if loadErr == nil {
		if freshIdx := fresh.findIndex(id); freshIdx >= 0 {
			p.LastOpenedAt = fresh.Profiles[freshIdx].LastOpenedAt
			fresh.Profiles[freshIdx] = p
			loadErr = s.saveBrowserProfiles(fresh)
		} else {
			loadErr = errors.New("profile gone")
		}
	}
	s.browserProfiles.mu.Unlock()
	if loadErr != nil {
		requestError(w, errors.New("客机 Cookie 已清除，但宿主档案保存失败，请重试轮换"))
		return
	}
	jsonReply(w, p)
}

func (s *Server) dropBrowserProfileNetwork(parent context.Context, id string) error {
	if !s.accountDesktopsSupported() || !s.vmRunning() {
		s.stopAccountNetworkLinkKind(id, "profile")
		return nil
	}
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	return s.dropAccountNetworkKind(ctx, id, "profile")
}

func (s *Server) deleteBrowserProfile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validClaudeID(id) {
		http.Error(w, "浏览器环境标识无效", http.StatusBadRequest)
		return
	}

	unlockLane, laneErr := s.browserProfiles.lockLane(r.Context(), id)
	if laneErr != nil {
		http.Error(w, "浏览器档案操作进行中，请稍后重试", http.StatusConflict)
		return
	}
	defer unlockLane()
	if r.Context().Err() != nil {
		http.Error(w, "请求已取消，请重试", http.StatusConflict)
		return
	}
	// Token after lane: queued ops must not run with stale token.
	token := s.guestProfileReady(w, "删除浏览器档案")
	if token == "" {
		return
	}
	s.browserProfiles.mu.Lock()
	store, err := s.loadBrowserProfiles()
	s.browserProfiles.mu.Unlock()
	if err != nil {
		requestError(w, err)
		return
	}
	idx := store.findIndex(id)
	if idx < 0 {
		http.Error(w, "未找到指定的浏览器环境", http.StatusNotFound)
		return
	}

	payload, _ := json.Marshal(map[string]string{"id": id})
	data, err := s.guestAPI(r.Context(), token, http.MethodPost, "/profile-delete", payload)
	if err != nil {
		requestError(w, err)
		return
	}
	if !validGuestOK(data) {
		requestError(w, errors.New("客机返回的浏览器档案删除结果无效，请重试"))
		return
	}
	if err := s.dropBrowserProfileNetwork(r.Context(), id); err != nil {
		http.Error(w, "客机档案已清除，但专属网络未移除，请重试删除", http.StatusConflict)
		return
	}

	s.browserProfiles.mu.Lock()
	fresh, loadErr := s.loadBrowserProfiles()
	if loadErr == nil {
		if freshIdx := fresh.findIndex(id); freshIdx >= 0 {
			fresh.Profiles = append(fresh.Profiles[:freshIdx], fresh.Profiles[freshIdx+1:]...)
			loadErr = s.saveBrowserProfiles(fresh)
		}
	}
	s.browserProfiles.mu.Unlock()
	if loadErr != nil {
		requestError(w, errors.New("客机数据已清除，但宿主档案保存失败，请重试删除"))
		return
	}
	jsonReply(w, map[string]any{"ok": true, "id": id})
}
