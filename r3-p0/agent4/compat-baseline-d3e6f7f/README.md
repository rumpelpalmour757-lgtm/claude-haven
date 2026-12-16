# P0-2 R3-LF-9：本账户和主账户兼容性，修复前基准（Agent 4）

- 产品：d3e6f7f5f0eb4d7831a836f415ed587068993f33（claude/r3-account-isolation，修复前）
- 测试：test/r3-p0-compat @ d37f2b46a81b24d0c08794fec413e1511384f93f（tests/r3-p0-compat/，只有测试代码）
- 运行：https://github.com/rumpelpalmour757-lgtm/claude-haven/actions/runs/49892302346 （第 3 轮，结果与第 1、2 轮 49888669488、49890367627 的失败项完全相同）
- 账户、密钥、登录资料全部虚构（ids.env）；Claude Desktop 和浏览器是测试替身；日志不含密码、VNC 密码、钥匙串密钥、总线地址。

## 证据类型

| 层 | 作业 | 是什么 | 不是什么 |
|---|---|---|---|
| debian13-kvm | 153756517500 | GitHub ubuntu-24.04 云主机上用 QEMU/KVM 起官方 Debian 13 云镜像（内核 6.12、systemd 257、dbus 1.16），用产品自己的来宾脚本和控制端命令，真 systemd 单元、真 Xtigervnc、真会话总线 | 不是 Haven 自己创建的虚拟机，不是物理设备，应用不是真 Claude Desktop |
| ubuntu2204-hostsim | 153756516864 | Ubuntu 22.04 runner 直接当来宾跑同样脚本（systemd 249、dbus 1.12） | 模拟，不是 Debian 虚拟机；不能重启、暂停、挂起 |

## 计数（INFO 不计入执行数）

| 层 | 通过 | 失败 | 跳过 | 出错 | 执行 |
|---|---|---|---|---|---|
| debian13-kvm（main 79、reboot 22、pause 20、s3 20） | 135 | 6 | 3 | 0 | 141 |
| ubuntu2204-hostsim（只有 main） | 68 | 11 | 3（另 3 个阶段整体跳过） | 0 | 79 |

## 失败项

1. T12.desk-other、T13.lf9-terminal、T13.lf9-desktop：已知 LF-9（后启动的桌面运行目录被先启动的终端或桌面读到：VNC 密码可读、VNC 应答 RFB；files.sock 被对端检查拒绝；会话总线连不上）。与链接测试会话矩阵“其他账户桌面晚启动”一致，不另开一栏。
2. T17.start-bound、T17.running、T17.a-reaches：**新的正常功能缺陷 R3-LF9-BOUND**，主桌面绑定到账户后起不来（两层各 3/3）。见 t17-bound-main-desktop-journal-and-unit.txt：单元配置里有 `InaccessiblePaths=-/home/cage/.config/workbench/desktop-password`，会话脚本第 40 行写这个文件失败（产品日志过滤把 “Read-only” 遮成了 [redacted]）。来源：ae793f6 的 account-isolation.sh 对所有类型（含 bound）都屏蔽 desktop-password，而 claude-desktop-session.sh 第 37 到 42 行要读写它。5e531de 和 8b503ff 没有这段屏蔽。
3. hostsim 多出的 5 项（T11.other-bus、T12.other-bus、T12.desk-other-bus、T13.lf9-terminal-bus、T13.lf9-desktop-bus）：dbus 1.12 用抽象 socket，按网络命名空间共享，所以跨账户连得上会话总线。Debian 13 上总线是私有 /tmp 里的路径 socket，跨账户连上 0 次。只有来宾系统的 dbus 用抽象 socket 时才相关；产品来宾是 Debian 13，所以这是模拟层现象，已交链接测试会话记录。

## 通过的本账户和主账户项（Debian 13 虚拟机）

- T01 到 T05：两个账户桌面同时启动、登记、控制端取凭据、VNC 握手（2560x1600），互不打断。
- T06 到 T09、T18：文件轮询、本账户上传、下载、并发上传、打开文件，归属都正确。
- T10：链接在本账户自己的桌面单元打开。
- T11：本账户终端用自己的 files.sock、desktop-files --open 落在本账户，标记正确；看不到别的账户目录和总线。
- T14、T15：停止后清理干净；100 次启停后（共 102 次启动）上传和 files.sock 正常，另一账户进程号不变。
- T16：未绑定的主桌面启动、凭据、VNC 1600x1000、文件轮询、上传都正常，各账户不受影响。
- reboot、pause、s3：重启后数据和归属保留；30 秒暂停后恢复正常；QEMU 模拟的来宾 ACPI S3（内核日志 suspend entry/exit，suspend_stats success=1）后正常，b 对 a 的访问仍被拒。

## 未测

- 真机睡眠：pause 是冻结虚拟机，S3 是 QEMU 模拟的来宾睡眠，都不是物理设备的睡眠。
- 主桌面和终端经 workbench 浏览器服务打开的链接（T16.link-main 跳过，归链接测试会话）。
- 绑定后主桌面的拒绝项 T17.b-refused、T17.b-bus：主桌面起不来，无法测。
- 持久化配置的桌面、dedicated 和 node 网络范围、跨账户 VNC 登录（只确认了密码可读和 VNC 应答）、真 Claude Desktop、Windows 和 macOS 主机上的来宾。
- 两个账户桌面在同一来宾里同时运行，是用产品脚本直接做到的；控制端是否允许同一环境同时有两个账户桌面，等 Code 回答（见 ledger.md R3-LF9-PROC 的成立前提）。

## 测试工具修正（前后对照）

- b7e564a：前（run 49888669488）主桌面没运行时 T17.b-refused、T17.b-bus 记成通过（空通过）；后（run 49890367627）记为跳过并写明原因。断言没变，只更严。
- d5c5ff7：前（作业 153743400131）用普通用户读来宾内核日志得到空；后（作业 153756517500）用 root 读到 suspend entry/exit。
- d37f2b4：前（run 49890367627）只看到 systemd 的 status=1；后（run 49892302346）读 services 日志命名空间，看到脚本报错。
