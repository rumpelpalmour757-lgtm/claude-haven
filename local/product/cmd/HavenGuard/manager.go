package main

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"havenlocal/internal/lockplan"
	"havenlocal/internal/userblock"
)

var (
	errSession     = errors.New("登录桌面与管理员身份不一致，或无法确认本机控制台。请直接登录主管理员账户再启用。撤回不要求此项核对。")
	errExtraGroups = errors.New("工作账户须仅属于本机内置的普通用户组。发现额外用户组或组名不符。请使用专用标准测试账户，不要改动日常账户的权限。")
)

func activeDesktop(session, console uint32) bool {
	return session != 0 && session != ^uint32(0) && session == console
}

func sameConsoleIdentity(computer, domain, user, localName, admin, owner string) bool {
	return computer != "" && strings.EqualFold(computer, domain) &&
		user != "" && strings.EqualFold(user, localName) && admin != "" && admin == owner
}

func onlyUsers(count uint32, group, usersAlias string) bool {
	return count == 1 && group != "" && group == usersAlias
}

// An already issued elevated token need not reflect a later role change.
// Only enrollment requires fresh, complete local group membership evidence.
func currentlyAdmin(groups []string, alias string) bool {
	if alias == "" {
		return false
	}
	found := false
	for _, group := range groups {
		if group == "" {
			return false
		}
		if group == alias {
			found = true
		}
	}
	return found
}

type manager struct {
	ctrl     lockplan.Control
	lock     func(enroll bool) (func(), error)
	readWork func() (string, string, error)
	owned    func(string) (bool, error)
	hints    func() ([]string, error)
	access   func(string) ([]string, error)
	ask      func(string) string
	out      io.Writer
}

func (m manager) say(args ...any) { fmt.Fprintln(m.out, args...) }

// Never keep the cross-session lock while waiting for interactive input.
// All changes revalidate the target and relevant system state under the lock.
func (m manager) locked(enroll bool, f func()) {
	release, err := m.lock(enroll)
	if err != nil || release == nil {
		if err == nil {
			err = errLockUnsafe
		}
		m.say(err)
		m.say("本次未更改规则或登记，原限制可能仍在。请保留原 SID 和本机管理程序。")
		if !errors.Is(err, errLockBusy) {
			m.say("请让管理员核对上面的本机位置、目录权限、文件属主与链接。不要删除、改名或替换未知文件，不要改权限或清空防火墙。")
		}
		m.say("先确认其他管理窗口已结束，安全恢复独占访问后选 2 复查。有登记用 3，缺失时用 4。拿不到锁请暂停试用。")
		return
	}
	defer release()
	f()
}

func (m manager) action(act string) {
	switch act {
	case "1":
		m.enroll()
	case "2":
		m.locked(false, m.inspect)
	case "3":
		m.restore()
	case "4":
		m.emergency()
	case "5":
		m.locked(false, m.upgradeUninstallCheck)
	}
}

type upgradeDecision uint8

const (
	upgradeUnknown upgradeDecision = iota
	upgradeRestoreFirst
	upgradeNoClues
)

type upgradeEvidence struct {
	registered bool
	rules      bool
	candidates int
}

type upgradeCheck struct {
	decision upgradeDecision
	evidence upgradeEvidence
}

// upgradeUninstallCheck collects only read-only evidence. A failed or
// malformed read is never treated as an empty system, and no call below can
// remove a rule or a recovery registration.
func evaluateUpgradeCheck(recorded func() (string, error), status func(string) (bool, error), hints func() ([]string, error)) upgradeCheck {
	if recorded == nil || status == nil || hints == nil {
		return upgradeCheck{decision: upgradeUnknown}
	}
	result := upgradeCheck{decision: upgradeNoClues}
	unknown := false
	sid, err := recorded()
	switch {
	case err != nil:
		unknown = true
	case sid != "":
		if !lockplan.ValidSID(sid) {
			unknown = true
			break
		}
		result.evidence.registered = true
		on, err := status(sid)
		if err != nil {
			unknown = true
		} else if on {
			result.evidence.rules = true
		}
	}
	found, err := hints()
	if err != nil {
		unknown = true
	} else {
		seen := make(map[string]bool, len(found))
		for _, id := range found {
			if !lockplan.ValidSID(id) {
				unknown = true
				break
			}
			if !seen[id] {
				seen[id] = true
				result.evidence.candidates++
			}
		}
	}
	if unknown {
		return upgradeCheck{decision: upgradeUnknown}
	}
	if result.evidence.registered || result.evidence.rules || result.evidence.candidates > 0 {
		result.decision = upgradeRestoreFirst
	}
	return result
}

func (m manager) upgradeUninstallCheck() {
	m.say("升级/卸载前检查只读，任何确认阶段都不删除规则或登记。")
	check := evaluateUpgradeCheck(m.ctrl.Read, m.ctrl.Status, m.hints)
	switch check.decision {
	case upgradeUnknown:
		m.say("无法确认，禁止升级/卸载。")
		m.say("请保留规则、登记和原 SID，先选 2 复查，必要时按 3/4 撤回并复查后再升级/卸载。")
	case upgradeRestoreFirst:
		if check.evidence.registered {
			m.say("发现登记存在。")
		}
		if check.evidence.rules {
			m.say("发现规则存在。")
		}
		if check.evidence.candidates > 0 {
			m.say("发现候选 SID。")
		}
		m.say("请先按 3/4 撤回并复查，再升级/卸载。撤回确认输入 RESTORE。")
	case upgradeNoClues:
		m.say("未见本工具登记或规则线索，仍需人工核对系统防火墙。")
	}
}

func (m manager) enroll() {
	if sid, err := m.ctrl.Read(); err != nil || sid != "" {
		m.say("登记异常或已有目标。先选 2 检查，需要时选 3 或 4 撤回。")
		return
	}
	p, err := m.ctrl.Current()
	if err != nil {
		m.say(err)
		return
	}
	if !p.Eligible() {
		m.say(lockplan.ErrTarget)
		return
	}
	fmt.Fprintf(m.out, "\n本机控制台管理员 SID  %s\n将限制专用标准账户 %q\n请在本机私下记好目标 SID  %s\n", p.Admin, p.Label, p.Work)
	m.say("只限制系统能归属到工作账户的 IPv4 / IPv6 入站接收和出站连接。没有本机回环或局域网例外，登录回调与开发服务可能中断。")
	m.say("系统域名解析、后台传输、文件共享和虚拟机可能由其他身份联网。未验证已有连接、开机早期、VPN 或安全软件的实际行为。")
	m.say("核对码仅用于防止选错，不能代替授权。已核对本地账户、组别及直接权限。另对五个常见组筛查特定高权限，未核实全部继承权限和最终有效权限。")
	m.say("先记下工作 SID，确认主账户浏览器、通信软件和 VPN 能用，并保留本机撤回手段。两账户均应先做 19 的联网基线与回环自检。")
	m.say("先退出联网应用。保留两边的检查窗口，使用切换用户。重启或删除程序不会自动撤回。")
	m.say("工作账户里的 Claude 也会受限。请勿在生产机使用。核对码在工作账户的 Haven Local 选 3 获取。")
	confirm := m.ask("核对目标后输入 LOCK、一个空格和工作账户核对码，其他输入取消 › ")
	if confirm != "LOCK "+lockplan.Code(p.Work) {
		m.say(lockplan.ErrConfirm)
		return
	}
	m.locked(true, func() {
		// A lost registry pointer must not produce a second target. A
		// read-only scan can fail or be incomplete. Never guess ownership.
		ids, err := m.hints()
		if err != nil || len(ids) > 0 {
			if err != nil {
				m.say(err)
			}
			m.say("发现已有规则线索或无法完整核实。未新增限制。请选 2 核对登记，丢失时选 4 检查原 SID。")
			return
		}
		if err := m.ctrl.Apply(p, confirm); err != nil {
			m.say(err)
			m.say("未确认启用成功。选 2 核实登记及规则，必要时选 3 或 4 撤回。")
			return
		}
		m.say("已回读四条工作账户规则。本进程回环自检未见退化。")
		m.say("主账户浏览器、VPN 和工作账户实际联网均未验收。请分别登录两个账户测试。主账户异常时立即选 3 撤回。")
		m.say("用选项 2 查看规则权限线索。请另测原有会话和系统服务代发，不能凭规则数量判断整个账户已离线。")
	})
}

// Distinguish no policy from an incomplete but fully attributable set.
// A conflicting field or a failed query never qualifies for removal.
type policyState uint8

const (
	unknownPolicy policyState = iota
	noPolicy
	partialPolicy
	completePolicy
)

func (m manager) policy(sid string) policyState {
	if !lockplan.ValidSID(sid) {
		m.say("目标编号无效，无法核实规则。")
		return unknownPolicy
	}
	on, err := m.ctrl.Status(sid)
	switch {
	case err != nil && userblock.Partial(err):
		m.say(err)
		return partialPolicy
	case err != nil:
		m.say("规则查询失败或归属冲突。", err)
		m.say("保留登记与冲突对象，请管理员核对。不要按名称或仅凭对象键删除。")
		return unknownPolicy
	case on:
		return completePolicy
	default:
		return noPolicy
	}
}

func (m manager) inspect() {
	sid, err := m.ctrl.Read()
	if err != nil || sid != "" && !lockplan.ValidSID(sid) {
		if err != nil {
			m.say(err)
		}
		m.say("原登记异常。选 4 查询只读线索，不要重新启用。")
		return
	}
	registered := sid != ""
	if !registered {
		m.say("无登记，不能排除其他目标的残留规则。可选 4 查看恢复线索。以下仅核对当前工作账户。")
		sid, _, err = m.readWork()
		if err != nil {
			m.say(err)
			return
		}
		if !lockplan.ValidSID(sid) {
			m.say("当前工作账户 SID 未确认。")
			return
		}
	}
	m.say("目标 SID", sid)
	state := m.policy(sid)
	switch state {
	case unknownPolicy:
		return
	case noPolicy:
		if registered {
			m.say("有登记无规则。核对原 SID 后，用 3 清理该项登记。")
		} else {
			m.say("当前候选无登记，未见该目标的规则。不能据此推断网络畅通。")
		}
		return
	}
	if registered {
		m.say("有登记。需要恢复时核对原 SID 后选 3。")
	} else {
		m.say("有规则无登记。保留原 SID，选 4 独立核对后再撤回。")
	}
	if state == partialPolicy {
		return
	}
	m.say("已核对四条规则。实际联网、主账户 VPN 和其他应用仍需单独验证。")
	lines, err := m.access(sid)
	for _, line := range lines {
		m.say(line)
	}
	if err != nil {
		m.say(err)
	}
	m.say("权限检查只提供线索，未实测工作账户能否更改规则。")
}

func (m manager) restore() {
	sid, err := m.ctrl.Read()
	if err != nil || !lockplan.ValidSID(sid) {
		if err != nil {
			m.say(err)
		}
		m.say("登记缺失或无法核实。请选 4 核对原目标。")
		return
	}
	m.say("请与原记录核对工作账户 SID", sid)
	before := m.policy(sid)
	switch before {
	case unknownPolicy:
		return
	case noPolicy:
		m.say("有登记无规则。本次只清理该 SID 的原登记，不恢复其他策略。")
	case partialPolicy:
		m.say("仅撤回归属已核实的残余对象。回读确认后再清理匹配的登记。")
	case completePolicy:
		m.say("仅撤回该 SID 的 Haven 专属规则，回读确认后再清理匹配的登记。")
	}
	m.say("如果无法确认旧目标，请取消。撤回可能恢复工作账户的网络连接。")
	if m.ask("输入 RESTORE 确认，其他输入取消 › ") != "RESTORE" {
		return
	}
	m.locked(false, func() {
		// No prompts inside the critical section. Validate the target again
		// before interpreting a receipt-only cleanup as a rule removal.
		current, err := m.ctrl.Read()
		if err != nil || current != sid || before != m.policy(sid) {
			if err != nil {
				m.say(err)
			}
			m.say("登记或规则在确认期间变化或未能核实。本次未改动，请选 2 重新核对。")
			return
		}
		if before == noPolicy {
			// Do not issue a delete when the administrator consented only
			// to clearing a stale pointer, even if an object appears later.
			err = m.ctrl.ClearVerified(sid)
		} else {
			err = m.ctrl.Remove(sid)
		}
		if err != nil {
			m.say(err)
			m.say("撤回未确认。保留原 SID 和登记，请选 2 检查，不要清空防火墙。")
			return
		}
		m.say("回读未见该组规则和登记。请在两个账户分别复查应用、VPN 及新连接。")
	})
}

type receiptView struct {
	sid        string
	unreadable bool
}

func (m manager) receipt() receiptView {
	sid, err := m.ctrl.Read()
	if err != nil || sid != "" && !lockplan.ValidSID(sid) {
		return receiptView{unreadable: true}
	}
	return receiptView{sid: sid}
}

func (m manager) emergency() {
	m.say("只读查找恢复线索。请与之前离线保留的原始 SID 比对，不能只照抄候选。无法确认时请取消。")
	hints, err := m.hints()
	if err != nil {
		m.say("未能完成查询，不能排除残留规则。", err)
	} else if len(hints) == 0 {
		m.say("未找到可核实的过滤器，不能排除仅有子层或其他残留。")
	} else {
		for _, id := range hints {
			if lockplan.ValidSID(id) {
				m.say("候选 SID", id)
			}
		}
	}
	original := m.ask("输入原工作账户 SID，其他输入取消 › ")
	if !lockplan.ValidSID(original) {
		m.say("已取消。")
		return
	}
	if !m.verify(original) {
		return
	}
	before := m.receipt()
	switch {
	case before.unreadable:
		m.say("原登记异常，保留登记，规则仅按独立确认的原 SID 核实。")
	case before.sid == "":
		m.say("没有登记，只核实该 SID 的原规则。")
	case before.sid == original:
		m.say("原登记匹配。回读规则确认撤回后，再核实并清理匹配的登记。")
	default:
		m.say("存在其他目标的登记，将保留原登记。请再次核对本次目标。")
	}
	m.say("仅撤回以下 SID 的 Haven 专属对象，可能恢复其网络连接。", original)
	if m.ask("输入 RESTORE 确认紧急撤回，其他输入取消 › ") != "RESTORE" {
		return
	}
	m.locked(false, func() {
		if before != m.receipt() {
			m.say("确认期间登记发生变化，未操作。请选 2 重新核对。")
			return
		}
		if !m.verify(original) {
			return
		}
		if err := m.ctrl.Set(original, false); err != nil {
			m.say("撤回未确认，请选 2 复查。", err)
			return
		}
		if state := m.policy(original); state != noPolicy {
			m.say("回读未确认。本次未更改登记，请先查明规则状态。")
			return
		}
		m.say("回读未见该 SID 的 Haven 规则。请分别复核两个账户的联网。")
		after := m.receipt()
		switch {
		case after != before:
			m.say("操作中登记发生变化，未清理登记，请选 2 重查。")
		case after.unreadable:
			m.say("原登记无法读取，未更改登记。请联系管理员核实后再启用。")
		case after.sid == original:
			if err := m.ctrl.ClearVerified(original); err != nil {
				m.say("登记清理未确认，请选 2 检查。", err)
			} else {
				m.say("已核实清理原目标登记。")
			}
		case after.sid != "":
			m.say("已保留另一目标的登记。请选 2 核对。")
		}
	})
}

func (m manager) verify(sid string) bool {
	if found, err := m.owned(sid); err != nil || !found {
		if err != nil {
			m.say(err)
		}
		m.say("无法确认 Haven 规则归属。本次未作修改，请保留现场。只有登记且无规则时请先选 2，再用 3 清理。")
		return false
	}
	return true
}
