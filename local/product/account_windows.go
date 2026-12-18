package main

import (
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"havenlocal/internal/lockplan"
	"havenlocal/internal/userblock"
	"runtime"
	"unsafe"
)

func networkPermission(e error) bool { return errors.Is(e, windows.WSAEACCES) }
func localControlAccount(id string) bool {
	if !lockplan.ValidSID(id) {
		return false
	}
	sid, e := windows.StringToSid(id)
	if e != nil || sid == nil || !sid.IsValid() {
		return false
	}
	// Domain users can have the same account name and SID prefix as a local user.
	var buf [512]uint16
	size := uint32(len(buf))
	if windows.GetUserNameEx(windows.NameSamCompatible, &buf[0], &size) != nil || size < 1 || size > uint32(len(buf)) {
		return false
	}
	machine, e := windows.ComputerName()
	if e != nil || machine == "" {
		return false
	}
	user, ok := localSAMName(windows.UTF16ToString(buf[:size]), machine)
	if !ok {
		return false
	}
	nm, e := windows.UTF16PtrFromString(user)
	if e != nil {
		return false
	}
	var raw *byte
	if windows.NetUserGetInfo(nil, nm, 23, &raw) != nil || raw == nil {
		return false
	}
	defer windows.NetApiBufferFree(raw)
	type info23 struct {
		name, fullName, comment *uint16
		flags                   uint32
		sid                     *windows.SID
	}
	u := (*info23)(unsafe.Pointer(raw))
	return u.sid != nil && u.sid.IsValid() && sid.Equals(u.sid) && u.flags&2 == 0
}

const unsupportedControl = "工作区可另行检查。新增网络限制只接受可核实的本机账户，域、Entra 或身份未确认时不发核对码。撤回已有规则请保留原 SID 并使用管理员工具。"

func showEnrollment(s session) {
	if !localControlAccount(s.id) {
		fmt.Println(unsupportedControl)
		return
	}
	if code := lockplan.Code(s.id); code != "" {
		fmt.Println("工作账户断网核对码 ›", code, "（只在主账户的管理程序中使用）")
	}
}

// Only test the existence of a few documented service keys. Presence says
// nothing about traffic, whether the service runs, or the user's permissions.
func delegationHints() {
	for _, row := range []struct {
		label string
		names []string
	}{
		{"系统解析与后台传输", []string{"Dnscache", "BITS", "WebClient"}},
		{"虚拟机或子系统", []string{"vmcompute", "vmms", "WslService", "LxssManager"}},
	} {
		state := "未发现所查条目，仍须单独实测"
		for _, name := range row.names {
			k, e := registry.OpenKey(registry.LOCAL_MACHINE, "SYSTEM\\CurrentControlSet\\Services\\"+name, registry.QUERY_VALUE|registry.WOW64_64KEY)
			if e == nil {
				k.Close()
				state = "存在相关组件线索，服务代发或转发需单独验证"
				break
			}
			if !errors.Is(e, registry.ErrNotExist) {
				state = "无法完整查看，待核实"
			}
		}
		fmt.Println(row.label, "·", state)
	}
}
func guardPanel(_ askUser) {
	delegationHints()
	fmt.Println("Windows 工作账户网络限制 · 本机管理员须从自己的控制台登录。")
	_, me, _, err := platformAccount()
	if err != nil || !localControlAccount(me) {
		fmt.Println(unsupportedControl)
	} else {
		fmt.Println("主账户选 1，工作账户选 3 记下工作账户断网核对码。核对码本身不代表限制已启用。")
	}
	fmt.Println("系统代发、虚拟机、已有会话及 VPN 须另验，回环和局域网可能受限。")

	name := "HavenGuard.exe"
	if runtime.GOARCH == "arm64" {
		name = "HavenGuard-ARM64.exe"
	}
	fmt.Println("回主账户核验程序来源后，以管理员身份单独运行", name, "。普通启动器不会请求提权。")
	fmt.Println("管理程序选 1 启用，2 核对，3 撤回。程序退出或重启后规则仍可能生效。")
	if id, e := lockplan.Recorded(); e != nil {
		fmt.Println("本机记录无法核实，请从管理程序选 2 查看。")
	} else if id == "" {
		fmt.Println("未登记断网目标。不能据此判断网络是否可用。")
	} else {
		if err == nil && me == id {
			fmt.Println("当前账户有断网登记。")
		} else {
			fmt.Println("本机存在断网登记。")
		}
		active, e := userblock.Status(id)
		if e != nil {
			fmt.Println("普通权限下未核实系统规则，请回管理程序选 2。")
		} else if active {
			fmt.Println("已核对四条系统规则。工作账户实际连接和主账户应用均未验证。请在两个账户各选 19。")
		} else {
			fmt.Println("登记与实际规则不一致。请立即回管理程序复核。")
		}
	}
}
func guardLaunchOK(s session) bool {
	id, e := lockplan.Recorded()
	if e != nil {
		fmt.Println("无法核实系统断网登记，本次不启动。")
		return false
	}
	if id == s.id {
		fmt.Println("当前账户有断网登记。请回管理程序核对或撤回后再使用在线客户端。")
		return false
	}
	if lockplan.ValidSID(s.id) {
		b, e := userblock.Status(s.id)
		if userblock.Inconsistent(e) {
			fmt.Println("发现残缺或冲突的断网规则，请先在管理程序检查。")
			return false
		}
		if e != nil {
			fmt.Println("普通权限下未核实 WFP 规则。此次仅按允许联网的模式启动，没有隔离结论。")
		}
		if e == nil && b {
			fmt.Println("当前账户有断网规则，本次不启动。")
			return false
		}
	}
	return true
}
