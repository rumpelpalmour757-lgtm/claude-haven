package main

// Portable logic for checking that the process observed after ShellExecute is
// the one this request started. Windows-specific collection lives in
// winlaunch_desktop_windows.go; this file has no platform APIs so the
// fail-closed rules can be tested on every host.

import (
	"fmt"
	"path/filepath"
	"strings"
)

type desktopProcess struct {
	PID     uint32
	SID     string
	Session uint32
	Created uint64
	Image   string
}

type desktopLaunchState uint8

const (
	desktopLaunchUnverified desktopLaunchState = iota
	desktopLaunchConfirmed
	desktopLaunchRejected
)

type desktopLaunchDecision struct {
	State  desktopLaunchState
	PID    uint32
	Reason string
}

func sameProcess(a, b desktopProcess) bool {
	return a.PID == b.PID && a.Created != 0 && a.Created == b.Created
}

func pathInside(root, path string) bool {
	if root == "" || path == "" {
		return false
	}
	root, path = filepath.Clean(root), filepath.Clean(path)
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}

func decideDesktopLaunch(before, after []desktopProcess, expectedSID string, session uint32, packageRoot string, started uint64) desktopLaunchDecision {
	if expectedSID == "" || packageRoot == "" || session == 0 {
		return desktopLaunchDecision{State: desktopLaunchRejected, Reason: "缺少可核实的账户、会话或安装包路径"}
	}
	var fresh []desktopProcess
	for _, p := range after {
		if !strings.EqualFold(filepath.Base(p.Image), "Claude.exe") {
			continue
		}
		old := false
		for _, b := range before {
			if sameProcess(p, b) {
				old = true
				break
			}
		}
		if !old {
			fresh = append(fresh, p)
		}
	}
	if len(fresh) == 0 {
		return desktopLaunchDecision{State: desktopLaunchUnverified, Reason: "请求已提交，但未观察到新的 Claude 进程；已有实例可能被复用，无法确认归属"}
	}
	if len(fresh) > 1 {
		return desktopLaunchDecision{State: desktopLaunchUnverified, Reason: "观察到多个新的 Claude 进程，无法唯一确认本次启动"}
	}
	p := fresh[0]
	if p.SID != expectedSID || p.Session != session {
		return desktopLaunchDecision{State: desktopLaunchRejected, PID: p.PID, Reason: "新进程的用户或登录会话与当前账户不一致"}
	}
	if p.Created == 0 || p.Created < started {
		return desktopLaunchDecision{State: desktopLaunchUnverified, PID: p.PID, Reason: "无法确认新进程的创建时间晚于本次请求"}
	}
	if !pathInside(packageRoot, p.Image) {
		return desktopLaunchDecision{State: desktopLaunchRejected, PID: p.PID, Reason: "新进程不在已核验的 Claude 安装包目录"}
	}
	return desktopLaunchDecision{State: desktopLaunchConfirmed, PID: p.PID, Reason: "已核实唯一新进程、账户、会话、包路径与创建时间"}
}

// A rejected observation is not a rejected shell request. The OS may
// already have started the app. Report exactly one result through the UI.
func desktopOutcome(d desktopLaunchDecision) uiLaunchOutcome {
	switch d.State {
	case desktopLaunchConfirmed:
		return uiLaunchOutcome{State: uiLaunchVerified, Detail: fmt.Sprintf("新进程 %d，%s。窗口与登录仍需核对", d.PID, d.Reason)}
	case desktopLaunchRejected:
		return uiLaunchOutcome{State: uiLaunchUnverified, Err: fmt.Errorf("已提交打开请求，核验不通过：%s。未终止任何进程，请暂停使用并核对账户", d.Reason)}
	default:
		return uiLaunchOutcome{State: uiLaunchUnverified, Err: fmt.Errorf("已提交打开请求，%s。请在任务管理器中核对账户与进程", d.Reason)}
	}
}
