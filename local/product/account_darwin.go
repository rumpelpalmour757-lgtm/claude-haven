package main

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

func networkPermission(e error) bool {
	return errors.Is(e, syscall.EACCES) || errors.Is(e, syscall.EPERM)
}
func showEnrollment(s session) {
	fmt.Println("可在工作账户用 18 管理已签名的 Mac 网络扩展。当前用户编号 ›", s.id)
}
func guardLaunchOK(s session) bool {
	fmt.Println("Mac 过滤器是否正在工作尚未核实。只按允许联网的模式启动。")
	return true
}

const filterPath = "/Applications/HavenFilter.app"

func signedManager() (string, string, bool) {
	for _, p := range []string{filterPath, filterPath + "/Contents", filterPath + "/Contents/MacOS", filterPath + "/Contents/MacOS/HavenFilter"} {
		real, e := filepath.EvalSymlinks(p)
		if e != nil || real != p {
			return "", "", false
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 7*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, "/usr/bin/codesign", "-d", "--verbose=4", filterPath)
	c.Dir = "/"
	c.Env = []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin", "LC_ALL=C"}
	out, e := c.CombinedOutput()
	if e != nil {
		return "", "", false
	}
	id, team, ok := managerIdentity(string(out))
	if !ok || !macBundleVerified(filterPath, "HavenFilter", id, team, false) {
		return "", "", false
	}
	nested := filepath.Join(filterPath, "Contents", "Library", "SystemExtensions", id+".data.systemextension")
	if _, ok := macInstallPath(filepath.Join(filterPath, "Contents", "Library"), true, false); !ok {
		return "", "", false
	}
	return id, team, macBundleVerified(nested, "HavenData", id+".data", team, false)
}
func guardPanel(ask askUser) {
	fmt.Println("Mac 系统过滤  /  使用单独签名安装的 HavenFilter")
	fmt.Println("请先退出工作应用。工作账户先核对短名和配对码，再由主账户管理员登录并确认。")
	fmt.Println("仅覆盖身份明确的新连接。系统代发、已有会话及本机代理须另验。")
	configured, valid := configuredManager()
	if !valid {
		fmt.Println("管理端的预设团队编号或应用标识不完整。请核实发行版本。")
		return
	}
	id, team, ok := signedManager()
	if !ok {
		fmt.Println("未找到可验证的 /Applications/HavenFilter.app。没有通过本菜单启用断网。")
		fmt.Println("安装包中提供扩展源码和构建说明。仅运行本机助手不能启用系统扩展。")
		fmt.Println("如已启用扩展需恢复，请在原签名管理端或系统设置的网络过滤器中只停用 Haven。")
		return
	}
	if configured {
		fmt.Println("已匹配发行时固定的团队和应用标识，签名核对不代表扩展已生效。")
		if ask("输入 1 打开管理端，其他取消 › ") != "1" {
			return
		}
	} else {
		fmt.Println("本构建未预设管理端身份。请从部署者独立取得团队编号和完整应用标识，不要照抄待检查应用的信息。")
		expected := ask("输入部署者提供的十位 Team ID，留空取消 › ")
		if expected == "" {
			return
		}
		if !trustedManager(expected, ask("输入部署者提供的完整应用标识，留空取消 › "), team, id) {
			fmt.Println("无法核对指定发布者和应用，本次未打开管理端。")
			return
		}
		fmt.Println("签名与输入的发布信息一致。打开管理端不表示扩展可用或限制已生效。")
	}
	if id2, t2, ok := signedManager(); !ok || id2 != id || t2 != team {
		fmt.Println("签名已变化，已停止。")
		return
	}
	if _, e := macRun("/usr/bin/open", filterPath); e != nil {
		fmt.Println("无法打开已验证的管理端。")
	}
}

// platformAccount already checked the local Directory Services record.
func localControlAccount(id string) bool { return id != "" }
