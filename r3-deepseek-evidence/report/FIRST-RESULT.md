# 第一份结果：N+P 删除失败后，档案记录 / 实际文件 / 连接各是什么状态

采样时间：2026-12-17 02:00–03:05（Asia/Taipei）。全部为虚构档案 A/B、临时目录、假客机；无真实账户、无真实文件、无密钥。

## 0. 先回答首要问题（N+P）

**N+P 无法干净组合，因此没有可运行的 N+P 删除状态可测。** 合并 `7bbe10b` 到 `81f053b` 在 `internal/workbench/browser_profiles_http.go::deleteBrowserProfile`（约 692–716 行）与 `README.md` 冲突；`updateBrowserProfile` 可自动合并。按任务规定，未选边覆盖，交 Gemini 出候选副本。

- N 侧必须保留：`guestProfileReady` 不适用（N 无此门槛）；404 后、移除记录前调用 `dropAccountNetwork(ctx,id)`（VM 可用时），拒绝则返回 409“无法移除该浏览器环境的专属网络，请重新连接环境或先停止环境，再删除”；`stopAccountNetworkLink(id)` 在清理前执行；客机档案数据由 `/profile-delete` 删除。
- P 侧必须保留：客机未就绪时 409 拒绝删除（防止只删宿主记录）；404 在任何客机调用之前；确认记录存在后才调用 `/profile-delete`；保存失败提示“客机数据已清除，但宿主档案保存失败，请重试删除”；客机 `remove()` 对关闭失败 fail-closed 且对已删档案重试幂等；列表展示 Cookie 保存/下载隔离状态。
- 冲突本身是文本/行为编排冲突，**不是产品运行故障**；合并前不得宣称 N+P 的运行结果。
- 证据：`r3-report/evidence/combo18-conflict.diff`、`r3-report/evidence/combo18-markers.txt`（WSL `/tmp/r3-evidence/` 副本），合并输出 `COMBO18_MERGE_CONFLICT`。

## 1. 各版本单独实测（文件级证据）

环境：WSL Ubuntu 24.04 / Go 1.26.10，模拟客机 HTTP 传输 + **真实临时文件**作为“虚拟机数据”，宿主档案为真实 JSON 文件，专属链路为真实 `accountNetworkLink` 对象。保存失败注入：档案目录用符号链接（`load` 可读、`EnsurePrivateDir` 拒绝链接目录）；另有既有测试以 RLIMIT_FSIZE 注入“磁盘写满”。脚本：`r3-scripts/wsl-q1-v2.sh`；测试文件：`r3-scripts/r3_q1_delete_consistency_test.go` / `r3_q1_drop_reject_test.go`。重放：在对应 worktree 中 `go test ./internal/workbench/ -count=1 -v -run TestR3Q1`（先按 CI 方式建立 `internal/workbench/web/index.html` 占位）。

| 版本组合和完整提交号 | 环境 | 最短重放命令和种子 | 预期与实际 | 发生次数和总次数 | 证据 | 建议负责人 |
|---|---|---|---|---|---|---|
| baseline `b516291f98568bb664dceef5e000d6a6deaa6501` | Linux/WSL，模拟客机+真文件 | Q1 v2 第 4 个用例（`r3-scripts/r3_q1_delete_consistency_test.go`） | 预期：失败时两边一致或准确提示。实际：**宿主记录 A 保留（界面数据源仍列出 A）、客机侧档案 A 的 Cookie 文件与下载目录文件已被真实删除（SHA-256 树摘要→ABSENT）、A 链路已停**；响应 400 `private storage must be a real directory`（内部英文原文，未告知数据已删）；B 记录/文件哈希/链路不变；重启后 A 仍在列表、文件仍不存在 | 1/1 | `evidence/q1-v2-main.log`、`q1-v2-results.jsonl` | Claude（保存原子性/提示）；Gemini 整合 |
| N `7bbe10bc571fef2539b32fc22a303a8ae3adae64` | 同上 | `... -run 'TestR3Q1DeleteConnectionCleanupRejected\|TestR3Q1DeleteSaveFailsAfterGuestWipe'` | 清理被拒：409“无法移除该浏览器环境的专属网络，请重新连接环境或先停止环境，再删除”；**A 文件已真实删除、宿主记录仍在（界面仍显示）、A 链路已断**；提示未说明数据已删。保存失败：400 内部原文 + 同一不一致状态。B 三项均不变；重启后仍不一致 | 2/2（两实验各 1/1） | `evidence/q1-v2-net.log` | Claude：N 分支删除顺序（客机删除在清理/保存之前） |
| N `7bbe10bc...` | 同上 | `... -run TestR3Q1UpdateConnectionCleanupRejectedKeepsSettings` | 预期：提示“暂未更改出口”则设置和连接都不变。实际：设置/文件确实未改（备注仍为旧值、出口仍为 X），但 **A 的专属链路已断**（`dropAccountNetwork` 先删本地链路再问客机，问失败后不回滚）；B 不变。409 提示与实际连接状态冲突 | 1/1 | `evidence/q1-v2-net.log`；既有 `TestR3NetCleanupRefusedBrowserProfileExit` 亦失败 | Claude |
| P `81f053b5b395cad28b8f83c7320b469bb040cedb` | 同上 | Q1 v2 第 4 个用例（同上测试文件） | 不一致**状态仍存在**（记录 A 保留、文件 ABSENT、链路已停），但响应明确为“客机数据已清除，但宿主档案保存失败，请重试删除”；重试成功且 B 不变 | 1/1 | `evidence/q1-v2-pr18.log` | 缪斯：提示已修复；底层原子性仍需整合层处理 |
| N/P/baseline | 同上 | `... -run 'TestR3Q1DeleteGuestRefusesWindowClose\|TestR3Q1DeleteReplyLostAfterWipe\|TestR3Q1DeleteSaveFailThenRetryClears'` | 拒绝关闭窗口：操作完全未生效（记录/文件/链路均原样），400 提示；客机删完但回复丢失：客机文件 ABSENT、记录保留、400；解除故障后重试：删除完成、B 不变、客机调用 2 次（幂等） | 各 1/1（3 版本 ×3 实验 = 9/9） | 三个 `q1-v2-*.log` | — |

**结论（第一批）**：会出现“电脑端显示档案仍然存在、虚拟机内容却已删除”。在 baseline 与 N 上属于**部分完成且未准确提示**；P 把提示改准，但没有消除这个状态窗口。N+P 的合并态未知，须等 Gemini 候选副本后用同一脚本复验。重试经实测不扩大损失（客机 `closeLocked` 对已删档案直接返回，重试幂等）。

**尚未覆盖（明确标注）**：真实虚拟机内的窗口句柄状态未测（假客机只记录真实文件与 HTTP 调用）；界面渲染层未实跑，界面“仍显示”的依据是宿主档案记录保留 + 列表接口从该记录读取（存储级证据 + 静态调用关系），不是截图。

## 2. 顺带复现的早期失败（首批发现，已交）

- R `56265a5eb2bb2a2a8f7a3b982418b8720a178abe`：`TestR3RelayDroppedDuringRestoreComesBack` 失败 6/6（首次 + `-count=5`），每次约 26s，浏览器档案 B 的中继在恢复窗口内掉线后 25s 仍无中继（monitor 每 1s）。固定种子/同步点重放：`R3_RELAY_SEEDS=1,2,3,4 R3_RELAY_STEPS=10 go test -run '^TestR3RelayDroppedDuringRestoreComesBack$' -count=5`。根因（代码推断，调用链已核实）：`continueAccountNetworkRestore` 完成回写 `r.wanted = failed > 0`，会覆盖运行在恢复期间由 `requestAccountNetworkRestore` 置起的 wanted（丢失唤醒）。证据：`evidence/resume-relay.log`、`resume-drop-x5.log`（WSL `/tmp/`）。建议 Claude 修。
- N：`TestR3NetCleanupRefusedBrowserProfileExit`、`TestR3NetSaveFailureBrowserProfile`（X→Y、X→""）、`TestR3NetPropertyFailedChangeKeepsOpenProfile`（150/200 序列）失败——保存/清理失败时已打开档案的中继被停、命名空间被删而设置仍旧；证据 `evidence/net-faults-7bbe10b.log`、`net-property-7bbe10b.log`。建议 Claude 修。
- #18 node 测试 `ProfileBrowser surfaces cookie save and wipe failures and unisolated downloads` 在 Windows 失败 1/17（`assert.rejects` Missing expected rejection，`browser-profiles.test.mjs:226`），Linux 17/17 通过，main 基线 13/13 通过：Windows 下 `fs.rm(force)`/`access` 把“父路径为普通文件”映射为 ENOENT，`removeAndVerify` 误判为已删。guest 实际运行在 Linux，产品路径不受影响；属测试平台不兼容（若将来宿主运行该模块则是潜在缺陷）。证据 `node-pr18.log`（Windows）、`node-pr18-linux.log`。建议缪斯给测试加平台条件或修正守卫的 Windows 判定。

后续仍在跑：N+R、N+R+I 组合测试与大样本压力；N+P 候选副本待 Gemini 提供；#22 下载兼容批次待做。
