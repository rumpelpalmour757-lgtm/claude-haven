//go:build windows

// Standalone, local-only administrative tool. Explicit manual elevation by
// the owner. No network privilege in HavenLocal and no command-line policy.
package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/windows"
	"havenlocal/internal/lockplan"
	"havenlocal/internal/term"
	"havenlocal/internal/userblock"
)

// Apply checks Current again before writing any policy and after installation.
// Recovery deliberately needs neither the console identity nor profile markers.
func target() (lockplan.Pair, error) {
	a, e := guardAdmin()
	if e != nil {
		return lockplan.Pair{}, e
	}
	b, n, e := workAccount()
	if e != nil {
		return lockplan.Pair{}, e
	}
	if e := checkAccountRights(b); e != nil {
		return lockplan.Pair{}, e
	}
	if e := confirmConsole(a); e != nil {
		return lockplan.Pair{}, e
	}
	return lockplan.Pair{Admin: a, Work: b, Label: n}, nil
}

func main() {
	_ = windows.SetConsoleCP(65001)
	_ = windows.SetConsoleOutputCP(65001)
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) || len(os.Args) != 1 {
		fmt.Println("只接受本机终端交互，不接收命令行参数或重定向。")
		return
	}
	input := bufio.NewScanner(os.Stdin)
	ask := func(s string) string {
		fmt.Print(s)
		if !input.Scan() {
			return "0"
		}
		return strings.TrimSpace(input.Text())
	}
	fmt.Println("\n  HAVEN   /   GUARD   0.5.0   修订 2    Windows 工作账户连接限制测试")
	fmt.Println("  只管理 Haven 专属规则，不修改 VPN 或路由。请在可恢复的本机测试环境中操作。")
	fmt.Println("  异常退出、断电或重启后先选 2 核实。原登记缺失或损坏时选 4 查找恢复线索。")
	fmt.Println("  仅本机物理控制台上的本地管理员可以新增。域账户不用于新增。Entra 管理账户不能运行本管理端。")
	fmt.Println("  撤回仍须支持的交互式提权管理员。请保留可登录的本地管理员，升级或卸载前先选 5 检查；退出或删除工具不会自动撤回。")
	if _, e := guardAdmin(); e != nil {
		fmt.Println(e)
		ask("按回车退出 › ")
		return
	}
	m := manager{
		ctrl: lockplan.Control{Read: lockplan.Recorded, Record: lockplan.Record, Forget: lockplan.Forget,
			Current: target, Status: userblock.Status, Set: userblock.Set, Loopback: lockplan.Loopback},
		lock: adminOperationLock, readWork: workAccount, owned: userblock.Owned,
		hints: userblock.RecoverySIDs, access: userblock.AccessReport, ask: ask, out: os.Stdout,
	}
	for {
		fmt.Println("\n  1  预览并启用限制    2  读取系统规则    3  撤回限制    4  按原 SID 紧急撤回    5  升级/卸载前检查    0  退出")
		act := ask("请选择 › ")
		if act == "0" {
			return
		}
		m.action(act)
	}
}
