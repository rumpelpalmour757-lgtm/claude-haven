package main

import (
	"bytes"
	"errors"
	"fmt"
	"havenlocal/internal/term"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"
	"unicode/utf8"
)

type askUser func(string) string

func display(text string, err error) {
	displayWith(text, err)
}

func displayWith(text string, err error, secrets ...string) {
	if err != nil {
		fmt.Println("已停止 ·", uiSanitizeError(err, secrets...))
		return
	}
	fmt.Println(text)
}
func validConfirm(text string) bool { return text == "CONFIRM" }
func accept(ask askUser) bool {
	if !validConfirm(ask("核对以上范围，输入 CONFIRM 继续，其他输入取消 › ")) {
		fmt.Println("已取消。未改动任何文件。")
		return false
	}
	return true
}

func optInLive(ask askUser) bool {
	fmt.Println("Haven 将用系统 DNS 查询 example.com，尝试 IPv4 / IPv6 的 TLS 证书验证。")
	fmt.Println("测试可能绕过应用自己的代理。解析服务和测试站点可能看到域名或来源 IP。")
	fmt.Println("不发送 HTTP 请求、账户或会话内容。测试结果只代表本次检查程序。")
	if ask("允许本次联网？输入 1 开始，其他输入返回 › ") != "1" {
		fmt.Println("已取消，未发起联网测试。")
		return false
	}
	return true
}

func secretInput(prompt string) ([]byte, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return nil, errors.New("只能在本机交互终端输入备份口令。")
	}
	fmt.Print(prompt)
	pw, e := term.ReadPassword(fd)
	fmt.Println()
	if e != nil || !utf8.Valid(pw) || len(pw) > 1024 || utf8.RuneCount(bytes.TrimSpace(pw)) < 12 {
		clear(pw)
		return nil, errors.New("备份口令未读到或不足 12 个字符，最多 1024 字节。")
	}
	return pw, nil
}

func backupUI(home, action string, ask askUser) {
	if action == "12" {
		plan, e := vaultPreview(home)
		if e != nil {
			displayWith("", e, home)
			return
		}
		fmt.Println(plan)
		fmt.Println("请退出 Claude。将加密写入 ~/" + backupFolder + "，丢失口令无法找回。")
		if !accept(ask) {
			return
		}
		if !cacheClaudeIdle() {
			displayWith("", errCacheBusy, home)
			return
		}
		pw, e := secretInput("新备份口令，至少 12 个字符（输入隐藏）› ")
		if e != nil {
			displayWith("", e, home)
			return
		}
		defer clear(pw)
		confirm, e := secretInput("请再次输入口令 › ")
		defer clear(confirm)
		if e != nil || !bytes.Equal(pw, confirm) {
			fmt.Println("两次口令不一致或无法读取，未写入。")
			return
		}
		if repeat, e := vaultPreview(home); e != nil || repeat != plan || !cacheClaudeIdle() {
			fmt.Println("资料或进程状态有变化，已取消。")
			return
		}
		fmt.Println("正在加密并逐文件校验，请勿关闭窗口。")
		file, e := vaultSave(home, pw)
		if e != nil {
			displayWith("", e, home)
			return
		}
		fmt.Println("已加密并校验 › ~/" + backupFolder + "/" + file)
		return
	}
	files, e := vaultList(home)
	if e != nil {
		displayWith("", e, home)
		return
	}
	if len(files) == 0 {
		fmt.Println("当前账户没有可用的 Haven 加密备份。可先选 12 创建加密备份。")
		return
	}
	for i, f := range files {
		fmt.Printf(" %d   %s\n", i+1, f)
	}
	i, e := strconv.Atoi(ask("选择备份编号，其他输入返回 › "))
	if e != nil || i < 1 || i > len(files) {
		fmt.Println("已取消选择备份，未读取或解密文件。")
		return
	}
	base := files[i-1]
	if action == "14" {
		fmt.Println("将验证并解密到 ~/" + backupFolder + " 下的全新私有目录。恢复结果是明文，不会导入或覆盖现有配置。")
		fmt.Println("仅处理自己创建并信任的备份。请勿直接运行恢复出的脚本。")
		if !accept(ask) {
			return
		}
	}
	pw, e := secretInput("请输入备份口令（输入隐藏）› ")
	if e != nil {
		displayWith("", e, home)
		return
	}
	defer clear(pw)
	if action == "13" {
		displayWith("完整性校验通过。未解密到磁盘。", vaultVerify(home, base, pw), home)
		return
	}
	folder, e := vaultRestore(home, base, pw)
	if e != nil {
		displayWith("", e, home)
		return
	}
	fmt.Println("已恢复到 ~/" + backupFolder + "/" + filepath.Base(folder))
	if ask("输入 1 查看恢复目录，其他输入返回 › ") == "1" {
		if e := platformOpenFolder(folder); e != nil {
			displayWith("", e, home)
		}
	} else {
		fmt.Println("已返回主菜单（恢复目录保留在当前账户的 ~/" + backupFolder + " 下）。")
	}
}

func cacheUI(home string, undo bool, ask askUser) {
	var selected string
	if undo {
		var e error
		selected, e = cacheChoose(home, ask)
		if e != nil {
			displayWith("", e, home)
			return
		}
		if selected == "" {
			fmt.Println("已取消撤回暂存，未改动任何文件。")
			return
		}
	}
	review := func() (string, []cacheItem, error) {
		if undo {
			return cacheReadBatch(home, selected)
		}
		list, e := cacheInspect(home)
		return "", list, e
	}
	id, items, e := review()
	if e != nil {
		displayWith("", e, home)
		return
	}
	if undo {
		fmt.Println("将撤回下列批次，原位置有文件时停止。", id)
	} else {
		fmt.Println("将移入当前账户的 ~/" + cacheShelf + "，未加密，不释放磁盘空间。")
	}
	fmt.Print(cacheSummary(items))
	fmt.Println("请先退出桌面版和所有 Claude 命令行，含 Node 方式启动的程序。不会移走会话、登录资料或桌面端数据。")
	if !accept(ask) {
		return
	}
	next, latest, e := review()
	if e != nil || next != id || !slices.Equal(latest, items) {
		fmt.Println("文件或范围有变化，已停止。")
		return
	}
	if !cacheClaudeIdle() {
		displayWith("", errCacheBusy, home)
		return
	}
	if undo {
		msg, err := cacheTransfer(home, id, items, true)
		displayWith(msg, err, home)
	} else {
		msg, err := parkReviewed(home, items)
		displayWith(msg, err, home)
	}
}

// No raw report, timestamps, names, file counts, console diagnostics or timezone enter the document.
type inspection struct {
	local                  HealthResult
	live                   HealthResult
	kit                    string
	network                observedNetwork
	localAt, liveAt, kitAt time.Time
}

func deskPrintln(s string) { fmt.Println(s) }

func (q *inspection) diagnoseWith(netFn func() observedNetwork, nowFn func() time.Time, write func(string)) {
	write("正在读取本机网络和时区设置…")
	q.observe(netFn(), nowFn())
	write(q.local.Local)
}

func (q *inspection) diagnose() {
	q.diagnoseWith(currentNetwork, time.Now, deskPrintln)
}

func (q *inspection) advanced(home string, ask askUser) {
	q.kit, q.kitAt = "", time.Time{}
	fmt.Println("仅运行内置检查。此包不附带独立网卡控制工具。")
	fmt.Println("系统验签可能自行联网查询证书。选离线检查也会先验签。")
	if ask("允许本次核对解释器签名？输入 1 继续，其他取消 › ") != "1" {
		fmt.Println("已取消扩展体检，未核对解释器且未运行脚本。")
		return
	}
	path := kitPython(home)
	if path == "" {
		fmt.Println(kitTrustHint(""))
		fmt.Println("没有确认可信的 Python 3.10+。可先用 8 和 9 做内置检查。")
		return
	}
	fmt.Printf("环境包 %s · 16 项   Python 3.10+   %q\n", uiKitVersion(), path)
	fmt.Println(kitTrustHint(path))
	fmt.Println("仅在信任此解释器时继续。运行内置的环境包副本，临时脚本用后清除。")
	fmt.Println("本地读取含账户字段的 ~/.claude.json、桌面配置和工作区概况来盘点 MCP。只返回 16 个状态，不存原始报告。")
	mode := ask("1  离线检查     2  检查并连续联网采样约 30 秒     其他返回 › ")
	if mode != "1" && mode != "2" {
		fmt.Println("已取消扩展体检，未运行脚本。")
		return
	}
	if mode == "2" && !optInLive(ask) {
		return
	}
	fmt.Println("正在检查，请稍候…")
	n, at := q.beforeSample()
	kit, e := runKit(home, path, mode == "2")
	displayWith(kit, e, home)
	if e == nil && q.afterSample(n, at) {
		q.kit, q.kitAt = kit, at
	}
}

func (q inspection) share(v verdict) string {
	return uiRenderReportShare(q, v, time.Now())
}

func (q inspection) html(v verdict) string {
	return uiRenderReportHTML(q, v, time.Now())
}

func (q inspection) exportWith(home string, v verdict, now time.Time, write func(string)) error {
	if !v.ok() || q.local.Share == "" || !withinWindow(q.localAt, now, 10*time.Minute) {
		return errors.New("请先完成账户和网络检查。")
	}
	work := filepath.Join(home, workspace)
	if e := privateDir(work, false); e != nil {
		return e
	}
	key, e := randomID()
	if e != nil {
		return e
	}
	name := "Haven-Check-" + key[:12] + ".html"
	if e := exclusive(filepath.Join(work, name), uiRenderReportHTML(q, v, now)); e != nil {
		return errors.New("报告写入失败，没有覆盖现有文件。")
	}
	write("已保存到 ~/" + workspace + "/" + name)
	return nil
}

func (q inspection) export(home string, v verdict) error {
	return q.exportWith(home, v, time.Now(), deskPrintln)
}

// The launch comparison is local and short-lived. It is NOT a network control.
func (q *inspection) askLaunchWith(ask askUser, netFn func() observedNetwork, nowFn func() time.Time, write func(string)) bool {
	prior := q.network
	q.diagnoseWith(netFn, nowFn, write)
	if prior.usable() && q.network != prior {
		write("本机观测结果与上次不同。请复核网络或时区后重新选择启动。")
		return false
	}
	write("只在允许联网时继续。启动预检不保证断网、出口或主账户状态。用 18 核对控制、19 验收。")
	if ask("已允许该工作账户联网并打开应用？输入 ONLINE 继续，其他取消 › ") != "ONLINE" {
		write("已取消启动，未请求系统打开应用。")
		return false
	}
	return q.launchUnchangedWith(netFn, nowFn, write)
}

func (q *inspection) askLaunch(ask askUser) bool {
	return q.askLaunchWith(ask, currentNetwork, time.Now, deskPrintln)
}

func (q *inspection) launchUnchangedWith(netFn func() observedNetwork, nowFn func() time.Time, write func(string)) bool {
	n := netFn()
	now := nowFn()
	ok := q.launchCurrent(n, now)
	if !ok {
		q.observe(n, now)
		write("启动前环境核对超时、状态变化或不完整。请重新确认。")
	}
	return ok
}

func (q *inspection) launchUnchanged() bool {
	return q.launchUnchangedWith(currentNetwork, time.Now, deskPrintln)
}
