<p align="center">
  <img src="logo.png" alt="Claude Haven" width="112" height="112" />
</p>

<h1 align="center">Claude Haven</h1>

<p align="center">
  <strong>在 Windows 或 macOS 的独立用户账户里使用电脑上已有的 Claude 应用。</strong>
</p>

[Haven Local 本机版源码](local/) · [本机版构建与验证](local/DEVELOPMENT.md)

## Haven Local 本机版

本机版在 [`main` 分支的 `local/`](local/) 独立维护。主程序和 Windows 管理端在 [product](local/product/)，macOS 系统扩展在 [mac-filter](local/mac-filter/)。本次公开的是 0.5.0 修订 2 的源码，暂不提供正式安装包。

例如，你可以把微信和日常浏览器留在主账户，另建一个标准用户运行 Claude 桌面端、命令行和工作用的浏览器。两个用户各自登录，仍共用系统服务。

**Haven Local 0.5.0 修订 2 尚未完成双账户真机验收。** 工作账户能否完全断网、主账户的 VPN 和应用能否照常使用，都有待验证。请勿在日常电脑上试用网络限制。

- **Windows** 已编译 x64 和 ARM64 测试程序，尚未签名。网络限制由管理员单独确认，退出程序不会自动撤回已启用的规则。
- **macOS** 已编译适用于 Apple 芯片和 Intel 的主程序。网络过滤扩展目前只提供源码，尚未签名和部署，单独运行主程序无法让工作账户断网。

## 来源与许可

Haven VM 虚拟机版已于 2026 年 12 月停止开发，并从本仓库移除。它基于 [Claude Cage](https://github.com/Lee-xeo/Claude-Cage) 改造，需要虚拟机环境请直接使用上游项目。感谢原作者和贡献者。Haven 与 Anthropic 无隶属关系。

本项目采用 [MIT 许可](LICENSE)。本机版的来源及第三方许可见 [Local 来源说明](local/NOTICES.txt) 和 [许可文件](local/LICENSES/)。
