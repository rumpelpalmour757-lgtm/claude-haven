# F-A2-01：`POST /browser-profiles/{id}/close` 返回 200 时无条件提示“已关闭环境并加密保存 Cookie”

01. **唯一问题编号、简短标题、对应业务约束**：`F-A2-01`｜关闭档案未核实回执与刷新状态即无条件宣称“已关闭环境并加密保存 Cookie”｜对应 V2 A2 约束与验收问题③。
02. **验证状态与严重程度**：验证状态：【已复现】；严重程度：【阻塞】。
03. **受影响分支、提交号、对照版本、补丁 SHA-256 及应用顺序**：
    - 受影响分支：`fix/browser-profiles-audit`（#18 第 32 批）
    - 基线 40 位提交号：`4a97141a3abaf4bc02fc527aca965766313ee589`（对照第 26 批 `d2ed0397c0188b0ab472b9334acc5ecad5c06a97`、`main` `b516291f98568bb664dceef5e000d6a6deaa6501`）
    - 修复补丁：`patches/a2-pr18-profile-notices.patch`（SHA-256: `400f5598418a281a22351727000c54c33422fd361574fab77ec3c837789dd4d9`，单独施加顺序 `1`）。
04. **涉及文件、函数或方法、关键行号范围（相对 `4a97141`）**：`ui/src/browser-profiles.jsx` `handleClose()`；修后新增 `ui/src/browser-profile-notices.mjs` `evaluateProfileCloseResult()`。
05. **前置状态、输入、进程与线程关系、触发窗口、注入点及环境**：档案运行中或已停止；`POST /browser-profiles/{id}/close` 返回 HTTP 200，但随后刷新出现 `running` 缺失/`null`/`true`、目标 ID 错号、`ok:false`、`ready:false`、`runtime_unavailable:true`、`cookie_save_error(_code)`、刷新失败或旧刷新迟到；Windows 11 + Node 24.22.3 + Chromium CDP。
06. **最短复现步骤、单条命令、种子、输入文件和事件顺序**：
    - 步骤：点击关闭运行中档案 → `POST /close` 返 `{ok:true,id:A}` → 随后 `GET /browser-profiles` 返回的档案省略 `running` 或携带 `cookie_save_error_code:"ENOSPC"`。
    - 单条命令：`python3 replay_case.py --root . --run-id batch-r6-before-0002 --seed 2026121802`
07. **预期结果及判据来源**：V2 第 03 节第六轮：必须区分“请求已接受”“窗口已关闭”“Cookie 已保存”“保存失败”“结果不明”五种状态；绝不把缺失的 `running` 推断为 `false`；无确凿证据绝不宣称 Cookie 已加密保存；合法成功路径（含允许省略的 Go `omitempty` 字段）不得被错误降级。
08. **实际结果、出现频率、影响范围、恢复方式和是否可逆**：修前 `4a97141` 在所有上述异常/未确认情形均直接弹出“已关闭环境并加密保存 Cookie”（R6 驱动 2/32 通过、30 失败；真实 Chromium 3/8 通过、5 失败；3×3 复现 9/9）。用户误信登录态已落盘后关闭机器将丢失会话（不可逆）。
09. **脱敏证据**：`evidence/batch-r6-before.log`、`evidence/batch-r6-after-v2.log`（32/32 PASS）、`evidence/batch-r6-cdp-before.log`、`evidence/batch-r6-cdp-after.log`（8/8 PASS）、`evidence/a2-input-display-table.md`、`evidence/shots/R6-A2-candidate-03-cookie-err.png`、`evidence/batch-r8-stress-100k.log`（D4 21,000/21,000 PASS）、`evidence/batch-r9-neg-pos-v2.log`（NEG-5 RED）。
10. **根因及因果证据**：根因（已证实，产品缺陷）：`4a97141` 中无 `browser-profile-notices.mjs`，`handleClose()` 收到 HTTP 200 即硬编码 `onNotify("已关闭环境并加密保存 Cookie")`，既不核对回执字段也不以 `refresh()` 结果交叉校验。引入 `evaluateProfileCloseResult()` 6 态分类器后，修前 9/9 复现降为修后 0/9。
11. **可落地的修复建议**：实现 `evaluateProfileCloseResult()` 严格校验回执 `ok===true && id===targetId`、新鲜刷新 `ready===true && !runtime_unavailable && typeof running==="boolean" && running===false && !cookie_save_error(_code)` 及 `wasRunning===true`；其他情形只陈述已确认事实。
12. **新增回归测试**：`ui/src/browser-profile-notices.test.mjs`（20 项单元测试）、`cases/a2_profiles_driver.mjs`（32 组）、`cases/a2_profiles_cdp.mjs`（8 组真实 Chromium 窗口验收）、`cases/v2_stress_100k.mjs`（D4 21,000 组 + 700/700 三因素交叉）。
13. **复验记录**：反重力独立本人复跑；`4a97141` + `400f5598...`；R6 驱动 32/32、R6 CDP 8/8、D4 21,000/21,000、UI 451/451 全绿。
14. **阻断判定、负责人与解除阻断最少证据**：修前【阻塞整合】，修后已消除阻断；负责人：反重力；解除阻断最少证据：干净 `#18` 施加 `a2-pr18-profile-notices.patch` 后 `browser-profile-notices.test.mjs` 20/20、`npm test` 451/451、`lint` 0、`build` 通过。
