package main

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// uiHooks injects OS/platform adapters and time/network observers so the exact
// production terminal loop runs unchanged on Windows, macOS, Linux fixture, and
// high-volume synthetic regression suites without weakening any security gate.
type uiHooks struct {
	goos           string
	width          func() int
	getenv         func(string) string
	now            func() time.Time
	account        func() (home, id string, standard bool, err error)
	openUsers      func() error
	openFolder     func(string) error
	launchDesktop  func() uiLaunchOutcome
	codePath       func(string) (string, error)
	runVerifiedCLI func(home, path string, c *exec.Cmd) error
	guardPanel     func(askUser)
	guardLaunchOK  func(session) bool
	showEnrollment func(session)
	identifyProbe  probeIdentity
	currentNetwork func() observedNetwork
	healthTime     func() error
	contextInspect func(string) (string, error)
	manualLive     func(*inspection, askUser)
	advancedKit    func(*inspection, string, askUser)
	backupUI       func(home, action string, ask askUser)
	cacheUI        func(home string, undo bool, ask askUser)
	prepareOwner   func(session, askUser) error
	probeMenu      func(*checkAccount, askUser, probeIdentity)
	checkWorkspace func(s session, owner string, create bool) (verdict, error)
	roleOf         func(s session) roleStatus
	validateSess   func(s session) error
	exportReport   func(q inspection, home string, v verdict, now time.Time, w func(string)) error
}

type uiApp struct {
	in         *uiLineReader
	out        *bufio.Writer
	hooks      uiHooks
	owner      string
	ownerLabel string
	q          inspection
	probe      checkAccount
	roleView   uiRoleView
	lastSess   session
	hasSess    bool
}

func newUIApp(r io.Reader, w io.Writer, hooks uiHooks) *uiApp {
	if hooks.goos == "" {
		hooks.goos = runtime.GOOS
	}
	if hooks.width == nil {
		hooks.width = func() int { return 80 }
	}
	if hooks.getenv == nil {
		hooks.getenv = os.Getenv
	}
	if hooks.now == nil {
		hooks.now = time.Now
	}
	if hooks.currentNetwork == nil {
		hooks.currentNetwork = currentNetwork
	}
	if hooks.healthTime == nil {
		hooks.healthTime = healthTimeSettings
	}
	if hooks.contextInspect == nil {
		hooks.contextInspect = contextInspect
	}
	if hooks.manualLive == nil {
		hooks.manualLive = func(q *inspection, ask askUser) { q.manual(ask) }
	}
	if hooks.advancedKit == nil {
		hooks.advancedKit = func(q *inspection, home string, ask askUser) { q.advanced(home, ask) }
	}
	if hooks.backupUI == nil {
		hooks.backupUI = backupUI
	}
	if hooks.cacheUI == nil {
		hooks.cacheUI = cacheUI
	}
	if hooks.prepareOwner == nil {
		hooks.prepareOwner = func(s session, ask askUser) error { return s.prepareOwner(ask) }
	}
	if hooks.probeMenu == nil {
		hooks.probeMenu = func(p *checkAccount, ask askUser, id probeIdentity) { p.menu(ask, id) }
	}
	if hooks.checkWorkspace == nil {
		hooks.checkWorkspace = func(s session, owner string, create bool) (verdict, error) {
			return s.checkWorkspace(owner, create)
		}
	}
	if hooks.roleOf == nil {
		hooks.roleOf = func(s session) roleStatus { return s.role() }
	}
	if hooks.validateSess == nil {
		hooks.validateSess = func(s session) error { return s.validate() }
	}
	if hooks.exportReport == nil {
		hooks.exportReport = func(q inspection, home string, v verdict, now time.Time, write func(string)) error {
			return q.exportWith(home, v, now, write)
		}
	}
	return &uiApp{
		in:       newUILineReader(r),
		out:      bufio.NewWriterSize(w, 8192),
		hooks:    hooks,
		roleView: uiRoleUnverified,
	}
}

func (a *uiApp) writeRaw(s string) {
	_, _ = a.out.WriteString(s)
}

func (a *uiApp) writeLine(s string) {
	_, _ = a.out.WriteString(s)
	_ = a.out.WriteByte('\n')
}

func (a *uiApp) writeWrappedWidth(s string, indent string, w int) {
	w = uiEffectiveWidth(w)
	limit := w - uiDisplayWidth(indent)
	if limit < 12 {
		limit = 12
	}
	if !strings.ContainsRune(s, '\n') && uiDisplayWidth(s) <= limit {
		if indent != "" {
			_, _ = a.out.WriteString(indent)
		}
		_, _ = a.out.WriteString(s)
		_ = a.out.WriteByte('\n')
		return
	}
	a.writeLine(uiWrapParagraph(s, w, indent))
}

func (a *uiApp) writeWrapped(s string, indent string) {
	a.writeWrappedWidth(s, indent, a.hooks.width())
}

func (a *uiApp) flush() {
	_ = a.out.Flush()
}

func (a *uiApp) activeSecrets() []string {
	var out [2]string
	n := 0
	if a.hasSess && a.lastSess.home != "" {
		out[n] = a.lastSess.home
		n++
	}
	if a.ownerLabel != "" {
		out[n] = a.ownerLabel
		n++
	}
	return out[:n]
}

// readPrompt writes the prompt, flushes the output buffer in one write, and
// reads a bounded line. Returns (text, ok): ok==false on EOF or overlong input.
func (a *uiApp) readPrompt(prompt string) (string, bool, bool) {
	a.writeRaw(prompt)
	a.flush()
	text, overlong, eof := a.in.readLine()
	if overlong {
		a.writeWrapped("输入内容过长（超过 4096 字节），已忽略本次输入。请仅输入菜单编号或所需标记。", "")
		return "", false, false
	}
	if eof {
		return "", false, true
	}
	return text, true, false
}

// ask returns an askUser callback for sub-prompts (confirmations, menus).
// On EOF or overlong input it returns "" so no confirmation ever auto-accepts.
func (a *uiApp) ask() askUser {
	return func(prompt string) string {
		text, ok, _ := a.readPrompt(prompt)
		if !ok {
			return ""
		}
		return text
	}
}

// resetSession clears all session-scoped markers, cached observations, and
// dual-account probe state without modifying any file on disk.
func (a *uiApp) resetSession(view uiRoleView) {
	a.owner = ""
	a.ownerLabel = ""
	a.q = inspection{}
	a.probe = checkAccount{}
	a.roleView = view
}

// syncAccount guards against silent OS account switches mid-session.
func (a *uiApp) syncAccount(s session) bool {
	changed := a.hasSess && s != a.lastSess
	if changed {
		a.resetSession(uiRoleUnverified)
		a.writeWrapped("检测到当前账户或目录归属发生变化，已清空旧会话的主账户标记、检查状态与双账户基线。下一步：请先选 20 只读核对新账户角色。", "")
	}
	a.lastSess = s
	a.hasSess = true
	return changed
}

// Bind observations to a known session, including when the first action is
// a live check. Repeat after a sample so a change during the check clears it.
func (a *uiApp) syncCurrentAccount() (session, bool) {
	home, id, std, err := a.hooks.account()
	if err != nil || home == "" || id == "" {
		msg := "无法确认当前账户"
		if err != nil {
			msg += "：" + strings.TrimSuffix(uiSanitizeError(err, append(a.activeSecrets(), home)...), "。")
		}
		a.resetSession(uiRoleUnverified)
		a.writeWrapped(msg+"。已清空本次检查记录，请以普通权限登录本地个人账户，或选 20 重试。", "")
		return session{}, false
	}
	s := session{home, id, std}
	a.syncAccount(s)
	return s, true
}

func (a *uiApp) writeMenu(w int) {
	a.writeRaw("\n")
	if w < 54 {
		a.writeWrappedWidth(uiStatusBarLine(a.roleView, a.owner != ""), "", w)
	} else {
		a.writeWrappedWidth(uiStatusBarLine(a.roleView, a.owner != ""), "  ", w)
	}
	a.writeRaw(uiMenuForWidth(w))
}

func (a *uiApp) readyToLaunch(s session) bool {
	home, id, std, e := a.hooks.account()
	return e == nil && std && s.standard && id != "" && id == s.id && home == s.home && envOK(home, a.hooks.getenv)
}

func (a *uiApp) run() {
	// Zero-side-effect startup: render static banner & initial menu without
	// probing user directories, writing files, elevating, or touching network.
	a.writeRaw(uiBannerForWidth(a.hooks.width()))
	ask := a.ask()

	for {
		w := a.hooks.width()
		a.writeMenu(w)
		action, ok, eof := a.readPrompt(uiPromptForWidth(w))
		if eof {
			a.writeLine("输入已结束，已安全退出。")
			a.flush()
			return
		}
		if !ok {
			continue
		}

		switch action {
		case "0":
			a.writeWrapped("已安全退出。如已启用系统断网限制，请按 18 说明在管理员端撤回。", "")
			a.flush()
			return
		case "7":
			a.resetSession(uiRoleReset)
			a.writeWrapped("已清除本次会话的主账户标记、离线/抽检记录和双账户验收基线（未改动任何文件）。下一步：选 20 查角色，或选 3/6 重新输入标记。", "")
			continue
		case "18":
			a.q = inspection{}
			a.writeWrapped(uiMenu18Notice(a.hooks.goos), "")
			a.flush()
			a.hooks.guardPanel(ask)
			continue
		case "19":
			a.writeWrapped(uiMenu19Notice, "")
			a.flush()
			a.hooks.probeMenu(&a.probe, ask, a.hooks.identifyProbe)
			continue
		case "8":
			a.q.diagnoseWith(a.hooks.currentNetwork, a.hooks.now, a.writeLine)
			a.flush()
			a.probe.invalidateChanged(a.q.network.interfaces)
			continue
		case "17":
			a.q.diagnoseWith(a.hooks.currentNetwork, a.hooks.now, a.writeLine)
			a.writeWrapped("系统时区影响同机账户。请按所在地检查设置，修改后重开 Haven 以刷新时间偏移。", "")
			if ask("只打开系统的日期与时间设置？输入 1 继续，其他取消 › ") == "1" {
				a.q = inspection{}
				a.flush()
				if e := a.hooks.healthTime(); e != nil {
					a.writeWrapped("已停止 · "+uiSanitizeError(e, a.activeSecrets()...), "")
				}
			} else {
				a.writeLine("已取消打开系统日期与时间设置。")
			}
			continue
		case "20", "1", "2", "3", "4", "5", "6", "9", "10", "11", "12", "13", "14", "15", "16":
		default:
			if action == "" {
				a.writeLine("未输入编号。请输入菜单中的 0–20 编号，或按 0 退出。")
			} else {
				a.writeLine("请输入菜单中的编号（0–20），未执行任何操作。")
			}
			continue
		}

		if action == "2" {
			if a.hooks.goos == "windows" {
				a.writeWrapped("在“其他用户”中添加新用户，账户类型选“标准用户”。", "")
			} else {
				a.writeWrapped("在“用户与群组”中添加新用户，类型选“普通”。", "")
			}
			a.writeWrapped("请使用系统界面设置密码。然后完整登录新用户，再运行此工具。", "")
			a.flush()
			if e := a.hooks.openUsers(); e != nil {
				a.writeWrapped("无法自动打开系统账户设置："+uiSanitizeError(e, a.activeSecrets()...)+"。请手动在系统设置中创建标准用户。", "")
			}
			continue
		}

		s, verified := a.syncCurrentAccount()
		if !verified {
			continue
		}
		home, std := s.home, s.standard

		if action == "9" {
			a.flush()
			a.hooks.manualLive(&a.q, ask)
			if !a.q.liveAt.IsZero() {
				a.syncCurrentAccount()
			}
			continue
		}

		if action == "20" {
			role := a.hooks.roleOf(s)
			a.roleView = uiRoleViewFromStatus(role)
			a.writeWrapped(uiMenu20Notice+" "+role.describe(), "")
			a.writeWrapped(uiRoleNextStep(role), "")
			continue
		}

		if action == "1" {
			a.flush()
			if e := a.hooks.prepareOwner(s, ask); e != nil {
				a.writeWrapped(uiSanitizeError(e, a.activeSecrets()...), "")
				continue
			}
			a.roleView = uiRoleOwner
			label := ownerLabel(filepath.Base(home))
			a.writeLine("\n已确认主账户可以读取样本。请记住下面的完整标记，包含目录名，仅供本机核对。")
			a.writeLine("主账户标记 › " + label)
			a.writeWrapped("下一步选 2 创建标准用户，切换登录后，在新账户运行程序并选 3。", "")
			continue
		}

		if !envOK(home, a.hooks.getenv) || a.hooks.validateSess(s) != nil {
			a.roleView = uiRoleUnknown
			a.writeWrapped("发现自定义目录，或无法核实账户归属。请回到默认的本地配置后重试，勿修改他人目录。", "")
			continue
		}

		if action == "11" {
			text, err := a.hooks.contextInspect(home)
			if err != nil {
				a.writeWrapped("已停止 · "+uiSanitizeError(err, a.activeSecrets()...), "")
			} else {
				a.writeLine(text)
			}
			continue
		}

		if !std {
			a.writeWrapped(wrongUser.Error()+"\n下一步：请选 2 建标准工作账户并切换登录，或在主账户用 18/19 核对限制。", "")
			continue
		}

		if action != "3" && a.hooks.roleOf(s) != roleWork {
			a.writeWrapped("未确认本账户已有独立工作区。先选 20 查看角色，在专用工作账户选 3 完成初始化。", "")
			a.resetSession(uiRoleUnverified)
			continue
		}

		if a.owner == "" {
			label := ask("请输入主账户标记（目录名#校验码，留空取消，不写入报告）› ")
			if label == "" {
				a.writeLine("已取消输入标记，未执行检查，未写入文件。")
				continue
			}
			parsed, err := ownerFromLabel(label)
			if err != nil {
				a.writeWrapped(uiSanitizeError(err, label, home)+"\n提示：请完整抄写主账户选 1 后显示的“目录名#6位校验码”；如需重来可按 7 清空会话标记。", "")
				continue
			}
			a.owner = parsed
			a.ownerLabel = label
		}

		result, err := a.hooks.checkWorkspace(s, a.owner, action == "3")
		a.writeLine("\n" + result.summary() + limits)
		if err != nil || !result.ok() {
			if err != nil {
				a.writeWrapped("已停止 · "+uiSanitizeError(err, a.activeSecrets()...), "")
			}
			a.writeWrapped("下一步：请选 20 核对当前账户角色；若主账户标记填错，请重新选 3 输入正确标记。", "")
			a.resetSession(uiRoleUnverified)
			continue
		}
		a.roleView = uiRoleWork
		if result.upperDenied {
			a.writeWrapped("上级路径受限 · 未确认样本存在。工作目录可用。", "")
		} else {
			a.writeWrapped("路径检查完成 · 测试路径无法读取，工作目录读写正常。", "")
		}

		if result.upperDenied && (action == "4" || action == "5") {
			a.writeWrapped("主账户上级路径拒绝访问，无法核实样本。请回到主账户选 1 确认样本仍在。", "")
			if ask("已复核并理解限制，输入 1 继续，其他键返回 › ") != "1" {
				a.writeLine("已取消启动，未请求系统打开应用。")
				continue
			}
		}

		if action == "4" || action == "5" {
			if !a.q.askLaunchWith(ask, a.hooks.currentNetwork, a.hooks.now, a.writeLine) {
				continue
			}
			if !a.readyToLaunch(s) {
				a.writeWrapped("账户或权限未能重新核实，已停止。下一步：请选 20 复核当前账户角色，必要时按 7 重置。", "")
				a.resetSession(uiRoleUnverified)
				continue
			}
			a.flush()
			if !a.hooks.guardLaunchOK(s) {
				a.writeWrapped("系统控制检查未放行本次启动。下一步：请选 18 查看控制状态，确认规则符合预期后再试。", "")
				continue
			}
			again, e := a.hooks.checkWorkspace(s, a.owner, false)
			if e != nil || !again.ok() || again.upperDenied != result.upperDenied {
				a.writeWrapped("权限状态有变化，已停止。下一步：请选 3 重新核对工作区后再试。", "")
				continue
			}
		}

		work := filepath.Join(home, workspace)
		switch action {
		case "3":
			a.flush()
			a.hooks.showEnrollment(s)
			if e := a.hooks.openFolder(work); e != nil {
				a.writeWrapped("无法自动打开工作区，请在个人目录中查看 "+workspace, "")
			}
		case "4":
			a.flush()
			outcome := a.hooks.launchDesktop()
			a.writeWrapped(uiFormatLaunchOutcome(outcome, a.activeSecrets()...), "")
		case "5":
			path, e := a.hooks.codePath(home)
			if e != nil {
				a.writeWrapped(uiSanitizeError(e, a.activeSecrets()...)+"\n下一步：请先在当前工作账户安装并核对官方 Claude Code，再重试 5。", "")
				continue
			}
			a.writeWrapped("Claude Code 会在工作区启动，仍能访问该账户有权查看的其他文件。可选设置也会由子进程继承。", "")
			mode := ask("1 仅本次请求关闭使用统计和错误上报（可能影响远程控制）  2 沿用原设置  其他取消 › ")
			if mode != "1" && mode != "2" {
				a.writeLine("已取消启动 Claude Code，未运行子进程。")
				continue
			}
			// Recheck after the prompt, not just when the menu was entered.
			path2, e := a.hooks.codePath(home)
			if e != nil || path != path2 {
				a.writeWrapped("启动文件已变化或签名未能确认，已停止。下一步：请核对官方安装来源后重试。", "")
				continue
			}
			again, e := a.hooks.checkWorkspace(s, a.owner, false)
			if e != nil || !again.ok() || again.upperDenied != result.upperDenied {
				a.writeWrapped("权限复查失败，已停止。下一步：请先选 3 复核工作区。", "")
				continue
			}
			if !a.q.launchUnchangedWith(a.hooks.currentNetwork, a.hooks.now, a.writeLine) {
				continue
			}
			if !a.readyToLaunch(s) {
				a.writeWrapped("账户或权限未能重新核实，已停止。下一步：请先选 20 复核账户角色。", "")
				a.resetSession(uiRoleUnverified)
				continue
			}
			a.flush()
			if !a.hooks.guardLaunchOK(s) {
				a.writeWrapped("系统控制检查未放行本次启动。下一步：请选 18 查看控制状态。", "")
				continue
			}
			c := exec.Command(path)
			c.Dir = work
			if mode == "1" {
				c.Env = privateCLI(c.Environ())
			}
			c.Stdin = os.Stdin
			c.Stdout = os.Stdout
			c.Stderr = os.Stderr
			a.flush()
			if e = a.hooks.runVerifiedCLI(home, path, c); e != nil {
				a.writeWrapped("Claude Code 未能启动或已异常退出。请核对工作账户安装与登录状态后重试。", "")
			}
		case "6":
			a.q.diagnoseWith(a.hooks.currentNetwork, a.hooks.now, a.writeLine)
			priorNet := a.q.network
			a.writeWrapped("摘要包括本次权限、离线网络检查和十分钟内的历史抽检。检测到环境改变时丢弃旧结果。仅导出固定结论。", "")
			if ask("输入 1 保存为离线 HTML，其他输入取消 › ") != "1" {
				a.writeLine("已取消导出，未写入报告文件。")
				continue
			}
			current, err := a.hooks.checkWorkspace(s, a.owner, false)
			if err != nil || !current.ok() || current != result || !a.readyToLaunch(s) {
				a.writeWrapped("账户复查失败或状态改变，未导出。下一步：请选 20 查角色，必要时按 7 重置标记。", "")
				a.resetSession(uiRoleUnverified)
				continue
			}
			// The confirmation and account checks can both take time. Keep the
			// original preview timestamp and render with the final check time.
			nextNet := a.hooks.currentNetwork()
			now := a.hooks.now()
			if nextNet != priorNet || !nextNet.usable() || !withinWindow(a.q.localAt, now, 10*time.Minute) {
				a.q = inspection{}
				a.writeWrapped("确认期间本机网络状态发生变化、无法核实或预览已过期，已丢弃旧结果且未导出。请重新选 6 核对最新快照。", "")
				continue
			}
			if e := a.hooks.exportReport(a.q, home, current, now, a.writeLine); e != nil {
				a.writeWrapped("已停止 · "+uiSanitizeError(e, a.activeSecrets()...), "")
			}
		case "10":
			a.flush()
			a.hooks.advancedKit(&a.q, home, ask)
			if !a.q.kitAt.IsZero() {
				a.syncCurrentAccount()
			}
		case "12", "13", "14":
			a.flush()
			a.hooks.backupUI(home, action, ask)
		case "15", "16":
			a.flush()
			a.hooks.cacheUI(home, action == "16", ask)
		}
	}
}
