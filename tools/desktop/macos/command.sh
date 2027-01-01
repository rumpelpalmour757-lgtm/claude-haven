#!/bin/bash
# seal.py turns this template into three entry points bound to one release.
set -euo pipefail
export PATH=/usr/bin:/bin:/usr/sbin:/sbin
unset CDPATH
action='__ACTION__'
interactive=yes
if [[ $# -eq 1 && $1 == --non-interactive && $action != setup ]]; then
    interactive=no
elif [[ $# -ne 0 ]]; then
    echo "不支持这些参数。" >&2
    exit 2
fi
if [[ "$(/usr/bin/uname -s)" != Darwin || ! -x /usr/bin/perl || -L "$0" ]]; then
    echo "请在提供系统 Perl 的 Mac 上直接打开原包中的命令。" >&2
    exit 1
fi
if [[ $EUID -eq 0 && $action == setup ]]; then
    echo "请在管理员账户中直接双击 SetupGuard.command，按提示确认权限。" >&2
    exit 1
fi
cd -P -- "$(/usr/bin/dirname "$0")"
bundle="$PWD/Claude Haven.app"
if [[ ! -f installer.pl || -L installer.pl ]]; then
    echo "缺少原版安装器。请重新解压完整的软件包。" >&2
    exit 1
fi
# Use the same bytes for verification and elevation. Never run a helper
# by its writable download path as an administrator.
helper="$(< installer.pl)"
cd /
checksum="$(printf '%s\n' "$helper" | /usr/bin/env -i PATH="$PATH" /usr/bin/shasum -a 256)"
if [[ "${checksum%% *}" != '__INSTALLER_DIGEST__' ]]; then
    echo "安装器校验失败，已停止。" >&2
    exit 1
fi

manage() {
    local command=(/usr/bin/env)
    if [[ $EUID -ne 0 ]]; then
        if [[ "$interactive" == yes ]]; then
            command=(/usr/bin/sudo -p "请输入本机管理员密码，输入时屏幕不会显示字符：" /usr/bin/env)
        else
            command=(/usr/bin/sudo -n /usr/bin/env)
        fi
    fi
    printf '%s\n' "$helper" | "${command[@]}" -i PATH="$PATH" HOME=/var/root LC_ALL=C /usr/bin/perl -f - "$1" "$bundle"
}

if [[ $action == uninstall ]]; then
    echo "将卸载 Claude Haven 及此桌面版配置的专用防护，保留个人账户和数据。"
    manage uninstall
    echo "Claude Haven 已卸载。"
    exit 0
fi

if [[ $action == install ]]; then
    echo "将安装 Claude Haven，开机自动检查网络和时区。普通模式不改代理、路由、防火墙或系统时区。"
    manage install
    echo "安装完成。请在「应用程序」中打开 Claude Haven。"
fi
if [[ $interactive == no || $EUID -eq 0 ]]; then
    exit 0
fi

echo "可随时双击 SetupGuard.command 单独配置专用防护。"
account=present
if ! /usr/bin/id -u havenprotected >/dev/null 2>&1; then
    account=missing
fi
if ! choice="$(/usr/bin/osascript - "$account" 2>/dev/null <<'APPLESCRIPT'
on run argv
    set noticeText to "专用防护需要本机 HTTP 代理在开机后、任何人登录前就能运行。若代理只随日常账户登录启动，专用账户须等它启动后才能联网。" & return & return & "若 Mac 已有自定义 PF 防火墙规则，本软件无法接管。请保留原规则并使用普通模式。"
    if item 1 of argv is "missing" then
        set nextStep to "请手动添加标准用户，账户名称填 havenprotected，全名填 Claude Haven dedicated account。安装好客户端后注销该账户，回到管理员账户双击 SetupGuard.command。"
        set nextButton to "打开用户与群组"
    else
        set nextStep to "请先注销专用账户。接下来由你核对代理端口，并确认是否访问出口检查服务、安装专用规则和后台服务。安装后须自行重启 Mac。"
        set nextButton to "继续配置"
    end if
    try
        set dialogResult to display dialog (noticeText & return & return & nextStep) with title "Claude Haven · 可选专用防护" buttons {"暂不配置", nextButton} default button "暂不配置" cancel button "暂不配置"
        if button returned of dialogResult is nextButton then return "continue"
    on error number -128
        return "cancel"
    end try
end run
APPLESCRIPT
)"; then
    echo "无法显示配置对话框。请在本机管理员的图形桌面中双击 SetupGuard.command 重试，专用防护未更改。" >&2
    exit 1
fi
case "$choice" in
    cancel) echo "已取消配置，专用防护未更改。"; exit 0 ;;
    continue) ;;
    *) echo "无法确认你的选择，专用防护未更改。" >&2; exit 1 ;;
esac

if [[ $account == missing ]]; then
    cat <<'GUIDE'
专用防护尚未开启。请在「系统设置 → 用户与群组」中添加一个标准用户。
账户名称必须是 havenprotected，全名必须是 Claude Haven dedicated account。
若有同名账户，请先确认用途，不要修改或删除已有账户。
如需为新账户安装客户端，请先登录该账户完成安装并注销。
完成后回到管理员账户，再双击 SetupGuard.command。普通模式可继续使用。
GUIDE
    if ! /usr/bin/open -a '/System/Applications/System Settings.app' 'x-apple.systempreferences:com.apple.Users-Groups-Settings.extension' 2>/dev/null &&
       ! /usr/bin/open '/System/Library/PreferencePanes/Accounts.prefPane' 2>/dev/null
    then
        echo "未能打开「用户与群组」，请按上方说明手动打开。" >&2
        exit 1
    fi
    exit 0
fi

manage setup
