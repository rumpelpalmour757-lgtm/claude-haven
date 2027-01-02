<p align="center">
  <img src="docs/images/logo.png" alt="Claude Haven 图标" width="88" height="88">
</p>

<h1 align="center">Claude Haven</h1>

**试用当前分支**　从页面上方的 Code → Download ZIP 下载并解压。在 Windows 双击 [Start-Check.cmd](Start-Check.cmd)，在 macOS 运行 `python3 -B desktop_check.py`，打开「恢复与验收」。下方主线和正式版下载对应各自的版本。

## Windows 本地工作台 · 仓库源码版

**[下载仓库源码](https://github.com/rumpelpalmour757-lgtm/claude-haven/archive/refs/heads/main.zip)**，完整解压，把下面这句话发给可以操作本机的 AI。部署后从桌面打开 **Claude Haven**。需要全机版 64 位 Python 和 Tk。[首次部署、功能与还原说明](AI-SETUP.md)

> 请按仓库根目录的 AI-SETUP.md 部署并核实本地工作台。保留已有网络、代理和账户，缺少依赖先告诉我。整机网络和专用保护我会在界面里自己确认，不开启自动恢复。

查看每个代理内核由哪个程序启动，以及隧道、DNS、防火墙、账户和资源状态，按卡顿时间回看事件，按需开启三天被动观察。可单独配置整机分流或专用账户保护，备份配置并撤销。部署本身不改变网络。下面的正式版本不含此工作台。

<h3>v0.9.0 · 桌面安装包、专用账户保护和断流排查</h3>

**下载桌面版**　[Windows 11 x64](https://github.com/rumpelpalmour757-lgtm/claude-haven/releases/download/v0.9.0/Claude-Haven-v0.9.0-windows-x64.zip) · [Mac Apple 芯片](https://github.com/rumpelpalmour757-lgtm/claude-haven/releases/download/v0.9.0/Claude-Haven-v0.9.0-macos-arm64.zip) · [Mac Intel](https://github.com/rumpelpalmour757-lgtm/claude-haven/releases/download/v0.9.0/Claude-Haven-v0.9.0-macos-x64.zip)

完整解压并保留原包。Windows 双击「安装.exe」，Mac 双击「Install.command」，按系统提示授权。桌面应用自带运行环境，日常使用从开始菜单或「应用程序」打开。Windows 版没有发布者签名，Mac 版使用临时签名且未经 Apple 公证，系统可能阻止安装。请勿关闭安全检查。

**普通安装完成后**，后台会随电脑启动，等到有网络再检查路由和台北时区。无需登录，也不会自己弹窗。可在应用内查看「开机守护」。普通模式只读，不接管流量，不会替你购买线路、启动第三方代理或改变现有国内分流。

**启用 Claude 专用保护** 可在安装末尾选择，也可稍后双击「专用保护.exe」或「SetupGuard.command」。需要专用标准账户和已有的本机 HTTP CONNECT 代理。向导尝试识别已启用的本机代理，无法唯一确定时会询问端口。确认后才会通过该代理联网核对并记住预期出口，安装账户规则与后台服务。Mac 需按提示创建标准账户并重启。系统时区需固定台北，关闭自动时区，未确认前保持暂停，软件不改日常账户的系统设置。若希望登录前就可用，上游代理也需能在登录前运行。

卸载或更新前请关闭应用、注销专用账户，双击原包「卸载.exe」或「Uninstall.command」。卸载保留专用账户及个人资料。Mac 启用过专用保护时卸载后也请重启。下面的脚本入口适用于源码和压缩包里的 Toolkit，和桌面安装方式二选一。

**开机自动保护。** 按[双端安装与卸载说明](docs/ACCOUNT-GUARD.md)配置一次，Windows 和 macOS 的后台守护就会随电脑启动。连上 Wi-Fi、手机热点、移动数据或网线后自动核对隔离规则、固定台北和代理出口。无需先登录 Claude 专用账户，不弹窗，不自动打开 Claude。网络断开或核对失败时暂停专用连接，恢复后自动复查。

需要用 Claude 时，在专用账户双击 [Start-Haven.cmd](Start-Haven.cmd)（Windows）或 [Start-Haven.command](Start-Haven.command)（macOS）。日常账户继续使用原来的网络和只读体检。专用账户只用于 Claude，账户里其他程序的直连也会受限。系统服务代发的 DNS 等流量不在按账户过滤的保证范围内。

如果虚拟网卡仍显示已连接，想先查断流又不打断当前工作，双击 [Start-TUN-Check.cmd](Start-TUN-Check.cmd)。默认离线观察两小时，只在窗口显示台北时间和状态变化，不重启代理、不改防火墙。连续三个采样间隔有发送却没有接收才提示，空闲不算异常。[怎么看结果和复现实测](docs/PHASE2-BASELINE.md)

**Windows 偶发断流**　[下载主线工具包](https://github.com/rumpelpalmour757-lgtm/claude-haven/archive/refs/heads/main.zip)，解压后双击 [Start-TUN-72h.cmd](Start-TUN-72h.cmd)。需要 Python 3.10 或更新版本。被动观察三天，结束时只保存一份本地摘要。它能区分单向流量、连接积压和采样缺口，不会自动恢复。此入口随主线提供，已发布的 v0.9.0 安装包不含这项更新。[如何判断是否有用](docs/PHASE2-BASELINE.md#三天被动观察)

**本分支新增**　在「恢复与验收」按出口地区[核对时区和语言、限制单一出口、逐包审计与评分](docs/PROTECTION.md)，也能打开[浏览器隐私检查](docs/browser_privacy.html)和[手机专用分流](mobile/README.md#claude-专用分流)。开机守护仍要求台北。地区由你选择，手动保护只覆盖明确接入的客户端。手机专用规则让清单外目标直连。
<hr>

<p align="center">看清电脑的网络状态，断网时能自救，配置有备份。</p>

<p align="center">
  <a href="https://github.com/rumpelpalmour757-lgtm/claude-haven/releases/latest"><b>下载最新正式版</b></a>
  &nbsp;·&nbsp;
  <a href="docs/USAGE.md">详细说明</a>
  &nbsp;·&nbsp;
  <a href="https://rumpelpalmour757-lgtm.github.io/claude-haven/">网页工作台</a>
</p>

<p align="center">
  <sub>个人开源项目，非 Anthropic 官方产品，与 Anthropic 无隶属或合作关系。Claude 是 Anthropic 的商标。</sub>
</p>

## 这是什么

一套在自己电脑上用的网络隐私小工具，支持 Windows、macOS 和 Linux。手机端只有配置模板和核对清单。

- **体检：** 查看路由、DNS 和防火墙，生成一份离线报告。只读，不改设置。
- **浏览器检查：** 打开 [leak-check.html](leak-check.html)，看网页和 WebRTC 会不会绕过代理。点了按钮才联网。
- **断网急救：** 在 Windows 上重启 v2rayN 的服务，并记录掉线经过。
- **备份：** 备份和恢复 v2rayN 配置、Claude Code 本地数据。
- **Windows 防护：** 可选的断网开关和 DNS 防护，先预览，再决定装不装。

## 断网了怎么办

适用于 Windows 11 和 v2rayN。先暂停敏感业务，再做：

1. 打开 v2rayN 主窗口，不要只留在托盘。
2. 双击 [Start-Recovery.cmd](Start-Recovery.cmd)。
3. 输入 `1`，按回车。网络会短暂中断，约 15 秒后显示结果。

还是不行，看[断网恢复说明](RECOVERY.md)。

**装过本工具的断网规则？** 代理掉线或节点换了地址时，它会拦住网络，删掉工具文件夹也不会解除。按[手工撤销步骤](WINDOWS-KILL-SWITCH.md#脚本跑不起来时的手工撤销)解除。

## 使用脚本版

安装桌面版后可直接打开应用，无需以下步骤。

1. [下载最新正式版](https://github.com/rumpelpalmour757-lgtm/claude-haven/releases/latest)，完整解压到一个新文件夹。
2. 安装 Python 3.10 或更高版本。
3. 打开体检窗口：
   - **Windows：** 双击 [Start-Check.cmd](Start-Check.cmd)。
   - **macOS、Linux：** 在解压目录运行 `python3 -B desktop_check.py`。
4. 点「一键离线体检」，选中任意一行看建议。

要发给别人时，点「导出脱敏结论」，只发它生成的文件。完整报告里有时区、系统设置等个人信息。

## 用之前要知道

- **脚本版的整机断网开关会影响整台电脑。** 它按网卡生效，同一台电脑的其他账户也会受影响。安装前先读[安装影响与回退](WINDOWS-KILL-SWITCH.md)。
- **脚本没有代码签名。** 公司或学校管理的电脑上，不要安装防火墙规则。
- **「待核实」不等于有问题。** 它表示证据不够。体检全部通过，也不能证明没有泄漏。
- **备份没有加密。** 里面有节点口令，也可能有对话记录。请放在只有自己能访问的加密硬盘上。
- **它改变不了你的实际所在地。** 也不能代替服务商的条款和[支持地区政策](https://www.anthropic.com/legal/supported-regions)，不保证账号结果。

## 更多说明

| 想了解 | 看这里 |
| --- | --- |
| 每项功能的步骤和命令 | [详细使用说明](docs/USAGE.md) |
| 断网恢复、双账户复测 | [恢复说明](RECOVERY.md) |
| Windows 断网开关、DNS 防护 | [安装、限制与回退](WINDOWS-KILL-SWITCH.md) |
| 各平台要核对什么 | [隐私检查清单](PRIVACY-CHECKLIST.md) |
| Android、iPhone 和 iPad | [移动端指南](mobile/README.md) |
| 客户端隐私研究 | [五端检查报告](docs/CLIENT-BOUNDARY-AND-LEAK-REPORT.md) · [公开脱敏版](docs/CLAUDE-PRIVACY-REVIEW.md)（[PDF](docs/claude-privacy-review.pdf)） |
| 设计、文件索引、测试到哪一步 | [设计与测试范围](docs/ABOUT.md) |
| 版本变化 | 当前 [v0.9.0](https://github.com/rumpelpalmour757-lgtm/claude-haven/releases/tag/v0.9.0) · [全部记录](CHANGELOG.md) |

## 许可与署名

- **许可协议**：本仓库按 **MIT License** 开源发布，版权人 **Celeste**，全文见 [LICENSE](LICENSE)。外部背景链接与许可边界见 [THIRD-PARTY-NOTICES.md](THIRD-PARTY-NOTICES.md)。
- **作者**：**Celeste**（GitHub：[rumpelpalmour757-lgtm](https://github.com/rumpelpalmour757-lgtm)）。项目定位、隐私边界与公开发布均由作者审核拍板。
- **协作**：**哈基米（Gemini）** 与 AI 助手参与完成了 `v0.4.0–v0.4.1` 的 MIT 公开化整理、综合报告归纳、体检单、离线工作台与配套矢量图。
- **同系列公开项目**：[novel-workshop（小说写作工坊）](https://github.com/rumpelpalmour757-lgtm/novel-workshop) · [bjm-portable（BJM 通用迁移包）](https://github.com/rumpelpalmour757-lgtm/bjm-portable) · [rule-conflict-constitution（AI 协作宪法）](https://github.com/rumpelpalmour757-lgtm/rule-conflict-constitution)
