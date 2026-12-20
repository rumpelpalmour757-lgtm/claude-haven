package main

import (
	"errors"
	"io/fs"
)

// uiRoleView tracks display-only guidance for the current terminal session.
// It is NEVER trusted for authorization or role enforcement; every privileged
// or account-scoped action still calls platformAccount / s.role / checkWorkspace.
type uiRoleView uint8

const (
	uiRoleUnverified uiRoleView = iota
	uiRoleReset
	uiRoleEmpty
	uiRoleOwner
	uiRoleWork
	uiRoleUnknown
)

func uiRoleViewFromStatus(r roleStatus) uiRoleView {
	switch r {
	case roleEmpty:
		return uiRoleEmpty
	case roleOwner:
		return uiRoleOwner
	case roleWork:
		return uiRoleWork
	default:
		return uiRoleUnknown
	}
}

// uiStatusBarLine returns a concise, beginner-friendly Chinese status and
// next-step line built purely from in-memory session observations (zero I/O,
// zero elevation, zero networking).
func uiStatusBarLine(view uiRoleView, hasOwner bool) string {
	switch view {
	case uiRoleUnverified:
		return "当前角色：待核实（首次使用请先选 20 只读查看；不改文件，按 0 随时退出）"
	case uiRoleReset:
		return "当前角色：待核实（已重置会话标记与缓存；请选 20 查角色或 3/6 重输标记）"
	case uiRoleEmpty:
		return "最近查看角色：尚无角色标记（主账户选 1；新工作账户选 3；可随时选 20 复查）"
	case uiRoleOwner:
		return "最近查看角色：主账户（选 2 建标准工作账户并切换登录，或选 18/19 核对限制）"
	case uiRoleWork:
		if hasOwner {
			return "最近查看角色：工作账户·已输标记（4/5 启动，6 导出，12-16 备份维护，7 重置）"
		}
		return "最近查看角色：工作账户·未输标记（请选 3 输入标记核对工作区；输错按 7 重置）"
	default:
		return "最近查看角色：待核实·目录异常或冲突（请保留原文件勿覆盖，换用专用标准账户）"
	}
}

// uiRoleNextStep returns concrete, beginner-friendly next actions after 20.
func uiRoleNextStep(r roleStatus) string {
	switch r {
	case roleEmpty:
		return "下一步：如果当前是日常主账户请选 1 准备样本；如果当前是新建专用工作账户请直接选 3（请勿混用）。"
	case roleOwner:
		return "下一步：主账户请勿运行工作区项 3–6。如需新建工作账户选 2；需查看或验收断网限制请分别选 18、19。"
	case roleWork:
		return "下一步：请选 3 输入主账户标记核对隔离与工作区；完成后再按需选 4/5/6 或 12–16。主账户标记输错可按 7 清空。"
	default:
		return "下一步：当前目录同时存在冲突标记或权限异常。请保留原文件，切勿覆盖或删除，改用全新专用标准账户并选 20 复核。"
	}
}

// uiLaunchState is a typed launch outcome so the UI never guesses permission
// or launch success from human-readable Chinese messages.
type uiLaunchState uint8

const (
	uiLaunchDenied uiLaunchState = iota
	uiLaunchUnverified
	uiLaunchRequested
	uiLaunchVerified
)

type uiLaunchOutcome struct {
	State  uiLaunchState
	Err    error
	Detail string
}

// uiClassifyDesktopErr maps a platformDesktop() return value to a typed
// launch outcome. A nil error from OS shell open/ShellExecute ONLY proves a
// launch request was submitted (uiLaunchRequested), NEVER uiLaunchVerified.
func uiClassifyDesktopErr(err error) uiLaunchOutcome {
	if err == nil {
		return uiLaunchOutcome{State: uiLaunchRequested}
	}
	if errors.Is(err, fs.ErrPermission) || errors.Is(err, wrongUser) {
		return uiLaunchOutcome{State: uiLaunchDenied, Err: err}
	}
	return uiLaunchOutcome{State: uiLaunchUnverified, Err: err}
}

// uiFormatLaunchOutcome produces honest Chinese text for all four typed states.
// Note: uiLaunchRequested MUST say "已请求打开" and NEVER "已成功打开".
func uiFormatLaunchOutcome(out uiLaunchOutcome, secrets ...string) string {
	switch out.State {
	case uiLaunchRequested:
		return "已请求打开当前账户中的 Claude（系统仅确认已受理打开请求，不代表应用已成功启动或完成登录；请确认窗口是否在当前工作账户出现）。"
	case uiLaunchVerified:
		if out.Detail != "" {
			return "启动已核实（独立核验：" + uiSanitizeText(out.Detail, secrets...) + "；不代表网络已隔离，请按需用 18/19 核对）。"
		}
		return "启动已核实（已收到独立核验结果；不代表网络已隔离，请按需用 18/19 核对）。"
	case uiLaunchDenied:
		msg := uiSanitizeError(out.Err, secrets...)
		return "启动已明确拒绝：" + msg + "\n下一步：请确认当前为专用标准工作账户，并选 18 查看控制状态或选 20 复核角色。"
	default:
		msg := uiSanitizeError(out.Err, secrets...)
		return "启动状态待核实（未能确认或未能打开）：" + msg + "\n下一步：请先在当前工作账户核对官方安装来源；若需检查限制状态请选 18。"
	}
}

// uiMenu18Notice clarifies 18/19/20 separation and platform-specific honesty.
func uiMenu18Notice(goos string) string {
	switch goos {
	case "windows":
		return "提示：18 仅查看控制状态，不能替代 19（双账户实际验收）或 20（只读查角色）。Windows 退出程序或重启不等于已撤回规则，撤回须回管理员工具选 3。"
	case "darwin":
		return "提示：18 仅查看控制组件与入口，不能替代 19（双账户实际验收）或 20（只读查角色）。未安装已签名的可用系统扩展时，不能声称控制已生效。"
	default:
		return "提示：18 仅查看控制状态，不能替代 19（双账户实际验收）或 20（只读查角色）。Windows 退出不等于已撤回；macOS 无可用签名扩展时不能声称控制已生效；当前平台无本地控制状态时保留“待核实”。"
	}
}

const (
	uiMenu19Notice = "提示：19 为双账户实际联网验收，不能替代 18（查看系统控制状态）或 20（只读查看账户角色）。超时、缺地址或未核实项均保留“待核实”，不判通过。"
	uiMenu20Notice = "只读目录检查（零写入、零提权、零联网），不能证明系统限制是否生效，也不能替代 18 或 19。"
)
