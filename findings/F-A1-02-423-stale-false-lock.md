# F-A1-02：同连接切换账号（A→B / A→B→A / 重登 / 换连接）后旧 423 经 `api.js` 误锁当前账号

01. **唯一问题编号、简短标题、对应业务约束**：`F-A1-02`｜无归属全局 `cage-account-locked` 事件导致旧账号/旧代次/旧连接 423 误锁新账号、清空输入并夺走焦点｜对应 V2 A1 约束与验收问题②。
02. **验证状态与严重程度**：验证状态：【已复现】；严重程度：【阻塞】。
03. **受影响分支、提交号、对照版本、补丁 SHA-256 及应用顺序**：`gemini/r3-account-forms` @ `0a9f2a3d609cd27f724a75d500eb4ce5c84e4707`；补丁 `patches/a1-pr19-account-events.patch`（SHA-256: `881d48ebcf9cd5085a5e7e4679530f5e8008b4bb3dad8c8830303b5a4e6c0d5c`，应用顺序 `1`）。
04. **涉及文件、函数或方法、关键行号范围（相对 `0a9f2a3`）**：
    - `ui/src/api.js`：`api()` L69、`uploadFile()` L97（直接 `window.dispatchEvent(new Event("cage-account-locked"))` 且早于 `assertConnection(connection)`）
    - `ui/src/account-lock.mjs`：`observeStatus()`、`createAccountController.locked()`
    - `ui/src/account.jsx`：`window.addEventListener("cage-account-locked", ...)` 监听器。
05. **前置状态、输入、进程与线程关系、触发窗口、注入点及环境**：连接保持 `conn-1` 不变，A 发起 HTTP 或 `uploadFile` 请求滞留；同连接刷新切换至已解锁 B，B 聚焦 `#ws-input` 输入 `"KEEP_ME_TYPING"`；随后释放 A 的 423；Windows 11 + Node 24.22.3 + Chromium CDP。
06. **最短复现步骤、单条命令、种子、输入文件和事件顺序**：
    - 步骤：T0 A 发起请求 → T1 切换为已解锁 B 并输入文本保持焦点 → T2 释放 A 的 423 走 `api.js` → `window` 事件 → 监听器 → 控制器。
    - 单条命令：`python3 replay_case.py --root . --run-id batch-r4-before-0001 --seed 2026121802`
    - 事件顺序：`T0(A_req)->T1(B_unlocked_typing)->T2(A_423_via_api_event)->T3(before_next_poll)->T4(real_B_423)`。
07. **预期结果及判据来源**：V2 第 03 节第四轮：A 的旧 423 不得误锁 B、不得清空 B 的输入、不得改变焦点；同时当前有效 B 真正返回 423 必须立即遮挡工作区，同账号锁屏内重复 423 保留用户输入，未带归属的遗留裸事件维持保守锁定。
08. **实际结果、出现频率、影响范围、恢复方式和是否可逆**：
    - 修前（`0a9f2a3`）：真实 Chromium `batch-r2-cdp-before` 复现 `t2Ws=false, t2Input=null, t2ActiveId=""`（B 的工作区瞬间消失、输入丢失、焦点丢失）；R4 10/15 失败；3×3 复现率 `9/9`。
    - 不可逆影响：用户正在工作区输入的内容被卸载清空。
09. **脱敏证据**：`evidence/batch-r2-cdp-before.log`、`evidence/batch-r2-cdp-after.log`（`t2Ws=true, t2Input="KEEP_ME_TYPING", t2ActiveId="ws-input"`）、`evidence/batch-r4-before.log`（5/15）、`evidence/batch-r4-after-v2.log`（15/15）、`evidence/batch-r5-matrix60.log`（24/24 423 窗口矩阵）、`evidence/batch-r8-stress-100k.log`（D2 21,000/21,000 PASS）、`evidence/batch-r9-neg-pos-v2.log`（NEG-3/NEG-4 RED, POS-2/POS-3 GREEN）。
10. **根因及因果证据**：根因（已证实，产品缺陷）：`api.js` 在请求发出时未捕获 `{ connectionId, generation, binding, source, path }`，`423` 返回时盲派无载荷 `Event`，且未拦截跨连接响应；`account-lock.mjs` 的 `epoch` 在 `false→true` 解锁时不变，无法区分 A→B→A 或同账号重登前后两代会话。加入单调 `state.generation` 与 `registerActiveAccountSession` 归属校验后问题彻底消除。
11. **可落地的修复建议**：在 `account-lock.mjs` 增加 `state.generation` 与 `registerActiveAccountSession`/`getActiveAccountSession`（零循环依赖）；`api.js` 在请求发起瞬间捕获 `eventMeta` 并在派发 `CustomEvent` 前校验 `connectionId === getClientContext().connection_id`；`locked(event)` 校验 `eventMatchesCurrent(detail)`，无 `detail` 时保留保守锁定。
12. **新增回归测试**：`ui/src/account-lock.test.mjs`、`cases/a1_controller_driver.mjs`（R4 15 组）、`cases/v2_browser_driver.mjs`（R5 24 组 423 窗口矩阵）、`cases/v2_stress_100k.mjs`（D2 21,000 组 + 420/420 三因素交叉）。
13. **复验记录**：反重力独立本人复跑；种子 `2026121801`/`02`/`03`；R4 15/15、R5 24/24、R8 D2 21,000/21,000、3×3 修前 9/9 → 修后 0/9。
14. **阻断判定、负责人与解除阻断最少证据**：修前【阻塞整合】，修后已消除阻断；负责人：反重力；解除阻断最少证据：干净 `#19` 试装补丁全绿 + Duet 复跑 `replay/duet-two-sequences.md` 序列二通过。
