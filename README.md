# Claude Haven

**在同一台 Windows 电脑上，给每个 Claude 账号留一张自己的桌面。**

Windows x64 测试版 0.2.7-queue.1 支持一号一台虚拟机。点下一个账号，当前任务可以继续在后台跑。确认上一台已停并正常退出后，才会打开下一台。终端保留 Cage 原有入口。

[安装与首次启动](packaging/windows/README.txt) · [切号与项目交接](docs/releases/haven-queue.md) · [标准模式说明](docs/releases/haven-standard.md) · [MIT 许可证](LICENSE)

## 第一次使用

先停止主环境的虚拟机，保留已解锁的主窗口。在侧栏或托盘菜单点「独立账号环境」新建账号环境，分别完成初始化和登录。之后在主窗口点击名称切换。一个 Windows 用户一次运行一台本地虚拟机，最多排一位。可以在停机前取消。

每个独立环境保留自己的磁盘和登录状态。物理主机、部分设备型号和网络出口仍可能相同。已有账号不会自动迁移。若希望多个桌面共用一台虚拟机，仍可在未绑定过账号的主环境使用「标准模式」。

## 文件怎么放

把工作资料和个人笔记放在两个不同的文件夹里，分别授权给对应的环境。两个环境如果都能访问同一个文件夹，改动的就是同一份原件。想分别保留修改，先复制一份再打开。

## 试用前请留意

- **版本**　当前分支提供 Windows x64 测试版源码。为兼容旧安装，程序文件名仍是 `NativeCage.exe`。
- **旧资料**　请先备份。遇到旧版密钥时，相关桌面和应用会暂停，Haven 不会自动迁移密钥。请保留原目录，另建独立环境试用。
- **自检**　安装后可运行 `双击自检.exe`。它用两个临时账号检查交叉登录、锁定和重启，不需要登录真实 Claude 账号。未签名的测试包不用于自动更新。

## 后台任务和休眠

有下一位时，独立环境连续确认空闲约 30 秒后自动停机。没排队时，只有隐藏或最小化并连续确认空闲约 2 分钟才会自动停机。终端、文件传输或其他可见任务仍在运行时会继续等待。无法判断桌面或页面内的工作时，切换前会请你确认。请先保存编辑并关闭不用的终端。

Windows 构建会安装候选程序，再用安装目录里的 QEMU 启动一台临时 Linux 虚拟机。测试先让后台进程连续写入超过两分钟，再等待两分钟空闲，暂停虚拟机并发出唤醒请求。只有原进程继续写入、记录没有缺号，安装包才会进入下载步骤。测试不连接真实账号，也不覆盖 Windows 整机睡眠、断网或在线会话超时。

## 来源与许可

Claude Haven 基于 [Claude Cage](https://github.com/Lee-xeo/Claude-Cage) 改造，沿用了 [agent-vm](https://github.com/sylvinus/agent-vm) 的虚拟机工作环境。感谢原作者和贡献者。Haven 与 Anthropic 无隶属关系。

本项目采用 [MIT 许可](LICENSE)。各组件沿用各自的许可，详见 [版权声明](NOTICE) 和 [第三方许可](THIRD_PARTY_LICENSES)。

<details>
<summary>桌面界面支持的语言与参考文档</summary>

简体中文链接指向本页。其他语言的文档来自上游 Claude Cage，里面的安装包和版本信息只适用于上游项目。安装 Haven 请按本页说明操作。

[简体中文](README.md) · [繁體中文](README.zh-TW.md) · [Русский](README.ru.md) · [العربية](README.ar.md) · [فارسی](README.fa.md) · [한국어](README.ko.md) · [Español](README.es.md) · [မြန်မာဘာသာ](README.my.md) · [Беларуская](README.be.md) · [پښتو](README.ps.md) · [دری](README.prs.md) · [አማርኛ](README.am.md) · [Soomaali](README.so.md) · [ትግርኛ](README.ti.md) · [Français](README.fr.md)

</details>
