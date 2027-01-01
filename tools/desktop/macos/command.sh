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
if ! /usr/bin/osascript >/dev/null 2>&1 <<'APPLESCRIPT'
display dialog "要配置 Claude 专用防护吗？需要独立标准账户。确认配置后会安装专用防火墙规则和后台服务，须自行重启 Mac。日常账户可继续使用普通模式。" with title "Claude Haven" buttons {"暂不配置", "继续配置"} default button "暂不配置" cancel button "暂不配置"
APPLESCRIPT
then
    exit 0
fi

if ! /usr/bin/id -u havenprotected >/dev/null 2>&1; then
    cat <<'GUIDE'
请在「系统设置 → 用户与群组」中添加一个标准用户。
账户名称必须是 havenprotected，全名必须是 Claude Haven dedicated account。
若有同名账户，请先确认用途，不要修改或删除已有账户。
如需为新账户安装客户端，请先登录该账户完成安装。
完成后回到管理员账户，再双击 SetupGuard.command。普通模式可继续使用。
GUIDE
    /usr/bin/open -a '/System/Applications/System Settings.app' 'x-apple.systempreferences:com.apple.Users-Groups-Settings.extension' 2>/dev/null ||
        /usr/bin/open '/System/Library/PreferencePanes/Accounts.prefPane' 2>/dev/null || true
    exit 0
fi

manage setup
