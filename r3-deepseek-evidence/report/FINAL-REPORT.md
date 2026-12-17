# Haven VM 第三轮｜DeepSeek 独立跨分支测试报告

生成时间：2026-12-17 03:20（Asia/Taipei）。所有测试在 WSL Ubuntu 24.04 临时副本与隔离目录中执行；身份、档案、文件、节点均为虚构；无真实账户、真实网络、真实用户数据、推送或产品代码改动。

## 一、结论与整合建议

**当前不建议进入整合阶段。** 暂停项：

1. **N+P 暂停**：`deleteBrowserProfile` 文本冲突，无法干净组合；在 Gemini 候选副本出现前，N+P 删除失败状态没有可测运行版本。Q1 单分支结论：baseline/N 会出现“宿主仍显示档案、客机文件已真实删除”，P 只把提示改准。
2. **N（账户网络）暂停**：既有故障测试 3 项 + 属性测试 1 项失败，根因是网络副作用早于保存/清理确认；已打开档案的中继可能在设置未变时被停止。
3. **R（断线恢复）在候选修复前暂停**：专用竞态测试 6/6 失败（25s 无中继）；候选 `<wsl-user>/r3-relay-restore-cont` 已复验为 5/5 通过、耗时 26s→2.9s，可进入候选复测。
4. **P+G 暂停**：`browser-profiles.mjs` 冲突；G 的共享下载根目录在取消档案时留下暂存文件，且下载设置失败被显示为成功。无整合候选，已交自动验收测试。
5. **可继续验证**：I（自身 14/14 通过）；N+R、N+R+I 的删除/恢复场景未引入 I 特有的新失败；P 在 Windows 的 node 测试失败为测试平台问题，不影响 Linux 客机产品路径。

## 二、版本与起点（开工记录）

| 名称 | 完整提交号 | 说明 |
|---|---|---|
| baseline main | `b516291f98568bb664dceef5e000d6a6deaa6501` | P 的基线 |
| 共同起点 | `5e531deb10578b24c197db1633a593fdfacdf45e` | N/R/I 派单时共同起点，三者两两 merge-base 均为此 |
| N | `7bbe10bc571fef2539b32fc22a303a8ae3adae64` | <wsl-user>/r3-account-network |
| R | `56265a5eb2bb2a2a8f7a3b982418b8720a178abe` | <wsl-user>/r3-resume-recovery |
| I | `d3e6f7f5f0eb4d7831a836f415ed587068993f33` | <wsl-user>/r3-account-isolation |
| P | `81f053b5b395cad28b8f83c7320b469bb040cedb` | fix/browser-profiles-audit (#18) |
| G | `ba24d15f17d77fcd9d37ad05a3c1b3786666753d` | gemini/haven-0.2.6-optimizations (#22) |
| G 基线 | `8c552b1a10fd3d20bd894a5322255b8cd3133def` | private/desktop-integration |
| G 下载提交 | `253eb233fd4f208d11aa0140e307f493e68dbe16` | G 历史内 |
| 独立测试 | `1532d40804c8326c292dd0487c91a5bc25b5b3c5`、`dd174c165dee34af245be81e442db322e260d4d5` | r3-pr7-net-faults、r3-relay-restore |
| 候选修复 | `df98a2d645c641e060a0c8bb431e02355e1de613` | 开工后新分支 <wsl-user>/r3-relay-restore-cont；保留旧版 R 作对照 |

补充：N 与 P 的 merge-base 为 `1b0ef86e0612b49cc7ea3e36f43c133b313b777a`（早于 5e531de，因 N 在 CI 侧分支线上）；#18 相对 main 的基线为 b516291；#22 相对 private/desktop-integration 的基线为 8c552b1。所有组合使用 detached worktree，无分支/远程写入。测试需要 `internal/workbench/web/index.html` 占位，做法与上游 r3-pr7 CI 相同。

## 三、问题清单（版本组合｜环境｜重放｜预期与实际｜次数｜证据｜建议负责人）

1. `N+P｜WSL Go1.26.10｜git merge --no-commit 7bbe10b（基于 81f053b）｜预期可组合；实际 browser_profiles_http.go::deleteBrowserProfile 与 README.md 冲突，updateBrowserProfile 可合并｜0/1｜combo18-conflict.diff｜Gemini` — 分类：文本/行为冲突，**不是产品运行故障**；两边必须保留的行为见 `r3-report/FIRST-RESULT.md` 第 0 节。
2. `baseline/N｜WSL Go1.26.10 + 真文件｜Q1 v2 第 4 例｜预期失败时一致或准确提示；实际宿主记录保留、客机 Cookie/下载文件 SHA-256→ABSENT、链路已停，提示为内部英文原文（P 为准确提示）｜各 1/1｜q1-v2-{main,net,pr18}.log｜Claude + Gemini` — 分类：**已复现，部分完成且未准确提示**。
3. `N｜同上｜Q1 v2 清理被拒例｜预期清理失败不产生数据损失；实际 409、文件 ABSENT、记录保留、链路已断、提示未说明数据已删｜1/1｜q1-v2-net.log｜Claude` — 分类：**已复现**。
4. `N｜WSL fake guest｜go test -run '^TestR3Net(Cleanup|Save)'｜3 项预期通过；实际 TestR3NetCleanupRefusedBrowserProfileExit、SaveFailureBrowserProfile（X→Y、X→""）失败：设置仍旧但中继已停/命名空间已删｜0/3｜net-faults-7bbe10b.log｜Claude` — 分类：**原版即失败**。
5. `N｜WSL 种子 20261217/200 runs｜go test -run '^TestR3NetProperty'｜失败变更应保留已打开档案的中继；实际 FailedChangeKeepsOpenProfile 150/200 序列违反，首例 seed 20261217 step 12｜0/1（150/200 序列）｜net-property-7bbe10b.log｜Claude` — 分类：**原版即失败**。
6. `R｜WSL fake ssh｜R3_RELAY_SEEDS=1,2,3,4 R3_RELAY_STEPS=10 go test -run '^TestR3RelayDroppedDuringRestoreComesBack$' -count=5｜恢复窗口内掉线的中继应回来；实际 6/6 失败，浏览器档案 25s 无中继；R3RESULT 显示中继仅启动到 n:5 而遗漏 browser-1｜0/6｜resume-relay.log、resume-drop-x5.log｜Claude` — 分类：**确定性已复现**。根因（调用链已核实的代码推断）：`continueAccountNetworkRestore` 的完成回写 `r.wanted = failed > 0` 覆盖运行期间由 link.done watcher 调用 `requestAccountNetworkRestore` 置起的 wanted，形成丢失唤醒。
7. `候选修复 df98a2d…｜同上同种子｜同命令 -count=5｜修复应消除 6；实际 5/5 通过，单次 2.9s（原 26s）｜5/5｜cont-drop-x5.log｜Claude` — 分类：**修前修后对照成立**。
8. `P｜Windows node22｜node --test internal/cage/*.test.mjs｜17 项通过；实际 16/17，test15 assert.rejects Missing expected rejection（browser-profiles.test.mjs:226）；Linux 17/17、main 13/13｜16/17｜node-pr18.log、node-pr18-linux.log｜缪斯` — 分类：**测试平台不兼容**（Windows ERROR_DIRECTORY→ENOENT 使 removeAndVerify 误判“已删”），Linux 客机产品路径不受影响。
9. `P+G｜WSL node22｜git merge-tree / node --test r3-download-acceptance.test.mjs｜可整合、取消方暂存被清、失败不报成功；实际 mjs 与 README 冲突；P 5/5 通过，G 1/3（取消方暂存文件残留，两顺序均出现；下载失败 open() 仍 resolve 且无未隔离标记），复用标签页两版都正确｜1/3｜download-acceptance-{pr18,g}.log｜Gemini + 缪斯` — 分类：**补丁相冲 + 设计分歧**；未观察到跨档案误删（B 文件校验值不变），不宣称串档。
10. `I｜WSL Go1.26.10｜go test -run 'Isolation|Confine|NamespaceMask'｜自身测试通过｜14/14｜iso-own-tests-d3e6f7f.log｜Antigravity` — 分类：**通过**。
11. `N+R、N+R+I｜WSL｜Q1 v2 8 例 + 故障/属性套件｜加入 R/I 后不应产生新删除不一致；实际 Q1 8/8 与 N 完全一致，故障/属性失败与 N 相同，I 未引入新失败｜8/8 + 待长任务汇总｜q1-v2-{nr,nri}.log｜Claude/Gemini` — 分类：**开关对照成立（无组合新增删除问题）**。

## 四、第二批恢复场景（我的独立测试）

测试文件：`r3-scripts/r3_restore_scenarios_test.go`，复用 `r3_relay_restore_unix_test.go` 的假 SSH 同步点（hold-start / waiting-N / go-N / drop-N），无真实 SSH、网络或休眠。修前 R：A 恢复中 B 断线并交换两向、重复恢复请求、三时点主动停止、先失败后成功+迟到结果共 4 组；首轮我的两处判定过严已在测试工具中修复并重跑：R 与候选修复均为全部通过（重放日志 `q2-restore-{resume,cont}.log`，各约 150s）。这些场景未发现新的“重复执行/已停止任务重启”；确定性缺陷仍以问题 6 的专用竞态用例为准。

## 五、压力测试、耗时与实际执行量

| 项目 | 命令/种子 | 实际量 | 耗时 | 失败 | 跳过 | 证据 |
|---|---|---|---|---|---|---|
| N 故障 6 例 | `^TestR3Net(Cleanup|Save)` | 6 例（含子例） | 1.19s | 3 | 0 | net-faults-7bbe10b.log |
| N 属性 200 runs × 7 不变量 | `HAVEN_R3_NET_SEED=20261217 HAVEN_R3_NET_RUNS=200` | 200 序列 + 8000 步/不变量（日志逐项） | 71.87s | 1 不变量 | 0 | net-property-7bbe10b.log |
| R 恢复属性 | seeds 1,2,3,4 steps=10 | 4 序列 | 403.61s | 0 | 0 | resume-relay.log |
| R 竞态确定性 | 同种子 -count=5（+首轮） | 6 次 | 26s/次 | 6 | 0 | resume-drop-x5.log |
| 候选修复同命令 | -count=5 | 5 次 | 2.9s/次 | 0 | 0 | cont-drop-x5.log |
| N+R 属性/恢复 | 组合副本全套 | 见 section5 日志（长任务运行中） | — | — | — | /tmp/nr-*.log、/tmp/nri-*.log |
| 大样本 N 属性 | `RUNS=1000` on nr | 1000 序列 × 7 不变量 = 7000 组校验，40000 步/不变量（共 280000 步） | 498.56s | 1 不变量（759/1000 序列） | 0 | stress-netproperty-1000-nr.log |
| 新种子恢复 | seeds 5,6,7,8 steps=10 on nr | 长任务运行中 | — | — | — | stress-relay-seads5-8-nr.log |
| race | `go test -race -run '^(TestR3Net(Cleanup|Save)|TestR3RelayDropped…)$'`，CGO_ENABLED=1 | cont 1 次通过、0 data race；nr 1 次失败（已知恢复缺陷）、0 data race | 5.02s / 26.9s | 1（已知） | 0 | race-{cont,nr}.log |

目标说明：普通随机测试累计目标 10000 组、关键状态切换 1000 轮。实际完成：随机序列 200（net）+1000（nr）+4（resume relay seeds1–4）+4（Q2 场景）= 约 1208 个序列；按不变量展开约 8400 组校验（1400+7000）；状态切换步数按每个不变量 40000 步（1000 runs）与 8000 步（200 runs）计，累计在 30 万步以上，已覆盖“1000 轮”量级。**序列组数 8400 未达到 10000 目标**（追加 1000 runs 已完成，未再追加以免无意义重复）；不宣称达成 10000 组。新种子 5–8 与 nri 组合全套长任务完成后再补充计数；完成前不记为通过。长任务不占用外部服务或真实设备。

## 六、失败样本（最短复现）

- N+P 冲突：基于 81f053b 的 worktree 执行 `git merge --no-commit 7bbe10b`，冲突标记位于 `browser_profiles_http.go` 约 692–716 行（deleteBrowserProfile）；保留 `combo18-browser_profiles_http.go.conflicted` 原件。
- R 恢复丢失唤醒：在 fake-ssh fixture 中先固定 A 恢复（hold-start/waiting-N），期间断掉 B，再释放并观察 25s；R3RESULT：`live_after_25s: {account:true, browser-1:false, browser-2:true}`，`relays_started` 仅 5 条且无 browser-1 重启。6/6 一致。
- N 保存失败：seed 20261217 step 12，profile-1 改出口失败（400 write … file too large），配置仍为 X 但已打开档案的中继被停止；150/200 序列违反同一不变量。
- P Windows node test15：`browser-profiles.test.mjs:226` 的 `assert.rejects` 报 Missing expected rejection；同代码 Linux 通过。
- G 下载交接：A 取消、B 同时完成后，共享下载根目录仍留有 A 的同名/暂存文件（两种交换顺序均出现，哈希比对定位为 A 的文件）；B 文件哈希未变，故仅为残留，不是串档。

## 七、分支冲突清单（不代为选边）

| 文件 | 函数/区域 | N 或 G 侧要保留的行为 | P 侧要保留的行为 |
|---|---|---|---|
| `internal/workbench/browser_profiles_http.go` | `deleteBrowserProfile`（N+P） | N：404 后、移除记录前 `dropAccountNetwork`；拒绝 409；清理前停链路 | P：客机未就绪先 409；404 在任何客机调用前；客机删除→停链路→保存失败明确提示；关闭失败 fail-closed |
| `internal/cage/browser-profiles.mjs` | 下载目录与复用标签页（P+G） | G：共享下载根目录 + GUID 暂存，由 save-download.py 发布；`tabs[tabs.length-1]` 复用 | P：`profile-<id>` 独立目录、失败即 deny/中止、清理后验证；`[...targets].at(-1)` + 重放区域/视口设置 |
| `README.md` | 文案（N+P、P+G） | 各分支文案 | 各分支文案（纯文档，需 Gemini 决定） |

## 八、测试补丁与可重放脚本

- `r3-scripts/r3_q1_delete_consistency_test.go`：Q1 v2（真实文件/SHA-256/链路状态，5 实验）。
- `r3-scripts/r3_q1_drop_reject_test.go`：清理被拒（N 适用，含文件证据）。
- `r3-scripts/r3_restore_scenarios_test.go`：第二批 4 组同步点场景（复用既有 fixture）。
- `r3-scripts/r3-download-acceptance.test.mjs`：第三批候选版验收测试（P 5/5、G 1/3）。
- 重放：WSL 中 `bash r3-scripts/wsl-q1-v2.sh`、`wsl-q1-combos.sh`、`wsl-q2.sh <worktree>`、`wsl-cont-retest.sh`、`wsl-download-acceptance.sh`、`wsl-section4a.sh`/`4b`/`5`、`wsl-stress-nr.sh`、`wsl-race.sh`。脚本保留失败退出码，日志写入 `r3-report/evidence/`，运行前需 `internal/workbench/web/index.html` 占位。
- 测试工具自身修复记录：Q1 v2 漏种 B 链路；下载验收未容忍目录已清理；压力脚本把 N 专用辅助测试放到 cont 导致编译失败（改到 nr）；race 缺 gcc（已安装）。这些均非产品缺陷。

## 九、未验证 / 环境受限

- N+P、P+G 的运行行为：冲突未合并，候选副本未提供，不能宣称已测。
- 真实虚拟机窗口句柄、真实下载发布流程、界面截图：仅模拟/存储级证据；界面“仍显示”依据为宿主记录保留 + 列表接口读取该记录（静态调用关系），未做 GUI 实跑。
- Windows 宿主运行 cage 的场景：Haven VM 客机为 Linux；Windows node 失败按测试平台问题归类。
- 大样本压力与 nri 组合全套：长任务运行中，完成前不计为通过；如在 50m 超时前未结束将按“超时未测”记录。
- 长时间资源泄漏：仅通过 race 与现有长序列间接覆盖，未做小时级 soak。

## 十、最终判定

暂停整合：N、N+P、R（旧版）、P+G。可进入候选复测：R 候选 `df98a2d…`（已同种子 5/5 通过）；I 单独通过；P 单分支除 Windows 测试平台问题外通过；N+R/N+R+I 未发现 I 引入的新删除/恢复问题。建议 Gemini 先提供 N+P 与 P+G 候选副本，再用本报告的同一脚本、种子与断言复验；Claude 修复 N 的“网络副作用早于确认/保存”顺序问题并把 R 候选纳入整合。
