# Haven R3 真机验证包（测试专用）

这个测试包在你自己的 **Windows 11 电脑** 或 **Mac（Apple 芯片或 Intel）** 上运行，检查 R3 要求的七项：

| 项目 | 自动检查 | 需要你确认（记为“人工确认”） | 这个包测不到 |
|---|---|---|---|
| 双账户互不影响 | 两个虚构账户反复锁定、关闭、强行结束（默认 30 次，记录随机种子）；一个账户重启或被强行结束时，另一个账户的身份、解锁状态、进度和进程不变；Windows 上还会真开两个窗口轮流开关（默认 10 次） | 两个账户的窗口各自显示自己的账户名 | |
| 文件归属 | 用另一账户的会话访问被拒绝（401）；两个账户的诊断包和账户目录里只有自己的数据 | 加 `--with-vm` 时：在虚拟机里上传、下载，另一账户看不到 | 不加 `--with-vm` 时虚拟机里的文件（files.sock）不测 |
| 链接归属 | | 加 `--with-vm` 时：虚拟机终端里打开的链接出现在哪个窗口 | 不加 `--with-vm` 时不测 |
| 休眠唤醒 | 从系统电源日志或计时停顿确认电脑真的睡过；唤醒后两个账户仍是自己、能用、进度连续 | 你让电脑睡眠并唤醒 | 没检测到睡眠时记为“未测”，不算通过 |
| 后台任务 | 每个账户的后台写入在另一账户切换、重启、强行结束和睡眠期间都不中断、不丢失 | | 虚拟机里真实的 Claude 任务 |
| 日志占用 | 跨日的日志和超过 5 MiB 的日志被占用时能启动、新记录不丢、解除后换用新日志、旧记录保留（与 8bf07d9 复验相同） | | |
| 数据保留 | 正常退出、强行结束、睡眠后数据仍在且属于原账户；给出旧版本安装包时还测升级和回滚 | | |

结果写在 `summary.json`：每一项的 PASS / FAIL / SKIP（未测）/ ERROR / 人工确认 次数。人工确认永远不会记成自动通过，没测的不会记成通过。

## 先看：安全须知

- **只在经授权的专用测试设备上运行，或者先在电脑上新建一个只用于测试的本地系统用户，登录那个用户再运行。** 不要在日常使用的账户里运行。
- 测试只用虚构账户（名字是 `Fictional A`、`Fictional B` 等），密码随机生成，不显示、不保存。
- 安装包装进临时文件夹，所有账户资料放在临时文件夹，测完删除。
- 开始前会检查默认位置有没有 Haven 资料（Windows: `%USERPROFILE%\.nativecage`、`%LOCALAPPDATA%\Programs\NativeCage` 和安装登记；Mac: `~/.nativecage`、`/Applications/Cage.app`、`~/Library/WebKit` 里的 Haven 数据等）。**发现了就停止，不读取、不复制。** 只有确认这台就是专用测试设备时，才加 `--dedicated-test-device` 继续。
- 测试不连接 GitHub，也不会把电脑接入任何自动测试。只访问本机 `127.0.0.1`。
- Windows 上安装程序会临时写入当前用户的卸载登记、开始菜单快捷方式和 PATH，测试结束时用卸载程序删除。窗口测试会在 `%USERPROFILE%\.nativecage\a` 下临时建一个虚构账户环境，测完删除。
- Mac 的窗口数据（WebKit）每个系统用户只有一份，这也是必须用专用设备或新建系统用户的原因。

## 准备

1. **设备**：Windows 11（不是 Windows Server），或 macOS 13 以上的 Mac。至少 2 GB 空闲磁盘。
2. **Node.js 20 或更新**（推荐 22 LTS），从 <https://nodejs.org> 安装。装完新开一个 PowerShell 或终端窗口，输入 `node --version` 确认。
3. **安装包**：从项目 CI 构建的测试包里下载（GitHub Actions 里那次构建的 Artifacts）。
   - Windows 11：`NativeCage-<版本>-windows-amd64-setup-unsigned.exe`
   - Apple 芯片 Mac：`Cage-<版本>-macos-arm64-test.tar.gz`
   - Intel Mac：`Cage-<版本>-macos-amd64-test.tar.gz`（不要在 Apple 芯片 Mac 上用它代替 Intel Mac）

   下载后核对 SHA-256：
   - Windows：`Get-FileHash -Algorithm SHA256 .\NativeCage-...-setup-unsigned.exe`
   - Mac：`shasum -a 256 Cage-...-test.tar.gz`

   结果要和下面的清单（也在 `manifest.json`）一致。不在清单里的新修复构建，用那次构建 Artifacts 里 `SHA256SUMS` 的值，运行时加 `--expect-sha256 <值> --commit <完整提交号>`。

<!-- MANIFEST-TABLE -->
| 提交 | 用途 | 平台 | 构建作业 | 文件 | SHA-256 |
|---|---|---|---|---|---|
| `d3e6f7f5f0eb4d7831a836f415ed587068993f33` | P0 修复前基准（主测） | Mac（Intel） | 运行 49860462078 的 `cage-macos-amd64-test` | `Cage-0.2.6-macos-amd64-test.tar.gz` | `550b161ef5c88be698b3c4af070ee45f820528a37736043c261e6c13acd15ab5` |
| `d3e6f7f5f0eb4d7831a836f415ed587068993f33` | P0 修复前基准（主测） | Mac（Apple 芯片） | 运行 49860462078 的 `cage-macos-arm64-test` | `Cage-0.2.6-macos-arm64-test.tar.gz` | `dfa65795a5de02bd473aa1fa670fb5d6ec7578aadd7fdf0fb98a68713a257851` |
| `d3e6f7f5f0eb4d7831a836f415ed587068993f33` | P0 修复前基准（主测） | Windows（在 Server 2022 上构建） | 运行 49860462078 的 `cage-windows-amd64-test-windows-2022` | `NativeCage-0.2.6-windows-amd64-setup-unsigned.exe` | `777279baee6c1df635b43e0536202658521c27acaf6309ddd6959c833fab87c1` |
| `d3e6f7f5f0eb4d7831a836f415ed587068993f33` | P0 修复前基准（主测） | Windows（在 Server 2025 上构建） | 运行 49860462078 的 `cage-windows-amd64-test-windows-2025` | `NativeCage-0.2.6-windows-amd64-setup-unsigned.exe` | `b0d5a1eb9a5d501a3181c2c3411e9d58c8548e3cfd85476b063d2d8d797a6e33` |
| `5e531deb10578b24c197db1633a593fdfacdf45e` | 旧版本，只用于 `--older-package` 升级和回滚 | Mac（Intel） | 运行 49803459678 的 `cage-macos-amd64-test` | `Cage-0.2.6-macos-amd64-test.tar.gz` | `deef0371cfd3faff9739c25a5c6795b140bfa70498cdd2ee49d645b6a2169e07` |
| `5e531deb10578b24c197db1633a593fdfacdf45e` | 旧版本，只用于 `--older-package` 升级和回滚 | Mac（Apple 芯片） | 运行 49803459678 的 `cage-macos-arm64-test` | `Cage-0.2.6-macos-arm64-test.tar.gz` | `09b44d92aef96691f3b575e4caac3c1d337451b680574a50449b0b6d90e690f6` |
| `5e531deb10578b24c197db1633a593fdfacdf45e` | 旧版本，只用于 `--older-package` 升级和回滚 | Windows（在 Server 2022 上构建） | 运行 49803459678 的 `cage-windows-amd64-test-windows-2022` | `NativeCage-0.2.6-windows-amd64-setup-unsigned.exe` | `ab60bbf41cb68e86598e7f77d1694d8160f0649c6b9c685646b41fcb84c46280` |
| `5e531deb10578b24c197db1633a593fdfacdf45e` | 旧版本，只用于 `--older-package` 升级和回滚 | Windows（在 Server 2025 上构建） | 运行 49803459678 的 `cage-windows-amd64-test-windows-2025` | `NativeCage-0.2.6-windows-amd64-setup-unsigned.exe` | `e890ea4833309c2c1c10ecb7f92d81d6f0b01b33ffb5f877dc3d2602052083de` |

说明：
- 以上 SHA-256 由云端作业（运行 49892733225 的 hashes 作业）对构建产物逐个计算，并与产物自带的 `SHA256SUMS` 一致。
- 当前还没有 P0 修复构建。修复提交出来后，用那次构建产物里的 `SHA256SUMS` 值，加 `--expect-sha256 <值> --commit <完整提交号>` 运行。
- d3e6f7f 不含启动修复 8bf07d9，日志占用两项在它上面预计失败（云端冒烟已复现），这是产品结果，不是测试包问题。
- Windows 两个构建分别在 Server 2022 和 Server 2025 构建机上打包，源码提交相同但安装包文件不同；任选一个，测 Windows 11 时报告写明用的是哪个。
- Windows 产物 2026-12-19 过期，macOS 产物 2026-12-30 过期，过期前请下载保存。
<!-- /MANIFEST-TABLE -->

4. **测试包本身**：把整个 `r3-real-device-kit` 文件夹复制到测试设备，并核对没被改动：
   - Mac：`cd r3-real-device-kit && shasum -a 256 -c SHA256SUMS`
   - Windows：运行时会自动核对；不一致会停止。

## 运行

Windows（普通 PowerShell 窗口，不要用管理员）：

```
cd <r3-real-device-kit 所在文件夹>
powershell -NoProfile -ExecutionPolicy Bypass -File .\run-windows.ps1 --package C:\path\to\NativeCage-0.2.6-windows-amd64-setup-unsigned.exe --device-kind physical
```

Mac（终端）：

```
cd <r3-real-device-kit 所在文件夹>
sh run-macos.sh --package ~/Downloads/Cage-0.2.6-macos-arm64-test.tar.gz --device-kind physical
```

常用选项：

| 选项 | 说明 |
|---|---|
| `--device-kind physical` 或 `vm` | 这台是物理设备还是虚拟机；不写会问你 |
| `--older-package <旧安装包>` | 同时测升级和回滚（旧版本的 SHA-256 也要在清单里，或加 `--older-expect-sha256 <值> --older-commit <提交号>`） |
| `--with-vm` | 加上虚拟机里的上传下载和链接检查（需要能启动 Haven 的虚拟机，按提示操作） |
| `--sleep manual` | 默认。到睡眠步骤时提示你手动睡眠和唤醒 |
| `--sleep auto` | 由测试让电脑立即睡眠；你需要按键或开盖唤醒。部分 Windows 电脑（现代待机）可能不按预期睡眠 |
| `--sleep skip` | 不测睡眠（结果会记为未测） |
| `--switches 30` | 双账户切换次数 |
| `--gui-switches 10` | Windows 窗口轮流开关次数（0 = 不测） |
| `--seed <数字>` | 重放一次失败时用同一个随机种子 |
| `--out <文件夹>` | 结果放哪里，默认当前文件夹下的 `haven-r3-kit-<时间>` |
| `--dedicated-test-device` | 确认这是专用测试设备（默认位置有 Haven 资料时也继续，但不读取、不修改它们） |

**运行中你需要做的：**

1. 回答设备类型，并确认这是专用测试设备或新建的测试用户。
2. 两个窗口会先后打开，回答窗口里显示的账户名对不对；然后关闭这两个窗口。
3. 加了 `--with-vm` 时，按提示在每个账户的虚拟机里上传、下载一个测试文件，并在终端里打开一个测试链接（地址是 `example.invalid`，不会真的打开网页），回答链接在哪里打开。
4. 到睡眠步骤时，让电脑睡眠，至少 1 分钟后唤醒，回到窗口按回车。

**用时**：一般 30 到 60 分钟（Windows 窗口测试和升级回滚会更久）。中途不要关机、注销或关闭这个窗口。

## 结果

结束时屏幕上会显示每一项的结果，退出码：0 全部通过，1 有失败或错误，2 开始前就停止（例如校验不符、发现真实资料），3 有未测项。

结果文件夹里：

- `summary.json`：汇总。包括每项的 PASS / FAIL / SKIP / ERROR / 人工确认 次数，随机种子，系统名称、版本和内部版本号，CPU 架构，你声明的设备类型，安装包 SHA-256，程序报告的提交号，测试包版本，开始和结束时间，已知限制和未测项。
- `kit.log`：逐条过程日志。
- `perf/`：双账户切换的详细数据。

日志已经去掉了你的用户名、主目录、电脑名、令牌、Cookie、密码和网址里 `#` 后面的部分。**发回之前请自己再看一遍**，确认没有个人信息。

**请发回**：整个结果文件夹（`summary.json`、`kit.log`、`perf/`），以及你下载安装包的来源（哪次构建）。

## 已知限制

- 虚拟机里的文件通道（files.sock）、桌面会话总线、VNC 和 Claude Desktop 打开的链接，需要真的虚拟机和 Claude Desktop，本包只能引导你人工确认（`--with-vm`）。
- 后台任务用测试自己的定时写入代替，虚拟机里真实的 Claude 任务不在自动检查里。
- dd174c1 的中继恢复测试是源码里的 Go 测试，不能在安装好的程序上跑；这里用强行结束、重启、睡眠后的账户和进度检查代替。
- Mac 上打开的文件挡不住改名，所以日志占用用“已锁定”（`chflags uchg`）模拟；它连追加写入也挡住，比 Windows 的占用更严格。
- Windows 安装到临时文件夹（`/D=`），不是默认的 `%LOCALAPPDATA%\Programs\NativeCage`。
- 在 Windows Server 上跑的结果不能当作 Windows 11；在 Apple 芯片 Mac 上跑 Intel 安装包（Rosetta）不能当作 Intel Mac。
- 设备类型是你声明的；`summary.json` 会记录系统给出的虚拟化迹象，供核对。

## 给维护者

- `perf/` 是 `tests/r3-perf`（test/r3-perf-win-rerun @ 7794435）的原样副本；`perf/harness.mjs` 里的重放提示仍写 `tests/r3-perf/` 路径，在本包里用 `node kit.mjs --seed <种子>` 重放。
- 云端冒烟：`.github/workflows/r3-real-device-kit-smoke.yml`（推送到 `test/r3-real-device-kit*` 时运行）用 `--cloud-smoke` 在 windows-2025、macos-15、macos-15-intel 上跑本包。云端结果只说明测试包本身能运行，**不是真机结果**；睡眠和所有人工项记为“未测（云端无人值守）”。
- 开发自测：`node kit.mjs --dev-self-test --dev-backend <后端程序>` 可在任何系统（包括 Linux）上直接对一个后端程序跑各阶段，用来检查测试包自己的代码；结果标为 `DEV-SELFTEST`，不能用于验收。
- 改了任何文件后重新生成 `SHA256SUMS`：`find . -type f ! -name SHA256SUMS | sed 's|^\./||' | LC_ALL=C sort | xargs sha256sum > SHA256SUMS`
