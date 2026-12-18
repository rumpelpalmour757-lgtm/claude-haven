package workbench

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/cage"
	"github.com/Lee-xeo/Claude-Cage/internal/exitpolicy"
	"github.com/Lee-xeo/Claude-Cage/internal/guestprofile"
	"github.com/Lee-xeo/Claude-Cage/internal/managedproxy"
	"github.com/lima-vm/lima/v2/pkg/guestidentity"
)

const (
	browserProfilesFilename = "browser-profiles.json"
	browserProfilesVersion  = 1
	maxBrowserProfiles      = 256
	defaultProfileGroup     = "默认分组"
)

var (
	profileSuffixPattern   = regexp.MustCompile(`^[a-f0-9]{16}$`)
	profileHostnamePattern = regexp.MustCompile(`^[A-Za-z](?:[A-Za-z0-9-]{0,13}[A-Za-z0-9])?$`)
	profileLocalePattern   = regexp.MustCompile(`^[A-Za-z]{2,3}(?:_[A-Za-z]{2})?(?:\.UTF-8)?$`)
)

var browserProfileWindowPresets = [][2]int{
	{1280, 720},
	{1280, 800},
	{1366, 768},
	{1440, 900},
	{1600, 900},
	{1920, 1080},
}

var browserProfileDisplayPresets = [][2]int{
	{1920, 1080},
	{1920, 1200},
	{2560, 1440},
	{2560, 1600},
	{2880, 1800},
	{3840, 2160},
}

type browserProfileManager struct {
	// mu guards only short store load-modify-save sections. Per-profile
	// lanes serialize one profile's whole operation across guest/network
	// calls, so a slow open/close of profile A no longer freezes other
	// profiles. Lanes are per-id (no stripe collisions), ctx-cancellable
	// while queued, and capped: the old striped Mutex queued unbounded
	// handler goroutines that could not leave on client disconnect.
	mu     sync.Mutex
	laneMu sync.Mutex
	lanes  map[string]*browserProfileLane
}

type browserProfileLane struct {
	sem     chan struct{}
	refs    int
	pending int
}

var errProfileLaneBusy = errors.New("浏览器档案操作进行中，请稍后重试")

func (m *browserProfileManager) lockLane(ctx context.Context, id string) (func(), error) {
	m.laneMu.Lock()
	if m.lanes == nil {
		m.lanes = map[string]*browserProfileLane{}
	}
	lane := m.lanes[id]
	if lane == nil {
		lane = &browserProfileLane{sem: make(chan struct{}, 1)}
		lane.sem <- struct{}{}
		m.lanes[id] = lane
	}
	if lane.pending >= 16 {
		m.laneMu.Unlock()
		return nil, errProfileLaneBusy
	}
	lane.refs++
	lane.pending++
	m.laneMu.Unlock()
	release := func() {
		m.laneMu.Lock()
		lane.refs--
		lane.pending--
		if lane.refs == 0 {
			delete(m.lanes, id)
		}
		m.laneMu.Unlock()
	}
	select {
	case <-lane.sem:
		var once sync.Once
		return func() {
			once.Do(func() {
				lane.sem <- struct{}{}
				release()
			})
		}, nil
	case <-ctx.Done():
		release()
		return nil, ctx.Err()
	}
}

// BrowserProfileFingerprint holds per-profile browser fingerprint and hardware
// presentation parameters. NativeCage never fabricates spoofed GPU strings.
//
// Only BrowserWidth/BrowserHeight/DisplayScale are applied in the guest
// today (CDP Emulation.setDeviceMetricsOverride), alongside timezone and
// locale. WebRTCPolicy is recorded but not per-profile: Chromium runs with
// the global --force-webrtc-ip-handling-policy=disable_non_proxied_udp flag,
// so "disabled" does not change behavior. DisplayWidth/DisplayHeight,
// GraphicsBackend, WebGL, Canvas, AudioModel, HostnameHint and
// ExtensionSuffix likewise have no guest application path yet; they are
// stored preferences, not applied settings, and must not be presented as
// effective.
type BrowserProfileFingerprint struct {
	DisplayWidth     int     `json:"display_width"`
	DisplayHeight    int     `json:"display_height"`
	BrowserWidth     int     `json:"browser_width"`
	BrowserHeight    int     `json:"browser_height"`
	DisplayScale     float64 `json:"display_scale"`
	GraphicsBackend  string  `json:"graphics_backend"`
	WebGL            string  `json:"webgl"`
	Canvas           string  `json:"canvas"`
	WebRTCPolicy     string  `json:"webrtc_policy"`
	AudioModel       string  `json:"audio_model"`
	AudioDescription string  `json:"audio_description"`
	HostnameHint     string  `json:"hostname_hint"`
	ExtensionSuffix  string  `json:"extension_suffix"`
}

// BrowserProfile represents one AdsPower-style isolated browser environment
// backed by NativeCage's VM isolation, per-node Linux netns routing, and
// encrypted per-context Cookie storage.
type BrowserProfile struct {
	ID              string                    `json:"id"`
	Number          int                       `json:"number"`
	Name            string                    `json:"name"`
	Group           string                    `json:"group"`
	Tags            []string                  `json:"tags,omitempty"`
	Notes           string                    `json:"notes,omitempty"`
	ProxyNodeID     string                    `json:"proxy_node_id,omitempty"`
	ExitPolicy      *exitpolicy.Policy        `json:"exit_policy,omitempty"`
	AutoTimezone    bool                      `json:"auto_timezone"`
	AutoLanguage    bool                      `json:"auto_language"`
	Timezone        string                    `json:"timezone,omitempty"`
	Locale          string                    `json:"locale,omitempty"`
	BrowserLanguage string                    `json:"browser_language,omitempty"`
	StartupURLs     []string                  `json:"startup_urls,omitempty"`
	Fingerprint     BrowserProfileFingerprint `json:"fingerprint"`
	CreatedAt       time.Time                 `json:"created_at"`
	UpdatedAt       time.Time                 `json:"updated_at"`
	LastOpenedAt    *time.Time                `json:"last_opened_at,omitempty"`
	RotationCount   int                       `json:"rotation_count,omitempty"`
}

type browserProfileStore struct {
	Version    int              `json:"version"`
	NextNumber int              `json:"next_number"`
	Profiles   []BrowserProfile `json:"profiles"`
}

type browserProfileInput struct {
	Name            string                     `json:"name"`
	Group           string                     `json:"group,omitempty"`
	Tags            []string                   `json:"tags,omitempty"`
	Notes           string                     `json:"notes,omitempty"`
	ProxyNodeID     string                     `json:"proxy_node_id,omitempty"`
	ExitPolicy      *exitpolicy.Policy         `json:"exit_policy,omitempty"`
	AutoTimezone    *bool                      `json:"auto_timezone,omitempty"`
	AutoLanguage    *bool                      `json:"auto_language,omitempty"`
	Timezone        string                     `json:"timezone,omitempty"`
	Locale          string                     `json:"locale,omitempty"`
	BrowserLanguage string                     `json:"browser_language,omitempty"`
	StartupURLs     []string                   `json:"startup_urls,omitempty"`
	Fingerprint     *BrowserProfileFingerprint `json:"fingerprint,omitempty"`
}

type guestProfileRuntime struct {
	ID          string   `json:"id"`
	Running     bool     `json:"running"`
	TabCount    int      `json:"tab_count"`
	TabIDs      []string `json:"tab_ids,omitempty"`
	ActiveTabID string   `json:"active_tab_id,omitempty"`
	ActiveURL   string   `json:"active_url,omitempty"`
	RouteID     string   `json:"route_id,omitempty"`
	Timezone    string   `json:"timezone,omitempty"`
	Language    string   `json:"language,omitempty"`
	Locale      string   `json:"locale,omitempty"`
	CookieCount int      `json:"cookie_count,omitempty"`
	// SessionOverrideError is set when a timezone/locale/viewport override
	// was rejected for a running tab, so the configured region is not in
	// effect there; NavigationError is set when a startup page failed to
	// load (Page.navigate errorText) and its tab sits on an error page;
	// CookieSaveError is set when persisting cookies failed
	// in the guest;
	// DroppedPartitionedCookies counts opaque-partition cookies that cannot
	// be restored after restart; DownloadsIsolated is false when the
	// per-profile download directory could not be applied, in which case
	// DownloadsDenied is true (downloads are denied for the context rather
	// than falling back to the shared directory; startup aborts if the
	// deny cannot be enforced).
	CookieSaveError           string `json:"cookie_save_error,omitempty"`
	SessionOverrideError      string `json:"session_override_error,omitempty"`
	NavigationError           string `json:"navigation_error,omitempty"`
	DroppedPartitionedCookies int    `json:"dropped_partitioned_cookies,omitempty"`
	DownloadsIsolated         *bool  `json:"downloads_isolated,omitempty"`
	DownloadsDenied           *bool  `json:"downloads_denied,omitempty"`
	DownloadsReason           string `json:"downloads_reason,omitempty"`
	CookieSaveErrorCode       string `json:"cookie_save_error_code,omitempty"`
	OpenedAt                  string `json:"opened_at,omitempty"`
}

type browserProfileProxySummary struct {
	NodeID      string `json:"node_id"`
	NodeName    string `json:"node_name"`
	NodeType    string `json:"node_type,omitempty"`
	SourceName  string `json:"source_name,omitempty"`
	Available   bool   `json:"available"`
	CountryCode string `json:"country_code,omitempty"`
	Region      string `json:"region,omitempty"`
	City        string `json:"city,omitempty"`
	Timezone    string `json:"timezone,omitempty"`
	IP          string `json:"ip,omitempty"`
}

type browserProfileView struct {
	BrowserProfile
	Running     bool     `json:"running"`
	TabCount    int      `json:"tab_count"`
	TabIDs      []string `json:"tab_ids,omitempty"`
	ActiveTabID string   `json:"active_tab_id,omitempty"`
	ActiveURL   string   `json:"active_url,omitempty"`
	CookieCount int      `json:"cookie_count,omitempty"`
	// See guestProfileRuntime for the meaning of these three fields.
	RuntimeTimezone           string                      `json:"runtime_timezone,omitempty"`
	RuntimeLanguage           string                      `json:"runtime_language,omitempty"`
	RuntimeLocale             string                      `json:"runtime_locale,omitempty"`
	CookieSaveError           string                      `json:"cookie_save_error,omitempty"`
	SessionOverrideError      string                      `json:"session_override_error,omitempty"`
	NavigationError           string                      `json:"navigation_error,omitempty"`
	DroppedPartitionedCookies int                         `json:"dropped_partitioned_cookies,omitempty"`
	DownloadsIsolated         *bool                       `json:"downloads_isolated,omitempty"`
	DownloadsDenied           *bool                       `json:"downloads_denied,omitempty"`
	DownloadsReason           string                      `json:"downloads_reason,omitempty"`
	CookieSaveErrorCode       string                      `json:"cookie_save_error_code,omitempty"`
	Proxy                     *browserProfileProxySummary `json:"proxy,omitempty"`
}

func profileChoose(n int) (int, error) {
	if n <= 0 {
		return 0, errors.New("随机选项为空")
	}
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		return 0, err
	}
	return int(v.Int64()), nil
}

func profileRandomHex(bytesLen int) (string, error) {
	buf := make([]byte, bytesLen)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func (s *Server) browserProfilesPath() string {
	return filepath.Join(s.profile, browserProfilesFilename)
}

func (s *Server) loadBrowserProfiles() (browserProfileStore, error) {
	store := browserProfileStore{
		Version:    browserProfilesVersion,
		NextNumber: 1,
		Profiles:   []BrowserProfile{},
	}
	data, err := os.ReadFile(s.browserProfilesPath())
	if os.IsNotExist(err) {
		return store, nil
	}
	if err != nil || json.Unmarshal(data, &store) != nil {
		return store, errors.New("浏览器档案文件无法读取，请检查配置目录或恢复备份")
	}
	if store.Version == 0 {
		store.Version = browserProfilesVersion
	}
	if store.Version < 0 || store.Version > browserProfilesVersion {
		return store, errors.New("浏览器档案文件版本不受支持，请更新程序或恢复备份")
	}
	if store.Profiles == nil {
		store.Profiles = []BrowserProfile{}
	}
	if len(store.Profiles) > maxBrowserProfiles {
		return store, errors.New("浏览器档案文件含过多记录，请从备份恢复")
	}
	ids := make(map[string]bool, len(store.Profiles))
	numbers := make(map[int]bool, len(store.Profiles))
	maxNum := 0
	for i := range store.Profiles {
		p := &store.Profiles[i]
		if !validClaudeID(p.ID) || ids[p.ID] || p.Number <= 0 || numbers[p.Number] || p.RotationCount < 0 {
			return store, errors.New("浏览器档案文件含无效或重复的记录，请从备份恢复")
		}
		if p.ProxyNodeID != "" && !validClaudeID(p.ProxyNodeID) {
			return store, errors.New("浏览器档案文件含无效的代理节点，请从备份恢复")
		}
		if p.ExitPolicy != nil {
			if err := p.ExitPolicy.Validate(); err != nil {
				return store, errors.New("浏览器档案文件含无效的出口策略，请从备份恢复")
			}
		}
		if _, err := normalizeProfileName(p.Name, p.Number); err != nil {
			return store, errors.New("浏览器档案文件含无效的环境名称，请从备份恢复")
		}
		if _, err := normalizeProfileGroup(p.Group); err != nil {
			return store, errors.New("浏览器档案文件含无效的分组名称，请从备份恢复")
		}
		if _, err := normalizeProfileTags(p.Tags); err != nil {
			return store, errors.New("浏览器档案文件含无效的标签，请从备份恢复")
		}
		if _, err := normalizeProfileNotes(p.Notes); err != nil {
			return store, errors.New("浏览器档案文件含无效的备注，请从备份恢复")
		}
		if _, err := normalizeStartupURLs(p.StartupURLs); err != nil {
			return store, errors.New("浏览器档案文件含无效的启动页，请从备份恢复")
		}
		if _, _, _, err := normalizeProfileRegion(p.AutoTimezone, p.AutoLanguage, p.Timezone, p.Locale, p.BrowserLanguage); err != nil {
			return store, errors.New("浏览器档案文件含无效的时区或语言设置，请从备份恢复")
		}
		// Validate fingerprint ranges/enums without assigning the
		// normalized copy, so loading never invents values (such as a
		// random extension suffix) that were not in the file.
		if _, err := normalizeFingerprint(&p.Fingerprint, p.Fingerprint); err != nil {
			return store, errors.New("浏览器档案文件含无效的指纹设置，请从备份恢复")
		}
		ids[p.ID] = true
		numbers[p.Number] = true
		if p.Number > maxNum {
			maxNum = p.Number
		}
	}
	if store.NextNumber <= maxNum {
		store.NextNumber = maxNum + 1
	}
	return store, nil
}

func (s *Server) saveBrowserProfiles(store browserProfileStore) error {
	store.Version = browserProfilesVersion
	if store.Profiles == nil {
		store.Profiles = []BrowserProfile{}
	}
	return writePrivate(s.browserProfilesPath(), store)
}

func (store *browserProfileStore) findIndex(id string) int {
	for i := range store.Profiles {
		if store.Profiles[i].ID == id {
			return i
		}
	}
	return -1
}

func randomBrowserFingerprint(avoid *BrowserProfileFingerprint) (BrowserProfileFingerprint, error) {
	var fp BrowserProfileFingerprint
	dispIdx, err := profileChoose(len(browserProfileDisplayPresets))
	if err != nil {
		return fp, err
	}
	fp.DisplayWidth = browserProfileDisplayPresets[dispIdx][0]
	fp.DisplayHeight = browserProfileDisplayPresets[dispIdx][1]

	var fitting [][2]int
	for _, size := range browserProfileWindowPresets {
		if size[0] <= fp.DisplayWidth && size[1] <= fp.DisplayHeight {
			fitting = append(fitting, size)
		}
	}
	if len(fitting) == 0 {
		fitting = [][2]int{{1440, 900}}
	}
	winIdx, err := profileChoose(len(fitting))
	if err != nil {
		return fp, err
	}
	if avoid != nil && len(fitting) > 1 && fitting[winIdx][0] == avoid.BrowserWidth && fitting[winIdx][1] == avoid.BrowserHeight {
		winIdx = (winIdx + 1) % len(fitting)
	}
	fp.BrowserWidth = fitting[winIdx][0]
	fp.BrowserHeight = fitting[winIdx][1]
	fp.DisplayScale = 2
	fp.GraphicsBackend = "auto"
	fp.WebGL = "native"
	fp.Canvas = "native"
	fp.WebRTCPolicy = "disable_non_proxied_udp"

	models := guestprofile.AudioModels()
	if len(models) > 0 {
		aIdx, err := profileChoose(len(models))
		if err != nil {
			return fp, err
		}
		if avoid != nil && len(models) > 1 && models[aIdx].ID == avoid.AudioModel {
			aIdx = (aIdx + 1) % len(models)
		}
		fp.AudioModel = models[aIdx].ID
		fp.AudioDescription = models[aIdx].Label
	}

	if ident, err := guestidentity.New(); err == nil && ident.Hostname != "" {
		fp.HostnameHint = ident.Hostname
	}
	suffix, err := profileRandomHex(8)
	if err != nil {
		return fp, err
	}
	fp.ExtensionSuffix = suffix
	return fp, nil
}

func normalizeFingerprint(in *BrowserProfileFingerprint, base BrowserProfileFingerprint) (BrowserProfileFingerprint, error) {
	fp := base
	if in != nil {
		// Each dimension merges independently like every other field:
		// paired assignment zeroed the omitted dimension, which then
		// silently reset to the hardcoded default (wave47).
		if in.DisplayWidth != 0 {
			fp.DisplayWidth = in.DisplayWidth
		}
		if in.DisplayHeight != 0 {
			fp.DisplayHeight = in.DisplayHeight
		}
		if in.BrowserWidth != 0 {
			fp.BrowserWidth = in.BrowserWidth
		}
		if in.BrowserHeight != 0 {
			fp.BrowserHeight = in.BrowserHeight
		}
		if in.DisplayScale != 0 {
			fp.DisplayScale = in.DisplayScale
		}
		if in.GraphicsBackend != "" {
			fp.GraphicsBackend = strings.TrimSpace(in.GraphicsBackend)
		}
		if in.WebGL != "" {
			fp.WebGL = strings.TrimSpace(in.WebGL)
		}
		if in.Canvas != "" {
			fp.Canvas = strings.TrimSpace(in.Canvas)
		}
		if in.WebRTCPolicy != "" {
			fp.WebRTCPolicy = strings.TrimSpace(in.WebRTCPolicy)
		}
		if in.AudioModel != "" {
			fp.AudioModel = strings.TrimSpace(in.AudioModel)
			fp.AudioDescription = strings.TrimSpace(in.AudioDescription)
		}
		if in.HostnameHint != "" {
			fp.HostnameHint = strings.TrimSpace(in.HostnameHint)
		}
		if in.ExtensionSuffix != "" {
			fp.ExtensionSuffix = strings.ToLower(strings.TrimSpace(in.ExtensionSuffix))
		}
	}

	if fp.DisplayWidth == 0 {
		fp.DisplayWidth = 1920
	}
	if fp.DisplayHeight == 0 {
		fp.DisplayHeight = 1080
	}
	if fp.BrowserWidth == 0 {
		fp.BrowserWidth = 1440
	}
	if fp.BrowserHeight == 0 {
		fp.BrowserHeight = 900
	}
	if fp.DisplayWidth < 800 || fp.DisplayWidth > 3840 || fp.DisplayHeight < 600 || fp.DisplayHeight > 2160 {
		return fp, errors.New("虚拟显示尺寸无效：宽 800–3840，高 600–2160")
	}
	if fp.BrowserWidth < 800 || fp.BrowserWidth > 3840 || fp.BrowserHeight < 600 || fp.BrowserHeight > 2160 {
		return fp, errors.New("浏览器窗口尺寸无效：宽 800–3840，高 600–2160")
	}
	if fp.BrowserWidth > fp.DisplayWidth || fp.BrowserHeight > fp.DisplayHeight {
		return fp, errors.New("浏览器窗口尺寸不能大于虚拟显示尺寸")
	}
	if fp.DisplayScale == 0 {
		fp.DisplayScale = 2
	}
	if fp.DisplayScale != 1 && fp.DisplayScale != 1.5 && fp.DisplayScale != 2 {
		return fp, errors.New("显示缩放仅支持 1、1.5 或 2")
	}
	if fp.GraphicsBackend == "" {
		fp.GraphicsBackend = "auto"
	}
	switch fp.GraphicsBackend {
	case "auto", "opengl", "vulkan", "software":
	default:
		return fp, errors.New("图形渲染后端无效")
	}
	if fp.WebGL == "" {
		fp.WebGL = "native"
	}
	if fp.WebGL != "native" && fp.WebGL != "disabled" {
		return fp, errors.New("WebGL 策略仅支持 native 或 disabled")
	}
	if fp.WebGL == "disabled" && fp.GraphicsBackend != "auto" {
		return fp, errors.New("关闭 WebGL 时请将图形后端保持为 auto")
	}
	if fp.Canvas == "" {
		fp.Canvas = "native"
	}
	if fp.Canvas != "native" && fp.Canvas != "blocked" {
		return fp, errors.New("Canvas 策略仅支持 native 或 blocked")
	}
	if fp.WebRTCPolicy == "" {
		fp.WebRTCPolicy = "disable_non_proxied_udp"
	}
	if fp.WebRTCPolicy != "disable_non_proxied_udp" && fp.WebRTCPolicy != "disabled" {
		return fp, errors.New("WebRTC 策略无效")
	}
	if fp.AudioModel != "" {
		models := guestprofile.AudioModels()
		found := false
		for _, m := range models {
			if m.ID == fp.AudioModel {
				fp.AudioDescription = m.Label
				found = true
				break
			}
		}
		if !found {
			return fp, errors.New("所选音频设备型号不存在")
		}
	}
	if fp.HostnameHint != "" && !profileHostnamePattern.MatchString(fp.HostnameHint) {
		return fp, errors.New("主机标识须为 1–15 位 ASCII 字母、数字或连字符，以字母开头")
	}
	if fp.ExtensionSuffix == "" {
		suffix, err := profileRandomHex(8)
		if err != nil {
			return fp, err
		}
		fp.ExtensionSuffix = suffix
	} else if !profileSuffixPattern.MatchString(fp.ExtensionSuffix) {
		return fp, errors.New("扩展实例标识须为 16 位小写十六进制字符")
	}
	return fp, nil
}

func normalizeProfileName(raw string, number int) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return fmt.Sprintf("环境 #%d", number), nil
	}
	if !validClaudeLabel(name) {
		return "", errors.New("环境名称长度须在 1–64 个字符内，且不能包含控制字符")
	}
	return name, nil
}

func normalizeProfileGroup(raw string) (string, error) {
	group := strings.TrimSpace(raw)
	if group == "" {
		return defaultProfileGroup, nil
	}
	if !validClaudeLabel(group) {
		return "", errors.New("分组名称长度须在 1–64 个字符内，且不能包含控制字符")
	}
	return group, nil
}

func normalizeProfileTags(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		tag := strings.TrimSpace(item)
		if tag == "" {
			continue
		}
		if len([]rune(tag)) > 24 || strings.ContainsFunc(tag, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			return nil, errors.New("每个标签不超过 24 个字符，且不能包含控制字符")
		}
		if !slices.Contains(out, tag) {
			out = append(out, tag)
		}
		if len(out) > 12 {
			return nil, errors.New("单个环境最多设置 12 个标签")
		}
	}
	return out, nil
}

func normalizeProfileNotes(raw string) (string, error) {
	notes := strings.TrimSpace(raw)
	if len([]rune(notes)) > 1000 {
		return "", errors.New("备注不能超过 1000 个字符")
	}
	return notes, nil
}

// Go url.Parse accepts out-of-range numeric ports the guest's JS URL
// rejects, so a saved startup/home URL was silently dropped guest-side
// and Bing opened instead (wave44). Zone hosts (%25eth0) likewise.
func validURLPort(parsed *url.URL) bool {
	if parsed == nil || strings.Contains(parsed.Host, "%") {
		return false
	}
	port := parsed.Port()
	if port == "" {
		return true
	}
	value := 0
	for _, c := range port {
		if c < '0' || c > '9' {
			return false
		}
		value = value*10 + int(c-'0')
		if value > 65535 {
			return false
		}
	}
	return value >= 1
}

func normalizeStartupURLs(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		value := strings.TrimSpace(item)
		if value == "" {
			continue
		}
		parsed, err := url.Parse(value)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" || parsed.User != nil || !validURLPort(parsed) {
			return nil, errors.New("启动页仅支持不含账号密码的 http:// 或 https:// 网址")
		}
		if len(value) > 2048 {
			return nil, errors.New("启动页网址过长")
		}
		if !slices.Contains(out, parsed.String()) {
			out = append(out, parsed.String())
		}
		if len(out) > 8 {
			return nil, errors.New("单个环境最多配置 8 个启动页")
		}
	}
	return out, nil
}

func normalizeProfileRegion(autoTZ, autoLang bool, tz, locale, lang string) (string, string, string, error) {
	tz = strings.TrimSpace(tz)
	locale = strings.TrimSpace(locale)
	lang = strings.TrimSpace(lang)
	if autoTZ && tz != "" {
		if tz == "Local" {
			tz = "" // auto: clear dirty stored value like lang/locale (wave47)
		} else if _, err := time.LoadLocation(tz); err != nil {
			tz = ""
		}
	}
	if !autoTZ && tz != "" {
		if tz == "Local" {
			return "", "", "", errors.New("不能使用宿主机 Local 时区，请指定标准 IANA 时区（如 America/New_York）")
		}
		if _, err := time.LoadLocation(tz); err != nil {
			return "", "", "", errors.New("时区无效，请使用标准 IANA 时区名称（如 America/New_York、Asia/Tokyo）")
		}
	}
	if lang != "" && !accountLanguagePattern.MatchString(lang) {
		if !autoLang {
			return "", "", "", errors.New("浏览器语言格式无效（如 en-US、ja-JP）")
		}
		lang = "" // auto: clear dirty stored value instead of leaking it at open
	}
	if locale != "" && !profileLocalePattern.MatchString(locale) {
		if !autoLang {
			return "", "", "", errors.New("区域设置格式无效（如 en_US.UTF-8）")
		}
		locale = ""
	}
	return tz, locale, lang, nil
}

func (s *Server) resolveProfileRegion(p BrowserProfile) (tz, lang string) {
	if !p.AutoTimezone && p.Timezone != "" {
		tz = p.Timezone
	}
	if !p.AutoLanguage && p.BrowserLanguage != "" {
		lang = p.BrowserLanguage
	}
	if !p.AutoTimezone && !p.AutoLanguage {
		return tz, lang
	}
	var country, detectedTZ string
	if p.ProxyNodeID != "" {
		if loc, ok := cage.LoadNodeLocation(s.profile, p.ProxyNodeID); ok {
			country = loc.CountryCode
			detectedTZ = loc.Timezone
		}
		if country == "" {
			if store, err := managedproxy.Load(s.profile); err == nil {
				if policy, ok := store.ExitPolicies[p.ProxyNodeID]; ok {
					country = strings.ToUpper(strings.TrimSpace(policy.CountryCode))
				}
			}
		}
	} else {
		s.mu.Lock()
		loc := s.location
		s.mu.Unlock()
		if loc != nil {
			country = strings.ToUpper(strings.TrimSpace(loc.CountryCode))
			detectedTZ = strings.TrimSpace(loc.Timezone)
		}
	}
	if p.AutoTimezone && detectedTZ != "" && detectedTZ != "Local" {
		if _, err := time.LoadLocation(detectedTZ); err == nil {
			tz = detectedTZ
		}
	}
	if p.AutoLanguage && country != "" {
		if _, browser := languageSuggestion(country); accountLanguagePattern.MatchString(browser) {
			lang = browser
		}
	}
	return tz, lang
}

func (s *Server) proxyNodeCatalog() ([]browserProfileProxySummary, map[string]browserProfileProxySummary) {
	byID := map[string]browserProfileProxySummary{}
	var list []browserProfileProxySummary
	store, err := managedproxy.Load(s.profile)
	if err != nil {
		return list, byID
	}
	for _, src := range store.Sources {
		for _, node := range src.Nodes {
			summary := browserProfileProxySummary{
				NodeID:     node.ID,
				NodeName:   node.Name,
				NodeType:   node.Type,
				SourceName: src.Name,
				Available:  true,
			}
			if loc, ok := cage.LoadNodeLocation(s.profile, node.ID); ok {
				summary.CountryCode = loc.CountryCode
				summary.Timezone = loc.Timezone
			}
			if policy, ok := store.ExitPolicies[node.ID]; ok {
				if summary.CountryCode == "" {
					summary.CountryCode = strings.ToUpper(strings.TrimSpace(policy.CountryCode))
				}
				summary.Region = policy.Region
				summary.City = policy.City
				summary.IP = policy.IP
			}
			list = append(list, summary)
			byID[node.ID] = summary
		}
	}
	return list, byID
}

// effectiveExitPolicy resolves the policy actually enforced for a profile:
// node policy for a bound non-selected node, otherwise the global policy.
// Profile-level exit_policy is only a constraint checked against this at
// open time; it is never silently stored-and-ignored.
func (s *Server) effectiveExitPolicy(p BrowserProfile) (exitpolicy.Policy, error) {
	cfg, err := loadConfig(s.configPath)
	if err != nil {
		return exitpolicy.Policy{}, err
	}
	if p.ProxyNodeID == "" {
		return cfg.ExitPolicy.Normalized(), nil
	}
	store, err := managedproxy.Applied(s.profile, cfg.ProxyURL, cfg.ProxyRevision)
	if err != nil {
		return exitpolicy.Policy{}, err
	}
	var policy exitpolicy.Policy
	if p.ProxyNodeID == store.Selected {
		// Enforcement merges the selected node's bound anchor too
		// (verifyNodeExit); the guard must not compare unbound.
		policy = cfg.ExitPolicy
	} else if stored, ok := store.ExitPolicies[p.ProxyNodeID]; ok {
		policy = stored
	} else {
		policy = exitpolicy.Policy{Mode: cfg.ExitPolicy.Mode, Scope: cfg.ExitPolicy.Scope}
	}
	policy = policy.Normalized()
	if err := policy.Validate(); err != nil {
		return exitpolicy.Policy{}, err
	}
	if !policy.NeedsBinding() {
		return policy, nil
	}
	// Enforcement merges the persisted Bound anchor (verifyNodeExit);
	// the guard must compare against that, not the unbound request.
	data, err := os.ReadFile(filepath.Join(managedproxy.Dir(s.profile), "account-policy", p.ProxyNodeID+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return policy, nil
	}
	if err != nil {
		return exitpolicy.Policy{}, err
	}
	var saved struct{ Requested, Bound exitpolicy.Policy }
	if json.Unmarshal(data, &saved) != nil || saved.Bound.Validate() != nil || saved.Bound.NeedsBinding() ||
		saved.Bound.Mode != saved.Requested.Mode || saved.Bound.Scope != saved.Requested.Scope ||
		exitpolicy.BoundConflicts(saved.Requested, saved.Bound) {
		return exitpolicy.Policy{}, errors.New("账号出口绑定记录无效")
	}
	if saved.Requested.Equal(policy) {
		return saved.Bound.Normalized(), nil
	}
	return policy, nil
}

// runningUnboundPolicyConflicts names running profiles that follow the
// global exit (no bound node) and carry an exit-policy constraint the
// candidate global policy would violate. Bound profiles keep their own
// node policy across a global switch; closed profiles are re-checked at
// open time.
func runningUnboundPolicyConflicts(profiles []BrowserProfile, running map[string]guestProfileRuntime, candidate exitpolicy.Policy) []string {
	var names []string
	for _, p := range profiles {
		if p.ProxyNodeID != "" || p.ExitPolicy == nil || !running[p.ID].Running {
			continue
		}
		if !p.ExitPolicy.Equal(candidate) {
			names = append(names, p.Name)
		}
	}
	return names
}
