# 设计、文件索引与测试范围

[回到首页](../README.md)。操作步骤见[详细使用说明](USAGE.md)。

## 功能与设计

查看电脑当前的路由、DNS 和防火墙状态，生成一份可离线阅读的体检单。Windows 另有防火墙规则预览和回退工具。手机端提供配置模板和核对清单。

### 工具设计与平台差异

- **先预览、后变更、随时可回退** — Windows 防火墙与断网脚本均强制区分 `Preview` / `Install` / `Status` / `Remove`；断网开关检测到 DHCP 网卡但漏填 `-DhcpServer` 时直接拒绝安装，避免续租被拦锁死网络。断网开关的回退办法是 `-Action Remove` 和文档里的手工撤销命令；LAN DNS Guard 安装前另外导出一份 `.wfw` 防火墙策略备份，并在日志里记录它的 SHA-256（只记录，不比对），备份位置和导回的后果见 [WINDOWS-KILL-SWITCH.md](../WINDOWS-KILL-SWITCH.md)。
- **桌面与 Android 共用同一份生态清单、离线 UI 与 Python 对账** — Windows（v2rayN）的两份生态置顶预设与 Android（v2rayNG + 离线二维码）规则包的前 4 条：35 项生态条目、`160.79.104.0/21` 与两个 Anthropic IPv6 前缀逐项相同，也都置顶阻断 UDP/443；iOS（Shadowrocket）模板是另一种写法：本地地址直连、公网 IPv6 在隧道内拒绝、其余全部走代理，没有国内直连分流，也没有 UDP/443 阻断。macOS 与 Linux 不带路由规则。离线工作台生成的路由 JSON 在单测中与 `build_routing.py` 的输出逐项比对，断网规划器在单测中与 `build_kill_switch.py` 比对规则表。
- **干净原创、无第三方原文镜像** — `v0.4.0` 公开前已彻底移除此前私有备份里的第三方文章与微信转发镜像目录，并重建干净的 Git 提交历史；所有外部背景仅保留公开出处链接（见 [THIRD-PARTY-NOTICES.md](../THIRD-PARTY-NOTICES.md)）。
- **明确的能力与合规边界** — 本项目中的外围域名同出口路由、宿主机时区/语言自查与前端脚本静态分析，作用是排查分流配置带来的双出口分裂与断线泄漏；Anthropic 的[支持地区政策](https://www.anthropic.com/legal/supported-regions)按用户实际物理位置判断（中国大陆、香港和澳门均不在支持名单内），防泄漏改变不了实际所在地，从不支持的地区经代理或 VPN 访问仍可能违反条款并导致账号被停用。在受支持地区用于常规网络防泄漏与隐私加固时不受此限。

![Claude Haven 四层架构图：从只读边界与链路体检，到跨端 35 项生态条目置顶路由与加密 DNS，再到 Windows 物理网卡防 DNS 旁路与含 DHCP 保护的断网开关，以及本地私有权限配置快照与离线交互展示台](images/architecture-cover.svg)

![开箱即用预览：桌面一键体检窗口三态汇总卡片、状态筛选条、单行排查建议，以及 35 项生态规则一键导出 v2rayN / v2rayNG / Clash·Mihomo / Sing-box 四端格式与账号导出复盘](images/desktop-preview.svg)

## 交互式展示与配置工作台（UI）

工作台可在浏览器中预览配置、规划 Windows 防火墙规则、导出自检清单和对照实测报告。离线使用时，用浏览器打开发布包里的 [docs/index.html](index.html)。

<table>
  <tr>
    <td width="112" align="center">
      <img src="images/hajimi-mascot.svg" alt="哈基米 (Gemini) 协作徽章" width="84" height="84">
    </td>
    <td>
      <b>五大交互面板 + 哈基米（Gemini）协作小助手</b><br>
      1. <b>总览与架构</b>：五端入口矩阵、四层纵深防护说明，以及 <b>Celeste × 哈基米（Gemini）</b> 共创名片与互动避坑贴士。<br>
      2. <b>路由工作台</b>：与 <code>build_routing.py</code> 同源的 5 套预设（分流 + 生态置顶、全公网 + 生态置顶、标准国内直连分流、标准全公网代理、外网优先分流），实时预览、复制或下载路由 JSON 与 35 项加密 DNS 清单。<br>
      3. <b>Windows 防火墙规划器</b>：与 <code>build_kill_switch.py</code> 同源的规则表与 IPv4 补集区间计算、DHCP 漏填预警、断网开关与 LAN DNS 旁路防护命令生成（卸载命令单独一块）与副作用提示。<br>
      4. <b>跨端隐私自检清单</b>：参考 <code>PRIVACY-CHECKLIST.md</code> 整理（条目与文档不一一对应），可勾选并自动保存在本地浏览器 <code>localStorage</code>，支持一键导出 Markdown / JSON 验收记录。<br>
      5. <b>五端检查与报告</b>　按平台查看权限和日志核对项，筛选 24 个样本域名，另可查阅旧版 CLI 冷启动记录和 Windows 安装包声明。
    </td>
  </tr>
</table>

## 五端隐私检查与历史记录

**11 月旧版记录已按 11 月 29 日的复核结果修订。** 默认冷启动时，客户端向本地代理发起 3 次连接尝试，代理全部拒绝。549,992 字节是本地失败缓存，无法据此确认上传量。12 月 13 日的新版检查没有重复该实验。[查看公开脱敏报告](CLIENT-BOUNDARY-AND-LEAK-REPORT.md)

### 报告章节与证据来源

对照 [日常检查清单](../PRIVACY-CHECKLIST.md) 和 [排查指南](../CLAUDE-PROXY-OPTIMIZATION-GUIDE.md) 阅读时，建议先看样本版本和观测方法。

1. **判断依据**　分开记录代码声明、代理连接尝试、本机接收与远端接收。
2. **五端隐私检查**　苹果端分开列出 iOS 和 macOS，另有 Android、Windows、网页和 CLI。每项都标出样本范围和需要在本机确认的内容。
3. **历史记录复核**　CLI `2.1.330` 调整五项设置后，当次未见连接尝试，缓存文件也没有列出。无法证明其他场景都不会联网。Desktop `6.28899.6` 只查了安装包。39 个历史目标是旧配置的匹配样本。
4. **本机检查的局限**　报告第 4 节说明如何分别核对桌面图形报错、网络中断和网页登录提示，以及公开反馈时应省略哪些信息。
5. **工具使用限制**　列出各脚本能测什么，以及修改配置前要考虑的影响。
6. **参考资料**　更多公开资料见 [THIRD-PARTY-NOTICES.md](../THIRD-PARTY-NOTICES.md)。

## 包内目录与模块

| 路径 / 文件 | 说明 |
| :--- | :--- |
| [docs/index.html](index.html) · `docs/styles.css` · `docs/app.js` | 零外部依赖的离线交互式展示与配置工作台 UI（GitHub Pages 入口） |
| [docs/CLIENT-BOUNDARY-AND-LEAK-REPORT.md](CLIENT-BOUNDARY-AND-LEAK-REPORT.md) | 五端隐私检查、历史记录复核及网络体检说明 |
| [架构总览图](images/architecture-cover.svg) | 项目徽标 `logo.png`、架构总览图 `architecture-cover.svg` 与哈基米徽章 `hajimi-mascot.svg` |
| [CLAUDE-PROXY-OPTIMIZATION-GUIDE.md](../CLAUDE-PROXY-OPTIMIZATION-GUIDE.md) · [PRIVACY-CHECKLIST.md](../PRIVACY-CHECKLIST.md) | 代理与分流落地优化指南、全平台日常/排错核对清单 |
| [build_routing.py](../build_routing.py) · [claude-doh-domains.txt](../claude-doh-domains.txt) · `routing-*.json` | 35 项生态条目置顶的路由生成器、DoH 域名清单与 3 套开箱即用路由模板 |
| [Manage-WindowsLanDnsGuard.ps1](../Manage-WindowsLanDnsGuard.ps1) · [build_lan_dns_guard.py](../build_lan_dns_guard.py) | Windows 物理网卡防路由器 53 端口旁路脚本（支持 `Suspend`/`Resume`、`-StartSuspended`、`-RequireActiveTunnel`，安装前导出 `.wfw` 备份并记录 SHA-256）与对照规划器 |
| [Watch-WindowsTunnelGuard.ps1](../Watch-WindowsTunnelGuard.ps1) | Windows 任意 Wi-Fi / Captive Portal / 隧道生命周期自适应联动守护（切网 15 秒宽限期、认证页放行、TTL 暂停标记与退出自动挂起防自锁；`Evaluate` 只读无须管理员） |
| [Manage-WindowsKillSwitch.ps1](../Manage-WindowsKillSwitch.ps1) · [build_kill_switch.py](../build_kill_switch.py) · [WINDOWS-KILL-SWITCH.md](../WINDOWS-KILL-SWITCH.md) | Windows 严格断网开关（支持 `Suspend`/`Resume`、日志失败强制解锁与 DHCP 防误锁；回退靠 `-Action Remove` 与手工撤销命令，不导出 `.wfw`）及说明、已知问题 |
| [Inspect-WindowsProxy.ps1](../Inspect-WindowsProxy.ps1) · [Inspect-WindowsFirewall.ps1](../Inspect-WindowsFirewall.ps1) · [Test-ProxyState.ps1](../Test-ProxyState.ps1) | Windows 只读代理/防火墙体检、MSIX 放行规则、孤立 53 端口自锁与 `WLAN 4003` / NCSI 诊断，以及按阶段观察 TUN 与断线时的连通性 |
| [Collect-WindowsEvidence.ps1](../Collect-WindowsEvidence.ps1) · [Get-WindowsKillSwitchEvidence.ps1](../Get-WindowsKillSwitchEvidence.ps1) | 统一体检在 Windows 上调用的只读采集器（汇总路由、DNS 与防火墙现状）；把一次受控探测与安全日志 5157 阻断事件关联起来的验收脚本 |
| [desktop_check.py](../desktop_check.py) · [Start-Check.cmd](../Start-Check.cmd) | 本地图形体检、主动联网采样、脱敏分享 |
| [network_monitor.py](../network_monitor.py) · [live_network.py](../live_network.py) · [share_report.py](../share_report.py) | 持续采样、分阶段演练和固定字段导出 |
| [environment_report.py](../environment_report.py) · [audit_client_boundary.py](../audit_client_boundary.py) · [audit_account_export.py](../audit_account_export.py) · [risk_model.py](../risk_model.py) · [inspect_unix_network.py](../inspect_unix_network.py) | 统一三态环境体检与离线可打印 HTML 体检单导出、本地 MCP 桥接盘点、Claude 账号导出包离线脱敏自查、跨三层初级规则风险评估模型（`heuristic-v1`，含脱敏 JSONL 特征导出）与跨平台只读网络审计 |
| [config_snapshot.py](../config_snapshot.py) · [claude_local_data.py](../claude_local_data.py) · [refresh_allowlists.py](../refresh_allowlists.py) | 私有权限配置快照备份/还原（两者都拒绝符号链接；明文密钥检查只有 `claude_local_data.py` 有）与上游直连名单预览 |
| [mobile/README.md](../mobile/README.md) · `mobile/` | Android `v2rayNG` 8 条精简可扫规则（版本 29 纯 ASCII 二维码 + 显式代理兜底）、静态校验器与 iOS Shadowrocket 模板 |
| [CHANGELOG.md](../CHANGELOG.md) · [LICENSE](../LICENSE) · [THIRD-PARTY-NOTICES.md](../THIRD-PARTY-NOTICES.md) · [AUTO-UPDATE.md](../AUTO-UPDATE.md) | 版本记录、MIT 许可、第三方参考声明与作者本机自动同步脚本的说明（默认不推送；脚本在 `tools/`，发布包里没有） |

## 验证到哪一步

自动测试覆盖报告生成、规则预览、静态校验和本地快照。Windows 防火墙规则的安装、卸载和断线回退仍需在个人主机上验证。移动端模板做过静态检查，macOS 部分依据 Unix 单测与静态审查。

### 做过的

- **连续采样和脱敏**　用模拟记录覆盖中途超时、恢复、取消和缺少 IPv6 地址。对比个人报告下载按钮、桌面导出和命令行的分享内容。自动测试不替代你设备上的换网和断网实测。
- **发布前检查**　测试会核对手动发布文件是否与审查版本一致。若误把临时发布配置合入主分支，测试会报错。维护者应检查差异后再决定是否更新校验值。测试不会替仓库启用强制合并限制。

- **跨平台离线单元测试**：全套 `test_*.py`（项数以运行结果为准），覆盖统一三态体检与可打印 HTML 渲染/转义、本地 MCP 桥接脱敏盘点、路由生成与校验、Windows 断网开关与 LAN DNS Guard（含 `Suspend`/`Resume`、`-StartSuspended`、`-RequireActiveTunnel` 与日志故障解锁）、[Watch-WindowsTunnelGuard.ps1](../Watch-WindowsTunnelGuard.ps1) 任意 Wi-Fi / 认证页状态机与 TTL 暂停标记、配置快照安全边界（含 Windows OneDrive 同步目录拦截与 `--exclude-sessions`）、Android/iOS 规则静态校验、自动同步脚本在临时仓库里的同步、还原与隐私闸门、MIT 与零镜像回归检查、GitHub Actions 提交哈希固定检查、全仓 Markdown 相对链接与发布包断链检查，以及通过 Node.js 对 `docs/app.js` 与 Python `build_routing.py` / `build_kill_switch.py` 的一致性交叉对账（平台专属用例按运行环境显式跳过）。CI 在 `ubuntu-latest`（Python 3.10、3.13 及 `tools/ci/sitecustomize.py` Windows 模拟）与 `windows-latest`（Python 3.13）上运行，并通过 `archive` 任务把 `git archive` 生成的发布包解到带空格和中文的目录后在双系统各跑一遍全套；发布工作流打包前要求目标提交上的测试全绿。`v0.4.4` 另已在简体中文 Windows 11（Python 3.12、Node.js、Windows PowerShell）实机上跑通全套离线测试。
- **PowerShell 语法与桩逻辑核验**：所有 `.ps1` 脚本经解析与逻辑核查，确认 DHCP 漏填拦截、PowerShell 5.1 严格模式空数组分支、目录 ACL 写权限位掩码、IPv6 `@('::/1', '8000::/1')` 拆分、LAN DNS Guard 分阶段回退、`Suspend`/`Resume` 恢复、日志不可写强制解锁、`Watch-WindowsTunnelGuard.ps1` 宽限期与 Captive Portal 退避、以及两份管理脚本卸载残留规则退出码 `2` 分支已通过 Windows PowerShell 桩测试与 `Preview` 对账；仍保留的限制见 [WINDOWS-KILL-SWITCH.md](../WINDOWS-KILL-SWITCH.md) 末尾的「已知问题与版本修复记录」。
- **历史记录和页面核对**　11 月的 CLI 冷启动、回环接收、安装清单和路由匹配只反映当时的样本。页面中的历史记录与当前设备的检查结果分开显示。
- **公开前隐私与历史核查**：公开前重建单提交干净历史，确认仓库工作区与 Git 历史中均无本机用户名路径、个人代理节点链接、第三方原文镜像或微信转发原文。

### 没做的

- **未在 CI 中修改真实防火墙或连真实代理节点**：单元测试与 PowerShell 桩测试覆盖规则规划、参数拦截，以及两份管理脚本 `Install`、`Remove`、`Status`、分阶段回退与外来规则检测的逻辑分支，但不会在 CI runner 上真实改写系统防火墙或联网拨号；CI 里的 GitHub Actions 已按完整 40 位提交哈希固定，但项目仍是个人维护，脚本未做代码签名。真实断网与断线演练需在个人主机先审阅脚本后按 [WINDOWS-KILL-SWITCH.md](../WINDOWS-KILL-SWITCH.md) 受控执行。
- **包内不含 Xray 二进制**：`mobile/` 的校验器只做静态结构检查，不做真实内核路由回放；Android 校验器不逐条比对 8 条规则，也不强制要求兜底规则，改过的文件也可能通过（具体查哪几项见 [mobile/README.md](../mobile/README.md)）。
- **未在 macOS 真机与旧版 PowerShell 5.1 实跑全部脚本**：macOS 侧逻辑按 Unix 网络接口单测与静态审查验证；PowerShell 5.1 兼容性通过静态语法与空集合边界修复保障，未在独立 Win10 5.1 环境全量实机安装断网开关。
- **不承诺账号结果或规避平台政策**：网络层防泄漏与出口一致性无法改变实际物理位置，也无法替代服务商的使用条款或[支持地区政策](https://www.anthropic.com/legal/supported-regions)。

## 离线自检命令

在仓库根目录运行全套测试。Windows 使用 `py -3`，macOS 和 Linux 使用 `python3`。

```bash
python3 -B -m unittest discover -p "test_*.py" -v
```

### 平台跳过项、Node.js 依赖与维护脚本

在仓库根目录执行以下命令即可离线复核全部测试（包含 UI 算法与文档链接回归检查；网页算法与 Python 对账的 3 项要用 Node.js，没装时显示为跳过）。只能在 Windows 上跑的用例，在 Linux 和 macOS 上会显示为跳过；只在 Linux 上跑的挂载表用例和只在 POSIX 上跑的文件权限用例，在 Windows 上会显示为跳过（挂载表那项在 macOS 上也跳过）；Windows 上不能建符号链接时（没开开发者模式，也不是管理员），用到符号链接的几项也会跳过；发布包里没有 `tools/`、`docs/releases/` 和 `.gitattributes`，自动同步相关的用例和几项只在完整仓库里才有意义的检查在包里也会跳过，这些都会标为跳过。

Windows 上写成 `py -3 -B -m unittest discover -p "test_*.py" -v`：python.org 的安装程序默认不把 `python` 加进 PATH，这时敲 `python` 会被系统自带的 Microsoft Store 别名接走。

如果你要复用本仓库的本地自动同步与干净打包脚本，请参阅 [AUTO-UPDATE.md](../AUTO-UPDATE.md)：默认只在本机提交、不推送（要推送必须加 `--push`），工作区不干净时拒绝运行，源目录里的新文件要用 `--allow-new` 点名，仓库里人工改过的文件不会被源目录悄悄覆盖；提交前照旧执行隐私与版权闸门（只是辅助检查）。脚本在 `tools/` 下，发布包里没有。

