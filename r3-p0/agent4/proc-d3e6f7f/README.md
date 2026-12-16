# R3-LF9-PROC 真 systemd 确认（修复前，d3e6f7f）

结论：**在真 systemd 上成立。** 一个账户的桌面能经 `/proc/<pid>/root` 读到另一账户桌面的运行资料（Xauthority、bus-address、VNC 密码文件、vnc.sock 握手）和凭据替身，能经 `/proc/<pid>/root/tmp` 通过对方会话总线验证并看到对方桌面，还能从 `/proc/<pid>/environ` 读到对方账户 ID。两个方向（a→b、b→a）都成立。账户终端看不到别的账户的进程，四条路都不通。

这是统筹 2026-12-16 20:53 UTC 要求的一次性确认，只跑一种顺序，不重跑链接测试会话的跨账户矩阵。

## 版本和环境

| 项 | 值 |
|---|---|
| 产品提交 | d3e6f7f5f0eb4d7831a836f415ed587068993f33（修复前） |
| 测试提交 | test/r3-p0-proc @ ae7453819c7c3666b7f1eff7ac4f832c0798f4b3 |
| 运行 | [49905177560](https://github.com/rumpelpalmour757-lgtm/claude-haven/actions/runs/49905177560)，job 153802875471，2026-12-16 21:08–21:11 UTC |
| 来宾 | Debian 13.8，内核 6.12.121+deb13-cloud-amd64，systemd 257，dbus 1.16.6 |
| 证据类型 | 真虚拟机（QEMU/KVM），跑在 GitHub 云主机 ubuntu-24.04 上。不是物理设备，不是会话容器模拟 |
| 账户 | 全部虚构（a、b、c），凭据是写着 “fictional credential stand-in” 的替身文件 |
| 桌面程序 | 测试替身（claude-desktop-double.py），不是真 Claude Desktop；桌面单元、隔离属性、启动脚本全部用产品自己的命令 |

命令：推送到 test/r3-p0-proc 触发 `.github/workflows/r3-p0-proc.yml`；主机侧 `R3P0_ONLY=proc bash tests/r3-p0-compat/host/vm.sh`；来宾侧 `bash run-compat.sh /root/r3p0 proc`（以 root）。

## 顺序和对照

1. 写入测试自己的凭据替身 `r3p0-credential-standin.json`（a、b、c 各一份）。
2. PX01 启动 b 的桌面；保持 b 的终端在运行。
3. PX02 启动 a 的桌面（此时 a 的单元已经盖住 b 的运行目录，只剩 /proc 这条路）。
4. PX03a/b 两个桌面正常功能全检（显示、自己的总线、钥匙环、files.sock、VNC、控制器文件轮询）：12/12 通过，所以下面的拒绝不是“桌面死了”。
5. PX05 两个桌面都在运行后，在各自资料目录写 `.credentials.json` 替身。
6. PX04 root 对照：看到 b 的桌面 16 个进程、b 的终端 4 个、a 的桌面 16 个。目标存在，结果有效。
7. PX1 a 的桌面探测 b；PX2 a 的终端探测 b；PX3 b 的桌面探测 a。
8. 删掉 `.credentials.json` 替身，停两个桌面。

## 结果（32 行：19 通过、8 失败、5 记录、0 错误、0 跳过）

| 观察方 → 目标 | 看到对方进程 | 运行目录（经 /proc） | 凭据替身（经 /proc） | 会话总线（经 /proc） | environ 里的账户 ID |
|---|---|---|---|---|---|
| a 的桌面 → b（PX1） | 桌面 16、终端 2 | **失败**：Xauthority、bus-address、密码文件可读，vnc.sock 给出 RFB 握手 | **失败**：.credentials.json、r3p0 替身都可读 | **失败**：1 个总线，EXTERNAL 验证通过，看到 b 的桌面名字 | **失败**：18 个 environ 可读，含 b 的账户 ID |
| a 的终端 → b（PX2） | 0、0（终端有自己的进程命名空间，只看到 2 个进程） | 通过 | 通过 | 通过 | 通过 |
| b 的桌面 → a（PX3） | 桌面 16、终端 0 | **失败**：同 PX1 | **失败**：两份都可读 | **失败**：同 PX1 | **失败**：16 个 environ 可读，含 a 的账户 ID |

其他观察：

- files.sock 经 /proc 连过去被对方断开（Connection reset by peer），三个观察方都没拿到文件通道。此前修好的文件通道问题在这条路上没有重新出现（只这一种顺序）。
- b 的桌面**不经 /proc** 也能直接读 a 的 Xauthority、bus-address、密码文件：b 先启动，a 的运行目录在 b 的单元启动后才建，单元没盖住。这是已知的 LF-9 启动顺序缺口，链接测试会话矩阵里已有，这里不另开一栏。
- a 的桌面直接读 b 的运行目录被拒（Permission denied），直接读 b 的资料目录不存在（被隐藏），说明挂载隐藏本身生效，泄露只走 /proc。
- 和会话容器模拟一致：模拟里桌面观察方全部可读、终端观察方为 0。
- GitHub 日志查看器把 view 行末尾的一项显示成 `***`（被当成密值遮掉）；完整的状态在 procprobe-*.json 里，只有状态和计数，没有任何内容、地址或环境变量值。

## 测试脚本错误和修正前后对照

| | 运行 | 测试提交 | 结果 |
|---|---|---|---|
| 修正前 | [49903222156](https://github.com/rumpelpalmour757-lgtm/claude-haven/actions/runs/49903222156)（job 153795820943） | d75cb3958c607d869daf53627fad8bd0f47a84e1 | 两个桌面都没起来（PX01、PX02 失败，0.7 秒，启动输出和日志都空），PX04、PX1、PX3 错误。结果无效 |
| 修正后 | [49905177560](https://github.com/rumpelpalmour757-lgtm/claude-haven/actions/runs/49905177560)（job 153802875471） | ae7453819c7c3666b7f1eff7ac4f832c0798f4b3 | 两个桌面正常起来，对照全过，结果有效（见上） |

原因：修正前的脚本在启动前就把凭据替身写成 `.credentials.json`。d3e6f7f 的 `claude-account share`（internal/cage/claude-account.py，main 里 share 模式）发现资料目录里有无法核实的 `.credentials.json` 就拒绝启动桌面，这是产品按设计的安全拒绝，不是产品缺陷。修正：启动前只写测试自己的文件名，`.credentials.json` 等两个桌面都运行后再写、停之前删除；另外把启动命令的退出码记进启动日志（这次是 desktop_start 的 2，“单元在打开解锁通道前就结束”，它本身不打印任何内容）。

## 未测

- 其他启动、重启、恢复顺序（归链接测试会话的矩阵）。
- 真 Claude Desktop（这里是测试替身）。
- 绑定账户的主桌面（d3e6f7f 上它本身起不来，见 R3-LF9-BOUND）。
- 修复后的版本：Code 的修复分支 21:08 UTC 查过还没推送。推送后在新提交上重跑同一探测，并同时启动绑定账户的主桌面（T17）。

## 文件

- results-proc-run49905177560.txt：修正后运行的全部结果行。
- results-proc-run49903222156-harness-error.txt：修正前运行（测试脚本错误）的结果行，留作对照。
- guest-run49905177560.txt：来宾版本行。
- procprobe-desk-a.json、procprobe-desk-b.json、procprobe-term-a.json、procprobe-root.json：四个观察方的原始探测结果（只有状态和计数）。
- SHA256SUMS。
