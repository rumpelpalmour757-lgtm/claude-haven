# R3 五类回归独立验收（regression-checks）

- 验收时间：2026-12-17 03:34–03:52（Asia/Taipei）。
- 仓库：`https://github.com/rumpelpalmour757-lgtm/<wsl-user>-haven`。
- 远端已 `git fetch origin --prune`；分支 HEAD 以本次 fetch 为准。
- 独立 detached worktree：`~/r3/ag-reg-stale`、`ag-reg-files`、`ag-reg-sleep`、`ag-reg-install`、`ag-reg-iso`、`ag-reg-repro`、`ag-reg-handoff`、`ag-reg-combo`；未触碰 lead 的 main/pr18/net/resume/iso/nr/nri/cont/g/gbase。
- 环境：WSL Ubuntu-24.04，Go 1.26.10（`/usr/local/go/bin`），Node v22.19.0（`~/node-v22.19.0-linux-x64/bin`），Python 3.12.3；Windows `pwsh` 仅做 PowerShell 静态解析。
- Go 测试前在每个相关 worktree 建 `internal/workbench/web/index.html` 占位（用户指定命令），未改产品逻辑。
- 所有用例只用虚构账户、`example.invalid`、合成 ID 与临时目录；未使用真实账户或凭据。
- 运行脚本不隐藏失败：`EXIT_A/B/C` 与原始 Go/TAP/unittest 输出均保留在日志。

## 0. 分支与 CI 快照

| 分支 | 本次 fetch 的完整提交号 | 备注 |
|---|---|---|
| `test/r3-pr7-stale-login-check` | `bd0b0d03aa8155d3b08de8ee5b672ca144c93dfb` | 顶端 `[no-identity]` 测试提交 |
| `test/r3-pr7-xmod-on-isolation` | `2521ea0ce0a6e5ca65f2fd92468a5dfc294c59df` | 顶端 `[no-identity]`；含 `d3e6f7f5f0eb4d7831a836f415ed587068993f33` 测试修正 |
| `test/r3-links-files-duet` | `a93099b806d4aff39a3bc6e3113f82d3dc604074` | links/files v2 测试 |
| `test/r3-handoff` | `0924cad414f2844d78c777aefb0e6c58f6a927ed` | 更正：不是 cfb8421；cfb8421 是 pr9-pr13-repro 的 HEAD |
| `test/r3-perf-stability` | `fb19957587b2c3dddb094e9e75dcd0aacaf68740` | full-scale baseline 提交，CI 仍 queued |
| `test/r3-pr9-pr13-repro` | `cfb84211d0d1905827c1ec99953af36a2691194c` | handoff v8 引用的表单/终端复测提交 |
| `test/r3-combo-1920` | `30fefd51c3499404b7c17cc668615f73932a3e38` | 三平台检查部分完成 |
| `test/r3-p0-legit-launch` | `cbaf8ed37b6cc54ee79636041e4f17e0e12e7f71` | 已跑，CI failure（测试复现失败） |
| `test/r3-p0-legit-launch-d3e6f7f` | `eee2cbfde2450115cf582c6231244f0b971ba551` | d3e6f7f 变体 |

- 共同基线：`f78fda62549717c3647dbcc5eac4aed5abccb045`。
- `gh pr list --state all`：相关 PR 为 #19/#20/#21 等草稿；这些 test/* 分支本身没有对应 PR。
- CI 原文保留在 `evidence/regression/gh-runs.txt`、`gh-jobs.txt`、`logs/gh-job-*.log`：
  - stale login 最新 `49878420915` queued；cross-module `49874812629` / `49874806615` 检查时仍 `in_progress`，已完成 Linux/Windows job 为 failure（复现失败），macOS-intel job 卡住。
  - perf full-scale `49858106719` queued；此前 `49855492638` linux smoke 每 chunk 3 窗口、passed=3/failed=0，不是 100 次 full-scale baseline。
  - combo `49880925078` 部分完成、macOS job queued。
  - P0 legit launch `49884973590` / `49884979494` 三平台 completed/failure，日志证明测试实际执行且每轮有 6 条 item6 子用例失败。
- 结论：不能把 queued/in_progress 的 CI 记为通过；本报告的“通过/失败”只指本地实际执行的用例或已完成 CI job。

## 1. 五类逐项验收表

| 类别 | 分支完整提交号 | 环境 | 重放命令 | 预期与实际 | 执行数/失败数/跳过数 | 证据 | 负责人 |
|---|---|---|---|---|---|---|---|
| (a) 旧登录状态 | `bd0b0d03aa8155d3b08de8ee5b672ca144c93dfb`；交叉模块 `2521ea0ce0a6e5ca65f2fd92468a5dfc294c59df` | WSL Ubuntu 24.04；Go 1.26.10；PR7 runs=20、X runs=50；另有 GitHub Actions 已完成 Linux/Windows job | `bash r3-report/evidence/regression/run-stale.sh`；`go test ./internal/workbench/ -run '^TestR3(Late\|Real\|Seed\|Property\|ReconnectAfterOwnLogin\|NoIdentity)' -count=1 -v`；`HAVEN_R3_X_RUNS=50 go test ... -run '^TestR3CrossModule(Detectors\|Property)$'` | 预期：旧检查不覆盖新状态、删除账号后不应无身份启动。实际：本地仍复现：7 个顶层失败、32 个子用例失败；`TestR3SeedMinimize` 为工具用例，按设计 skip；Python 客端 launcher 3/3 OK。CI 中 cross-module job 为 failure，最新标记运行未结束。 | Go 顶层 8 pass / 7 fail / 1 skip；子用例 349 pass / 32 fail / 0 skip；Python 3/3；耗时 113s | `logs/local-stale-login.log`、`logs/local-results.csv`、`logs/gh-job-stale-seeds-linux.log`、`source-snapshots/stale/...` | regression-checks |
| (b) 文件与剪贴板归属 | `a93099b806d4aff39a3bc6e3113f82d3dc604074` | WSL Ubuntu 24.04；Go 1.26.10；Node v22.19.0 | `bash r3-report/evidence/regression/run-files.sh`；`go test ./internal/clipboardfiles/ -count=1 -v`；`(cd ui && node --test src/desktop-file-routing.test.mjs src/shared-clipboard.test.mjs)`；`bash -n tests/r3-links-files/*.sh` | 预期：归属校验、双向控制字符拒绝、剪贴板/文件切换不串账户。实际：Go 16 顶层通过、1 个子进程 fixture 按设计 skip；Node 36/36 通过；shell/Python 语法 OK。完整 guest harness 未运行：无 KVM、非 root。 | Go 顶层 16 pass / 0 fail / 1 fixture skip；Node 36 pass / 0 fail / 0 skip；静态语法 4 项 OK；耗时 6s | `logs/local-files-clipboard.log`、`source-snapshots/files/...`、`assertion-review.txt` | regression-checks |
| (c) 睡眠唤醒/后台任务 | `fb19957587b2c3dddb094e9e75dcd0aacaf68740` | WSL Ubuntu 24.04；Node v22.19.0 | `bash r3-report/evidence/regression/run-sleep.sh`；`(cd ui && node --test src/idle/controller.test.mjs src/idle/policy.test.mjs src/idle/regression.test.mjs src/idle-view.test.mjs)`；`node --test scripts/vm-idle/qemu.test.mjs` | 预期：暂停提议、确认、唤醒与 QMP 心跳不串、不重复。实际：Node idle 52/52、qemu 单元测试 8/8、语法检查 OK；但 `Q3-b [keep] ... 10000 ms is unknown` 把已知边界行为固定为期望，不能据此判 I10 已修。QEMU/KVM 不存在，真实 VM 暂停/整机睡眠未跑；full-scale 100 次基线 CI 仍 queued。 | Node 60 pass / 0 fail / 0 skip（52+8）；静态语法 2 项 OK；耗时 27s | `logs/local-sleep-wake.log`、`source-snapshots/sleep/ui/src/idle/regression.test.mjs:97`、`source-snapshots/sleep/scripts/vm-idle/qemu.test.mjs:19`、`gh-runs.txt` | regression-checks |
| (d) 双用户安装回滚 | `cbaf8ed37b6cc54ee79636041e4f17e0e12e7f71`；相关脚本同 HEAD | WSL Ubuntu 24.04 跑 Go；Windows `pwsh` 只做静态解析 | `bash r3-report/evidence/regression/run-install.sh`；`go test ./internal/workbench/ -run '^TestUpdater\|^TestUpdate' -count=1 -v`；PowerShell Parser.ParseFile | 预期：更新助手 5 分钟时限生效、回滚后登记版本正确、测试脚本读输出有上限。实际：Go updater 17 项通过；PowerShell 0 语法错误；但 `UpdateInstaller.cs:98-99,163` 仍把取消令牌交给 `Console.In.ReadLineAsync`，`test-windows-update-flow.ps1:347,363` 仍为无时限 `ReadToEnd/ReadLine`。真实双标准用户安装/回滚环境受限，不能判通过。 | Go 顶层 3 pass / 0 fail / 0 skip；子用例 14 pass / 0 fail / 0 skip；静态解析 2 文件 0 错误；耗时 71s | `logs/local-install-rollback.log`、`source-snapshots/install/scripts/test-windows-update-flow.ps1:347,363`、`source-snapshots/install/desktop/windows/UpdateInstaller.cs:98,163`、handoff `:396-441` | regression-checks |
| (e) 账户隔离补测 | `2521ea0ce0a6e5ca65f2fd92468a5dfc294c59df`（含 `d3e6f7f5f0eb4d7831a836f415ed587068993f33`）；P0 变体 `eee2cbfde2450115cf582c6231244f0b971ba551`；表单复测 `cfb84211d0d1905827c1ec99953af36a2691194c` | WSL Ubuntu 24.04；Go 1.26.10；Node v22.19.0 | `bash r3-report/evidence/regression/run-iso.sh`；`bash r3-report/evidence/regression/run-repro.sh`；`go test ./internal/workbench/ -run '^Test(AccountConfine\|...\|R3CrossModuleDetectors)$'` | 预期：账户命令/桌面只访问本账户资源，表单不串账户。实际：账户隔离 Go 17 顶层通过、75 子用例通过；`d3e6f7f` 把误判断言改窄为只查 helper 参数，属收紧非放宽。跨模块属性 50 seed 中仍报 `no-identity-launch` 1 seed、`stale-result` 1 seed；cfb8421 表单逻辑测试仍有 10/12、5/21、3/6 失败。完整 guest namespace/root 用例未跑。 | 顶层 17 pass / 1 fail（跨模块属性父测试）/ 0 skip；子用例 75 pass / 0 fail；Node 21 pass / 18 fail / 0 skip（12+6+21）；耗时 99s + 1s | `logs/local-account-isolation.log`、`logs/local-login-forms.log`、`source-snapshots/iso/internal/workbench/account_confine_test.go:61-100`、`assertion-review.txt:71-89` | regression-checks |

## 2. 断言与“是否真的运行”核查

### 2.1 用例数 > 0、无缺依赖、无静默跳过

- 每个本地脚本记录 `GO/NODE/PYTHON` 版本、commit、START/END/ELAPSED、以及每个命令的 `EXIT_*`。
- Go/TAP/unittest 原始输出均保留；失败用例没有被 `|| true` 吞掉，父命令退出码为 1。
- 观察到的 skip 共两类，均已在表格记录：
  1. `TestR3SeedMinimize`：日志写明 `set HAVEN_R3_PR7_MINIMIZE=1 to recompute the shortest orders`，是重算工具入口，不是验收断言。
  2. `TestCacheProducerFixture`：`ownership_test.go:159: subprocess fixture`，是子进程夹具。
- `ui/node_modules` 在 worktree 中不存在，但本次运行的 Node 逻辑测试未依赖 jsdom，均实际执行通过；需要 jsdom 的 `render-forms.mjs` / `render-lock-screen.mjs` 因 `R3_JSDOM` 未配置，未运行，不记为通过。

### 2.2 断言是否放宽

- `assertion-review.txt` 记录关键提交 stat 与差异：
  - stale/xmod 顶端提交只新增测试文件与 workflow（各 368 insertions），未删改既有断言。
  - `d3e6f7f` 对 `TestSharedNetworkAccountCommandIsConfined` 的修改从“全命令Contains `--desktop`”改为“只检查 helper 参数段”，是修复测试误判、收紧定位，不是放宽产品要求。
  - `cfb8421` 相对 `1492548` 只有新增 README/判定脚本/渲染场景/T4-T6，共 198 insertions，旧用例未改。
  - links/files 顶端只扩展 v2 测试脚本，未改判定标准。
- 未发现为了通过而删除 `t.Fatal`/`assert` 或把预期改为当前错误行为的情况；但休眠 `Q3-b [keep]` 与 `R3-LF-8` 的“仅记录”属于把已知问题保留在测试命名/记录中，不能当作已修。

### 2.3 已有修复只复核补测

- 未重复 lead 已做的 main/pr18/net/resume/iso/nr/nri/cont/g/gbase 同版本同输入同环境检查。
- 对 `d3e6f7f` 只复核其测试误判修正（本地 `TestSharedNetworkAccountCommandIsConfined` 通过），未重跑他人同环境全量。
- 对 `cfb8421` 只补固定 seed=5、1 run 的本地逻辑测试，用于确认用例确实运行且断言未放宽；不替代其云端 11/11 页面场景结论。

## 3. 各类别详细证据与文件行号

### (a) 旧登录状态

- 主证据：`logs/local-stale-login.log`。
- 关键失败：
  - `TestR3NoIdentityLaunchAfterDelete`：账号删除后登录目录为其他环境主人 A / 陌生 C 时，启动命令仍为普通 `<wsl-user>`，无 `ACCOUNT_SUBJECT`，尽管默认登录检查已报身份冲突（见 source-snapshots/stale/internal/workbench/ 下该测试文件 106–121 行）。
  - `TestR3NoIdentityTerminalAfterDelete`：新终端启动前缀为 `["<wsl-user>"]`，会话记录 account 为空（见同目录该测试文件 168–202 行）。
  - `TestR3SeedReplay` 12/12 子用例失败，`20261217` 真实冲突后 A 仍显示可用；`20261300` 最新检查确认 A 后仍显示 changed（见同目录种子重放测试文件 372–443 行）。
  - 跨模块 50 seed：`SUMMARY class=no-identity-launch seeds=1`、`class=stale-result seeds=1`。
- 对照通过：`TestR3SeedReplayControl` 6/6；guest launcher Python 3/3；cross-module detectors 10/10。
- CI 证据：`logs/gh-job-stale-seeds-linux.log` 显示 deterministic/property/seeds 实际执行并有大量 FAIL，非空跑；`gh-runs.txt`/`gh-jobs.txt` 显示最新运行仍排队或 in_progress。

### (b) 文件与剪贴板归属

- 主证据：`logs/local-files-clipboard.log`。
- Go `internal/clipboardfiles`：双向控制字符拒绝、Windows 重写名拒绝、cache ownership/recovery 等 16 顶层通过；`TestR3RecordUncoveredInvisibleCharacters` 通过但明确记录 U+200B/U+200C/U+200D/U+FEFF/U+2028/U+2029/U+0085/U+00AD/U+180E/U+3164/U+2800/U+FE0F 仍被接受（`zz_r3_names_property_test.go:78-81`），属于已知范围外风险。
- Node 36/36：覆盖桌面归属、显式同意、剪贴板 revision/ACK、切账户/锁屏/断连取消 native 写等。
- 完整 links/files harness（`tests/r3-links-files/run-all-v2.sh` 等）只做 `bash -n` / `py_compile`，未执行场景：当前 WSL `KVM_PRESENT=no`、uid=1000、非 root，无法建立 guest users/netns/systemd/VNC。真虚拟机、真 systemd 单元、真 Chromium 窗口均未测。

### (c) 睡眠唤醒/后台任务

- 主证据：`logs/local-sleep-wake.log`。
- `ui/src/idle/regression.test.mjs:97`：`Q3-b [keep] the 10 s deadline: 9999 ms is accepted, 10000 ms is unknown` 通过；这固定了 handoff `R3-HIST-I10`（`:658-664`）指出的边界不一致，不能判为修复。
- QMP 单元测试只覆盖 `parseBeat`、`monitor`、`bounded` 与 5 类拒绝场景（`qemu.test.mjs:19-61`），未启动 QEMU，未验证真实暂停/恢复。
- `KVM_PRESENT=no`、`QEMU=MISSING`；整机睡眠、长时间暂停、真机唤醒均环境受限。
- `fb19957` full-scale 100 start/exit + 100 switches + 100 window opens 的 CI run `49858106719` 仍 queued；已完成 run `49855492638` 只有 smoke-loop 每 chunk 3 窗口，不能替代 full-scale 结果。

### (d) 双用户安装回滚

- 主证据：`logs/local-install-rollback.log`、PowerShell parser 输出（0 errors）。
- Go updater 17 项通过，但它们是 stop/handoff/ticket 逻辑，不覆盖 Windows 安装器、卸载登记、NSIS helper 或双用户 SID 属主。
- 静态审查确认未修复项：
  - `UpdateInstaller.cs:98-99` 5 分钟 `CancellationTokenSource` 传给 `Console.In.ReadLineAsync`；`:163` READY 后再次 `ReadLineAsync(inputTimeout.Token)`。handoff `:396-408` 记录真实 Windows runner 上 390 秒仍不退出。
  - `test-windows-update-flow.ps1:347` 无时限 `ReadToEnd`；`:363` 无时限 `ReadLine`；`WaitForExit(120000)` 在它们之后，无法生效（handoff `R3-514-H1`, `:410-419`）。
  - handoff `R3-514-F5`（`:429-441`）记录回滚后 `DisplayVersion` 仍为 0.1.8；本环境无 Windows installer artifact，`INSTALLER_ARTIFACT=MISSING`。
- 环境受限：无 Windows、无管理员权限、无真实两个标准用户、无产品安装包；不写“通过”。

### (e) 账户隔离补测

- 主证据：`logs/local-account-isolation.log`、`logs/local-login-forms.log`。
- `TestSharedNetworkAccountCommandIsConfined`、`TestRoutedAccountCommandIsConfined` 与 11 个桌面隔离测试通过；`TestWrapOfflineAccountNamespacePaths` 5 个子用例、`TestClassifyAccountProbeError` 10 个子用例通过。
- `d3e6f7f` 断言修正见 `assertion-review.txt:71-89`：只检查 `exec python3 -I -c "$account_confine" ` 与 ` -- ` 之间的参数，避免把帮助文本里的 `[--desktop ID]` 当参数。判为测试修正，不是放宽。
- 跨模块属性仍发现 `no-identity-launch` 与 `stale-result` 各 1 seed；这与账户隔离修复无关，但说明端到端身份状态仍有问题。
- `cfb8421` 本地补测：
  - `r3-lock-failure-kinds.test.mjs` 12 tests / 2 pass / 10 fail / 0 skip。
  - `r3-terminal-reconnect-end.test.mjs` 6 tests / 3 pass / 3 fail / 0 skip（T1/T3/T6 失败）。
  - `r3-lock-save-failure.test.mjs` seed=5、1 run：21 tests / 16 pass / 5 fail / 0 skip。
  - 失败与 handoff 记录的未修 #13/#9 状态一致；#19/#20 的修复不在该测试分支产品代码中，不能据此否定其云端复测，也不能把 cfb8421 判为修复通过。
- 完整 guest namespace/root、真实 systemd、真实桌面切换未跑；R3-LF-9 晚启动桌面运行目录可读可连在 handoff 中标为 d3e6f7f 仍在（`:213-224`），本次未独立真机复测。

## 4. 未测项与剩余风险

1. CI 排队风险：stale 最新、xmod 最新、perf full-scale、combo 的 macOS/部分 job 在检查时仍 queued/in_progress；不得根据 workflow YAML 存在就判通过。
2. 旧登录状态未修：无身份启动/新终端、种子 20261217 状态错误、跨模块 stale-result 均本地复现；P0 legit launch 测试也显示 item6 失败。
3. 休眠边界未修：`10000 ms => unknown` 被 `[keep]` 固化；真实整机睡眠/QEMU/KVM 全未测。
4. 安装回滚未修/未测：S6 5 分钟时限、测试脚本无时限读、DisplayVersion 回滚登记三项在代码中仍存在；真实双用户 Windows 未测。
5. 文件/剪贴板 guest harness 未执行：无 root/KVM/systemd/VNC/真实 Chromium；R3-LF-9、LF-5、LF-6、LF-7 的真机影响未独立确认。
6. 不可见字符范围外风险：U+200B 等 12 类字符仍被接受，测试仅记录不判失败；是否拒绝需产品方决定。
7. 表单/终端真实页面未测：jsdom 未配置，render-forms/render-lock-screen 未跑；cfb8421 只做了无 jsdom 的逻辑测试。
8. 断言保护：关键测试断言未被放宽；`d3e6f7f` 为收紧。后续若 Code 修 #13/#19/#7，必须用同一套用例在新完整提交号上复测，旧结论不沿用。

## 5. 证据文件索引

- `evidence/regression/branch-inventory.txt`、`branch-targeted.txt`：分支/提交/差异清单。
- `evidence/regression/assertion-review.txt`：断言与测试提交差异。
- `evidence/regression/gh-runs.txt`、`gh-jobs.txt`、`logs/gh-job-*.log`：GitHub Actions 查询与下载日志。
- `evidence/regression/run-*.sh`：本地最小独立重放脚本（只写证据与 web stub，不改产品代码）。
- `evidence/regression/logs/local-*.log`：本地实际执行日志。
- `evidence/regression/logs/local-results.csv`、`log-counts.csv`：执行/失败/跳过计数与耗时。
- `evidence/regression/source-snapshots/`：从各 detached worktree 复制的关键测试与产品代码快照，供行号引用。
