# Haven R3 + 浏览器档案修复｜独立验收报告（等待 GPT 独立审核）

2026-12-17 03:45（Asia/Taipei）。范围：22 个未合并 PR 的版本核对与依赖分析；重点 #18/#22 下载冲突、#13/#19 账户锁定、#20/#21 与 Claude R3 分支；五类回归复核；测试质量核查。全部在隔离 WSL/Windows 临时副本执行，虚构账户与脱敏资料；未改产品代码、未推送/合并/发布。

## 0. 判定摘要

- **#18 已更新**：开工快照 81f053b → 最新 `a421fcd`，新增提交只改 cage JS/测试；以最新提交复核：Q1 6/6、node 21/21、下载验收 5/5 均通过；与 N 仍在 `browser_profiles_http.go`/README 冲突，与 G 仍在 `browser-profiles.mjs`/README 冲突。
- **#22 G**：下载验收 1/3（取消方暂存文件残留、下载失败被报成功；两种交换顺序均复现，但**未观察到跨档案误删**）；与 P 补丁相冲，需 Gemini 候选。
- **N 分支**：账户网络副作用早于保存/清理确认，既有故障测试 3 项与属性测试 1 类失败；属原版即失败，需 Claude 修。
- **R 分支**：恢复丢失唤醒确定性失败 6/6；候选修复 `<wsl-user>/r3-relay-restore-cont` 同命令同种子 5/5 通过（26s→2.9s）。
- **测试质量重要发现**：N+R/N+R+I 的 relay 属性测试 4/4 失败是**测试工具误报**——N 把 SSH 转发目标从 `/n-<节点>` 改为 bridge `127.0.0.1:<端口>`，测试正则仍按旧格式解析，导致节点字段为空并每步 75s 超时。已用最小探针打印真实命令行确证；长跑已主动中止，不能据此判定产品故障。
- 并行核查项（#13/#19、#20/#21、五类回归）结果见第 3、4 节，待各组回收后定稿。

## 1. 版本核对与依赖

完整 22 个 PR 的头分支/提交号/base 见 `r3-report/pr-inventory.md`（由 `gh pr list --json ...` 实测）。关键依赖：
- #19 base = `<wsl-user>/ui-lock-cover`（#13 head）→ #19 堆叠在 #13 上；
- #20 base = `<wsl-user>/r3-resume-recovery`（R）；
- #21 base = `<wsl-user>/r3-account-isolation`（I）；
- #18 base = main，#22 base = private/desktop-integration；
- R 的后续修复分支 `<wsl-user>/r3-relay-restore-cont` = `df98a2d645c641e060a0c8bb431e02355e1de613`（新分支，旧版 R 保留对照）。

## 1b. 22 个 PR 的互相覆盖 / 重复修改机械核查

方法：对每个 head 与其自身 base 取 `git diff --name-only`，汇总“同一文件被多个 PR 触及”，再对真实重叠对做 `git merge-tree --write-tree --name-only`；原始清单在 `r3-report/evidence/pr-filemap/pr-*-files.txt`，逐对结果在 `merge-*.txt`。

- 基线假象：PR1–PR14 多数都显示 `README.md`、`internal/appupdate/catalog/{catalog.go,nativecage_test.go}` 变更——它们共享 base `8c552b1` 且包含同一段上游提交，属共同血缘，不是各自独立重写，不记为冲突。
- **PR10 vs PR13：14 个 `ui/src/locales/*.json` 内容冲突**（am/ar/be/es/fa/fr/ko/my/prs/ps/ru/so/ti/zh-TW，冲突标记约第 3844–3854 行）：M5 可信密钥文案与 #13 锁定提示文案落在同一翻译键区域；合并须保留两套键的并集，不能选边丢翻译。证据 `evidence/pr-filemap/merge-10-13.txt`、`markers-13-10-*.txt`。
- **PR4 / PR5 vs PR22：`desktop/windows/UpdateInstaller.cs` 冲突**（PR22+4 标记 343–354 行；PR22+5 标记 349–360 行）：PR4 保留严格 SID 属主校验、PR5 回滚只停当前账号程序且保留同名备份、PR22 安装器加固与未签名安装器拦截，三者行为必须同时保留；交 Gemini。证据 `merge-4-22.txt`、`merge-5-22.txt`、`markers-22-4-UpdateInstaller.cs.txt`、`markers-22-5-UpdateInstaller.cs.txt`。
- 合并干净的对：PR4+5、PR9+22、PR6+11、PR6+22、PR2+6、**PR13+19**（#19 以 #13 为 base，叠加无冲突）。
- 其他重叠需关注但自动合并干净：`ui/src/account.jsx`（PR10/13/19）、`internal/workbench/account.go`（PR9/22）、`internal/cage/browser-agent.mjs`（PR6/22）、`internal/workbench/account_network.go`（PR6/11）、`scripts/ci-windows-build.ps1`（PR14/22）。

## 2. 重点组合：#18 与 #22（最新提交）

| 项 | 提交号 | 环境 | 重放 | 结果 | 证据 |
|---|---|---|---|---|---|
| #18 最新 | `a421fcdaa614ea175b962c5482bed61ef794e7c1` | WSL Go1.26.10 / node22 | Q1 v2；`node --test internal/cage/browser-profiles.test.mjs internal/cage/browser-cookies.test.mjs`；下载验收 | Q1 6/6、node 21/21、验收 5/5；保存失败仍为“记录保留+客机文件真实删除”，提示准确 | `evidence/q1-v2-pr18new.log`、`node-pr18new-linux.log`、`download-acceptance-pr18new.log` |
| #22 | `ba24d15f17d77fcd9d37ad05a3c1b3786666753d` | WSL node22 | 同一验收测试 | 3 项中 1 项通过：取消方暂存文件残留（两顺序）、下载设置失败 open() 仍 resolve 且无未隔离标记；复用标签页正确；B 文件校验值不变 | `evidence/download-acceptance-g.log` |
| #18+#22 | 上述两号 | WSL | `git merge-tree --write-tree --name-only a421fcd ba24d15` | CONFLICT：`internal/cage/browser-profiles.mjs`、`README.md`；无整合候选，不代选边 | `evidence/merge-new18-g.txt` |

涉及文件与行号：`internal/cage/browser-profiles.mjs` 约 170 行（复用标签页选择）与约 203 行（下载目录：P=`downloadBase/profile-<id>` + fail-closed；G=共享 `downloadBase` + GUID 暂存）；`internal/workbench/browser_profiles_http.go::deleteBrowserProfile` 约 677–710 行（N vs P 冲突）；`internal/cage/browser-profiles.test.mjs:226`（Windows 测试平台失败点）。

## 3. #13 与 #19 账户锁定关系（pr13-pr19 组已交回）

结论：**通过**。#19 以 #13 head 为 base 是正确叠加；无覆盖、无重复实现、无产品逻辑回退；#19 修复了 #13 把 401/423 都当 `setAccount(null)` 的遗漏。提交：base=`8c552b1a10fd3d20bd894a5322255b8cd3133def`、#13=`7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f`、#19=`0a9f2a3d609cd27f724a75d500eb4ce5c84e4707`（父 = #13 head）。`git merge-tree --write-tree base #19` exit 0 无冲突；`git diff --check` 两方 exit 0。

| 项 | 文件与行号（#19 head） | 重放 | 结果 |
|---|---|---|---|
| 叠加/重复修改 | 仅改 `ui/src/account-lock.mjs`、`account-lock.test.mjs`、`ui/src/account.jsx`（#13 已改文件的子集）；测试仅新增 59 行无删除；#13 的 13 个 locale 与 account-operation.test.mjs 原样保留 | diff/stat + merge-tree | 通过 |
| 锁定 UI 与状态重读 | `ui/src/account-lock.mjs:22-33`（lockedView）、43-52（状态重读/epoch）、215-219（cover） | 静态审查 + 定向测试 | 通过 |
| 表单清空与作用域 | `account-lock.mjs:71-81`；`ui/src/account.jsx:130-134,189-255(246-249 清密码),330-398(342-348 清状态),446-454,530-568(549-556 startedScope)` | 静态审查 + 定向测试 | 通过 |
| 401/423 分离 | `ui/src/account-lock.mjs:183-212,276-295` | 独立最小行为测试（虚构账户） | 通过：423 unlocked→locked 只 epoch++/invalidate，重复 423 scope 稳定；401 清会话 |
| 测试执行 | `ui/src/account-lock.test.mjs:347-404`（#19 新增 2 例） | WSL Node22 定向脚本 | #13 47/47、#19 49/49、独立行为 1/1；0 fail、0 skip；614/632/436 ms |

无 Go 差异（两 PR 仅改 ui/）。证据：`r3-report/evidence/pr13-pr19/acceptance-report.md`、`pr13.targeted.tap`、`pr19.targeted.tap`、`independent-pr19-behavior.tap`、`base-merge-pr19.merge-tree.txt`、`commit-metadata.txt`。剩余风险：未做 GUI/E2E 运行时验证；#19 对 account.jsx 有 327 行增量重构，建议 UI 负责人做真实界面冒烟；多语言目录仅代码测试覆盖。建议负责人：#13 Claude、#19 rumpelpalmour757-lgtm；按 base→#13→#19 顺序集成。

## 4. #20/#21 与 R3 分支（pr20-pr21 组已交回）

结论：**兼容，无文本冲突；实际运行的定向测试全通过**。提交：#20=`68b1e3eddab9f609652a4194727e7076ca79adc9`（base R=56265a5…）、#21=`725d8febb345224f141dc175485d8d67dc81438e`（base I=d3e6f7f…）；cont=`df98a2d…` 仅作组合输入，未视为已合并。

| 项 | 文件与行号 | 重放 | 结果 | 证据 |
|---|---|---|---|---|
| #20 终端重连二次校验 | `ui/src/terminal-stream.mjs:47-57`（timer 回调第53行二次查 visible/ended）；测试 `ui/src/terminal-stream.test.mjs:1-10,364-403` | `node --test ~/r3/ag20/ui/src/terminal-stream.test.mjs`；同样在最终组合树 | 10/10 pass、0 fail、0 skip，单分支164.7ms、组合116.7ms | `evidence/pr20-pr21/node-pr20.log`、`node-finalcombo.log` |
| #21 账户归属回归（仅测试） | `internal/workbench/r3_account_scope_regression_test.go:10,13-313`（2 函数，无产品改动） | `go test ./internal/workbench -run '^TestR3(DefaultAccount|IndependentDesktop)ScopeOwnershipStartupAndWrongIdentityRejection$' -count=1 -v` | I 基 2/2、I+N+cont 2/2、全量组合 2/2；0 fail/0 skip | `evidence/pr20-pr21/go-pr21.log`、`go-p21comb.log`、`go-finalcombo.log` |
| 组合 relay | R/N/cont/I 并存 | `go test ./internal/workbench -run 'TestAccountRelay|TestAttachRestoresRelays' -count=1 -v` | 4/4 pass、0 fail/0 skip | `evidence/pr20-pr21/go-relay-finalcombo.log` |

merge-tree 对 PR20+cont、PR20+N、PR21+cont、PR21+N、PR20+PR21、三组/四组组合均 exit 0 无冲突（`evidence/pr20-pr21/merge-*.txt`）。静态审查未运行项：无独立测试直接注入“timer 存活但 visible=false”（公开 setVisible(false) 会取消 timer，风险低）；Linux root 命名空间与 Python confinement 全量 CI 未跑。需人工保留的重叠行为：`account_network.go` 同时保留 R 的非预期退出恢复请求、N 的 exit 清理/dropAccountNetwork、I 的 confinement scope；`account_network_recovery.go` 保留 R 恢复器 + cont 的 round/backoff 修正。建议负责人：#20 UI 终端流 owner、#21/I owner、R/N/cont owner。

## 5. 五类回归复核（regression-checks 组已交回）

提交号更正：`test/r3-handoff` 最新为 `0924cad414f2844d78c777aefb0e6c58f6a927ed`；`cfb84211d0d1905827c1ec99953af36a2691194c` 属于 `test/r3-pr9-pr13-repro`。

| 类别 | 分支完整提交号 | 环境 | 预期与实际 | 执行数/失败数/跳过数 | 结论 | 证据 |
|---|---|---|---|---|---|---|
| 旧登录状态 | `bd0b0d03aa8155d3b08de8ee5b672ca144c93dfb`；交叉 `2521ea0ce0a6e5ca65f2fd92468a5dfc294c59df` | WSL Go1.26.10；PR7 runs=20、X runs=50；CI 日志只读 | 预期旧检查覆盖新状态；实际无身份 launch/terminal 各 2 例失败，种子重放 12/12 失败，50 seed 中 no-identity-launch 与 stale-result 各 1 seed | Go 顶层 8/7/1（skip 为工具入口）；子用例 349 pass/32 fail/0 skip；Python 3/3；113s | **未修复，失败**；CI queued 不判通过 | `evidence/regression/logs/local-stale-login.log`、`gh-runs.txt` |
| 文件与剪贴板归属 | `a93099b806d4aff39a3bc6e3113f82d3dc604074` | WSL Go/Node；guest harness 无 KVM/root | 代码级归属、双向控制字符、剪贴板 revision/ACK 通过；完整 guest harness 未跑 | Go 16/0/1（fixture skip）；Node 36/36/0；语法 4 项；6s | **代码级通过；端到端环境受限** | `evidence/regression/logs/local-files-clipboard.log` |
| 睡眠唤醒/后台任务 | `fb19957587b2c3dddb094e9e75dcd0aacaf68740` | WSL Node22；无 KVM/QEMU | idle/QMP 单元通过；`Q3-b [keep] 10000 ms is unknown` 固化 I10；full-scale CI queued | Node 60/0/0；语法 2 项；27s | **代码级通过；真实睡眠未测，I10 未修** | `evidence/regression/logs/local-sleep-wake.log` |
| 双用户安装回滚 | `cbaf8ed37b6cc54ee79636041e4f17e0e12e7f71` | WSL Go；Windows 仅静态解析；无真实安装器/管理员 | updater Go 单元通过；静态发现 `UpdateInstaller.cs:98-99,163` 仍无时限读输出、`test-windows-update-flow.ps1:347,363` 无时限；DisplayVersion 回滚登记未测 | Go 3/0/0，子用例 14 pass；静态解析 0 错误；71s | **环境受限，不判通过** | `evidence/regression/logs/local-install-rollback.log` |
| 账户隔离补测 | `2521ea0...`（含 I=d3e6f7f）；P0 `eee2cbfde2450115cf582c6231244f0b971ba551`；`cfb8421...` | WSL Go/Node；无 guest namespace/root | 隔离 Go 通过；d3e6f7f 属断言收紧非放宽；跨模块属性仍有 stale/no-identity；cfb8421 表单逻辑大量失败 | 隔离 Go 17/1（跨模块父测试）/0，子用例 75 pass；Node 21/18/0；99s+1s | **隔离单元通过；端到端/表单未通过** | `evidence/regression/logs/local-account-isolation.log`、`local-login-forms.log` |

核查点：断言未放宽（stale/xmod 顶端只新增测试，d3e6f7f 收紧 `--desktop` 检查，cfb8421 相对 1492548 新增 198 行）；两类 skip 均为工具/夹具入口并已记录；排队 CI 未当通过；真实安装/睡眠/QEMU/root 均列环境受限。完整报告见 `evidence/regression/REPORT.md`、`assertion-review.txt`。

## 6. 测试质量与工具修复

- 已核对实际命中用例数：Go 故障 6 例、属性 200×7 与 1000×7 不变量、node main13/#18旧17/#18新21/G13、Q1 6–8 例、Q2 4 组、PR 自身测试 I14；零用例/编译失败均记为失败或未测，未记通过。
- 放宽断言核查：产品与既有测试断言未改；我的测试工具三处误判已修正并记录（Q1 漏种 B 链路、下载验收未容忍已清理目录、Q2 把在途启动当重启）；`F18` 为既有 relay 属性工具与 N 新命令格式不兼容，已用探针确证。
- 长任务中止说明：N+R/N+R+I 的 relay 属性在 75s/步的空节点误报下继续跑无意义，明确中止并记录“测试工具误报，非产品故障；未在该组合上取得有效属性结论”。

## 7. 剩余风险与未测项

- N+P、P+G 运行行为：补丁冲突，候选未提供；静态冲突清单已交，不宣称已测。
- 真实 VM 窗口/真机安装回滚/真实休眠唤醒：隔离环境无真实设备与管理员安装条件，按环境受限处理；仅模拟层与脚本静态审查。
- 大规模压力：序列组数约 8400，未达 10000 目标；不宣称达标。
- 等待 GPT 审核后，如收到候选修复，使用同一脚本/种子/判定标准复测并附修前修后对照。
