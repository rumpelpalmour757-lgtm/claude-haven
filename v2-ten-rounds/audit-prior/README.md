# V2 旧结论审计与固定差异覆盖登记

审计人：v2-audit。范围：只读审计 lead 此前 DeepSeek/R3 验收结论，逐文件读完 `v2-ten-rounds/evidence/round1/diffs/*.full.diff`，并逐行读取 W25 协议核心测试源码。本目录只写证据与审计文档；未改产品代码、未 push、未冒充 Go/Node 执行轮。

## 判定规则

【可复用】仅当四要素全同：**完整版本对象相同 + 输入/命令/种子相同 + 断言相同 + 执行环境相同**。只复用了旧脚本或旧日志而任一要素不同，一律【撤销通过/待复验】。历史 CI queued/in_progress、提交说明、静态推断、旧 GUI 未测项、测试工具修正后的“通过”均不得写成产品通过。

V2 固定版本按 lead 指令与 `v2-ten-rounds/versions.json`：P 使用 lead 指定前缀 `5a05d249…`，W32 与其同为固定目标；W24=`5c45f022…`、W25=`b6788f87…`、W26=`3233f644…`、main=`3f368eeb…`、G=`ba24d15f…`、G 基线=`8c552b1a…`、PR13=`7ed593ca…`、V2 PR19=`23631e91…`、network=`2fcdf1e9…`、resume=`f7862e3b…`、identity=`5ca05597…`、isolation=`6ed3c8d2…`。旧报告中的 P 多为 `P=81f053b/a421fcd/dcb6133`、`N=7bbe10b/2fcdf1e`、`R=56265a5/f7862e3`、`cont=df98a2d/5d426b5` 等非固定对象，不能按版本复用。

## 旧结论逐组审计

原始证据根目录：`claude-haven/r3-deepseek-evidence/report/`（工作区镜像 `r3-report/`）与 `claude-haven/r3-joint-acceptance/r3-joint/`（工作区镜像 `r3-joint/`）。下表日志路径以工作区镜像为主；Git 分支产物路径将 `r3-report/` 替换为 `r3-deepseek-evidence/report/`，`r3-joint/` 替换为 `r3-joint-acceptance/r3-joint/`。

| 组 | 旧结论/次数 | 旧完整提交号 | 断言 | 环境 | 输入与原始日志 | V2 判定 | 审计备注 |
|---|---|---|---|---|---|---|---|
| N01 | node 21/21 | `a421fcdaa614ea175b962c5482bed61ef794e7c1` | `node --test internal/cage/browser-profiles.test.mjs internal/cage/browser-cookies.test.mjs` 全通过 | WSL Ubuntu24.04 / Go1.26.10 / Node22.19.0 | `r3-report/evidence/node-pr18new-linux.log`；脚本见 `r3-deepseek-evidence/scripts/wsl-new18.sh` | 【撤销通过/待复验】 | 非 V2 P 固定对象；Node24 不可用；只能作线索 |
| N02 | node 16/17 Windows、17/17 Linux、main 13/13 | P=`81f053b5b395cad28b8f83c7320b469bb040cedb`；main=`b516291f98568bb664dceef5e000d6a6deaa6501` | Windows 失败为测试平台问题；Linux 产品路径通过 | Windows node22 / WSL node22 | `node-pr18-windows.log`、`node-pr18-linux.log`、`node-main-linux.log` | 【撤销通过/待复验】 | 版本与平台均非 V2 固定组合；平台差异结论不可外推 |
| Q01 | Q1 6/6 | `a421fcdaa614ea175b962c5482bed61ef794e7c1` | 删除失败状态一致或提示准确，重试不扩大损失 | WSL Go1.26.10，模拟客机+真文件 | `q1-v2-pr18new.log`；测试 `r3-deepseek-evidence/scripts/r3_q1_delete_consistency_test.go` | 【撤销通过/待复验】 | 旧 P 版本不同；日志中保存失败仍为“记录保留+客机文件已删”，只是提示准确，不可当产品状态已修 |
| Q02 | Q1 8/8（N、N+R、N+R+I） | N=`7bbe10bc571fef2539b32fc22a303a8ae3adae64`；组合 `c715bfb…`、`N+R+I 3e36e9c`（旧报告仅短号） | 加入 R/I 不产生新的删除不一致 | WSL Go1.26.10，fake guest | `q1-v2-net.log`、`q1-v2-nr.log`、`q1-v2-nri.log` | 【撤销通过/待复验】 | N 号固定但组合号非 V2；8/8 是“无新增问题”对照，不是产品删除状态通过；完整组合号在旧证据中不可核验 |
| B01 | B 组五实验：BASE 6/8、N 8/8、P 6/8、链路观察 3/3 | BASE=`5e531deb10578b24c197db1633a593fdfacdf45e`、N=`2fcdf1e9…`、P=`dcb61338128cb08f00f7bf5856239973442608fa`、提示提交 `cf098a88…` | 拒绝关闭/清理失败/保存失败/回复丢失/重试五类状态判定 | WSL Go1.26.10，lead Q1 补丁+web stub | `r3-joint/evidence/B/BASE.go-test.log`、`N.go-test.log`、`P.go-test.log`、`*.reply-link.log`、`REPORT.md` | 【撤销通过/待复验】 | N+P 冲突未运行；BASE/P 版本非 V2；N 的 8/8 仍伴随“记录保留+VM 已删+链路断” |
| D01 | 下载验收 P 5/5、G 1/5 | P=`dcb61338128cb08f00f7bf5856239973442608fa`、G=`ba24d15f17d77fcd9d37ad05a3c1b3786666753d`、MAIN=`3f368eeb…`、C81=`81f053b5…` | 取消方暂存清理、失败不报成功、复用标签页 | Windows node22.19.0（另 WSL node22 补测） | `r3-joint/evidence/D/acceptance-P-dcb6133.log`、`acceptance-G-ba24d15.log`、`extra-*.log` | 【撤销通过/待复验】 | G 版本虽同，但环境为 Windows node22，V2 为 WSL；P 版本不同；Node24 未满足 |
| D02 | 下载验收 5/5（新 P）、G 1/3 | P=`a421fcdaa614ea175b962c5482bed61ef794e7c1`、G=`ba24d15f…` | 同上，3 项中 1 项通过 | WSL node22 | `r3-report/evidence/download-acceptance-pr18new.log`、`download-acceptance-g.log` | 【撤销通过/待复验】 | 非 V2 P；G 的 1/3 与 D 组 1/5 分母不同，不可混写 |
| A01 | A 组 90 例（6/6+1/6、2、64、6、6、12） | TARGET=`8c552b1a10fd3d20bd894a5322255b8cd3133def`、PR22=`ba24d15f17d77fcd9d37ad05a3c1b3786666753d` | 只抽取 `internal/cage/desktop-downloads.py`，判定源文件保留、重启可见、可重试、成品校验值 | WSL Ubuntu24.04 / Python3.12.3 / git2.43.0，与 V2 工具记录一致 | `r3-joint/evidence/A/commands-final.txt`、`logs/baseline-{target,pr22}.stdout.txt`、`logs/restart51.log`、`logs/boundary.log`、`logs/cross.log`、`logs/kill.log`、`results/compact-summary.txt` | 【可复用】 | 四要素在**文件级抽取范围**全同；仅可复用 `desktop-downloads.py` 的源文件保留/恢复结论，不得外推到完整产品、浏览器下载或 V2 P/W32 |
| C01 | C 组 Q2：R 4 组场景全通过 | R=`56265a5eb2bb2a2a8f7a3b982418b8720a178abe` | 交换掉线、重复恢复请求、三时点主动停止、失败后成功+迟到结果不重复中继/不重启已停止任务 | WSL Go1.26.10 fake ssh，与 V2 工具链一致 | `r3-report/evidence/q2-restore-resume.log`；测试 `r3-deepseek-evidence/scripts/r3_restore_scenarios_test.go` | 【可复用】 | 四要素在 R 固定版本与 fake-ssh 范围内全同；测试工具修正后输入已留档；仅限模拟层，不含真实 VM/网络 |
| C02 | C 组 Q2/竞态：cont 5/5、N+R/N+R+I 组合、6/6 恢复失败 | cont=`df98a2d645c641e060a0c8bb431e02355e1de613`；组合 `c715bfb…`、`N+R+I 3e36e9c`、`dd3de64…`、`df98a2d…` | 候选消除丢失唤醒；组合不新增失败 | WSL Go1.26.10 fake ssh | `q2-restore-cont.log`、`cont-drop-x5.log`、`resume-drop-x5-56265a5.log`、`resume-relay-56265a5.log` | 【撤销通过/待复验】 | cont 与组合对象非 V2 固定版；6/6 是旧版失败线索，不是通过 |
| R01 | 五类回归 (a) 旧登录状态 | `bd0b0d03aa8155d3b08de8ee5b672ca144c93dfb`、交叉 `2521ea0ce0a6e5ca65f2fd92468a5dfc294c59df` | 旧检查不覆盖新身份/删除后无身份启动 | WSL Go1.26.10，CI 日志只读 | `r3-report/evidence/regression/REPORT.md`、`logs/local-stale-login.log`、`gh-runs.txt` | 【撤销通过/待复验】 | 旧结论本身为失败；CI queued/in_progress 不得当通过；非 V2 固定版 |
| R02 | 五类回归 (b) 文件与剪贴板归属 | `a93099b806d4aff39a3bc6e3113f82d3dc604074` | 代码级归属、控制字符、剪贴板 revision/ACK 通过 | WSL Go1.26.10 / Node22.19.0 | `r3-report/evidence/regression/logs/local-files-clipboard.log` | 【可复用】 | 仅代码级 Go16+Node36+语法4项；完整 guest harness 未跑，不可写端到端通过 |
| R03 | 五类回归 (c) 睡眠唤醒 | `fb19957587b2c3dddb094e9e75dcd0aacaf68740` | idle/QMP 单元 60 pass；I10 边界被 `[keep]` 固化 | WSL Node22.19.0，无 KVM/QEMU | `logs/local-sleep-wake.log`、`gh-runs.txt` | 【撤销通过/待复验】 | 版本非 V2；真实睡眠/QEMU/full-scale CI 未测 |
| R04 | 五类回归 (d) 双用户安装回滚 | `cbaf8ed37b6cc54ee79636041e4f17e0e12e7f71` | Go updater 3/14 子用例、静态解析 0 错误 | WSL Go + Windows 静态解析 | `logs/local-install-rollback.log`、`source-snapshots/install/...` | 【撤销通过/待复验】 | 无真实安装器/管理员/双标准用户；旧报告亦判环境受限 |
| R05 | 五类回归 (e) 账户隔离补测 | `2521ea0ce0a6e5ca65f2fd92468a5dfc294c59df`（含 I=`6ed3c8d2…`）、P0 `eee2cbf…`、表单 `cfb8421…` | 隔离 Go 17/75 子用例；跨模块仍有 stale/no-identity；表单大量失败 | WSL Go/Node | `logs/local-account-isolation.log`、`logs/local-login-forms.log` | 【撤销通过/待复验】 | 分支非 V2 固定 isolation；端到端/表单未通过 |
| I01 | I 自身 14/14 | `d3e6f7f5f0eb4d7831a836f415ed587068993f33` | `go test -run 'Isolation|Confine|NamespaceMask'` 14/14 | WSL Go1.26.10 | `r3-report/evidence/iso-own-tests-d3e6f7f.log` | 【可复用】 | 仅 I 自身测试范围；不可外推到 N+P/P+G/组合真机 |
| P1 | PR13/19 叠加通过，#13 47/47、#19 49/49、独立 1/1 | 旧 #13=`7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f`、旧 #19=`0a9f2a3d609cd27f724a75d500eb4ce5c84e4707`（base `5e531de…`） | 无覆盖/重复实现/逻辑回退，401/423 分离 | WSL Node22，静态+定向测试 | `r3-report/evidence/pr13-pr19/acceptance-report.md`、`pr13.targeted.tap`、`pr19.targeted.tap`、`independent-pr19-behavior.tap`、`base-merge-pr19.merge-tree.txt` | 【撤销通过/待复验】 | V2 PR19 固定对象与旧 #19 不同；未做 GUI/E2E；不可沿用 |
| P2 | PR20/21 兼容、定向测试全通过 | #20=`68b1e3eddab9f609652a4194727e7076ca79adc9`、#21=`725d8febb345224f141dc175485d8d67dc81438e`；组合 `1b96d05…`、`3392191…` | 终端重连二次校验 10/10，账户归属 2/2，relay 4/4，merge-tree 无冲突 | WSL Go1.26.10 / Node22.19.0 | `r3-report/evidence/pr20-pr21/report.md`、`node-pr20.log`、`go-pr21.log`、`go-finalcombo.log`、`merge-*.txt` | 【撤销通过/待复验】 | V2 固定清单未纳入 PR20/21；部分结论为静态审查；不可沿用 |
| N03 | N 故障 3 项与属性 1 类失败、1000 runs 759/1000 违反 | `2fcdf1e9…`、组合 `c715bfb…` | 保存/清理失败时不得停止已打开档案中继 | WSL Go1.26.10 fake guest | `net-faults-7bbe10b.log`、`net-property-7bbe10b.log`、`stress-netproperty-1000-nr.log` | 【撤销通过/待复验】 | 无“通过”可复用；可作为历史失败线索，但 V2 需按固定版重跑 |
| S01 | stress-relay seeds5–8、race、长任务汇总 | `c715bfb…`、`df98a2d…`、`56265a5…` | 无数据竞争/无新失败 | WSL Go1.26.10 CGO=1 | `stress-relay-seeds5-8-nr.log`、`race-cont.log`、`race-nr.log`、`FINAL-REPORT.md` | 【撤销通过/待复验】 | 旧报告明写部分长任务“运行中/未达 10000”；版本非 V2 固定；不得算通过 |

## 固定差异覆盖统计

逐文件登记在 `full-diff-coverage.tsv`，分段正文在 `evidence/diff-sections/`，机器统计在 `evidence/diff-coverage-summary.json` 与 `evidence/diff-file-index.json`。

- 9 组 diff（含 `W32_Platest` 空差异），350 个文件行、245 个唯一文件，新增 23,564 行、删除 8,317 行；逐文件分段读至 EOF，0 文件未读。
- W24→W25：2 文件 / +55−4；W25→W26：2 / +62−1；W26→W32：13 / +972−163；W32→P_latest：0；main→P：54 / +7,032−453；G 基线→G：91 / +2,129−274；PR13→PR19：63 / +3,614−517；身份候选→隔离：115 / +9,093−6,012；网络→恢复：10 / +607−893。
- 生成/嵌入型范围：`internal/cage/guest.go` 的 `//go:embed` 大字符串已按完整行扫描，但内容来自被嵌入 JS；依赖/清单类文件按差异原文登记，不把“读到清单”写成依赖树复验。
- 缺口：所有覆盖仅为差异阅读与责任人线索；V2 固定版本上的实际 Go/Node/Python 行为复验仍归各执行 agent。旧报告中的 5e531de、7bbe10b、81f053b、a421fcd、dcb6133、5d426b5、c715bfb、3e36e9c、0a9f2a3、23631e91 等对象差异必须在台账中显式标注。

## 目录

- `evidence/diff-sections/`：逐文件分段 diff 正文（读取证据）。
- `evidence/diff-file-index.json`、`evidence/diff-coverage-summary.json`：机器统计。
- `evidence/old-branch-file-index.txt`：旧证据分支清单（按 Git 对象只读列出）。
- `findings/AUDIT-V2-01.md`：14 字段审计发现。
- `call-order-network.md`：W25 网络调用链草稿。
- `rounds/01/ledger.tsv`、`rounds/02/ledger.tsv`：本审计的部分轮次登记，字段沿用 `v2-ten-rounds/rounds/01/ledger.tsv`，非 Go/Node 执行轮。
