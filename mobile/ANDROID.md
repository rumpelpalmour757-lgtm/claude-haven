# 安卓手机：让电脑上的 AI 连手机装好

用数据线把手机连到电脑，把下面这段话发给能操作这台电脑的 AI：

> 请按 https://github.com/rumpelpalmour757-lgtm/claude-haven 里的 mobile/ANDROID.md，帮我连着的安卓手机装好 v2rayNG。手机上的弹窗和订阅由我自己来，不要向我要订阅内容。

## 手机主人自己做的事

1. 手机「设置 → 关于手机」，连点 7 次 **版本号**，再到「开发者选项」打开 **USB 调试**。小米等手机还要打开 **USB 安装**。
2. 接上数据线，手机弹出「允许 USB 调试吗？」时点 **允许**。不用勾「一律允许」。
3. 有的手机会再问一次是否安装，点 **安装**。
4. 装好以后，在手机的 v2rayNG 里点右上角 **+**，从剪贴板导入自己的订阅或节点。这一步不要交给 AI。
5. 打开「路由设置」，用右上角菜单里的「从 QRcode 导入规则集」扫电脑上的[规则二维码](android-v2rayng-claude-routing-qr.png)。以前改过规则的，先导出备份。
6. 选中节点，点右下角的启动按钮，系统问 VPN 时点 **确定**。
7. 打开一个国内网站和一个国外网站，都正常后，回到「开发者选项」**关掉 USB 调试**，拔线。

## 给执行的 AI

1. 只操作用户说的那一台手机。不要读取或导出手机里的文件、账号、短信、订阅和剪贴板，不要截取含订阅的画面，不要替用户点系统的授权弹窗。
2. 需要 Python 3.10 以上和 Android 官方的 [platform-tools](https://developer.android.com/tools/releases/platform-tools)（里面有 `adb`）。缺了先告诉用户，同意后只从官方地址下载。
3. 在仓库根目录先检查，再安装。`adb` 不在 PATH 里时，用 `--adb` 写出完整路径。

   ```text
   python3 mobile/android_setup.py
   python3 mobile/android_setup.py --install
   ```

   Windows 上把 `python3` 换成 `py -3`。脚本从 v2rayNG 官方发布页下载固定版本，核对 SHA-256 后才安装。手机里已经有 v2rayNG 时不会改动它。
4. 规则只用仓库原有的 [android-v2rayng-claude-routing.json](android-v2rayng-claude-routing.json) 和它的[二维码](android-v2rayng-claude-routing-qr.png)，不要改，也不要自己另写。装好后在电脑上打开二维码给用户扫。
5. 装好后停下来，请用户做上面的第 4 到第 7 步。最后确认用户已经关掉 USB 调试。

**卸载：** 在手机上像普通应用一样卸载 v2rayNG，它会带走里面的订阅和规则。

## 为什么有几步必须手动

USB 调试、安装确认和 VPN 授权是安卓留给手机主人的确认，电脑替不了。v2rayNG 也没有开放从电脑写入分流规则的入口，只能在手机屏幕上扫码导入。规则里每一条的作用见[手机端网络隐私验收](README.md#android)。
