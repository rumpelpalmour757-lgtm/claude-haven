# joint-c 独立验收报告（第二批：连接恢复、迟到结果、主动停止）

负责人：joint-c  
提交基线：N=7bbe10bc571fef2539b32fc22a303a8ae3adae64；R=56265a5eb2bb2a2a8f7a3b982418b8720a178abe；N+R（本地 detached 合并）=9ef4e11c946ac7e9cb3b5289421e14b66ac3c4a8；N+R+I（本地 detached 合并）=27412c1371eb0a5a1d0d9bad2296cc4619204764；cont=df98a2d645c641e060a0c8bb431e02355e1de613。  
测试来源：net=1532d40804c8326c292dd0487c91a5bc25b5b3c5；relay=dd174c165dee34af245be81e442db322e260d4d5；同步点场景=lead 提供的 `r3_restore_scenarios_test.go`。  
证据根目录：`r3-joint\evidence\C\`（本会话落盘为 `r3-report/evidence/joint-c`）。  
约束遵守：产品代码只读；仅在 detached worktree 内做本地组合合并；未 push、未合并远端分支；身份/节点/路径均为虚构测试数据。

## 环境与口径

- Ubuntu 24.04；`/usr/local/go/bin/go version go1.26.10 linux/amd64`；`PATH=/usr/local/go/bin:...`。
- 每组合独立 detached worktree：`~/r3/jc-n`、`jc-r`、`jc-nr`、`jc-nri`、`jc-cont`（补测用 `jc-nrelay`）。
- Web 占位：`internal/workbench/web/index.html`，内容为 `<!doctype html><title>joint-c web stub</title>`。
- 测试均为模拟 guest（fake ssh），无真实 VM、真实网络、真实账户或机器睡眠。
- 所有既有命令均保留原参数：`-count=1 -v -run ...`；另加 `-timeout 60m` 防止挂死。
- 为让 net 测试在 R/cont 上编译，从 N 复制测试辅助文件 `internal/workbench/account_network_unix_test.go`；未改产品代码。
- 旧 relay 属性测试正则 `/n-([0-9a-f]{24})\b` 与 N 系列 bridge 转发不兼容，已在测试副本中修正为「节点为空时跳过节点断言」；原误报日志与探针证据均保留。

## 逐项表（预期 vs 实际）

计数口径：`RUN` 为 `=== RUN` 行数（含子测试），`PASS/FAIL` 为 `--- PASS/FAIL` 行数；次数均为 `-count=1`。

| 完整提交号 | 环境 | 命令 / 种子 / 顺序 | 预期与实际 | 次数 | RUN / PASS / FAIL / SKIP | 日志 | 负责人 |
|---|---|---|---|---|---|---|---|
| N `7bbe10bc571fef2539b32fc22a303a8ae3adae64` | jc-n，Linux/Go1.26.10 | `go test ./internal/workbench/ -count=1 -v -run '^TestR3Net(Cleanup|Save)'` | 预期净故障全过；实际 4 过 2 败：`CleanupRefusedBrowserProfileExit`、`SaveFailureBrowserProfile` 中已打开 profile 的中继被停 | 1 | 12 / 4 / 2 / 0 | `jc-n-net-cleanup-save-v2.log` | joint-c |
| N | jc-n | `HAVEN_R3_NET_SEED=20261217 HAVEN_R3_NET_RUNS=200 ... -run '^TestR3NetProperty'` | 预期 7 属性全过；实际 6 过 1 败：`failed-change-keeps-open-profile` 150/200 序列失败，首例 seed 20261217 step 12 改出口失败后中继被停 | 1 | 207 / 6 / 1 / 0 | `jc-n-net-property-200-v2.log` | joint-c |
| R `56265a5eb2bb2a2a8f7a3b982418b8720a178abe` | jc-r | 同上 cleanup/save | 实际 6/6 顶层失败（含 `PendingLogin`、`BrowserProfileDelete`、`BoundAccount/delete` 等），因 R 缺 N 的 account-network 修复 | 1 | 12 / 0 / 6 / 0 | `jc-r-net-cleanup-save-v2.log` | joint-c |
| R | jc-r | 同上 property | 实际 4 过 3 败：`RelayOnConfiguredExit`、`NoNamespaceWithoutExit`(140/200)、`Recovers`(199/200) | 1 | 207 / 4 / 3 / 0 | `jc-r-net-property-200-v2.log` | joint-c |
| N+R `9ef4e11c946ac7e9cb3b5289421e14b66ac3c4a8` | jc-nr | 同上 cleanup/save | 与 N 完全一致：4 过 2 败，未因组合新增失败 | 1 | 12 / 4 / 2 / 0 | `jc-nr-net-cleanup-save-v2.log` | joint-c |
| N+R | jc-nr | 同上 property | 与 N 完全一致：6 过 1 败（`failed-change-keeps-open-profile`） | 1 | 207 / 6 / 1 / 0 | `jc-nr-net-property-200-v2.log` | joint-c |
| N+R+I `27412c1371eb0a5a1d0d9bad2296cc4619204764` | jc-nri | 同上 cleanup/save | 与 N+R 完全一致：4 过 2 败，I 未引入新失败 | 1 | 12 / 4 / 2 / 0 | `jc-nri-net-cleanup-save-v2.log` | joint-c |
| N+R+I | jc-nri | 同上 property | 与 N+R 完全一致：6 过 1 败 | 1 | 207 / 6 / 1 / 0 | `jc-nri-net-property-200-v2.log` | joint-c |
| cont `df98a2d645c641e060a0c8bb431e02355e1de613` | jc-cont | 同上 cleanup/save | 与 R 一致：6/6 败（候选修复不覆盖 account-network 净故障） | 1 | 12 / 0 / 6 / 0 | `jc-cont-net-cleanup-save-v2.log` | joint-c |
| cont | jc-cont | 同上 property | 与 R 一致：4 过 3 败 | 1 | 207 / 4 / 3 / 0 | `jc-cont-net-property-200-v2.log` | joint-c |
| R `56265a5eb2bb2a2a8f7a3b982418b8720a178abe` | jc-r，测试正则已修正 | `R3_RELAY_SEEDS=1,2,3,4 R3_RELAY_STEPS=10 go test ... -run '^TestR3Relay'` | 预期修前失败；实际 `DroppedDuringRestoreComesBack` FAIL：browser-1 25s 无中继；4 个 property seed 全过但慢（slowest 64.98s） | 1 | 6 / 1 / 1 / 0（497s） | `jc-r-relay-existing-v2.log` | joint-c |
| cont `df98a2d645c641e060a0c8bb431e02355e1de613` | jc-cont，同命令同种子 | 同上 relay | 预期修后通过；实际 2/2 顶层通过：browser-1 以 n6 恢复，25s 后 A/B/C 全 live；4 seed 全过，slowest 4.02s | 1 | 6 / 2 / 0 / 0（74s） | `jc-cont-relay-existing-t.log` | joint-c |
| N+R | jc-nr，测试正则已修正 | `-run '^TestR3RelayDroppedDuringRestoreComesBack$'` | 预期同 R 修前失败；实际 FAIL，browser-1 未恢复 | 1 | 1 / 0 / 1 / 0（30s） | `jc-nr-relay-dropped-only.log` | joint-c |
| N+R+I | jc-nri，同命令 | 同上 dropped-only | 与 N+R 同败，I 未引入新失败 | 1 | 1 / 0 / 1 / 0（29s） | `jc-nri-relay-dropped-only.log` | joint-c |
| N+R | jc-nr，测试正则已修正 | `R3_RELAY_SEEDS=1 ... -run '^TestR3RelayRestorePropertySequences/seed-1$'` | 预期工具误报消失；实际 PASS，problems=null | 1 | 2 / 1 / 0 / 0（21s） | `jc-nr-relay-property-seed1.log` | joint-c |
| N+R+I | jc-nri，同命令 | 同上 seed-1 | PASS，与 N+R 相同 | 1 | 2 / 1 / 0 / 0（21s） | `jc-nri-relay-property-seed1.log` | joint-c |
| R | jc-r | `-run '^TestR3Q2'` | 预期四场景通过；实际 4/4 顶层、9 RUN 全过 | 1 | 9 / 4 / 0 / 0（152s） | `jc-r-lead-scenarios-t.log` | joint-c |
| N+R | jc-nr | `-run '^TestR3Q2'` | 同上，全过 | 1 | 9 / 4 / 0 / 0（153s） | `jc-nr-lead-scenarios-t.log` | joint-c |
| N+R+I | jc-nri | `-run '^TestR3Q2'` | 同上，全过；I 未引入新失败 | 1 | 9 / 4 / 0 / 0（152s） | `jc-nri-lead-scenarios-t.log` | joint-c |
| cont | jc-cont | `-run '^TestR3Q2'` | 同上，全过；候选修复无 Q2 回归 | 1 | 9 / 4 / 0 / 0（151s） | `jc-cont-lead-scenarios-t.log` | joint-c |
| N | jc-nrelay | `-run '^TestR3Relay'`（仅证明能力缺口） | 预期无法运行：N 无 restore 产品 API；实际 build failed（0 RUN），非产品故障，属环境/基线能力不足 | 1 | 0 / 0 / 0 / 0（6s） | `jc-nrelay-relay-existing.log` | joint-c |

## 最早出错组合与分类

1. **最早出错（既有基线）**：N 本身在 net 净故障上已有 3 个失败（2 个 cleanup/save、1 个 property），见 `jc-n-net-cleanup-save-v2.log`、`jc-n-net-property-200-v2.log`。这不是 R/I/组合引入。
2. **恢复能力最早出错**：R 基线在 `TestR3RelayDroppedDuringRestoreComesBack` 已失败；N+R、N+R+I 同败，故不是组合后才出现，也不是 I 引入。
3. **组合后/I 新增失败**：本轮未发现。N 与 N+R、N+R+I 的 net 计数完全一致；R 与 N+R 的 dropped 结果一致；Q2 四组合全过。
4. **测试工具误报**：旧 relay 属性正则 `/n-([0-9a-f]{24})\b` 在含 N bridge 的组合中把节点解析为空并触发 `relays through , owner now uses Y`，每步 settle 75s。探针 `jc-nr-bridge-probe.log` 显示真实 fake-ssh 参数为 `--route-id <id>`、host bridge `-R /tmp/socket-...:127.0.0.1:<port>`、`--stdin-auth`，没有 `/n-<24hex>`；因此归类为测试工具误报。修正测试副本后 seed-1 PASS（见上表）。
5. **环境不足**：N 缺 `restore`/`requestAccountNetworkRestore`/`continueAccountNetworkRestore`，restore 测试无法编译（见 `jc-nrelay-relay-existing.log`）；这是基线能力差异，不计产品故障。

## 候选修复前后对照（同命令、同种子 1,2,3,4 / steps 10）

| 项目 | 修前 R `56265a5eb2bb2a2a8f7a3b982418b8720a178abe` | 修后 cont `df98a2d645c641e060a0c8bb431e02355e1de613` |
|---|---|---|
| `DroppedDuringRestoreComesBack` | FAIL；25s 后 `{account:true,browser-1:false,browser-2:true}`；仅启动 n1..n5 | PASS（3.10s）；n6 恢复 browser-1；25s 后 `{account:true,browser-1:true,browser-2:true}` |
| Relay property seed 1-4 | 4/4 PASS；总 497s；seed-3 slowest 64.98s | 4/4 PASS；总 74s；slowest 4.02s |
| Q2 四场景（A/B 交换、重复请求、三时点停止、先失败后成功+迟到） | 4/4 PASS（152s） | 4/4 PASS（151s） |
| 结论 | 修前存在恢复遗漏与长退避 | 候选修复使断线中继重新回来并显著缩短退避；未引入 Q2 回归 |

## 三个关键调用的核对

- `ensureAccountNetwork`：Q2 fixture 对 A/B 各调用一次，返回 nil（否则测试会 Fatal）；R3RESULT 显示初始 `live` 同时含 A、B。Relay dropped 测试对 account/browser-1/browser-2 各调用一次；cont 25s 后三者全 live，R/N+R 中 browser-1 缺失。
- `requestAccountNetworkRestore`：Q2 重复请求场景中第一次恢复被 hold 时再调用一次；cont 日志显示 A 仅多启动 n3（before=1, after=2），最终 `live` 恰为 A+B。三个停止时点注入迟到 request 后，最终 `live` 仅剩 B，A 未重启；R/N+R/cont Q2 均通过。
- `continueAccountNetworkRestore`：Q2 由 `r3Monitor` 每 1s 调用，property 每 5s 调用。修前 R/N+R 在 dropped 场景中虽有监视调用，browser-1 25s 未恢复；修后 cont 约 3s 恢复。Property seed 1-4 在 R/cont 均 PASS；bridge 组合 seed-1 在测试工具修正后 PASS。

## 未测项

- 未执行 100/1000 个不同种子的新增压力（按 lead 指示优先交付可靠结果；原长跑因已知正则误报/75s 每步被中止）。已测种子仅 relay 1,2,3,4 / steps 10，以及 bridge 组合 seed-1 sanity。
- 条件分支 `I`、`N+I`、`R+I` 未单独运行：N+R+I 在 net、dropped、Q2、property seed-1 上均未显示 I 新增失败，故未触发补测条件。
- 未在 N+R 上跑完整修正后 `^TestR3Relay` 四种子长序列；仅跑 dropped-only 与 seed-1 sanity，避免重复长跑。
- 未做真实 VM/真实 SSH/真实网络、Windows/macOS、`-race`、1000 种子扩展。
- 旧候选/旧 R 的短标签仅作历史对照，本会话以 lead 给定的最新完整提交号为验收对象。

## 证据文件索引

均位于 `r3-joint\evidence\C\`（`r3-report/evidence/joint-c`）：

- 汇总：`matrix-summary.tsv`（首轮，含工具误报证据）、`matrix-summary-v2.tsv`、`targeted-summary.tsv`、`final-checks-summary.tsv`。
- 关键日志：`jc-nrelay-relay-existing.log`（bridge 探针/误报与 restore 能力缺口）、`jc-r-relay-existing-v2.log`（修前）、`jc-cont-relay-existing-t.log`（修后）、`jc-{r,nr,nri,cont}-lead-scenarios-t.log`（Q2）、`jc-{n,r,nr,nri,cont}-net-*.log`（net 矩阵）、`jc-{nr,nri}-relay-dropped-only.log`（组合 dropped）。
