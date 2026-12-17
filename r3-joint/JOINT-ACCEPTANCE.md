# Haven VM R3｜DeepSeek 联合验收（2026-12-17）

状态：**四组独立验收全部完成**，结论已汇总；测试补丁与证据将提交到用户 GitHub 仓库的独立分支（不触碰产品代码）。

## 版本（开工核对，git fetch origin 实测）

| 名称 | 完整提交号 |
|---|---|
| N | `7bbe10bc571fef2539b32fc22a303a8ae3adae64` |
| R | `56265a5eb2bb2a2a8f7a3b982418b8720a178abe` |
| I | `d3e6f7f5f0eb4d7831a836f415ed587068993f33` |
| R 候选修复 | `df98a2d645c641e060a0c8bb431e02355e1de613` |
| P (#18) | `dcb61338128cb08f00f7bf5856239973442608fa` |
| G (#22) | `ba24d15f17d77fcd9d37ad05a3c1b3786666753d` |
| 桌面集成基线 | `8c552b1a10fd3d20bd894a5322255b8cd3133def` |
| main | `b516291f98568bb664dceef5e000d6a6deaa6501` |
| Gemini 本地回传 | `686b1cebd10cb4d41b6fe955bc874b4600226a73`（远端不可获取：not our ref） |

历史对照：N=7bbe10b、R=56265a5、P=81f053b/a421fcd、R 旧候选=df98a2d。P 最新相对 a421fcd 新增 11 个提交（区域回放/复用窗口修复，browser_profiles.mjs +271 行、测试 +488 行，browser_profiles_http.go 仅 +2 行）。

## 第一批 A：桌面下载误删与重启恢复（joint-a 已交回）

**最早出错：PR22 `ba24d15f17d77fcd9d37ad05a3c1b3786666753d`**（`desktop-downloads.py` SHA-256 `bd935db5b0cd099cf2b30562e7449c374fd0c6e4b48d2ba3bb8ec594b52209f4`）；桌面集成基线 `8c552b1a10fd3d20bd894a5322255b8cd3133def`（SHA-256 `8c3b6342ceafa4cad1ba78fc8a9d460fccd03c47117158f47193515dc3041ba3`）全过。

| 项 | 完整提交号 | 系统/证据类型 | 输入与命令 | 预期与实际 | 复现次数/总次数、跳过 | 源文件与成品校验值 | 日志 | 建议负责人 |
|---|---|---|---|---|---|---|---|---|
| 附件脚本复核 | 8c552b1 / ba24d15 | WSL Python3.12 + 最小源码副本 | `python3 -I check_downloads.py "$TARGET"` / `"$PR22"` | TARGET 6/6 保留、exit0；PR22 1/6、exit1 | 1/1 各，0 skip | 脚本打印两版 SHA-256 与说明一致 | `evidence/A/logs/baseline-*.stdout.txt` | Gemini |
| 重启与实际导出 | 同上 | 独立 Python 模拟，新建 Downloads 实例 | `python3 -I tests/independent_a_tests.py restart51 --target … --pr22 …` | TARGET 源与成品 SHA-256 同为 `49109ce9cb3…05a37`，重启可见、解除故障后 retry 成功；PR22 写回失败后源文件消失、成品 null、重启可见但 `retryable=False`，`retry()` 抛 `ValueError('完整下载源文件不可用，请重新下载')` | 2 例，TARGET 0 fail / PR22 1 fail，0 skip；12.3s | PR22 源前 `d1f77d5ea78a5a32f6fd48527a6dd72a5c3cff2bf13b67d0c4913161d176e95e`→不存在 | `evidence/A/logs/restart51.log`、`artifacts/restart51-*.json` | Gemini |
| 边界 | 同上 | Python 模拟 | 49/50/51 与 99/100/101；最旧分别 retryable/saved/cancelled/saving；正常/缺失/截断/过大/暂不可读/写回失败；磁盘满/权限用异常注入 | 49/50 不淘汰故未丢；51/99/100 的 persist 淘汰四种状态全丢源；101 在 init 的 last-100 外 prune 丢源；其余异常均丢源 | 64 例（每版32），TARGET 0 fail / PR22 24 fail，0 skip；74.7s | 逐例哈希见 `artifacts/boundary-cases.json` | `evidence/A/results/compact-summary.txt` | Gemini |
| A/B 交叉 | ba24d15 | Python 模拟 | 暂停 A 清理→B 同名同长异内容→恢复 A 取消/重试；交换 | B 成品/任务哈希不变；PR22 只删暂停方 cancel 暂存目录。刻意路径复用（constructed）：PR22 删除 B 的替换文件，前哈希 `487ffaa1…29d5`→不存在 | 6 例，0 skip；5.4s | 逐例见 `artifacts/cross-cases.json` | `evidence/A/logs/cross.log` | Gemini；构造异常单列，不推断日常串档 |
| 进程中断（与模拟分开） | 两版 | 自建子进程 SIGKILL | 暂存写完、成品落盘记录未写回、清理即将开始三点 | 无错误成品；product kill 点两版均重复导出（2 次 copier，内容正确）；PR22 cleanup kill 点重启后源 `a32fa8d20b9c71355eabd67a532233ae6c4ca5c73809b0d438736c7f39f3e2ef`→不存在但成品正确 | 6 例，0 skip；8.3s | `artifacts/kill-cases.json` | `evidence/A/logs/kill.log` | Gemini |

**首次不可恢复步骤**：第 51 条记录 `persist()` 的淘汰分支先执行 `_remove_staging_dir()` / `shutil.rmtree()` 删除完整 failed/retryable 源文件，早于 `state.tmp` 写回/替换；写回失败后记录已无可用源。修复位置：`internal/cage/desktop-downloads.py::_prune_orphaned_staging_dirs` / `_remove_staging_dir` / `persist` 淘汰分支。总计 90 例、0 skip；未改产品代码。未测：真实 Chromium inotify/GUI、100/1000 种子 fuzz、真实磁盘满/权限、非构造的正常路径复用。

## 第一批 B：跨分支更新与删除（joint-b 已交回，标签已更正）

映射：N=`7bbe10bc571fef2539b32fc22a303a8ae3adae64`，P=`dcb61338128cb08f00f7bf5856239973442608fa`，任务对照起点=`5e531deb10578b24c197db1633a593fdfacdf45e`。

**N+P 仍无法组合**：`git merge-tree` exit1；冲突 `README.md` 与 `internal/workbench/browser_profiles_http.go`，代码冲突只在 `deleteBrowserProfile`；`updateBrowserProfile` 自动合并并保留 N 的 `dropAccountNetwork` 与 P 的 exit-policy 校验。未选边、未构建、未测组合，因此 N+P 删除失败后的电脑档案/VM 文件/连接/提示状态**未定义、未取证**；需 Gemini 候选副本后重跑。

| 版本组合与完整提交号 | 系统与证据类型 | 输入与命令 | 预期与实际 | 复现次数/总次数、跳过 | 文件哈希/对象 | 日志位置 | 建议负责人 |
|---|---|---|---|---|---|---|---|
| BASE 5e531de | WSL Go1.26.10，lead Q1 v2 补丁 | `go test -run TestR3Q1`（同输入、web stub） | 6/8 PASS、2 FAIL（drop-reject 用例返回200误报成功，因该代码无 dropAccountNetwork）；宿主保存失败=档案保留/VM 已删/链路停 | 6/8，0 skip，3151ms | A 源文件 ABSENT、B 哈希不变 | `evidence/B/BASE.go-test.log` | — |
| N 2fcdf1e | 同上 | 同上 | **8/8 PASS**：清理拒绝返回409，档案保留、VM 文件已真实删除、链路已断，409 提示未宣称已删；宿主保存失败同样不一致状态；链路观察补测通过 | 8/8，0 skip，3056ms | 同输入虚构文件前后哈希一致；B 不变 | `evidence/B/N.go-test.log`、`N.reply-link.log` | Claude |
| P dcb6133 | 同上 | 同上 | 6/8 PASS、2 FAIL（drop-reject 用例：该代码无 dropAccountNetwork，返回200）；宿主保存失败明确提示“客机数据已清除，但宿主档案保存失败，请重试删除”，档案保留/VM 已删/链路停 | 6/8，0 skip，2859ms | 同上 | `evidence/B/P.go-test.log`、`P.reply-link.log` | 缪斯（提示层）；原子性待整合 |
| 三版本 | 补充链路观察 | 回复丢失实验 | 均：档案保留、VM 文件 ABSENT、链路仍在、400 通用提示——部分完成且未恢复 | 3/3 观察通过 | B 记录/哈希不变 | `evidence/B/*.reply-link.log` | Claude |

五实验分类：拒绝关闭旧窗口=完全未生效；连接清理失败=N 部分完成且已提示、BASE/P 误报成功；宿主保存失败=部分完成且已提示（P 提示明确）；回复丢失=部分完成且未恢复；删除/更新重试=恢复且不扩大 B 损失（删除调用2次幂等，B 记录/notes/哈希不变）。最早版本：N 的 `dropAccountNetwork`/409 由 `2fcdf1e` 引入；P 的“客机删除先于宿主保存”顺序在 5e531de 基线已存在，P 继承；P 的 fail-closed guest ready 与明确保存失败提示由 `cf098a880954ef379d46bdca737f23dfb8e4e47a` 引入。注入复核证据 `drop-reject-injection-check.txt`（未 mock drop，BASE/P 返回200是代码无该调用，非工具问题）。未测：N+P 运行、清理失败/回复丢失后重试、实验1重启、实验2更新链路与重启、真实 GUI 窗口、旧 81f/a421 重放。

## 第二批：恢复、迟到结果与主动停止（joint-c 已交回）

提交：N=`7bbe10bc571fef2539b32fc22a303a8ae3adae64`；<redacted>`；<redacted>`；<redacted>`；候选修复=`df98a2d645c641e060a0c8bb431e02355e1de613`。环境 WSL Ubuntu24.04 Go1.26.10 fake-ssh + web 占位。

| 测试 | N | R | N+R | N+R+I | cont（修复候选） |
|---|---|---|---|---|---|
| net cleanup/save（RUN/PASS/FAIL/SKIP） | 12/4/2/0 | 12/0/6/0 | 12/4/2/0 | 12/4/2/0 | 12/0/6/0 |
| net property（种子20261217,200 runs） | 207/6/1/0 | 207/4/3/0 | 207/6/1/0 | 207/6/1/0 | 207/4/3/0 |
| relay 既有命令（seeds1–4,steps10；修正节点解析后） | 无法编译（缺 restore 接口，0 RUN，环境/基线能力不足） | 6/1/1/0，497s | 仅 dropped 1/0/1/0 | 仅 dropped 1/0/1/0 | 6/2/0/0，74s |
| Q2 同步点场景（A/B 交换、重复请求、三时点停止、失败后成功+迟到） | — | 9/4/0/0（约151s） | 9/4/0/0 | 9/4/0/0 | 9/4/0/0 |
| relay property seed-1（修正工具后） | — | PASS | PASS | PASS | PASS |

结论：最早出错为 N 基线已有的 3 个 net 故障与 R 基线的断线中继恢复失败（N+R 与 N+R+I 同败，**非组合引入**）；I 未引入新失败。修前 R/N+R 在 `TestR3RelayDroppedDuringRestoreComesBack` 上 browser-1 25s 无中继、仅 n1–n5；修后 cont 约3s 恢复（n6）、A/B/C 全 live，property 最慢稳定从 64.98s 降到 4.02s，Q2 无回归。

测试工具误报确证：旧 relay 属性正则 `/n-<node>` 在含 N bridge 的组合里把节点解析为空并触发 75s/settle 误报；探针显示真实 fake-ssh 参数为 `--route-id <id>` + host bridge `-R /tmp/socket-...:127.0.0.1:<port>` + `--stdin-auth`，无 `/n-<24hex>`。修正测试工具后 seed-1 PASS，未记产品故障。三调用核对：`ensureAccountNetwork` 返回 nil、A/B live；`requestAccountNetworkRestore` 重复/迟到请求未造成重复中继或已停止任务重启；`continueAccountNetworkRestore` 修前未 25s 恢复、修后约3s。未测：100/1000 种子扩展、N+R 完整四 seed 长序列、I/N+I/R+I 单独补测（因 N+R+I 无新失败）、真实 VM/网络、Windows/macOS、-race。证据：`evidence/C/report.md`、`jc-*.log`、探针与修正后测试文件。

## 第三批：#18/#22 下载交叉（joint-d 已交回）

P 最新 `dcb61338128cb08f00f7bf5856239973442608fa` 与 G `ba24d15f17d77fcd9d37ad05a3c1b3786666753d` 仍分歧：`git merge-tree` exit1，冲突文件 `README.md`、`internal/cage/browser-profiles.mjs`（tree `54fdafca59362f8ecbe92e5ba6d6828e67278878`）。

| 版本组合与完整提交号 | 系统与证据类型 | 输入与命令 | 预期与实际 | 复现次数/总次数、跳过 | 校验值与删除对象 | 日志位置 | 建议负责人 |
|---|---|---|---|---|---|---|---|
| P dcb6133 | Windows node22.19.0，验收测试 | `node --test internal/cage/r3-download-acceptance.test.mjs` | 5/5 通过：取消/完成交换两序 `leftovers=[]`；下载失败 `resolved, isolated=false, denied=true`；复用 `first=target-2,second=target-2,reused=true,live=1` | 5/5，0 skip，352ms | 只删取消方 `downloads/profile-<ID>/same-name.bin`，完成方哈希保留 | `evidence/D/acceptance-P-dcb6133.log` | 缪斯 |
| G ba24d15 | 同上 | 同上 | **1/5 通过**：两序取消方 GUID 文件残留；下载失败 `resolved` 无隔离/拒绝标记；复用标签页通过 | 1/5，0 skip，839ms | 实际删除共享根下 `profile-<取消方ID>/profile-marker`，GUID 文件残留 | `evidence/D/acceptance-G-ba24d15.log` | Gemini |
| P/G 补测 | node22，G 专属/通用补测 | 同名不同 GUID + 重启、编号重复、人为重复 GUID、共享根重复 | P 5/7、G 4/7：人为重复 GUID 时 `sourceFile()` 拒绝读取但 `discard()` 返回 `ok:true`（P 无文件删除；G 共享根+档案目录重复时实际删除根 A）；false-success 仍在。人为编号重复单列，**不推断日常串档** | 0 skip | 重启前后哈希一致；B 保留 | `evidence/D/extra-*.log` | Gemini + 缪斯 |
| RETURN 脚本 | Windows/WSL node22、Python3.12 | `node check_sources.mjs`、`python3 -I check_save.py` | G：check_sources 0/3（`duplicate-in-root selected=A, discardAccepted=true, A_retained=false`；normal 场景 `refused` 属夹具与 `sourceExists()` 路径不匹配，不判产品缺陷）；check_save 在 P/G/MAIN 均无 `open_staged_source`（AttributeError），Python 实际选源未测 | 0/3 生效用例；Python 脚本 0 用例 | 模块 SHA `47880d6f…`、脚本 SHA `055e1270…`、G save-download.py SHA `3602ec69…` | `evidence/D/return-scripts-G-*.log`、`python-interface-*.log` | Gemini（提供含接口候选后复测） |

Gemini 本地回传版 `686b1cebd10cb4d41b6fe955bc874b4600226a73` 远端不可获取（not our ref），未测；与 G `ba24d15` 是不同对象。本机 Node22.19.0（非要求的24），按环境受限记录。

## 测试数量、未测项与提交

实际执行（均为真实运行，0 跳过除明确标注）：

- A 下载误删：附件脚本 2 次（TARGET 6/6、PR22 1/6）+ 独立 90 例（重启/导出2、边界64、A/B交叉6、进程中断6、附件复核12等），未改产品代码。
- B 删除一致性：BASE/N/P 各 8 例 Q1 + 各 1 组链路观察，N+P 因冲突未运行。
- C 恢复：net cleanup/save 5×12=60 例、net property 5×207=1035 例、relay/ Q2 等约 26 例，另含探针与工具修正验证；100/1000 种子扩展未跑。
- D 下载交叉：P/G/祖先/基线验收 5×4=20 例、G 专属补测7、P/C81补测14、RETURN 脚本 3×4=12 次（接口/夹具不匹配，不计产品失败）。

总计约 1200+ 实际执行用例/子例；所有失败均附完整日志与退出码，零用例项未记为通过。

共同未测项：N+P（冲突）、Gemini 本地回传版 `686b1cebd10cb4d41b6fe955bc874b4600226a73`（远端不可获取）、Node24（本机22.19.0）、Python `open_staged_source` 真实选源、真实 VM/磁盘满/权限、GUI/真实下载目录、Windows/macOS 双账户真机、100/1000 种子扩展、-race 与小时级 soak。

**总判定**：暂停整合。最早出错：A 在 G（PR22 `ba24d15`）；B 的顺序问题在基线已存在、N 的清理失败 409 状态由 `2fcdf1e` 引入、P 的明确提示由 `cf098a8` 引入；C 的恢复缺陷在 R 基线、由 cont `5d426b5` 修复；D 的 G 下载策略与 P 冲突且验收 1/5。建议负责人见各节：A/D 下载交 Gemini，B 交 Claude（原子性）与缪斯（提示），C 交 Claude 并纳入 cont，N+P/P+G 需 Gemini 候选副本后按同脚本复验。提交与推送信息见随附的 GitHub 分支。
