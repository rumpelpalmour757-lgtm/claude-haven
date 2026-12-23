package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/guestprofile"
)

// queryGuestProfiles returns the open browser environments. None can be open
// while the guest is not ready, so that is an empty answer, not an error.
func (s *Server) queryGuestProfiles(ctx context.Context) (map[string]guestProfileRuntime, error) {
	result := map[string]guestProfileRuntime{}
	s.mu.Lock()
	ready, token := s.ready, s.credentials.Token
	s.mu.Unlock()
	if !ready || token == "" {
		return result, nil
	}
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	data, err := s.guestAPI(probeCtx, token, http.MethodPost, "/profile-list", []byte("{}"))
	if err != nil {
		return result, err
	}
	var payload struct {
		Profiles []guestProfileRuntime `json:"profiles"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return result, err
	}
	for _, item := range payload.Profiles {
		result[item.ID] = item
	}
	return result, nil
}

func (s *Server) listBrowserProfiles(w http.ResponseWriter, r *http.Request) {
	s.browserProfiles.mu.Lock()
	store, err := s.loadBrowserProfiles()
	s.browserProfiles.mu.Unlock()
	if err != nil {
		requestError(w, err)
		return
	}

	nodes, nodeByID := s.proxyNodeCatalog()
	runtimeMap, _ := s.queryGuestProfiles(r.Context())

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
		MultiExitSupported bool                         `json:"multi_exit_supported"`
	}{
		Profiles:           views,
		Groups:             groups,
		ProxyNodes:         nodes,
		DefaultExit:        defaultExit,
		AudioModels:        guestprofile.AudioModels(),
		GuestProfile:       gp,
		Ready:              ready,
		MultiExitSupported: s.accountDesktopsSupported(),
	})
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

	s.browserProfiles.mu.Lock()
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
		requestError(w, err)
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

	s.browserProfiles.mu.Lock()
	defer s.browserProfiles.mu.Unlock()
	store, err := s.loadBrowserProfiles()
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
	if in.ProxyNodeID != p.ProxyNodeID {
		// Open tabs stay on the exit they were opened with. Changing it under
		// them would cut them off while they still show as running.
		open, err := s.queryGuestProfiles(r.Context())
		if err != nil {
			http.Error(w, "无法确认该浏览器环境是否在运行，暂未更改出口", http.StatusConflict)
			return
		}
		if open[id].Running {
			http.Error(w, "该浏览器环境正在运行，请先关闭它，再更改出口", http.StatusConflict)
			return
		}
	}
	if p.ProxyNodeID != "" && in.ProxyNodeID != p.ProxyNodeID {
		if in.ProxyNodeID == "" && s.accountDesktopsSupported() && s.vmRunning() {
			// The guest takes an existing namespace as an exit of the
			// environment's own; back on the shared network it must go.
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			if err := s.dropAccountNetwork(ctx, id); err != nil {
				http.Error(w, "无法移除该浏览器环境的专属网络，暂未更改出口", http.StatusConflict)
				return
			}
		}
		// Nothing more leaves through the previous exit; the next open
		// starts a relay on the new one.
		s.stopAccountNetworkLink(id)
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
	store.Profiles[idx] = p
	if err := s.saveBrowserProfiles(store); err != nil {
		requestError(w, err)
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
		requestError(w, err)
		return
	}
	jsonReply(w, cloned)
}

func (s *Server) openBrowserProfile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validClaudeID(id) {
		http.Error(w, "浏览器环境标识无效", http.StatusBadRequest)
		return
	}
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

	routeID := ""
	if p.ProxyNodeID != "" {
		if !s.accountDesktopsSupported() {
			http.Error(w, "当前环境版本不支持多环境独立出口，请先更新客机组件", http.StatusNotImplemented)
			return
		}
		if err := s.ensureAccountNetwork(r.Context(), p.ID, p.ProxyNodeID); err != nil {
			requestError(w, err)
			return
		}
		routeID = p.ID
	}

	tz, lang := s.resolveProfileRegion(p)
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
		"locale":           p.Locale,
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
		if routeID != "" {
			s.stopAccountNetworkLink(p.ID)
		}
		requestError(w, err)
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

	var runtimeState json.RawMessage
	if json.Valid(rawRuntime) {
		runtimeState = rawRuntime
	}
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
	s.mu.Lock()
	ready, token := s.ready, s.credentials.Token
	s.mu.Unlock()
	if ready && token != "" {
		payload, _ := json.Marshal(map[string]string{"id": id})
		if _, err := s.guestAPI(r.Context(), token, http.MethodPost, "/profile-close", payload); err != nil {
			requestError(w, err)
			return
		}
	}
	s.stopAccountNetworkLink(id)
	jsonReply(w, map[string]any{"ok": true, "id": id})
}

func (s *Server) rotateBrowserProfile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validClaudeID(id) {
		http.Error(w, "浏览器环境标识无效", http.StatusBadRequest)
		return
	}

	s.mu.Lock()
	ready, token := s.ready, s.credentials.Token
	s.mu.Unlock()
	if ready && token != "" {
		payload, _ := json.Marshal(map[string]string{"id": id})
		if _, err := s.guestAPI(r.Context(), token, http.MethodPost, "/profile-rotate", payload); err != nil {
			requestError(w, err)
			return
		}
	}
	s.stopAccountNetworkLink(id)

	s.browserProfiles.mu.Lock()
	defer s.browserProfiles.mu.Unlock()
	store, err := s.loadBrowserProfiles()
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

	p.Fingerprint = nextFP
	p.RotationCount++
	p.UpdatedAt = time.Now().UTC()
	store.Profiles[idx] = p
	if err := s.saveBrowserProfiles(store); err != nil {
		requestError(w, err)
		return
	}
	jsonReply(w, p)
}

func (s *Server) deleteBrowserProfile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validClaudeID(id) {
		http.Error(w, "浏览器环境标识无效", http.StatusBadRequest)
		return
	}

	s.mu.Lock()
	ready, token := s.ready, s.credentials.Token
	s.mu.Unlock()
	if ready && token != "" {
		payload, _ := json.Marshal(map[string]string{"id": id})
		if _, err := s.guestAPI(r.Context(), token, http.MethodPost, "/profile-delete", payload); err != nil {
			requestError(w, err)
			return
		}
	}
	s.stopAccountNetworkLink(id)

	s.browserProfiles.mu.Lock()
	defer s.browserProfiles.mu.Unlock()
	store, err := s.loadBrowserProfiles()
	if err != nil {
		requestError(w, err)
		return
	}
	idx := store.findIndex(id)
	if idx < 0 {
		http.Error(w, "未找到指定的浏览器环境", http.StatusNotFound)
		return
	}
	// Only a listed environment's namespace goes: accounts' namespaces share
	// the guest's net-<id> names. A stopped environment has none, so
	// deletion is never stuck on an unreachable guest.
	if s.accountDesktopsSupported() && s.vmRunning() {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		if err := s.dropAccountNetwork(ctx, id); err != nil {
			http.Error(w, "无法移除该浏览器环境的专属网络，请重新连接环境或先停止环境，再删除", http.StatusConflict)
			return
		}
	}
	store.Profiles = append(store.Profiles[:idx], store.Profiles[idx+1:]...)
	if err := s.saveBrowserProfiles(store); err != nil {
		requestError(w, err)
		return
	}
	jsonReply(w, map[string]any{"ok": true, "id": id})
}
