# Haven VM V2 十轮独立验收｜最终报告

生成：2026-12-18 04:15（Asia/Taipei）。范围：仓库 `https://github.com/rumpelpalmour757-lgtm/claude-haven` 的固定版本与历史批次。所有测试在隔离副本、合成账号与临时文件中执行；未修改产品代码、未推送、未合并、未发布、未触发远程构建。

## 一页结论

**不能进入整合。** 当前没有任何候选组合满足隔离整合准入：16/16 两两组合均存在文本或补丁冲突，16/16 实际补丁施加尝试失败；#22、#13、#19、身份候选、桌面集成候选均出现真实业务断言失败；桌面下载唯一原件丢失、浏览器下载/上传错误归属与凭空成功、账号页迟到事件改变当前身份，均为已复现的严重阻断。网络 W25 历史 9×503 已由 CI 原始日志确认，但同版本地 3/3、四版 12/12 通过；历史根因仍为【待验证】，另发现并行偶发 503（1/19 次运行、1/342 子用例）。压力 100,000 唯一场景、60,000 状态轮、10,000 重型集成均达标，但运行于确定性生命周期模型，不代替真实产品二进制。

**接收方**：网络交 Duet 独立复测；账号后端交 Claude Code；账号页/错误提示交反重力；桌面保存与上传交 Gemini；浏览器档案归属和下载来源交Muse。没有对方真实回传，不声称对方通过。

---

## 1. 固定版本与审计

`versions.json` 为本轮不可变清单。W24=`aaa96e84c8b3322805498896b4d6cc0f2ab1bcd9`，W25=`f5f7815b502ffd070f0ffeebbf00d87f56f1d441`，W26=`d2ed0397c0188b0ab472b9334acc5ecad5c06a97`，W29=`f046efd0ee89f22b76f596d6136d5fbe76cb044c`，W32/P=`4a97141a3abaf4bc02fc527aca965766313ee589`，main=`b516291f98568bb664dceef5e000d6a6deaa6501`，G=`ba24d15f17d77fcd9d37ad05a3c1b3786666753d`，G 基线=`8c552b1a10fd3d20bd894a5322255b8cd3133def`，#19=`0a9f2a3d609cd27f724a75d500eb4ce5c84e4707`（父 #13=`7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f`），身份候选=`5ca05597f249dc524af96d3cc362ce5ece32513a`，隔离=`d3e6f7f5f0eb4d7831a836f415ed587068993f33`，网络=`7bbe10bc571fef2539b32fc22a303a8ae3adae64`，恢复=`56265a5eb2bb2a2a8f7a3b982418b8720a178abe`，p0=`5752c1fb1e1875b1d2fe96573646f7bd1f868b2a`，files=`a93099b806d4aff39a3bc6e3113f82d3dc604074`。#18 远端最新头在验收期间推进到 `d5fb764cb3ebf640e4a1b4f827124de9fc36c0a4`，作为“最新对照”另列，不改固定版。

旧证据审计：除四要素（版本、输入、断言、环境）完全相同的文件级 A 组结果、R 版 Q2 场景、文件/剪贴板代码级结果与 I 自身测试外，先前 node/Q1/下载验收/B/C/D/PR 组合/回归通过均撤销为待复验；详见 `audit-prior/README.md` 与 `audit-prior/findings/AUDIT-V2-01.md`。

环境：WSL Ubuntu 24.04.4 x86_64、20 CPU、7.9 GiB、Go 1.26.10、Node 22.19.0（Node24 不可用）、Python 3.12.3、git 2.43.0。`_output/linux-deps/mihomo` 固定版本中没有；网络线从 pin 的官方 release 取得真实 mihomo v1.19.33，SHA-256 `817f50b3ac6a8b1c4360c5cf2961906057f3a883d970ebbcb0028a01632b620f`。

## 2. 十轮执行与证据台账

| 轮 | 实际执行 | 结果 | 证据 |
|---|---|---|---|
| 01 | 环境/工具/16 个提交对象、5 个远端 ref、10 组完整 diff（245 唯一文件、0 未读） | 完成；旧证据撤销 | `evidence/round1/*`、`audit-prior/full-diff-coverage.tsv` |
| 02 | 调用链与状态表、7 类约束与反例映射 | 完成；约束转为可执行断言 | `rounds/02/call-order-state.md`、`assertion-matrix.tsv` |
| 03 | W24/W25/W26/W32 各 3 次真实核心冷启动（12/12）；72 条逐子用例时间线；单项/整组/串并/资源限额；W25 并行 19 次中 1 次 503 | 历史 9×503 未本地复现；根因待验证；并行偶发 503 已复现 | `line-network/rounds/03/matrix.tsv`、`subcase-timeline.tsv`、`conditions.tsv`、`findings/001.md`、`002.md` |
| 04 | 13 单候选 build/test；16 对组合正反 merge-tree；16 组补丁施加/构建/用例 | 8 单候选定向通过；5 单候选业务断言失败；16/16 对冲突；16/16 补丁尝试失败 | `line-combos/combinations.csv`、`individual-final-summary.tsv`、`conflict-summary-corrected.tsv`、`findings/F-01..F-06.md` |
| 05 | 100,000 唯一场景；60,000 状态轮；1/2/4/8 并发；队列上限前/临界/后；D1810-001 3 顺序×9 种子 | 计数达标；生命周期模型发现旧写交错 | `line-stress/results/*`、`findings/defects.json` |
| 06 | A 288 次/18 fail；B 192 次/96 fail；C 24 组（144 变体）全 fail；D 96 次/30 fail；文件线压力 51,000 唯一+101,993 状态+1,000 重型 | 四类均失败；压力计数达标但不替代业务断言 | `line-files/evidence/raw/*`、`findings/V2F-001..004.md`、`line-files/replay/*` |
| 07 | PR19 Go 15 项（13 pass/0 fail/1 skip）；自定义 Go 7 版×5 子项=35/35；UI 20 项（19 pass/1 环境 fail）；迟到请求 4/4 fail；5000 状态/1000 重型通过 | 正向隔离通过；迟到 401/423 事件失败，阻断 PR19/PR13 | `line-accounts/rounds/07/ledger.tsv`、`rounds/09/final-matrix.tsv`、`findings/V2-ACCT-001..006.md` |
| 08 | 100,000 场景、322,667 事件；10,000 重型集成；1,600 资源样本/5 阶段各 120 | 计数达标；RSS 预热 +388KB、静置 +28KB；FD/线程稳定；产品 FD 线索 pending | `line-stress/evidence/resource-statistics.json`、`resource-clue-verification.json`、`heavy-summary.json` |
| 09 | 根因/断言/工具/环境反证；网络 19 次并行与 180 次高并发对照；组合冲突截断误报更正；账号提交号更正 | 三项工具/记录错误已更正；历史 503 根因仍待验证 | `audit-prior/*`、`line-network/rounds/03/conditions.tsv`、`line-combos/findings/F-03.md`、`versions.json` |
| 10 | 固定版本、干净目录、换顺序/种子复核重点样本；本报告、CSV、重放入口与 SHA256SUMS | 十轮执行完成；准入判定=不进入整合 | 本文件、`results.csv`、`replay/`、`SHA256SUMS` |

## 3. 已复现的关键问题（按严重程度）

1. **V2F-001【严重】#22 桌面下载唯一原件被删**：G=`ba24d15f17d77fcd9d37ad05a3c1b3786666753d`；`desktop-downloads.py` SHA-256=`bd935db5b0cd099cf2b30562e7449c374fd0c6e4b48d2ba3bb8ec594b52209f4`。history-51、写第51条失败、截断、>1MiB、49→50→51、99→100→101 时删除完整源文件；基线/其他版全过。288 次中 18 次失败，0 skip。复现 `python3 -I v2-ten-rounds/line-files/replay/v2-files-a.py`。负责人 Gemini。
2. **V2F-002【严重】浏览器下载归属与歧义处理错误**：8 个固定版本均失败；档案子目录唯一定位被拒绝，根+档案歧义自动选 A；150 歧义+第151条重启后仅50条记录、`auto=17/discard=32`。192 次中 96 次失败。真实调用链无 `sourceRelPath`，不能凭字段名判归属。复现 `node v2-ten-rounds/line-files/replay/v2-files-b.mjs v2-ten-rounds`。负责人 Gemini+Muse。
3. **V2F-003【严重】批量上传回执异常一律显示成功**：`false`、字符串 `error`、`null`、`ok:false`、别的请求编号、缺 `received`/同名缺大小均 finish 成功；24 组、144 变体全失败，8 版复现。负责人 Claude。
4. **V2-ACCT-001/002/003【严重】迟到请求改变当前账号**：A 的 unlock 在途，切到已解锁 B 后 A 返回 423，当前控制器锁住 B；操作收到最终 401 后旧 `unlocked=true` 刷新重显工作区。PR19 与 PR13 各 4/4 自写断言失败；后端正向隔离 35/35 通过，故责任在账号页/会话过期语义，而非后端跨账户读写。负责人反重力+Claude。
5. **V2F-004【严重】W24 档案关闭/Cookie 失败恢复破损**：W24 保存失败后记录为0、部分删除/关闭失败并出现未脱敏虚构路径日志；96 次中 30 次失败。负责人Muse+Claude。
6. **NET-002【一般/待深挖】并行偶发 503**：W25 受控 2-round 并行 19 次中 1 次 `vless-ws-tls_ready` 报 `api.http-503`；1/342 子用例；20 rounds/180 子用例与 8 rounds/72 全过，根因未区分 mihomo 并发状态竞态与测试目标握手竞争。交 Duet。
7. **NET-001【待验证】历史 9×503**：W25 CI 原始日志确认九个 `/delay` 均 503；四版相关源码/脚本哈希一致，本地各 3 次均 448 passed；不能确认产品版本缺陷，也不能宣称修复。
8. **F-06【严重】单候选业务断言失败**：g22、pr13、pr19、identity、deskint 在 `TestInstalledComponentsCarryNoProductIdentity`、`TestAgentLockedAccountKeepsJobAndStatusReadable` 等真实断言失败；不是编译错误。
9. **D1810-001【一般】旧写交错**：确定性生命周期模型 3 顺序×9 种子重放；非产品二进制确认。

## 4. 整合判定

- **可进入隔离整合**：无。此前“pr19+network、pr19+resume 静态无冲突”已被未截断冲突输出推翻（各 28 个冲突文件）；C48 撤销。
- **暂缓**：全部 16 个组合；#22、#13、#19、identity、deskint 单候选；网络候选；任何含桌面下载/上传/账号页的链路。
- **继续单独验证**：main、p18、isolation、network、resume、testp0、testfiles、h19doc 的构建+定向用例通过；仅为单候选最小证据，非发布资格。
- **发布**：未授权，不判定。

## 5. 压力与资源

普通随机/边界去重 100,000（目标 50,000，推进到 100,000）；状态切换 60,000 场景/322,667 事件（目标 5,000）；重型集成 10,000（目标 10,000）；每缺陷 3 顺序×9 种子。主种子 2026121801–03、压力 2026121810+；每场景含派生种子、输入、顺序、时钟、故障点、重放参数与前置状态。文件线另有 51,000 去重、101,993 状态、1,000 重型。资源：RSS 中位 51,974KB、P95 56,460、峰值 57,328（早期样本）/预热 +388KB、静置 +28KB（阶段样本），无持续增长；FD 中位 1、线程中位 4–5。产品同版 FD 线索 pending，真实产品二进制执行 0。

## 6. 未测与环境受限

真实 VM/整机重启、真实 Chromium/CDP/GUI、真实下载目录、真实安装器与双用户、整机睡眠、root/netns/systemd/VNC、Node24、macOS CLI/transcript、save-download.py 的真实宿主/sudo 入口、完整产品二进制压力与长时间驻留资源趋势。所有此类项均不记通过。

## 7. 重放与归档

重点重放入口：
- 网络：`line-network/replay/first-failure-parallel-w25/`、`matched-success-serial-w25/`、`scripts/run-timeline.sh`。
- 文件：`line-files/replay/v2-files-a.py`、`v2-files-b.mjs`、`v2-files-cd.mjs`、`v2-files-stress.mjs`。
- 账号：`line-accounts/replay/replay-late-account.ps1`、`scripts/run-single-matrix.sh`。
- 组合：`line-combos/replay/round04-replay.md`。
- 压力：`line-stress/replay/`、`scripts/stress_ledger.py`。

机器可读结果：`results.csv`；版本：`versions.json`；逐轮：`rounds/01..10/`；各线原始证据：`line-*`。归档 `v2-ten-rounds.zip` 与 `SHA256SUMS` 在交付前校验。
