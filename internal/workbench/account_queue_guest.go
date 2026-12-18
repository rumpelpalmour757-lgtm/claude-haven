package workbench

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
)

// Reuse the guest's CLI activity probe, not the host's sleep policy (which
// deliberately expires some waits). Only task metadata and service invocation
// IDs leave this probe. Never infer completion from an idle mouse or low CPU.
var queueActivityProbe = []byte("__name__ = 'queue_probe'\n" + string(agentActivityProbe) + `
import subprocess
view = snapshot()
view["desktops"] = {}
units = subprocess.check_output(["systemctl", "list-units", "--all", "--type=service", "--plain",
                   "--no-legend", "--full", "--no-pager", "desktop-*.service"], text=True, timeout=4)
for line in units.splitlines():
    name, loaded, active, sub, *_ = line.split()
    if active == "inactive":
        continue
    if loaded != "loaded" or active != "active" or sub != "running":
        view["unknown"] = True
        continue
    ident = subprocess.check_output(["systemctl", "show", "--property=InvocationID", "--value",
                                     name], text=True, timeout=3).strip()
    if not re.fullmatch("[0-9a-f]{32}", ident):
        raise ValueError("missing desktop identity")
    view["desktops"][name] = ident
print(json.dumps(view, separators=(",", ":")))
`)

type queueActivity struct {
	Boot      string            `json:"bootId"`
	Tasks     []json.RawMessage `json:"tasks"`
	Terminals []json.RawMessage `json:"terminals"`
	Unknown   *bool             `json:"unknown"`
	Desktops  map[string]string `json:"desktops"`
}

type queueFiles struct {
	Available *bool                 `json:"available"`
	Uploads   []json.RawMessage     `json:"uploads"`
	Downloads []browserDownloadInfo `json:"downloads"`
	Tabs      []struct {
		ID, Document, URL string
		Login             bool
	} `json:"tabs"`
}

func (files queueFiles) check() queueResult {
	if files.Uploads == nil || files.Downloads == nil {
		return queueUnknown("无法确认文件传输状态")
	}
	if len(files.Uploads) > 0 {
		return queueBusy("仍有文件选择或上传请求")
	}
	for _, file := range files.Downloads {
		switch file.State {
		case "saved", "failed", "canceled":
		case "downloading", "saving":
			return queueBusy("仍有文件正在下载或保存")
		default:
			return queueUnknown("无法确认下载状态")
		}
	}
	return queueResult{}
}

func queueActivityView(activity queueActivity, browser, desktop queueFiles, desktopID string) queueResult {
	if len(activity.Tasks) != 0 || len(activity.Terminals) != 0 {
		return queueBusy("命令行仍有任务、待审批请求或终端会话")
	}
	if activity.Boot == "" || activity.Unknown == nil || *activity.Unknown || activity.Tasks == nil ||
		activity.Terminals == nil || activity.Desktops == nil {
		return queueUnknown("无法确认虚拟机内的任务或桌面状态")
	}
	if result := browser.check(); result.State != "" {
		return result
	}
	if desktopID == "" {
		if len(activity.Desktops) != 0 {
			return queueUnknown("检测到未登记的桌面，无法确认传输状态")
		}
	} else {
		if result := desktop.check(); result.State != "" {
			return result
		}
		if desktopID == "default" {
			desktopID = "session"
		}
		_, running := activity.Desktops["desktop-"+desktopID+".service"]
		if running != (desktop.Available == nil || *desktop.Available) {
			return queueUnknown("桌面与文件服务状态不一致，请重新检查")
		}
	}
	if browser.Tabs == nil {
		return queueUnknown("无法确认浏览器页面状态")
	}
	var review []string
	if len(activity.Desktops) > 0 {
		review = append(review, "桌面应用仍在运行，无法判断应用内任务是否结束")
	}
	pages := false
	for _, tab := range browser.Tabs {
		if tab.Login {
			return queueBusy("浏览器正在登录授权")
		}
		if tab.ID == "" || tab.URL == "" {
			return queueUnknown("浏览器页面状态不完整")
		}
		if tab.URL != "about:blank" && tab.URL != defaultBrowserHomeURL {
			pages = true
		}
	}
	if pages {
		review = append(review, "浏览器仍有打开的页面")
	}
	// Bind confirmation to these application launches and page documents.
	// Do not expose window names, URLs or task IDs in responses or logs.
	b, _ := json.Marshal([]any{desktopID, activity.Desktops, browser.Tabs})
	sum := sha256.Sum256(b)
	result := queueResult{State: "idle", boot: activity.Boot, desktop: hex.EncodeToString(sum[:])}
	if len(review) > 0 {
		result.State, result.Reason = "review", strings.Join(review, "。")+"。请确认工作已保存且任务已结束"
	}
	return result
}

func (s *Server) queueGuest(ctx context.Context) queueResult {
	if probe := s.accountQueue.guestProbe; probe != nil {
		return probe(ctx)
	}
	raw, _, err := s.link().QuickInput(ctx, "exec /usr/bin/python3 -I -", queueActivityProbe, 64<<10)
	var activity queueActivity
	if err != nil || json.Unmarshal(raw, &activity) != nil {
		return queueUnknown("读取虚拟机任务状态失败")
	}
	if len(activity.Tasks) != 0 || len(activity.Terminals) != 0 {
		return queueBusy("命令行仍有任务、待审批请求或终端会话")
	}
	s.mu.Lock()
	token := s.credentials.Token
	s.mu.Unlock()
	var browser queueFiles
	tabs, err := s.guestAPI(ctx, token, http.MethodGet, "/tabs", nil)
	if err != nil || json.Unmarshal(tabs, &browser) != nil {
		return queueUnknown("无法确认浏览器任务和文件传输状态")
	}
	return s.queueDesktopActivity(ctx, activity, browser)
}

func (s *Server) queueDesktopActivity(ctx context.Context, activity queueActivity, browser queueFiles) queueResult {
	// A CLI-only account may have removed its default desktop. There is
	// no authorized broker to poll in that case. Require the guest's
	// independently observed desktop list to be empty as well.
	s.claudeAccounts.mu.Lock()
	list, err := s.loadClaudeAccounts()
	s.claudeAccounts.mu.Unlock()
	if err != nil || list.Standard || list.desktopCount() > 1 {
		return queueUnknown("无法确认桌面归属")
	}
	entries := list.desktopInstances(nil)
	if len(entries) == 0 {
		return queueActivityView(activity, browser, queueFiles{}, "")
	}
	// Inspect the raw arrays before the UI poll normalizes missing fields.
	desktopID := entries[0].ID
	var desktop queueFiles
	data, err := s.guestFilesForDesktop(ctx, desktopID, "desktop", http.MethodGet, "/requests", nil, "")
	if err != nil {
		return queueUnknown("无法读取桌面文件传输状态")
	}
	files, err := json.Marshal(data)
	if err != nil || json.Unmarshal(files, &desktop) != nil {
		return queueUnknown("无法确认桌面文件传输状态")
	}
	return queueActivityView(activity, browser, desktop, desktopID)
}
