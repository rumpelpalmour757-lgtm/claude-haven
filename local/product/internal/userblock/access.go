package userblock

import (
	"errors"
	"strings"
)

// FWPM_ACTRL_* in fwpmu.h. These are permissions on BFE management objects.
// They must never be interpreted as the rights in an ALE user condition.
const (
	actrlAdd           uint32 = 0x00000001
	actrlAddLink       uint32 = 0x00000002
	actrlBeginWriteTxn uint32 = 0x00000008
	actrlWrite         uint32 = 0x00000400
	deleteAccess       uint32 = 0x00010000
	changeAccess       uint32 = 0x00040000
	takeOwnership      uint32 = 0x00080000
	genericWrite       uint32 = 0x40000000
	genericAll         uint32 = 0x10000000
	writeRights               = actrlAdd | actrlAddLink | actrlBeginWriteTxn | actrlWrite | deleteAccess | changeAccess | takeOwnership | genericWrite | genericAll
)

var (
	errUnknownAccess = errors.New("权限检查未完成。请管理员复核，勿推断工作账户无权修改。")
	errReviewAccess  = errors.New("有需复核的所有者或授权。请管理员按对象核对实际有效权限。")
)

type permissionTarget struct {
	title    string
	specific uint32
}

var permissionTargets = [...]permissionTarget{
	{"筛选引擎", actrlWrite | actrlBeginWriteTxn},
	{"子层容器", actrlAdd},
	{"过滤器容器", actrlAdd},
	{"专用子层", actrlAddLink},
	{"出站 IPv4 规则", 0},
	{"出站 IPv6 规则", 0},
	{"入站 IPv4 规则", 0},
	{"入站 IPv6 规则", 0},
}

type grants struct {
	rights                      uint32 // union of allow ACEs outside SYSTEM and built-in administrators
	owner, unprotected, unknown bool
}

func (g grants) review() error {
	if g.unknown {
		return errUnknownAccess
	}
	if g.owner || g.unprotected || g.rights&writeRights != 0 {
		return errReviewAccess
	}
	return nil
}

func (g grants) line(target permissionTarget) string {
	var items []string
	if g.owner {
		items = append(items, "所有者需核对")
	}
	if g.unprotected {
		items = append(items, "未见有效访问控制列表")
	}
	for _, r := range []struct {
		bit  uint32
		name string
	}{
		{deleteAccess, "删除"}, {changeAccess, "改访问权限"}, {takeOwnership, "接管所有权"},
		{genericWrite, "通用写入"}, {genericAll, "通用完全控制"},
		{actrlAdd, "新增对象"}, {actrlAddLink, "引用子层"}, {actrlBeginWriteTxn, "启动写事务"}, {actrlWrite, "修改引擎选项"},
	} {
		if g.rights&r.bit == 0 {
			continue
		}
		if r.bit&(actrlAdd|actrlAddLink|actrlBeginWriteTxn|actrlWrite) != 0 && target.specific&r.bit == 0 {
			continue
		}
		items = append(items, r.name)
	}
	if other := g.rights & (actrlAdd | actrlAddLink | actrlBeginWriteTxn | actrlWrite) &^ target.specific; other != 0 {
		items = append(items, "另有写类权限位，适用性未核实")
	}
	if g.unknown {
		items = append(items, "信息不完整，待核实")
	}
	if len(items) == 0 {
		items = append(items, "本次未见上述风险线索")
	}
	return target.title + "  ·  " + strings.Join(items, "、")
}

// Always finish every category. A failed engine query cannot suppress a
// readable filter warning, and clean children cannot mask a missing parent.
func summarizeAccess(read func(index int) grants) ([]string, error) {
	lines := []string{"只读初筛。列出 SYSTEM 和内置管理员组之外的所有者、写入类允许项。"}
	var warn, unknown bool
	for i, target := range permissionTargets {
		g := read(i)
		lines = append(lines, g.line(target))
		warn = warn || g.owner || g.unprotected || g.rights&writeRights != 0
		unknown = unknown || g.unknown
	}
	lines = append(lines, "组继承、实际登录令牌、其他子层及最终有效权限未核实。未尝试修改或删除任何对象。")
	if unknown && warn {
		return lines, errors.Join(errUnknownAccess, errReviewAccess)
	}
	if unknown {
		return lines, errUnknownAccess
	}
	if warn {
		return lines, errReviewAccess
	}
	return lines, nil
}
