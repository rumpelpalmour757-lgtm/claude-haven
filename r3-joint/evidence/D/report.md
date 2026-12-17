# R3 Joint D — #18/#22 浏览器下载兼容性独立验收（G 已更正）

负责人：joint-d  
证据目录：`r3-joint/evidence/D/`  
时间：2026-12-17（Asia/Taipei）  
约束遵守：仅新增独立测试/记录；未改产品代码；未推送、未合并、未批准、未触发远程工作流；未使用真实账号、真实下载目录或密钥。

**重要更正**：此前报告中作为 G 写入的错误对象（见旧日志）不是有效对象，已作废并忽略。lead 更正后的 G 为 `ba24d15f17d77fcd9d37ad05a3c1b3786666753d`（`origin/gemini/haven-0.2.6-optimizations`，可 fetch、本地可取）。`ba24d15...` 与不可获取的 `686b1ce...` 本地回传版是**不同对象**；本修订只把 `ba24d15...` 作为 G 实测对象，`686b1ce...` 仍未测。

## 0. 环境与对象

- 宿主：Windows PowerShell；Git `2.54.0.windows.1`
- Node：Windows `v22.19.0`；WSL `~/node-v22.19.0-linux-x64/bin/node` = `v22.19.0`。**Node 24 不可用**；按 lead 许可使用 22 并记录版本差异。
- Python：Windows `3.12.10`；WSL Ubuntu `Python 3.12.3`。Windows Python 缺 `pwd` / `fcntl`，POSIX 模块导入在 Windows 侧失败；已用 WSL 实测。
- P：`dcb61338128cb08f00f7bf5856239973442608fa`（origin/fix/browser-profiles-audit）
- G（更正后）：`ba24d15f17d77fcd9d37ad05a3c1b3786666753d`（origin/gemini/haven-0.2.6-optimizations）
- 不可获取的本地回传版：lead 最初给出的 `686b1ce...`（与 `ba24d15f17d77fcd9d37ad05a3c1b3786666753d` 不同；仍未取得）
- 可获得祖先候选 C81：`81f053b5b395cad28b8f83c7320b469bb040cedb`（P 的祖先，非 G）
- 基线 MAIN：`b516291f98568bb664dceef5e000d6a6deaa6501`
- 脚本/模块 SHA-256 见 `environment-and-hashes.log`（含 G 修正追加段）。

## 1. P/G 分歧静态核对

### P（dcb6133）
- `browser-profiles.mjs:514-541`：下载目录 `join(downloadBase, "profile-" + id)`；`Browser.setDownloadBehavior(allowAndName, downloadPath=profileDir)`。`allowAndName` 失败时不回退共享目录，改为 `deny`，并把 `downloads_isolated=false` / `downloads_denied=true` 返回调用方；连 `deny` 失败才抛错。
- 复用标签页：`browser-profiles.mjs:371-407` 先取最后跟踪 tab，再用 `Target.getTargets` 校验存活页，剔除无通知死亡的 tab，激活存活列表最后一个。
- 模块哈希：`browser-downloads.mjs` `47880d6f...`；`save-download.py` `d8848807...`；`browser-profiles.mjs` `cc727694...`。

### G（ba24d15，实测）
- `browser-profiles.mjs:205-215`：注释明确“Stage GUID-named downloads in the shared Downloads base”；所有档案把同一个 `this.downloadBase` 作为 `downloadPath` 下发给 `allowAndName`，并用 `.catch(() => {})` 吞掉失败。无 `deny` 回退，也不返回 `downloads_isolated` / `downloads_denied` 标记。
- 复用标签页：`browser-profiles.mjs:166-183` 直接取 `[...existing.targets].at(-1)`，无 `Target.getTargets` 存活校验。
- `browser-downloads.mjs` 与 P 同哈希 `47880d6f...`；但实际暂存根由 ProfileBrowser 改为共享根，文件按 GUID 命名。
- `save-download.py` 哈希 `3602ec69...`，有 `check_source/publish/request_publish`，但仍无 `open_staged_source`。

### C81（祖先候选）
- 下载目录同为 `profile-<id>`，失败走 `deny`；复用直接取最后 tab，无 live-target 校验。不是 G。

### merge-tree 冲突清单（真实 P/G）
命令：`git -C <wsl-user>-haven merge-tree --write-tree --name-only dcb6133 ba24d15`

- exit 1，tree `54fdafca59362f8ecbe92e5ba6d6828e67278878`
- 冲突文件：
  1. `README.md`
  2. `internal/cage/browser-profiles.mjs`
- 输出还显示 `internal/cage/browser-profiles.test.mjs` 被 auto-merging，但未列为冲突。
- 对照：`merge-tree --write-tree P C81` exit0、tree `f7bdc990...`（C81 是 P 祖先），不得冒充 P/G。
- 日志：`G-merge-tree-conflicts.log`, `G-corrected-fetch-and-worktree.log`。

## 2. lead 验收测试 `r3-download-acceptance.test.mjs`

命令：`node --test internal/cage/r3-download-acceptance.test.mjs`（仅复制独立测试到隔离 worktree）。

| 对象 | 完整提交号 | 环境 | 预期 | 实际：tests/pass/fail/skipped, exit, 耗时 | 校验值与删除对象 | 日志 | 负责人 |
|---|---|---|---|---|---|---|---|
| P | `dcb61338128cb08f00f7bf5856239973442608fa` | Windows node22.19.0 | 5/5 | 5/5/0/0, exit0, 352 ms | `leftovers=[]`×2；失败 `resolved, isolated=false, denied=true`；复用 `target-2/target-2,reused=true,live=1`。A/B 补测哈希见 `extra-P-dcb6133.log`。删除对象=取消档案 `downloads/profile-<ID>/same-name.bin`。 | `acceptance-P-dcb6133.log`, `extra-P-dcb6133.log` | joint-d |
| C81（非 G） | `81f053b5b395cad28b8f83c7320b469bb040cedb` | 同上 | 候选复测 | 5/5/0/0, exit0, 256 ms | 同 P；删除对象同为取消档案独立目录内文件。 | `acceptance-C-81f053b.log`, `extra-C-81f053b.log` | joint-d |
| MAIN（非 G） | `b516291f98568bb664dceef5e000d6a6deaa6501` | 同上 | 基线 | 3/5/2/0, exit1, 280 ms | 失败注入无标记→false success；复用 `target-2/undefined` 选错 tab；`leftovers=[]`。 | `acceptance-MAIN-b51629.log`, `extra-MAIN-b51629.log` | joint-d |
| **G（更正后）** | `ba24d15f17d77fcd9d37ad05a3c1b3786666753d` | Windows node22.19.0 | lead 预期：共享根 GUID 暂存，取消方残留 + 失败误报成功 | **1/5/4/0, exit1, 839 ms** | A取消-B完成：`leftovers=["<tmp>/downloads/guid-A"]`；B取消-A完成：`leftovers=["<tmp>/downloads/guid-B"]`；失败注入：`reported=resolved` 且无 `downloads_isolated`/`downloads_denied` 字段；复用：`first=target-2, second=target-2, reused=true, live=1`（通过）。实际删除对象（G 专属补测）：仅 `downloads/profile-<取消方ID>/profile-marker` 随档案目录被删除；共享根中的取消方 GUID 文件仍在。 | `acceptance-G-ba24d15.log`, `extra-G-ba24d15.log` | joint-d |

G 的 4 个失败来自：2 个取消/完成子用例（各 1 个残留）+ 父测试 + 失败设置用例；复用 tab 用例通过。

## 3. 独立补测

### 3.1 P/C81/MAIN（通用补测）
独立测试：`tests/r3-browser-source-selection.test.mjs`

| 对象 | 完整提交号 | 7 用例结果 | 退出码/耗时 | 日志 |
|---|---|---|---|---|
| P | `dcb61338128cb08f00f7bf5856239973442608fa` | 5 pass / 2 fail / 0 skipped | exit1 / 370 ms | `extra-P-dcb6133.log` |
| C81 | `81f053b5b395cad28b8f83c7320b469bb040cedb` | 5 pass / 2 fail / 0 skipped | exit1 / 390 ms | `extra-C-81f053b.log` |
| MAIN | `b516291f98568bb664dceef5e000d6a6deaa6501` | 4 pass / 3 fail / 0 skipped | exit1 / 348 ms | `extra-MAIN-b51629.log` |

### 3.2 G 专属补测（共享根 + GUID）
独立测试：`tests/r3-G-source-selection.test.mjs`  
命令：`R3_SUBJECT=<G worktree> node --test r3-G-source-selection.test.mjs`  
结果：**4 pass / 3 fail / 0 skipped，exit1，512 ms**；日志 `extra-G-ba24d15.log`。

| 用例 | G 实测值 | 判定 |
|---|---|---|
| 共享根 A/B 交换（两种顺序） | 两档案 CDP `downloadPath` 相同：`<tmp>/downloads`。A/B GUID 文件哈希 `becb2169...` / `850a7289...`。取消方 GUID 文件**保留为 leftover**；完成方文件保留且哈希不变。实际删除对象=`<tmp>/downloads/profile-<取消方ID>/profile-marker`（即只删档案目录 marker）；CDP dispose ctx-1/ctx-3。 | 通过（符合 G 预期行为） |
| 两个档案显示编号同为 7 | 两 tab `target-2`/`target-4`、同一共享根、不同 GUID 文件；哈希 `559aead0...` / `df7e70e5...`。 | 通过 |
| 浏览器重启 | 两次得到的 downloadPath 完全一致（均为同一共享根），`identical=true`。 | 通过 |
| 同名不同 GUID + 重启 | 新 `DownloadManager` 的 `sourceFile(A/B)` 指向 `<dir>/Downloads/<GUID-A/B>`，哈希 `559aead0...` / `df7e70e5...`；`discard(A)` 返回 ok，实际删除 `<dir>/Downloads/<GUID-A>`，B 保留且哈希不变。 | 通过 |
| 人为重复：两个档案目录各一份同 GUID | `sourceFile()` 拒绝读取（`readRefused=true`）；`discard()` 返回 `{ok:true}` 而非拒绝；**无文件被删除**，A/B 均保留，哈希 `559aead0...` / `df7e70e5...`。 | FAIL（未拒绝删除） |
| 人为重复：共享根与档案目录各一份同 GUID | `sourceFile()` 读到根 A（`readRefused=false`）；`discard()` 返回 ok，**实际删除 `<dir>/Downloads/<GUID-X>`**；档案目录 B 保留，哈希 `df7e70e5...`。 | FAIL（候选未全部保留） |
| 下载设置失败 | `open()` resolved，返回对象无 `downloads_isolated` / `downloads_denied` 字段。 | FAIL（false success） |

人工编号重复场景为人为构造，**不据此推断日常下载已串档**。

## 4. 附件 RETURN 脚本在 G 上的结果

条件：`686b1ce...` 本地回传版仍不可获取；`ba24d15...` 可获取且已实测。脚本保持原样。

### `check_sources.mjs`
- G Windows node22：exit1，248 ms；G WSL node22：exit1，517 ms。
- 三用例均 FAIL，值与 P/C81/MAIN 相同：
  - `same-name-distinct-ids selected=refused discardAccepted=true A_retained=true B_retained=true FAIL`
  - `duplicate-in-profiles selected=refused discardAccepted=true A_retained=true B_retained=true FAIL`
  - `duplicate-in-root selected=A discardAccepted=true A_retained=false B_retained=true FAIL`
- 模块 SHA-256 `47880d6fa3fdb2684d9f1cad8df13af1970a208bdf52ad0f18806421fb96d3c8`（与 P 同）；脚本 SHA-256 `055e1270316eee641fa37b73bc2e4aeba7cb3ba4a59a2ffcc3e75dd86e1e39f9`。
- 接口差异解释：脚本把候选写在 `profile-a.../profile-b...`，而 `DownloadManager.sourceExists()` 只看 `<dir>/Downloads/<GUID>`；G 的 ProfileBrowser 又把真实下载根目录设为共享根。正常场景的 `refused` 属于夹具路径/接口不匹配，不直接判产品缺陷；第三项确实删除根 A，已在 G 专属补测记录。

### `check_save.py`
- G Windows Python 3.12.10：exit1，导入 `fcntl` 失败（环境差异）。
- G WSL Python 3.12.3：exit1，910 ms；到达 `module.open_staged_source(...)` 后抛 `AttributeError: module 'save_check' has no attribute 'open_staged_source'`。
- G `save-download.py` SHA-256 `3602ec69067a9ed87d0682637b75b3e592483c54ff21799c77392a2edd638e0e`。
- 独立 AST 探针 `python-interface-G-ba24d15-wsl.log`：函数列表含 `_is_valid_filename, checked_download, ..., check_source, publish, request_publish, main`，但 `has_open_staged_source=false`；无 `profile-` 枚举。
- 结论：G 仍未提供 `open_staged_source`，Python 保存器实际选源/拒绝行为未执行；接口缺失不等于误删，静态分析不记实测。

### Python 证据（已更正）
- P/C81/MAIN 模块 SHA-256 `d8848807...`，G 模块 SHA-256 `3602ec69...`。
- 四对象均未通过 `check_save.py` 的接口前置条件。

## 5. 三类证据边界

1. **JavaScript 查找**：`ProfileBrowser` CDP `downloadPath` + `DownloadManager.sourceFile()`。P 为 per-profile 目录；G 为共享根 GUID；重启后映射稳定。
2. **Python 保存器选源**：只完成接口/AST 检查；四对象均缺少 `open_staged_source`，实际选源未测。
3. **浏览器下载管理器**：`discard()`/`remove()` 的真实删除对象。P：取消方独立目录内文件被删；G：取消方 GUID 文件残留，只删档案 marker 目录；人工重复场景均发现未拒绝删除。

不要把 JavaScript 通过外推成 Python 通过；不要把人工重复外推成日常串档。

## 6. 冲突清单（更正后）

- P vs G（`ba24d15...`）：`merge-tree --write-tree --name-only` exit1；冲突文件 `README.md`、`internal/cage/browser-profiles.mjs`。tree `54fdafca59362f8ecbe92e5ba6d6828e67278878`。
- P vs C81：无冲突（C81 是 P 祖先），tree `f7bdc990...`，仅作对照。
- 未执行 merge/push/分支写入。

## 7. 未测项

1. lead 最初给出的 `686b1ce...` 本地回传版：仍不可获取；它与 `ba24d15f17d77fcd9d37ad05a3c1b3786666753d` 是不同对象，本轮 G 结果不替代它。
2. 带 `open_staged_source` 的 Python 保存器候选：四对象均未提供，Python 实际选源/拒绝未测。
3. Node 24 兼容性：环境仅 22.19.0。
4. 真实浏览器下载、真实用户目录、真实账号、网络页面、远程工作流：按约束未使用。
5. 桌面下载 `check_downloads.py` 的 #22 主线：本轮 lead 指定浏览器下载兼容性，未运行，不给结论。
6. 人工编号重复之外的自然重复成因：未推断、未测量。

## 8. 证据文件索引

- `acceptance-P-dcb6133.log`, `acceptance-C-81f053b.log`, `acceptance-MAIN-b51629.log`, `acceptance-G-ba24d15.log`
- `extra-P-dcb6133.log`, `extra-C-81f053b.log`, `extra-MAIN-b51629.log`, `extra-G-ba24d15.log`
- `return-scripts-P/C81/MAIN/G-*-mjs.log`, `return-scripts-*-mjs-wsl.log`
- `return-scripts-P/C81/MAIN/G-*-py.log`, `return-scripts-*-py-wsl.log`
- `python-interface.log`, `python-interface-wsl.log`, `python-interface-G-ba24d15-wsl.log`
- `G-corrected-fetch-and-worktree.log`, `G-merge-tree-conflicts.log`
- 历史（已作废 G 结论）：`fetch-gemini-raw.log`, `gemini-commit-and-merge-tree.log`
- `environment-and-hashes.log`
- `tests/r3-browser-source-selection.test.mjs`, `tests/r3-G-source-selection.test.mjs`, `tests/r3_python_source_interface_test.py`
- `worktrees/G-ba24d15`（只读隔离检出；仅复制 lead 的独立验收测试）
