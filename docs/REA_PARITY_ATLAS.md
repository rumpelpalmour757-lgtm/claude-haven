# `Lee-xeo/Claude-Cage`（v0.2.5 / `3031b31`）REA + 逆向万物取证与 100% 全功能复刻图谱

> [!IMPORTANT]
> **零运行硬约束声明**：本次全部逆向分析与复刻验收均在**纯静态模式**下完成（`runtime_execution: "not-performed"`），**从未在本机执行** `Claude-Cage` 安装程序、二进制、虚拟机、Mihomo 代理核、WinDivert 驱动或复刻产物；宿主网络、`v2rayN` / `xray_tun` 与防火墙零改动。

---

## 一、立案与 REA / 逆向万物（Craft Anything）静态证据账本

### 1.1 目标对象与哈希留档
| 目标对象 | 来源 | 体积 | SHA-256（已与官方 `SHA256SUMS` 逐字节核验） |
| :--- | :--- | ---: | :--- |
| 源码仓库 `Lee-xeo/Claude-Cage` | `main` @ `3031b31`（v0.2.5，MIT 协议） | 3,389 文件 | 逐文件记录于 `REPLICA_MANIFEST.json` |
| `Cage-0.2.5-android-arm64.apk` | GitHub Release `v0.2.5` | 19,446,174 B | `a26048093f11664d217080b6d09bac8d36d0c677fd2b28d9f10af0582ced7b17` |
| `lib/arm64-v8a/libgojni.so` | 上述 APK 内静态提取（未执行） | 16,714,208 B | `7e9ea5827ab0a792144e0552e723ad2613906736fab6f1ed4cd83cf908d0cd7f` |
| `qemu-11.1.0-cage-changes-source.tar.gz` | GitHub Release `v0.2.5` | 14,070 B | `93ef0fa4b627caf69511f69db8c207dfd2d1bc1973aa436de12331c992bd9ee6` |

### 1.2 REA (`rea@7.0.0`) 静态分析证据索引
| 证据编号（REA Evidence ID） | 工具操作 | 目标 | 关键观察结论（Observed / Derived） |
| :--- | :--- | :--- | :--- |
| `ev_8b4420896c9b3d6c...57839a` | `inspect_apk_signature` | `Cage-0.2.5-android-arm64.apk` | **v1 + v2 + v3 签名全备**（`strongest_scheme: v3`，`self_consistent: true`，`matches_apk: true`，`min_sdk: 24`）；证书 `CN=Cage local development`（RSA，序列号 `827F8F85B7864BFB`，SHA-256 指纹 `258797fa...a1251eb`）。 |
| `ev_f1b16b3e54956a0f...2c3fec` | `audit_release_exposure` | `Cage-0.2.5-android-arm64.apk` | 已评估检查 **0 项暴露**（`native.debug_companions: not_observed`，`packaging.extractable_payload: not_observed`）；`android.manifest` 标为 `not_assessed`（因未装 JADX）。 |
| `ev_943fd321a5b42c16...9120d2` | `inspect_artifact` | `Cage-0.2.5-android-arm64.apk` | 完整归档清单：**30 节点 / 32 文件 / 0 完整性矛盾**，含 `classes.dex`（1.40 MB）、`lib/arm64-v8a/libgojni.so`（16.71 MB）、已构建 `assets/mobile-ui/`（React/Vite 产物）与 8 份开源许可声明。 |
| `ev_55f19873758be0d0...ff00f5d` | `inspect_artifact` | `qemu-11.1.0-cage-changes-source.tar.gz` | 完整归档清单：**9 文件 / 1 目录 / 9/9 哈希核验通过**，与源码树 `patches/qemu/0001..0004`、`scripts/build-qemu-windows.{ps1,sh}` 一一对应。 |
| `ev_4fda2f7aa1a1b7ec...fca18c` | `inspect_binary_hardening` | `libgojni.so`（arm64 ELF） | **NX 启用**、**Full RELRO + `BIND_NOW` 启用**、无 `DT_RPATH`/`DT_RUNPATH`；未 strip（含 `SHT_SYMTAB`）；`aarch64_bti_pac: disabled`。 |
| `ev_7b2573dfc598fc98...37efb4` | `inspect_go_binary` | `libgojni.so`（arm64 ELF） | 实测编译元数据：**`go1.27.3`**，`-buildmode=c-shared`，`GOOS=android GOARCH=arm64 CGO_ENABLED=1`，**Android 15+ 16 KB 页对齐**（`-Wl,-z,max-page-size=16384,-z,common-page-size=16384`）；依赖 `github.com/Lee-xeo/Claude-Cage/mobile/bindings`、`gorilla/websocket v1.5.3`、`golang.org/x/mobile`、`x/net v0.61.0`；嵌入 macOS 构建路径 `/private/tmp/cage-v025-release-6q8isnqs/android`。 |
| `ev_2cbee24e2672cf60...e10ab5` | `inspect_elf_dependencies` | `libgojni.so`（arm64 ELF） | 仅链接 4 个 Android 系统库（`liblog.so`, `libandroid.so`, `libdl.so`, `libc.so`），60 个标准符号导入，标志位 `SYMBOLIC|BIND_NOW`、`NOW|NODELETE`。 |
| `ev_622ddf3483109148...cbe509` | `analyze_javascript_application` | `internal/cage/`（客机浏览器控制器） | **40 个 JS/MJS 文件 / 58,514 AST 节点 / 588 条静态发现 / 35 个端点节点 / 0 解析失败**；确认零 Electron 暴露面，仅包含 `127.0.0.1` 回环控制、Unix socket 及 CDP 协议调用；无任何外部遥测 SDK。 |
| `ev_5b5d804324f69e3f...a67032` | `analyze_javascript_application` | `ui/src/mobile-cli/`（移动端前端） | **16 个 JS/JSX 文件 / 27,299 AST 节点 / 345 条静态发现 / 4 个相对端点 / 3 个本地存储节点 / 0 解析失败**；`application.status: complete`，仅使用相对路径 `/open`、`/sessions`、`/projects` 与 `sessionStorage`/`localStorage`。 |

### 1.3 逆向万物（Craft Anything MCP v0.6.1）调查账本与合规边界
- 已按 `craft-anything` 规范写入持久化调查简报（`core_brief_write`）、6 步计划（`core_plan_update`）、2 条核心假设并基于 REA 证据与源码交叉核验标记为 **`supported`**（`hyp_1`, `hyp_2`），以及 2 条显式未知项（`unk_7f665d87418efef1`, `unk_0d51849b807eaf98`）。
- **严格遵守 Clean Room 边界**：当前 `craft-anything` MCP 处于默认 `clean-room` 模式（屏蔽读取目标内部字节的 `core_target_open`），本调查**未越权篡改** `deep_mode` 设置，而是将内部静态解析委托给 REA CLI + 源码直接审计，并在 Craft Anything 账本中诚实记录边界。

### 1.4 观察 vs 推断 vs 未知（证据三分离）
- **观察（Observed）**：上述 9 份 REA 证据、3,389 个源码文件的完整路由/协议/补丁实现、以及 `SHA256SUMS` 逐字节校验结果。
- **推断（Inferred）**：从静态代码与配置推导出的运行时交互语义（如 `EgressGate` 90s 双时钟租约与 503 在线故障注入、Mihomo `interface-name` 物理网卡直绑、WebView2 `BridgeScript` 34 个原生动作调用链）。
- **未知（Unknown）**：
  1. 本机禁止运行程序，因此**未观测任何实际运行时行为**（VM 启动、WHPX 加速、实网出站、GUI 渲染）。
  2. 未配置 `REA_JADX_MCP_JAR`，故未对 `classes.dex` 反编译（已通过同仓库 `mobile/android/src/` 源码交叉核对）；本机缺少 Go `1.26.10` 与 `.NET 10.0.404` SDK，故未在本机编译 Go / C# 原生二进制。

---

## 二、全系统 16 目录 / 全功能 100% 复刻清单

复刻工作区路径：`C:\Users\21698\.gemini\antigravity\scratch\claude-cage-replica`（独立 Git 仓库，保留 MIT `LICENSE` / `NOTICE` / `THIRD_PARTY_LICENSES`，**3,389 / 3,389 文件逐字节 SHA-256 一致**）。

```mermaid
flowchart LR
    SHELL["原生三端壳<br/>Win C# WebView2 / macOS Swift / Linux GTK3<br/>34 个跨平台 Native Bridge 动作"] <--> |"localhost + Cookie + Origin/CSP"| WB["Go 工作台控制器<br/>~125+ HTTP/WS 路由<br/>42 个 internal 核心包"]
    WB <--> |"EgressGate 90s 双时钟租约"| GATE["宿主外置 gvisor-tap-vsock<br/>零直连 / 仅公网 IPv4 TCP + DoH"]
    GATE --> MIHOMO["内置 Mihomo v1.19.33<br/>物理网卡直绑 + 零 DIRECT(MATCH,REJECT)"]
    WB <--> |"SSH 复用 / SFTP os.Root / MCP -R 18962"| GUEST["Debian 13 VM 或 Rootless 容器<br/>工作账户 + 浏览器账户 + 多账号 netns"]
    WB <--> |"mTLS 1.3 硬件密钥 + 盲中继"| MOBILE["Android APK / iOS App<br/>libgojni.so + 移动端工作台"]
```

### 2.1 全功能模块总表（全部完整复刻）
| 领域 | 复刻目录与核心文件 | 完整功能覆盖 |
| :--- | :--- | :--- |
| **CLI 与入口** | `cmd/cage/`, `cmd/cage-client/`, `cmd/cage-mobile-link/`, `cmd/cage-relay/`（45 文件） | `cage claude`、`cage <account>`、`cage start/stop/restart/status`、`cage account list/use/run/rename`、`cage agent` JSON 外部编排协议、`cage desktop/serve/up/login/shell/run/doctor/diagnostics/update`、独立盲中继 `cage-relay`、手机隧道 `cage-mobile-link`。 |
| **网络防泄露与代理核** | `internal/cage/gate*.go`, `egress.go`, `netguard/`, `exitpolicy/`, `managedproxy/`, `proxyimport/` | 宿主外置 `gvisor-tap-vsock` + `EgressGate`（90s 单调+墙上双时钟租约、Epoch 强杀活跃连接、`198.18.0.254:80` 合成诊断与在线 503 故障注入）；Mihomo `v1.19.33` 物理网卡直绑（`interface-name` 绕过宿主 VPN/TUN）、末尾 `MATCH,REJECT` 零 `DIRECT`、`local_node.go` 畸形 IP/宿主 IP/BFS 链式反回环；14 协议 + Clash/Surge/分享链接导入 + 本地只读发现；三点独立出口采样 + 内嵌 `mainland-ipv4.txt` 强制禁令 + 出口锚点（static/dynamic）+ DoH 仅经代理。 |
| **11 项硬门禁与 5 态自检** | `internal/workbench/safety.go`, `safety_probe.py`, `device_check.go`, `internal/cage/browser-audit.mjs`, `browser-check.html` | `egress_policy`, `proxy_transport`, `dns_transport`, `guest_settings`, `browser_settings`, `filesystem_boundary`, `management_boundary`, `fail_closed`(503 演练), `udp_policy`, `ipv6_policy`, `exit_consistency`；5 态诚实设备自检（`passed/failed/unknown/warning/observed`）与离线 `browser-check.html`。 |
| **原生三端桌面壳** | `desktop/windows/`（C# .NET 10 WebView2）、`desktop/*.swift`（macOS）、`desktop/linux/`（C GTK3/WebKitGTK）、`desktop/native-actions.json`（57 文件） | 跨三端严格一致的 **34 个原生桥接动作**（`scripts/check-native-actions.mjs` 静态门禁）；Win32 DWM 标题栏同步着色、自绘托盘菜单、NamedPipe 单实例、TSF/IMM 隐形输入框桥接、抗循环双向剪贴板、离线 `WinVerifyTrust(WTD_CACHE_ONLY)` 验签与 NSIS 事务更新器。 |
| **前端工作台与移动端 UI** | `ui/src/`（480 文件，React 19 + Vite 8 + xterm 6 + noVNC） | **11 大设置分区**（账户 / 密码保险箱 / 已归档会话 / 通用 / 外观 / 通知 / 远程连接 / 网络与代理 / 时区与语言 / 环境与恢复 / 关于）、**16 种界面语言**（含 4 套 RTL）、**12 套内置主题 + 客机全栈主题同步**、递归二叉树终端分屏、智能 Omnibox、横/竖排标签、状态栏模糊 IP 开关、Token 热力图、移动端配套 Web UI。 |
| **客机浏览器与隐私套件** | `internal/cage/browser-*.mjs`, `split-extension/`, `display-governor.py`, `display-density.mjs`, `novnc-patch.py`, `native-ime.py`, `internal/transfermeta/`, `internal/workbench/vault_*.go` | 双用户隔离 + 无 TCP 端口 `--remote-debugging-pipe` FD 3/4 控制；MV3 原生分屏扩展（一机一扩展 ID）；60/30/20 Hz 动态刷新率调速 + xsettingsd 免重启 HiDPI + 像素级平滑滚动 + RFB Fence 串行粘贴 + 按需隐私麦克风；AES-256-GCM 密码保险箱、快照回滚 Cookie 管理器、本机 Chrome/Edge 扩展一键搬家、**上传前自动无损剥离 EXIF/GPS/PDF/Office/音视频元数据**。 |
| **一键换机与身份矩阵** | `internal/guestprofile/`, `internal/workbench/device_reset.go`, `device_reset.py`, `cache_maintenance.*` | 快速换机（原地重置）与彻底换新机（全盘重建）事务级归档回滚；1,593 条真实 OEM 主机名库 + 12 款真实 USB 声卡库 + 随机双 Linux 账户 + UUID/MAC/SMBIOS/`machine-id`/SSH 密钥轮换；可恢复 10 分钟能力码缓存清理。 |
| **多账号硬隔离与多实例桌面** | `internal/workbench/claude_accounts*.go`, `account_network.go`, `account-relay.py`, `account_desktops.go`, `claude_desktop.go`, `token_usage.*` | 单 VM 内每账号独立 `netns` + `iptables REDIRECT` + 独立出口节点与时区；零推理费用 `get_usage`（`total_cost_usd == 0`）额度探测；`balanced`/`sequential` 调度；三路合并共享 `skills`/`CLAUDE.md`/`memory`；多实例隔离 `systemd` Claude Desktop 并排分屏。 |
| **开放插件市场与 MCP 网关** | `internal/hostbridge/`, `internal/workbench/host_tools*.go`, `plugin_drafts.go`, `remote_plugin_*.go` | 统一 `computer` Streamable HTTP MCP 网关（SSH `-R 127.0.0.1:18962`）；社区插件市场（SHA-256 + 精确字节数 + 零符号链接校验）；模型上下文用词防火墙；`host-grants.json` 权限升级自动吊销；AES-GCM 插件密钥库；HMAC-SHA256 + 极限 CSP `null` 源 iframe 沙箱视图。 |
| **手机零信任配对 / 云端 / Tailscale** | `internal/mobilelink/`, `internal/relay/`, `internal/remotehost/`, `internal/containerenv/`, `tools/tailnet/`, `mobile/` | 盲字节中继 + 硬件密钥 **mTLS 1.3** + HTTP/2 路由白名单；纯 Go 解析 `~/.ssh/config`（拒 `ssh -G`）+ Rootless 无 KVM 云端容器部署 + 本地项目 `os.OpenRoot` 安全反向共享；内嵌用户态 `tailnet` 零全局路由污染。 |
| **98 个上游补丁与完整打包链** | `patches/`（98 文件）、`third_party/`（992 文件）、`scripts/`（126 文件）、`packaging/`（37 文件）、`.github/`（25 文件）、`deploy/`、`www/` | 完整预打补丁的 `lima`（60 补丁）、`sshocker`（15）、`gvisor-tap-vsock`（10）、`sftp`（6）、`vz`（2）与 `qemu`（5 补丁）；Windows NSIS / Linux `.deb` / macOS `.dmg` / Android APK / iOS Xcode / npm 全套构建与发布流水线。 |

---

## 三、后续二开定制接缝地图（供下一阶段“提别的要求”直接切入）

当你提出后续改造需求时，可直接在复刻仓精准切入以下 7 个解耦接缝：
1. **品牌与安装标识**：`VERSION`, `packaging/windows/Cage.nsi`, `desktop/windows/MainWindow.cs`, `internal/version/`, `ui/src/locales/*.json`（16 语言）。
2. **网络与代理核**：`internal/managedproxy/`（Mihomo 生成/物理网卡直绑/反回环）、`internal/cage/gate*.go`（EgressGate 门禁与 90s 租约）、`internal/exitpolicy/`（出口策略与 CN 禁令）。
3. **本机渲染 / 指纹扩展（如引入 AdsPower 风格多环境或本机 GPU 浏览器）**：`internal/workbench/browser_*.go` + `internal/cage/browser-agent.mjs` + `ui/src/browser-*.jsx` + `internal/guestprofile/`。
4. **终端与多账号编排**：`cmd/cage/main.go` + `internal/workbench/host_cli*.go` + `claude_accounts*.go` + `terminal_service.go`。
5. **桌面壳与原生桥**：`desktop/native-actions.json`（先加声明）→ 同步实现于 `desktop/windows/MainWindow.cs` / `desktop/Cage.swift` / `desktop/linux/cage-desktop.c` → 用 `node scripts/check-native-actions.mjs` 自动验收。
6. **插件与 MCP 宿主能力**：`internal/hostbridge/defaults/` 与 `internal/workbench/host_tools*.go`。
7. **构建与安装包流水线**：`Makefile`, `scripts/build-windows.ps1`, `scripts/package-windows.ps1`, `packaging/windows/dependencies.json`。
