# F-A1-01：最终 401 后旧 `/account` 刷新返回 `unlocked=true` 导致旧工作区反弹暴露

01. **唯一问题编号、简短标题、对应业务约束**：`F-A1-01`｜最终 401 后旧刷新令失效界面重新显示已解锁并暴露工作区｜对应 V2 A1 约束（最终 401 后任何旧刷新不得使工作区哪怕暴露一帧）。
02. **验证状态与严重程度**：验证状态：【已复现】；严重程度：【阻塞】。
03. **受影响分支、提交号、对照版本、补丁 SHA-256 及应用顺序**：
    - 受影响分支：`gemini/r3-account-forms`（#19）
    - 基线 40 位提交号：`0a9f2a3d609cd27f724a75d500eb4ce5c84e4707`（上游 `#13` `7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f`）
    - 修复补丁：`patches/a1-pr19-account-events.patch`（SHA-256: `881d48ebcf9cd5085a5e7e4679530f5e8008b4bb3dad8c8830303b5a4e6c0d5c`，单独施加顺序 `1`）。
04. **涉及文件、函数或方法、关键行号范围（相对 `0a9f2a3`）**：
    - `ui/src/account-lock.mjs`：`createAccountController` 内 `act()`（约 L254-L280）、`refresh()`、`observeStatus()`
    - `ui/src/api.js`：`api()` 401 续期与终态拒绝分支（L62-L70）
    - `ui/src/account.jsx`：`AccountProvider` 事件订阅与 `AccountGate` 渲染护栏。
05. **前置状态、输入、进程与线程关系、触发窗口、注入点及环境**：
    - 前置状态：锁定测试账号 `synth-A`（或创建入口时无账号）停留在表单；单渲染器进程异步微任务/网络回包乱序；触发窗口为 `POST /api/account/{create|unlock|recovery-reset}` 与并发 `GET /api/account` 之间；本地 HTTP 控制服务滞留响应；Windows 11 + Node 24.22.3 + Chromium CDP 1280×800 / 640×800。
06. **最短复现步骤、单条命令、种子、输入文件和事件顺序**：
    - 步骤：T0 锁定态 → T1 发起 `unlock` 与并发 `GET /account` → T2 `unlock` 返回最终 `401` → T3 滞留的 `GET /account` 返回 `200 unlocked=true`。
    - 单条重放命令：`python3 replay_case.py --root . --run-id batch-r3-before-0001 --seed 2026121802`
    - 种子：`2026121801` / `2026121802` / `2026121803`；事件顺序：`T0->T1(act+refresh)->T2(final_401)->T3(stale_200_unlocked)->T4(fresh_refresh)`。
07. **预期结果及判据来源**：V2 第 02/03 节验收问题①：最终 401 抵达后旧账号/表单/恢复信息/设备提示即时清空，滞留的 `unlocked=true` 刷新不得使工作区出现哪怕 1 帧，且不得触发服务端工作区操作。
08. **实际结果、出现频率、影响范围、恢复方式和是否可逆**：
    - 修前（`0a9f2a3`）：真实 Chromium `batch-r2-cdp-before` 复现 `exposedFrames=2`、`wsVisible=true`、`actionHitsAtT3=1`；控制器测试 `batch-r3-before` 8/11 失败；3×3 交叉复现率 `9/9`。
    - 影响范围：`create`、`unlock`、`recovery-reset` 三入口在直接 401、续期后 401、续期抛错、无原生桥接四条路径全部受影响；仅在下一次合法刷新失败后被动恢复（期间已可点击工作区按钮）。
09. **脱敏证据**：
    - 修前：`evidence/batch-r2-cdp-before.log`（`exposedFrames=2, actionHitsAtT3=1`）、`evidence/batch-r3-before.log`（3/11 PASS, 8 FAIL）
    - 修后：`evidence/batch-r2-cdp-after.log`（`exposedFrames=0, actionHitsAtT3=0`）、`evidence/batch-r3-after-v2.log`（11/11 PASS）、`evidence/batch-r5-matrix60.log`（36/36 401 窗口交错全绿）、`evidence/shots/R5-M60-*.png`、`evidence/batch-r8-stress-100k.log`（D1 21,000/21,000 PASS）。
10. **根因及因果证据**：
    - 根因（已证实，产品缺陷）：`0a9f2a3` 中 `act()` 对非遮挡操作（`create`/`unlock`/`recovery-reset`）无 `catch (error)` 401 失效处理，既未递增 `state.sequence` 作废在途 `beginRead()`，也未清空 `account`/`recovery`/`deviceCheck`；同时 `api.js` 终态 401 未派发带归属的 `cage-session-expired` 事件。
    - 因果证据：引入 `expireSession()` 递增 `sequence`/`epoch`/`generation` 并立即清空状态后，同命令修前 `9/9` 失败转为修后 `0/9` 复现（100% 消除），且负对照 `NEG-1`/`NEG-2` 证实监测器可捕获单帧闪现与键盘穿透。
11. **可落地的修复建议**：在 `account-lock.mjs` 新增 `expireSession()` 与 `expired(event)`，在 `act()` 捕获 `status===401 || sessionExpired` 且 `operationCurrent && operation.generation===state.generation` 时立即失效；在 `api.js` 终态 401/续期失败派发带 `eventMeta` 的 `cage-session-expired`；在 `account.jsx` 订阅该事件。兼容性风险低（现有调用方无破坏）。
12. **新增回归测试**：`worktrees/pr19-a1/ui/src/account-lock.test.mjs`（3 条 401 rebound 回归 + 1 条 same-account late-401 回归）、`cases/a1_controller_driver.mjs`（R3 11 组）、`cases/v2_browser_driver.mjs`（R5 36 组真实 Chromium 窗口矩阵 + MutationObserver 帧检测）。
13. **复验记录**：反重力独立本人复跑（未收到外部独立回传）；版本 `0a9f2a3` + `881d48eb...`；种子 `2026121801`/`02`/`03`；R3 11/11、R5 36/36、R8 D1 21,000/21,000、3×3 0/9 复现。
14. **阻断判定、负责人与解除阻断最少证据**：修前【阻塞整合】，修后已消除阻断；负责人：反重力（已完成补丁交付）；解除阻断最少证据：干净 `#19` 施加 `a1-pr19-account-events.patch` 后 `account-lock.test.mjs` 34/34、`npm test` 506/506、`lint` 0、`build` 通过及 Duet 复跑 `replay/duet-two-sequences.md` 序列一通过。
