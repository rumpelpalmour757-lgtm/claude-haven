# Haven VM 第三轮双 P0：跨平台结果核对（Agent 5）

- 维护：Duet 性能稳定性线程（Agent 4、Agent 5）。版本账本见同目录 [ledger.md](ledger.md)（链接测试会话维护）；两边互相引用，平台细节以本文件为准，各提交的结论以 ledger.md 为准。
- 第 5 版：2026-12-16 21:20 UTC（台北 12-17 05:20）：加入 R3-LF9-PROC 在真 systemd（Debian 13 KVM 虚拟机）上的确认结果（d3e6f7f，运行 49905177560：成立，8 项失败）；记一次测试脚本错误及修正前后对照。
- 第 4 版：2026-12-16 21:02 UTC（台北 12-17 05:02）：加入真机验证包在云端 macOS 15 Apple 芯片的试跑结果（job 153765628645，23 过 4 败 9 未测）；P0-1 macOS Intel 复现作业改为已结束。
- 第 3 版：2026-12-16 20:50 UTC（台北 12-17 04:50）：按 Agent 7 复核把 Windows 新开终端入口改为“Windows 不适用（有意排除）”；加入 P0-2 本账户和主账户兼容性基准（Debian 13 KVM 虚拟机）；真机验证包已交付；刷新 macOS 作业状态。第 2 版：2026-12-16 19:45 UTC（台北 12-17 03:45），19:50 UTC 补记 Windows Server 2025 性能重跑结果。第 1 版 19:40 UTC。本版刷新了所有引用作业的状态（19:40 到 19:45 UTC 用 GitHub 接口查），加入新的 P0 运行，新增“Windows 11 和 macOS 真机七项”一节（用户 12-17 03:33 补充任务第 4 项）。
- 当前状态：21:08 UTC 再查，Code 的修复分支仍不在远端。21:00 UTC 再查，claude/r3-noid-identity、claude/r3-lf9-runtime、claude/r3-isolation-cont 仍不在远端。19:43 UTC 用 `git ls-remote` 查过，claude/r3-noid-identity、claude/r3-lf9-runtime、claude/r3-isolation-cont 都还不在远端。下表全部是**修复前基准**；每收到一个修复提交就加一节，旧提交的结果不沿用。
- 结论档位：🟢 已通过独立复测 · 🟡 模拟通过，等待真机 · 🟠 部分修复，仍有失败 · 🔴 修复验证失败 · ⚪ 尚无有效测试条件。
- 证据类型：静态（读代码）· 单元（产品自带测试）· 模拟（测试替身、真实内核或真实进程，但不是产品的虚拟机）· 云端（GitHub 托管机器上跑）· 真虚拟机 · 物理设备。云端跑的单元或模拟测试仍然是单元或模拟，不算真机。
- 规则：Windows Server 不等于 Windows 11；macOS 编译通过不等于运行通过；跳过、零用例、排队中、运行中都不算通过。
- 真机验证包已交付：outputs/haven-r3/p0/real-device-kit/，分支 test/r3-real-device-kit @ 22fd6c129603fe7c8633237c7ac985b67ff9e61d（Windows 11 和 Mac 上手动运行，只用虚构账户和临时目录；用法见包内 README.md）。云端试跑只证明脚本能跑，不是真机结果，见下面各平台一节。

## 当前结论

| 问题 | 修复提交 | 结论 | 原因 |
|---|---|---|---|
| P0-1 R3-7-NOID | 还没有 | ⚪ 尚无有效测试条件 | 等 Code 的修复提交；修复前基准在 Linux、Windows Server 2025、macOS Intel 云端都复现（macOS 新开终端入口的结果因夹具误判无效） |
| P0-2 R3-LF-9 | 还没有 | ⚪ 尚无有效测试条件 | 等 Code 的修复提交。修复前基准在 d3e6f7f 上复现：会话容器模拟（链接测试会话 247 格矩阵），以及 GitHub 云主机上的 Debian 13 KVM 虚拟机（本账户和主账户兼容性，141 项 135 过 6 败）。另发现修复前就有的正常功能缺陷：主桌面绑定账户后起不来（见下文 P0-2 兼容性一节） |

## P0-1 R3-7-NOID 修复前基准

“复现”表示问题还在，作为修复前对照是预期结果；这些作业在 GitHub 上显示“失败”，正是因为复现测试失败。

### 相关运行（19:42 UTC 状态）

| 运行 | 产品 | 测试 | 谁的 | 作业和状态 |
|---|---|---|---|---|
| [49878426559](https://github.com/rumpelpalmour757-lgtm/claude-haven/actions/runs/49878426559) | d3e6f7f5f0eb4d7831a836f415ed587068993f33 | test/r3-pr7-xmod-on-isolation 2521ea0ce0a6e5ca65f2fd92468a5dfc294c59df | #7 测试会话（Agent 1） | windows-2025 153707187161 复现；ubuntu-24.04 153707187618 复现；macos-15-intel 153707187675 失败（19:55 起跑）：新任务入口复现 A、C 两种情形；新开终端入口连对照组也失败，是 Agent 1 已认定并修正的 macOS 临时目录链接夹具误判（见 ledger.md Agent 1 一节），这一入口的 macOS 结果无效 |
| [49878420915](https://github.com/rumpelpalmour757-lgtm/claude-haven/actions/runs/49878420915) | 5e531deb10578b24c197db1633a593fdfacdf45e | test/r3-pr7-stale-login-check bd0b0d03aa8155d3b08de8ee5b672ca144c93dfb | Agent 1 | windows-2025 153707168109 复现（新任务入口）；ubuntu-24.04 153707168190 复现（新任务、新终端两个入口）；macos-15-intel 153707167674 失败（新任务入口复现；新开终端对照组因 Agent 1 已认定的 macOS 临时目录夹具误判，结果无效，见下方 macOS Intel 行） |
| [49874806615](https://github.com/rumpelpalmour757-lgtm/claude-haven/actions/runs/49874806615) | d3e6f7f（1000 种子属性测试） | test/r3-pr7-xmod-on-isolation 9c181ff | Agent 1 | windows-2025 153694423364、ubuntu-24.04 153694423791：同样 20 个种子出现无身份启动；macos-15-intel 153694422877 19:32 开始运行，未完成 |
| [49874812629](https://github.com/rumpelpalmour757-lgtm/claude-haven/actions/runs/49874812629) | 5e531de（1000 种子） | test/r3-pr7-stale-login-check 57e6a78 | Agent 1 | windows-2025 153694442902、ubuntu-24.04 153694443650：同上；macos-15-intel 153694443875 19:33 开始运行，未完成 |
| [49884973590](https://github.com/rumpelpalmour757-lgtm/claude-haven/actions/runs/49884973590) | 5e531de | test/r3-p0-legit-launch cbaf8ed37b6cc54ee79636041e4f17e0e12e7f71 | #5/#14 测试会话（Agent 2） | 3 个作业都失败。按 ledger.md Agent 2 一节：ubuntu-24.04 通过 32、失败 6、跳过 0，6 个失败都是 R3-7-NOID；windows-2022、windows-2025 无效（测试脚本误判临时目录短名），跳过不算通过 |
| [49884979494](https://github.com/rumpelpalmour757-lgtm/claude-haven/actions/runs/49884979494) | d3e6f7f | test/r3-p0-legit-launch-d3e6f7f eee2cbfde2450115cf582c6231244f0b971ba551 | Agent 2 | 同上，3 个作业都失败；Linux 结果与 5e531de 相同，Windows 无效 |
| [49886474722](https://github.com/rumpelpalmour757-lgtm/claude-haven/actions/runs/49886474722) | 241992146cbf9fe8cd12c199051dd9a4422034f9（claude/r3-login-stale-check，修复预检） | test/r3-pr7-p0-noid-2419921 9646f07b1f57 | Agent 1 | windows-2025 153735681464、ubuntu-24.04 153735682081 19:36 开始运行，未完成 |

### 按平台

| 平台 | 静态 | 单元 | 模拟（结果） | 云端（作业） | 真虚拟机 | 物理设备 |
|---|---|---|---|---|---|---|
| Windows Server 2022 | 见下方“与平台无关” | 未测 | 无有效结果：P0-1 复现运行都没排 2022；Agent 2 的合法启动测试排了 2022，但结果无效（脚本误判） | 153730373903、153730394881（无效） | 不适用（问题在主机控制器） | 无设备 |
| Windows Server 2025 | 同上 | — | 新任务入口复现（d3e6f7f 和 5e531de 都是）；新开终端入口：Windows 不适用（有意排除，测试文件头 `//go:build !windows`），不是失败也不是通过 | 153707187161、153707168109、153694423364、153694442902 | 不适用 | 无设备 |
| Windows 11 | 同上 | — | 未测 | 云端没有 Windows 11 | 不适用 | 无设备，缺 Windows 11 双账户真机 |
| Ubuntu Linux | 同上 | — | 两个入口都复现；1 轮、20 轮、竞态 5 轮一致；1000 种子同样 20 个种子触发；合法启动 32 项通过 | 153707187618、153707168190、153694423791、153694443650、Agent 2 的 ubuntu 作业 | 不适用 | 无设备 |
| Debian 虚拟机 | 同上 | — | 未测 | — | 未测：客体端身份比对（ACCOUNT_SUBJECT）没在真 Debian 来宾里跑过 | 无设备 |
| macOS Apple Silicon | 同上 | — | 未测：P0-1 工作流只排 macos-15-intel，没排 Apple 芯片 | — | 不适用 | 无设备 |
| macOS Intel | 同上 | — | 四个作业 19:51 到 20:01 UTC 都结束，都是“失败”：新任务入口复现（A、C 两种情形，修复前预期）；新开终端入口的对照组也失败，是 Agent 1 已认定并修正的 macOS 临时目录链接夹具误判，这一入口的 macOS 结果无效，要用修正后的测试提交重跑 | 153707187675、153707167674（复现）；153694422877、153694443875（1000 种子） | 不适用 | 无设备 |

- 与平台无关（静态）：#7 测试会话读代码核对，5e531de、8c552b1、d3e6f7f 三个版本 mobile_cli.go 第 49、108、116 行相同；终端入口 terminal_service.go → cli_channel.go 不调默认登录检查。
- 复现测试提交 test/r3-no-identity-launch 97c86f3（新任务入口）和 7d2c248（终端入口），基于 5e531de。
- 独立复核的证据（Agent 7）在 p0/review-evidence/noid-baseline/、legit-baseline/、pr7-precheck-2419921/。

## P0-2 R3-LF-9 修复前基准

产品 d3e6f7f5f0eb4d7831a836f415ed587068993f33，测试 test/r3-links-files-duet a93099b806d4aff39a3bc6e3113f82d3dc604074（链接测试会话），证据在 outputs/haven-r3/links-files/evidence/d3e6f7f/、04-retest-8b503ff-c40aae8.md 和 p0/review-evidence/lf9-baseline/。生命周期矩阵基准由链接测试会话（Agent 3）跑，结果写在 ledger.md 的 Agent 3 一节（19:45 UTC 时尚未填写）。

| 平台 | 静态 | 单元 | 模拟 | 云端 | 真虚拟机 | 物理设备 |
|---|---|---|---|---|---|---|
| Debian 虚拟机（客体端，问题所在） | account-confine.py 注释写明晚启动的桌面不覆盖；account-isolation.sh 也只盖住启动时已有的 /run/desktop-* | 产品自带隔离测试在产品 CI 运行 [49860462078](https://github.com/rumpelpalmour757-lgtm/claude-haven/actions/runs/49860462078) 通过（linux/debian、package-compatibility debian:12 容器），但这些测试不覆盖“桌面晚启动” | 复现：桌面晚于别的账户终端启动时，终端能读密码文件替身、能连总线替身；桌面先启动时拿不到。会话容器（Claude 云端容器，不是 GitHub），真实网络命名空间和系统用户，桌面运行文件夹是替身 | 模拟（Ubuntu 22.04 runner 直接当来宾，job 153756516864）：68 过 11 败（LF-9 3 项、主桌面绑定后起不来 3 项、dbus 1.12 抽象 socket 下跨账户总线 5 项） | GitHub 云主机上的 Debian 13 KVM 虚拟机（真 systemd、真 VNC、真会话总线；不是 Haven 自己创建的虚拟机；应用是替身），job 153756517500：141 项 135 过 6 败（LF-9 3 项复现、主桌面绑定后起不来 3 项）；会话总线跨账户连上 0 次 | 无设备 |
| Ubuntu Linux | 同上 | 产品 CI linux / debian 作业通过（同上，不覆盖本问题） | 同上一行（会话容器是 Ubuntu 系） | 未测 | — | 无设备 |
| Windows Server 2022 / 2025 | 客体端问题，与主机系统无关；主机经虚拟机运行同一客体端 | 产品 CI windows 作业通过（不涉及客体端隔离） | 未测 | 未测 | 未测：GitHub Windows 机器上没有起来宾虚拟机 | 无设备 |
| Windows 11 | 同上 | — | 未测 | 云端没有 Windows 11 | 未测 | 无设备，缺 Windows 11 真机 |
| macOS Apple Silicon / Intel | 同上 | 产品 CI macos、macos-intel checks 通过（不涉及客体端隔离） | 未测 | 未测 | 未测 | 无设备 |

**R3-LF9-PROC 真 systemd 确认（Debian 虚拟机行“真虚拟机”一格的补充）**：产品 d3e6f7f5f0eb4d7831a836f415ed587068993f33，测试 test/r3-p0-proc @ ae7453819c7c3666b7f1eff7ac4f832c0798f4b3，运行 [49905177560](https://github.com/rumpelpalmour757-lgtm/claude-haven/actions/runs/49905177560)（job 153802875471），Debian 13.8、systemd 257，真虚拟机（KVM）跑在 GitHub 云主机上。**成立**：a、b 两个桌面互相经 /proc/&lt;pid&gt;/root 读到对方运行资料和凭据替身、通过对方会话总线验证、从 environ 读到对方账户 ID（8 项失败）；账户终端四项都通过（有自己的进程命名空间）；两个桌面正常功能 12/12 通过。32 行：19 通过、8 失败、5 记录、0 错误、0 跳过。只跑一种顺序（统筹 20:53 UTC 的一次性例外）。修正前那次运行 49903222156 是测试脚本错误（启动前写了 .credentials.json 替身，产品按设计拒绝启动），结果无效。证据和对照：[compat/proc-d3e6f7f/README.md](compat/proc-d3e6f7f/README.md)。

## P0-2 本账户和主账户兼容性（Agent 4，修复前基准，d3e6f7f）

测试 test/r3-p0-compat @ d37f2b46a81b24d0c08794fec413e1511384f93f，运行 [49892302346](https://github.com/rumpelpalmour757-lgtm/claude-haven/actions/runs/49892302346)（前两轮 49888669488、49890367627 失败项相同）。证据和说明：[compat/baseline-d3e6f7f/README.md](compat/baseline-d3e6f7f/README.md)。跨账户读取矩阵归链接测试会话，这里只记正常功能和合法启动；矩阵外的发现已交链接测试会话入台账。

| 层 | 证据类型 | 通过 | 失败 | 跳过 | 执行 |
|---|---|---|---|---|---|
| Debian 13 KVM 虚拟机（job 153756517500） | 真虚拟机，跑在 GitHub 云主机上 | 135 | 6 | 3 | 141 |
| Ubuntu 22.04 当来宾（job 153756516864） | 模拟 | 68 | 11 | 3（另有重启、暂停、挂起三个阶段整体跳过） | 79 |

- 正常：两个账户桌面同时运行互不打断；本账户上传、下载、打开文件、链接都落在本账户；本账户终端用自己的 files.sock；100 次启停后资源仍可用，另一账户不受影响；未绑定的主桌面全部正常；虚拟机重启、30 秒暂停、QEMU 模拟的来宾 S3 睡眠后归属和数据保留。
- 新缺陷 R3-LF9-BOUND（正常功能，修复前就有）：**主桌面绑定账户后起不来**（T17，两层各 3/3）。ae793f6 的 account-isolation.sh 对 bound 类型也屏蔽 ~/.config/workbench/desktop-password，会话脚本第 40 行写它失败。已按反馈格式交给 Code（经统筹）。
- 复现已知 LF-9：T12.desk-other、T13.lf9-terminal、T13.lf9-desktop，与链接测试会话矩阵一致。
- 未测：真机睡眠（暂停不是睡眠，S3 是 QEMU 模拟）；workbench 浏览器服务打开的链接；绑定后主桌面的拒绝项；持久化配置的桌面；dedicated、node 网络范围；真 Claude Desktop。

## Windows 11 和 macOS 真机七项（用户 12-17 03:33 补充任务第 4 项）

三台都**缺真机证据**：我们和用户都没有已授权的 Windows 11 或 Mac 设备，也没有连上的电脑，不能买云服务。下面每格先写“缺真机证据”，再列最接近的现有证据和它的实际结果；这些都不能升级成真机通过。19:45 UTC 用 GitHub 接口逐个核对过作业状态。

缩写：后台切换 = 性能测试 ab（同一台机器上主资料和独立账户环境两个后台，一个常驻并每 1.5 秒写后台进度，另一个随机锁定、关闭或强杀，再互换）；窗口交替 = gui.mjs win-gui-ab（两个账户的原生窗口，一个常驻、一个开关）；启停 = lifecycle（每次重启核对上一轮写入的进度还在）；强杀恢复 = kill。

### Windows 11

最接近的是 GitHub 云端 Windows Server 2022、2025 虚拟机。Windows Server 不等于 Windows 11（桌面版的默认安全设置、睡眠方式、WebView2 更新方式都不同）。

| 项目 | 真机 | 最接近的证据（类型 · 平台 · 产品提交 · 测试提交 · 作业） | 那份证据的实际结果 |
|---|---|---|---|
| 双账户互不影响 | 缺真机证据 | 模拟 · 云端 Windows Server 2022 · 5e531de · 7794435f993ca5114d0eda7c5b116f7aaba95de9 · job 153690033508（run 49873537521） | 后台切换 100/100，0 违规；窗口交替 100/100，0 违规，关闭后 0 残留进程 |
| | | 同上 · 云端 Windows Server 2025 · 5e531de · fb19957587b2c3dddb094e9e75dcd0aacaf68740 · job 153635388044（run 49858106719） | 首轮：后台切换 100/100，0 违规；窗口交替 99/100，1 次窗口自检超时，常驻账户后台写入 1 次被拒（400）；作业标失败是窗口循环的测试工具误判（已修）。重跑 job 153690033409（测试 7794435，run 49873537521，19:46 UTC 完成，失败）：后台切换 100/100，0 违规；窗口交替 75/100，关闭主资料窗口后它的 WebView2 进程 31 秒仍在 25 次（未定性），常驻账户后台写入 1 次被拒（409） |
| | | 模拟 · 云端 Windows Server 2022、2025 · 两个标准用户安装、更新、回滚 · 5e531de / 0430406（job 153695523230、153695523881），8c552b1 / d1cd5ff（job 153695532687、153695533404） | 每个作业 16 场景：14 通过、2 失败、0 跳过；A 更新、回滚期间 B 不变。2 个失败是 F5：回滚后“已安装的应用”里登记的版本号仍是新版本（程序问题，P2，不涉及别的账户） |
| 文件归属 | 缺真机证据 | 无 | Windows 主机上没有按账户核对文件归属的测试。文件通道 files.sock 在客体 Linux 里，只在会话容器模拟过（见 P0-2 表） |
| 链接归属 | 缺真机证据 | 无 | 链接归属只在 Linux 会话容器测过（links-files 01、04） |
| 休眠唤醒 | 缺真机证据 | 无 | 云端虚拟机不能整机睡眠，没有任何平台测过。网络恢复修复 56265a5 的独立测试 dd174c1 只在 Ubuntu 跑（是断网恢复，不是睡眠）；Code 自己的 CI（run 49844640278）windows development 2022/2025 通过，是单元测试，不含睡眠 |
| 后台任务 | 缺真机证据 | 模拟 · 云端 Windows Server 2022 · 5e531de · 7794435 · job 153690033508 | 后台切换期间常驻账户后台写入 72 次 0 失败；窗口交替期间 301 次 0 失败；强杀恢复 30/30，最后确认的进度都在 |
| | | 同上 · 云端 Windows Server 2025 · 5e531de · fb19957 · job 153635388044 | 首轮：后台切换期间 70 次 0 失败；窗口交替期间 1 次被拒（400，没记原因）；强杀恢复 30/30。重跑 job 153690033409：后台切换期间 64 次 0 失败；窗口交替期间 1 次被拒（409，接口没给原因）；强杀恢复 30/30 |
| 日志占用 | 缺真机证据 | 单元 · 云端 Windows Server 2022、2025 · 8bf07d91ae7cff825bdfbc40a717944bf9bdb7af · 1340e0809041f7e1ac5a3c155feab984c54acae5 · job 153597103664、153597103947（run 49847422565） | 失败：跨日、满额的活动日志被另一进程占用时，新日志 5 条全丢；控制器能启动，但启动记录没写进日志。同日占用、过期日志占用两项通过。占用方式：另一进程打开文件且不允许删除（FILE_SHARE_DELETE 缺失） |
| 数据保留 | 缺真机证据 | 模拟 · 云端 Windows Server 2022 · 5e531de · 7794435 · job 153690033508 | 启停 100/100，每次重启上一轮进度还在；强杀恢复 30/30 |
| 七项合并（真机验证包云端试跑） | 缺真机证据 | 云端 Windows Server 2025 · d3e6f7f · test/r3-real-device-kit 22fd6c1 · job 153765628121（run 49894964430） | 25 过 4 败 8 未测：双账户、文件归属（主机侧）、后台任务、数据保留（含升级回滚 4/4）、两窗口 3/3 通过；4 个失败全是日志占用（d3e6f7f 不含 8bf07d9，产品问题）；链接归属、睡眠、需要人看的项都记未测。只证明脚本能跑 |
| | | 模拟 · 云端 Windows Server 2022、2025 · 两个标准用户安装、更新、回滚、卸载（同上 4 个作业） | A 的资料、旧备份、快捷方式、PATH 都保留，B 不变；回滚后版本登记错误（F5，P2） |

### macOS Apple Silicon

最接近的是 GitHub 云端 macOS 15（Apple 芯片）虚拟机。今天排在 Apple 芯片上的性能作业没跑就被取消；网络恢复、日志占用和真机验证包试跑三项跑完。

| 项目 | 真机 | 最接近的证据 | 那份证据的实际结果 |
|---|---|---|---|
| 双账户互不影响 | 缺真机证据 | 模拟 · 云端 macOS 15 Apple 芯片 · 5e531de · fb19957 · job 153635388028 | 17:22 UTC 起排队，没跑就被取消（run 49858106719 20:07 UTC 结束），无结果 |
| | | 单元 · 云端 macOS 15 Apple 芯片 · Code 的产品 CI “macos / checks” · d3e6f7f · job 153644476952（run 49860462078） | 通过（含“Native account credential status”等步骤）；是否覆盖两个账户互不影响没有逐项核对，只能算构建和单元证据 |
| 文件归属 | 缺真机证据 | 单元 · 同上 job 153644476952 的“Patched networking and shared files”步骤 | 通过；是否覆盖按账户的文件归属没有核对 |
| 链接归属 | 缺真机证据 | 单元 · browser-login.test.mjs 只在两个 macOS 构建工作流里跑（见 links-files/00-README） | 单账户的登录浏览器测试，没有双账户链接归属 |
| 休眠唤醒 | 缺真机证据 | 无 | 网络恢复测试 dd174c1（测 56265a5）的 macos-15 job 153613584603 20:10 UTC 跑完：失败，TestR3RelayDroppedDuringRestoreComesBack 和 Linux 上一样漏恢复，随机种子 1 到 4 通过。这是模拟来宾（假 ssh）的断网恢复，不是睡眠 |
| 后台任务 | 缺真机证据 | 模拟 · 云端 macOS 15 Apple 芯片 · d3e6f7f · 真机验证包 22fd6c1 · job 153765628645 | 用替身写入后台进度：另一账户切换、重启、强杀期间常驻账户写入 14 次，失败 0 次。不是真实后台任务，睡眠期间未测 |
| 日志占用 | 缺真机证据 | 单元 · 云端 macOS 15 Apple 芯片 · 8bf07d9 · 1340e08 · job 153597103169 | 失败：跨日、满额、同日三种活动日志被锁时新日志都丢；控制器能启动，但启动记录没写。占用方式是 chflags uchg（Finder“已锁定”），因为 macOS 上别的进程打开文件不会挡住改名，这是比真实情况更严的模拟 |
| 数据保留 | 缺真机证据 | 模拟 · 云端 macOS 15 Apple 芯片 · d3e6f7f（升级前 5e531de）· 真机验证包 22fd6c1 · job 153765628645 | 正常重启、强杀、升级（5e531de→d3e6f7f）、回滚后两个账户的值都保留，6/6；睡眠后未测。解压到临时目录，不是真实安装。产品 CI 的“Native application updater”步骤通过，是单元测试 |
| 七项合并（真机验证包云端试跑） | 缺真机证据 | 云端 macOS 15 Apple 芯片 · d3e6f7f · 22fd6c1 · job 153765628645（run 49894964430） | 23 过 4 败 9 未测。双账户 3/3、文件归属 5/5、后台 3/3、数据保留 6/6 通过；4 项失败全在日志占用：跨日和满额日志被锁时启动失败、占用期间记录写不进，解除后恢复，旧记录保留。d3e6f7f 不含 8bf07d9，是预期的产品问题。窗口归属、链接、虚拟机内上传下载、睡眠 9 项云端未测 |

### macOS Intel

最接近的是 GitHub 云端 macOS 15 Intel 虚拟机（这台云端机器本身较慢）。

| 项目 | 真机 | 最接近的证据 | 那份证据的实际结果 |
|---|---|---|---|
| 双账户互不影响 | 缺真机证据 | 模拟 · 云端 macOS 15 Intel · 5e531de · fb19957 · job 153635388164（run 49858106719） | 后台切换 100/100，0 违规。没有原生窗口的双账户测试 |
| | | 单元 · Code 的产品 CI “macos-intel / checks” · d3e6f7f · job 153644477065 | 通过；双账户覆盖没有核对 |
| 文件归属 | 缺真机证据 | 单元 · 同上 job 153644477065 | 通过；按账户的文件归属覆盖没有核对 |
| 链接归属 | 缺真机证据 | 单元 · browser-login.test.mjs（macOS 构建工作流） | 单账户，没有双账户链接归属 |
| 休眠唤醒 | 缺真机证据 | 无 | 没有任何证据 |
| 后台任务 | 缺真机证据 | 模拟 · 同 job 153635388164 | 后台切换期间常驻账户后台写入 105 次 0 失败；强杀恢复 30/30 |
| 日志占用 | 缺真机证据 | 单元 · 云端 macOS 15 Intel · 8bf07d9 · 1340e08 · job 153597104071 | 与 Apple 芯片相同：三种活动日志被锁时新日志都丢，启动记录没写 |
| 数据保留 | 缺真机证据 | 模拟 · 同 job 153635388164 | 启停 100/100，每次重启上一轮进度还在；强杀恢复 30/30 |
| 七项合并（真机验证包云端试跑） | 缺真机证据 | 云端 macOS 15 Intel · d3e6f7f · 22fd6c1 · job 153765628304（run 49894964430） | 23 过 4 败 9 未测：双账户、文件归属（主机侧）、后台任务、数据保留（含升级回滚）通过；4 个失败是日志占用（macOS 用 chflags 锁文件，比 Windows 的占用更严，要在含 8bf07d9 的版本上对比后才能定性）。只证明脚本能跑 |

### 相关修复的 Code 自测（只作参考，不能代替独立测试）

| 分支 | 提交 | Code 的 CI | 结果 |
|---|---|---|---|
| claude/r3-startup-stability | 8bf07d91ae7cff825bdfbc40a717944bf9bdb7af | run 49842937870 | macos / checks 失败（TestBrowserSSHCancelIsNotAFailure、TestCLIChannelProtocol），其余通过 |
| claude/r3-diag-logs-cont | 31867c532355（含 8bf07d9 和后续日志修复） | run 49881420944、49881426246 | Windows 构建失败；Apple 芯片构建排队。我们没测过这个提交 |
| claude/r3-resume-recovery | 56265a5eb2bb2a2a8f7a3b982418b8720a178abe | run 49844640278 | 全部通过（单元，不含睡眠） |

## 待复测提交

| 问题 | 分支 | 提交 | 状态 |
|---|---|---|---|
| P0-1 | claude/r3-noid-identity（统筹转述的名字） | 19:43 UTC 不在远端 | 等 Code |
| P0-2 | claude/r3-lf9-runtime（统筹转述的名字） | 19:43 UTC 不在远端 | 等 Code |
| P0-1 预检 | claude/r3-login-stale-check | 241992146cbf9fe8cd12c199051dd9a4422034f9 | Agent 1 运行 49886474722 进行中 |
| 日志占用（真机第 6 项相关） | claude/r3-diag-logs-cont | 31867c532355 | 未复测 |
