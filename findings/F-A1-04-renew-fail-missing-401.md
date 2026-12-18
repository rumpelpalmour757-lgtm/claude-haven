# F-A1-04：`renewSession()` 原生桥接异常缺少 401/失效标记导致过期会话未清空

01. **唯一问题编号、简短标题、对应业务约束**：`F-A1-04`｜首次 401 触发 `renewSession()` 后原生桥接抛错时未标记会话失效，导致旧界面未及时清空｜对应 V2 第三轮（区分续期成功、续期后仍 401、续期失败、无原生续期）。
02. **验证状态与严重程度**：验证状态：【已复现】；严重程度：【严重】。
03. **受影响分支、提交号、对照版本、补丁 SHA-256 及应用顺序**：`gemini/r3-account-forms` @ `0a9f2a3d609cd27f724a75d500eb4ce5c84e4707`；补丁 `patches/a1-pr19-account-events.patch`（SHA-256: `881d48ebcf9cd5085a5e7e4679530f5e8008b4bb3dad8c8830303b5a4e6c0d5c`，应用顺序 `1`）。
04. **涉及文件、函数或方法、关键行号范围（相对 `0a9f2a3`）**：`ui/src/api.js` `renewSession()` L23-L43 与 `api()` L65-L68、`uploadFile()` L111-L115。
05. **前置状态、输入、进程与线程关系、触发窗口、注入点及环境**：原生桥接存在（`window.cageNativeBridge`），业务请求首返 `401`，`native("refreshSession")` 抛出普通 `Error`（无 `.status=401`）；Node 24.22.3 + Chromium CDP。
06. **最短复现步骤、单条命令、种子、输入文件和事件顺序**：
    - 步骤：存在可控原生桥接 → 发起 `unlock` 返回 `401` → `refreshSession` 抛错 → 释放并发旧 `GET /account` 返回 `unlocked=true`。
    - 单条命令：`python3 replay_case.py --root . --run-id batch-r3-after-0006 --seed 2026121802`
07. **预期结果及判据来源**：V2 第 03 节第三轮：续期失败属于最终会话失效，必须立即清空旧账号并阻断旧刷新反弹；而续期成功时不得误清会话。
08. **实际结果、出现频率、影响范围、恢复方式和是否可逆**：修前 `0a9f2a3` 中抛出的普通错误无 `.status` 属性，`act()` 与 `refresh()` 均未将其识别为会话失效，旧账号与在途刷新继续存活；100% 必现。
09. **脱敏证据**：`evidence/batch-r3-before.log`、`evidence/batch-r3-after-v2.log`、`evidence/batch-r8-stress-100k.log`（D1 `renew_throw` 3,000/3,000 PASS）、`evidence/batch-r9-neg-pos-v2.log`（POS-1 合法续期成功通过）。
10. **根因及因果证据**：`api.js` 中 `await renewSession()` 异常直接向外抛出，既未附带 `sessionExpired: true`，也未派发 `cage-session-expired`。修后续期抛错统一标记 `error.sessionExpired = true` 并派发带归属的 `cage-session-expired`。
11. **可落地的修复建议**：在 `api.js` 捕获 `renewSession()` 失败，附加 `error.sessionExpired = true` 并调用 `dispatchAccountEvent("cage-session-expired", eventMeta, error.message)`；续期成功则正常重试原请求且不触发失效事件。
12. **新增回归测试**：`cases/a1_controller_driver.mjs`（`renew_throw` 与 `renew_ok` 对照）、`cases/v2_stress_100k.mjs`（D1 3,000 组 `renew_throw` + 3,000 组 `renew_ok`）、`cases/v2_neg_controls.mjs`（POS-1）。
13. **复验记录**：反重力独立本人复跑；修前失败 → 修后全部通过。
14. **阻断判定、负责人与解除阻断最少证据**：已修复并验证；负责人：反重力。
