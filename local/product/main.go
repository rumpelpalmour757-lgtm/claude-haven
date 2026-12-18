//go:build windows || darwin || (linux && havenfixture)

package main

import (
	"bufio"
	"fmt"
	"havenlocal/internal/term"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func main() {
	platformInit()
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		fmt.Println("请在本机交互式终端运行。为保护口令和确认步骤，本版本不接受重定向。")
		return
	}
	in := bufio.NewScanner(os.Stdin)
	read := func(s string) string {
		fmt.Print(s)
		if !in.Scan() {
			return "0"
		}
		return strings.TrimSpace(in.Text())
	}
	fmt.Println("\n  HAVEN   /   LOCAL      " + version + "      本机工作区   ·   修订 2  ·  测试版")
	fmt.Println("  内部测试。系统限制仅针对可归属的连接，不能证明全部离线。18 检查控制，19 手动验收。")
	var owner string
	var q inspection
	var probe checkAccount
	for {
		fmt.Println("\n  网络  18  工作账户网络限制    19  双账户联网验收     20  只读查看账户角色")
		fmt.Println("  准备   1  主账户准备样本       2  打开账户设置        7  重新输入标记")
		fmt.Println("  工作   3  检查并打开工作区     4  Claude 桌面版       5  Claude Code")
		fmt.Printf("  检查   8  网络和时区           9  联网抽检           10  环境包 %s · 16 项\n", kitVersion())
		fmt.Println("        11  上下文分析          17  日期与时间设置      6  导出脱敏摘要")
		fmt.Println("  备份  12  创建加密备份        13  验证备份           14  解密到新目录")
		fmt.Println("  维护  15  暂存两类缓存        16  撤回暂存            0  退出")
		action := read("  选择编号 › ")
		switch action {
		case "0":
			return
		case "7":
			owner = ""
			q = inspection{}
			probe = checkAccount{}
			continue
		case "18":
			q = inspection{}
			guardPanel(read)
			continue
		case "19":
			probe.menu(read, identifyProbe)
			continue
		case "8":
			q.diagnose()
			probe.invalidateChanged(q.network.interfaces)
			continue
		case "9":
			q.manual(read)
			continue
		case "17":
			q.diagnose()
			fmt.Println("系统时区影响同机账户。请按所在地检查设置，修改后重开 Haven 以刷新时间偏移。")
			if read("只打开系统的日期与时间设置？输入 1 继续 › ") == "1" {
				q = inspection{}
				if e := healthTimeSettings(); e != nil {
					fmt.Println(e)
				}
			}
			continue
		case "20", "1", "2", "3", "4", "5", "6", "10", "11", "12", "13", "14", "15", "16":
		default:
			fmt.Println("请输入菜单中的编号。")
			continue
		}
		if action == "2" {
			if runtime.GOOS == "windows" {
				fmt.Println("在“其他用户”中添加新用户，账户类型选“标准用户”。")
			} else {
				fmt.Println("在“用户与群组”中添加新用户，类型选“普通”。")
			}
			fmt.Println("请使用系统界面设置密码。然后完整登录新用户，再运行此工具。")
			if e := platformOpenUsers(); e != nil {
				fmt.Println(e)
			}
			continue
		}

		home, id, std, e := platformAccount()
		if e != nil {
			fmt.Println(e)
			continue
		}
		s := session{home, id, std}
		if action == "20" {
			fmt.Println("只读目录检查，不能证明系统限制是否生效。", s.role().describe())
			continue
		}
		if action == "1" {
			if e := s.prepareOwner(read); e != nil {
				fmt.Println(e)
				continue
			}
			fmt.Println("\n已确认主账户可以读取样本。请记住下面的完整标记，包含目录名，仅供本机核对。")
			fmt.Println("主账户标记 ›", ownerLabel(filepath.Base(home)))
			fmt.Println("下一步选 2 创建标准用户，切换登录后，在新账户运行程序并选 3。")
			continue
		}
		if !envOK(home, os.Getenv) || s.validate() != nil {
			fmt.Println("发现自定义目录，或无法核实账户归属。请回到默认的本地配置后重试。")
			continue
		}
		if action == "11" {
			display(contextInspect(home))
			continue
		}
		if !std {
			fmt.Println(wrongUser)
			continue
		}
		if action != "3" && s.role() != roleWork {
			fmt.Println("未确认本账户已有独立工作区。先选 20 查看角色，在专用工作账户选 3 完成初始化。")
			q = inspection{}
			probe = checkAccount{}
			owner = ""
			continue
		}
		if owner == "" {
			label := read("请输入主账户标记（目录名#校验码，不写入报告）› ")
			owner, e = ownerFromLabel(label)
			if e != nil {
				fmt.Println(e)
				continue
			}
		}
		result, err := s.checkWorkspace(owner, action == "3")
		fmt.Println("\n" + result.summary() + limits)
		if err != nil || !result.ok() {
			if err != nil {
				fmt.Println("已停止 ·", err)
			}
			owner = ""
			q = inspection{}
			probe = checkAccount{}
			continue
		}
		if result.upperDenied {
			fmt.Println("上级路径受限 · 未确认样本存在。工作目录可用。")
		} else {
			fmt.Println("路径检查完成 · 测试路径无法读取，工作目录读写正常。")
		}

		if result.upperDenied && (action == "4" || action == "5") {
			fmt.Println("主账户上级路径拒绝访问，无法核实样本。请回到主账户选 1 确认样本仍在。")
			if read("已复核并理解限制，输入 1 继续，其他键返回 › ") != "1" {
				continue
			}
		}
		if action == "4" || action == "5" {
			if !q.askLaunch(read) {
				continue
			}
			if !s.readyToLaunch(platformAccount) {
				fmt.Println("账户或权限未能重新核实，已停止。")
				continue
			}
			if !guardLaunchOK(s) {
				continue
			}
			again, e := s.checkWorkspace(owner, false)
			if e != nil || !again.ok() || again.upperDenied != result.upperDenied {
				fmt.Println("权限状态有变化，已停止。")
				continue
			}
		}
		work := filepath.Join(home, workspace)
		switch action {
		case "3":
			showEnrollment(s)
			if e := platformOpenFolder(work); e != nil {
				fmt.Println("无法自动打开工作区，请在个人目录中查看", workspace)
			}
		case "4":
			if e := platformDesktop(); e != nil {
				fmt.Println(e)
			} else {
				fmt.Println("已请求系统打开当前账户中的 Claude。")
			}
		case "5":
			path, e := platformCodePath(home)
			if e != nil {
				fmt.Println(e)
				continue
			}
			fmt.Println("Claude Code 会在工作区启动，仍能访问该账户有权查看的其他文件。可选设置也会由子进程继承。")
			mode := read("1 仅本次请求关闭使用统计和错误上报（可能影响远程控制）  2 沿用原设置  其他取消 › ")
			if mode != "1" && mode != "2" {
				continue
			}
			// Recheck after the prompt, not just when the menu was entered.
			path2, e := platformCodePath(home)
			if e != nil || path != path2 {
				fmt.Println("启动文件已变化或签名未能确认。")
				continue
			}
			again, e := s.checkWorkspace(owner, false)
			if e != nil || !again.ok() || again.upperDenied != result.upperDenied {
				fmt.Println("权限复查失败。")
				continue
			}
			if !q.launchUnchanged() {
				continue
			}
			if !s.readyToLaunch(platformAccount) {
				fmt.Println("账户或权限未能重新核实，已停止。")
				continue
			}
			if !guardLaunchOK(s) {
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
			if e = runVerifiedCLI(home, path, c); e != nil {
				fmt.Println("Claude Code 未能启动或已异常退出。")
			}
		case "6":
			q.diagnose()
			fmt.Println("摘要包括本次权限、离线网络检查和十分钟内的历史抽检。检测到环境改变时丢弃旧结果。仅导出固定结论。")
			if read("输入 1 保存为离线 HTML，其他输入取消 › ") == "1" {
				q.observe(currentNetwork(), time.Now())
				current, err := s.checkWorkspace(owner, false)
				if err != nil || !current.ok() || current != result || !s.readyToLaunch(platformAccount) {
					fmt.Println("账户复查失败或状态改变，未导出。")
					continue
				}
				if e := q.export(home, current); e != nil {
					display("", e)
				}
			}
		case "10":
			q.advanced(home, read)
		case "12", "13", "14":
			backupUI(home, action, read)
		case "15", "16":
			cacheUI(home, action == "16", read)
		}
	}
}
