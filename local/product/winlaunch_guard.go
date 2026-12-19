package main

// Portable launch-guard decision logic. The Windows wrapper supplies the
// actual receipt and WFP status probe; this file is deliberately free of
// platform APIs so the same failure-closed rules can be tested everywhere.

import "havenlocal/internal/lockplan"

type launchGuardState struct {
	sessionSID string
	recorded   string
	recordErr  error
	local      bool
	status     func(string) (bool, error)
}

// launchGuardDecision returns allow=false unless all identity and policy
// checks are positive. "No isolation conclusion" is never treated as success.
func launchGuardDecision(st launchGuardState) (bool, string) {
	if st.recordErr != nil {
		return false, "无法核实系统断网登记，本次不启动。"
	}
	if !lockplan.ValidSID(st.sessionSID) || !st.local {
		return false, "该账户不是可核实的本机标准账户，不能作为受支持的工作账户启动。"
	}
	if st.recorded == st.sessionSID {
		return false, "当前账户有断网登记。请回管理程序核对或撤回后再使用在线客户端。"
	}
	if st.status == nil {
		return false, "无法核实系统规则，本次不启动。"
	}
	active, err := st.status(st.sessionSID)
	if err != nil {
		return false, "无法核实当前账户的系统规则。请先在管理程序选 2 检查规则状态，本次不启动。"
	}
	if active {
		return false, "当前账户有断网规则，本次不启动。"
	}
	return true, ""
}
