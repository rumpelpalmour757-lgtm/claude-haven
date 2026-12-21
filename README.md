# Claude Haven

**在同一台 Windows 电脑上，给每个 Claude 账号留一张自己的桌面。**

Windows x64 测试版 0.2.7-parallel.8 可以同时运行多个独立桌面。每个独立桌面用一台虚拟机。常用桌面可以点「保持运行」。普通网页统一在主窗口的一个浏览器里打开，可同时开多个标签。切换桌面不改变网页登录状态。主窗口可按组接续 Claude Code 会话，桌面聊天各自保留。

[安装与首次启动](packaging/windows/README.txt) · [切号与项目交接](docs/releases/haven-parallel.md) · [标准模式说明](docs/releases/haven-standard.md) · [MIT 许可证](LICENSE)

本版收紧了终端历史、切换账号和文件粘贴的权限检查。发现登录身份冲突时，先在账号管理中点「检查状态」，核对成功后重新打开终端。

此前移植了 [Cage 0.2.7-rc](https://github.com/Lee-xeo/Claude-Cage/releases/tag/v0.2.7-rc) 和[后续性能修复](https://github.com/Lee-xeo/Claude-Cage/commit/68aa0d2cf66aa65ced562f92f56d152f8d532ef3) 中适用于本版的改动。终端能分别在不同 Git 工作目录中运行，支持批量停止。共享屏幕时可以隐藏工作台里的账号名和邮箱。详见[改动和升级注意事项](docs/releases/haven-parallel.md)。

## 第一次使用

解锁主窗口，从侧栏或托盘菜单点「独立账号环境」，为每个账号新建环境，分别完成初始化和登录。点击已开的名称可直接回到对应窗口。两台都打开后，点「并排显示」选两个桌面。请保留主窗口运行，方便切换和管理。

独立环境分别保留磁盘和登录状态。物理主机、部分设备型号和网络出口仍可能相同。旧账号不会自动迁移。终端跨账号接续在未绑定单一账号的主环境中开启。

## 文件怎么放

在主窗口点「共享本机项目」，选择文件夹，再勾选有权读写的独立环境。改动会写回同一份文件。先保存再接手，避免同时改同一文件。不要共享个人目录、凭据或配置文件。

## 试用前请留意

- **版本**　当前分支提供 Windows x64 测试版源码。为兼容旧安装，程序文件名仍是 `NativeCage.exe`。
- **旧资料**　请先备份。遇到旧版密钥时，相关桌面和应用会暂停，Haven 不会自动迁移密钥。请保留原目录，另建独立环境试用。
- **自检**　安装后可运行 `双击自检.exe`。它用两个临时账号检查交叉登录、锁定和重启，不需要登录真实 Claude 账号。未签名的测试包不用于自动更新。

## 后台任务和休眠

切换窗口不会停止其他桌面。隐藏或最小化的独立窗口连续确认空闲约两分钟后自动停止。终端、文件传输仍在运行或无法确认桌面是否空闲时会继续等待。请先保存编辑并关闭不用的终端。

Windows 构建会安装候选程序，再用安装目录里的 QEMU 同时启动两台无网络的临时 Linux 虚拟机，要求至少有 30 秒重叠写入时间。测试先让两个后台进程分别连续写入超过两分钟，再等待两分钟空闲，暂停虚拟机并发出唤醒请求。只有原进程继续写入、记录没有缺号，安装包才会进入下载步骤。测试不连接真实账号，也不覆盖 Windows 整机睡眠、断网或在线会话超时。

## 来源与许可

Claude Haven 基于 [Claude Cage](https://github.com/Lee-xeo/Claude-Cage) 改造，沿用了 [agent-vm](https://github.com/sylvinus/agent-vm) 的虚拟机工作环境。感谢原作者和贡献者。Haven 与 Anthropic 无隶属关系。

本项目采用 [MIT 许可](LICENSE)。各组件沿用各自的许可，详见 [版权声明](NOTICE) 和 [第三方许可](THIRD_PARTY_LICENSES)。

<details>
<summary>桌面界面支持的语言与参考文档</summary>

简体中文链接指向本页。其他语言的文档来自上游 Claude Cage，里面的安装包和版本信息只适用于上游项目。安装 Haven 请按本页说明操作。

[简体中文](README.md) · [繁體中文](README.zh-TW.md) · [Русский](README.ru.md) · [العربية](README.ar.md) · [فارسی](README.fa.md) · [한국어](README.ko.md) · [Español](README.es.md) · [မြန်မာဘာသာ](README.my.md) · [Беларуская](README.be.md) · [پښتو](README.ps.md) · [دری](README.prs.md) · [አማርኛ](README.am.md) · [Soomaali](README.so.md) · [ትግርኛ](README.ti.md) · [Français](README.fr.md)

</details>
