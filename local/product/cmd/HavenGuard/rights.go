package main

import (
	"errors"
	"strings"
)

var (
	errRights        = errors.New("无法可靠读取工作账户直接获授的本地权限。已停止新增规则，不会修改权限。")
	errPowerfulRight = errors.New("工作账户直接获授高权限。已停止新增规则，请使用普通的独立测试账户。不要更改日常账户权限。")
	errOtherRight    = errors.New("工作账户直接获授非常规或未知权限。请管理员核实，已停止新增规则。")
)

// The SID is from the local SAM or a fixed group. A missing policy account
// means that there is no separate rights entry for this SID. Never generalize
// that case to a failed policy open, a missing SAM user or another NTSTATUS.
// MS-LSAD, LsarEnumerateAccountRights, STATUS_OBJECT_NAME_NOT_FOUND.
const noPolicyAccount uint32 = 0xc0000034

func directRightsResult(status uint32, names []string) error {
	if status == noPolicyAccount && len(names) == 0 {
		return nil
	}
	if status != 0 || len(names) == 0 || len(names) > 128 {
		return errRights
	}
	var review error
	for _, right := range names {
		if right == "" || len(right) > 128 {
			return errRights
		}
		for _, c := range right {
			if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z') {
				return errRights
			}
		}
		switch strings.ToLower(right) {
		case "sebackupprivilege", "serestoreprivilege", "sedebugprivilege",
			"seloaddriverprivilege", "setcbprivilege", "seimpersonateprivilege",
			"secreatetokenprivilege", "seassignprimarytokenprivilege",
			"setakeownershipprivilege", "sesecurityprivilege",
			"semanagevolumeprivilege", "sesystemenvironmentprivilege",
			"setrustedcredmanaccessprivilege", "sedelegatesessionuserimpersonateprivilege",
			"secreatepermanentprivilege", "serelabelprivilege", "seenabledelegationprivilege":
			return errPowerfulRight
		case "seinteractivelogonright", "sechangenotifyprivilege",
			"seincreaseworkingsetprivilege", "setimezoneprivilege", "seundockprivilege",
			"sedenynetworklogonright", "sedenyinteractivelogonright",
			"sedenyremoteinteractivelogonright", "sedenybatchlogonright", "sedenyservicelogonright":
			// Routine local rights or explicit logon denials, not an elevation grant.
		default:
			review = errOtherRight
		}
	}
	return review
}

var (
	errGroupQuery = errors.New("无法完整读取常见组的本地授权。已停止新增规则，查询和撤回仍可使用。")
	errGroupPower = errors.New("常见组存在需要复核的高权限授权，未新增限制。请联系管理员复核，不要为此修改系统组策略。")
)

// These fixed SIDs do not rely on localized account names. The check covers
// a subset of groups relevant to a local interactive logon. It does NOT
// construct the user's access token, inspect every group or predict access.
func checkAssignments(account string, query func(string) error) error {
	if err := query(account); err != nil {
		return err
	}
	for _, group := range [...]string{
		"S-1-5-32-545", // BUILTIN Users
		"S-1-1-0",      // Everyone
		"S-1-5-11",     // Authenticated Users
		"S-1-5-4",      // Interactive
		"S-1-5-113",    // Local account
	} {
		switch query(group) {
		case nil, errOtherRight:
			// Ordinary group policies often include rights such as local
			// shutdown or network logon. The account's strict allowlist
			// does not apply to groups. Only screen known risky grants.
		case errPowerfulRight:
			return errGroupPower
		default:
			return errGroupQuery
		}
	}
	return nil
}
