<p align="center">
  <img src="logo.png" alt="Claude Haven" width="112" height="112" />
</p>

<h1 align="center">Claude Haven</h1>

<p align="center">
  <strong>想直接用电脑上已有的应用，选 Haven Local 本机版。需要单独的 Linux 工作环境，选 Haven VM 虚拟机版。</strong>
</p>

| 对比 | Haven Local · 本机版 | Haven VM · 虚拟机版 |
| --- | --- | --- |
| 运行方式 | 在 Windows 或 macOS 的独立用户账户里 | 在电脑上启动一台 Linux 虚拟机 |
| 隔离范围 | 日常账户和工作账户各有自己的用户目录，共用同一个操作系统 | 虚拟机有自己的操作系统，按需授权访问电脑上的文件 |
| 资源与操作 | 不用启动虚拟机，需要切换系统用户 | 需要开启硬件虚拟化，额外占用内存和磁盘 |
| 当前进度 | Windows 和 macOS 测试源码已公开 | 本仓库保留基础版和 Windows x64 桌面测试版 |

[Haven Local 本机版源码](local/) · [本机版构建与验证](local/DEVELOPMENT.md) · [Haven VM 虚拟机版](#haven-vm-虚拟机版)

## Haven Local 本机版

本机版在 [`main` 分支的 `local/`](local/) 独立维护。主程序和 Windows 管理端在 [product](local/product/)，macOS 系统扩展在 [mac-filter](local/mac-filter/)。本次公开的是 0.5.0 修订 2 的源码，暂不提供正式安装包。

例如，你可以把微信和日常浏览器留在主账户，另建一个标准用户运行 Claude 桌面端、命令行和工作用的浏览器。两个用户各自登录，仍共用系统服务。

**Haven Local 0.5.0 修订 2 尚未完成双账户真机验收。** 工作账户能否完全断网、主账户的 VPN 和应用能否照常使用，都有待验证。请勿在日常电脑上试用网络限制。

- **Windows** 已编译 x64 和 ARM64 测试程序，尚未签名。网络限制由管理员单独确认，退出程序不会自动撤回已启用的规则。
- **macOS** 已编译适用于 Apple 芯片和 Intel 的主程序。网络过滤扩展目前只提供源码，尚未签名和部署，单独运行主程序无法让工作账户断网。

## Haven VM 虚拟机版

[Windows x64 桌面测试版源码](https://github.com/rumpelpalmour757-lgtm/claude-haven/tree/private/desktop-integration) · [安装与首次启动](https://github.com/rumpelpalmour757-lgtm/claude-haven/blob/private/desktop-integration/packaging/windows/README.txt) · [账号隔离自检源码](https://github.com/rumpelpalmour757-lgtm/claude-haven/tree/private/desktop-integration/cmd/accountcheck)

`main` 保留虚拟机基础版。上面的三个链接指向 `private/desktop-integration` 分支。桌面测试版需要开启硬件虚拟化和 Windows 虚拟机监控程序平台，首次启动会下载 Linux 镜像。

### 在窗口里选哪个入口

- **「Claude Desktop · 主桌面」** 打开电脑上安装的 Claude Desktop。这是 Haven VM 的一个快捷入口，点击它不会启动 Haven Local。
- **「独立账号环境」** 用来创建或打开虚拟机里的工作环境。每个环境只绑定一个账号，移除账号后仍保留原绑定。一次只能打开一个独立环境。切换前请先保存工作，停止并退出当前环境。

### 共享文件、升级与自检

只给每个环境授权它需要的文件夹。比如把「客户项目」和「个人笔记」分开存放。**如果两个环境都能访问同一个共享文件，改动的就是电脑上的同一份原件。**

升级前请备份并保留原目录。遇到旧版密钥或混用账号的旧环境，相关桌面可能暂停启动。Haven 不会自动迁移旧资料，请另建独立环境试用。为兼容旧安装，程序文件名仍是 `NativeCage.exe`。

Windows 桌面测试包尚未签名，真机安装和升级仍待验证。安装目录中的 `双击自检.exe` 使用临时本地账号检查交叉登录、锁定和重启。它不会启动虚拟机或登录 Claude，也无法验证整机休眠唤醒。

## 来源与许可

Haven VM 虚拟机版基于 [Claude Cage](https://github.com/Lee-xeo/Claude-Cage) 改造，沿用了 [agent-vm](https://github.com/sylvinus/agent-vm) 的虚拟机工作环境。感谢原作者和贡献者。Haven 与 Anthropic 无隶属关系。

本项目采用 [MIT 许可](LICENSE)。本机版的来源及第三方许可见 [Local 来源说明](local/NOTICES.txt) 和 [许可文件](local/LICENSES/)。各组件沿用各自的许可，详见 [版权声明](NOTICE) 和 [第三方许可](THIRD_PARTY_LICENSES)。

<details>
<summary>桌面界面支持的语言与参考文档</summary>

简体中文链接指向本页。其他语言的文档来自上游 Claude Cage，里面的安装包和版本信息只适用于上游项目。试用 Haven VM 请以本页链接的 Windows 安装说明为准。

[简体中文](README.md) · [繁體中文](README.zh-TW.md) · [Русский](README.ru.md) · [العربية](README.ar.md) · [فارسی](README.fa.md) · [한국어](README.ko.md) · [Español](README.es.md) · [မြန်မာဘာသာ](README.my.md) · [Беларуская](README.be.md) · [پښتو](README.ps.md) · [دری](README.prs.md) · [አማርኛ](README.am.md) · [Soomaali](README.so.md) · [ትግርኛ](README.ti.md) · [Français](README.fr.md)

</details>
