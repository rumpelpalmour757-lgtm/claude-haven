# F-A1-03：`GET /api/account` 返回 423 引发 `api.js → locked() → refresh()` 同步递归循环

01. **唯一问题编号、简短标题、对应业务约束**：`F-A1-03`｜`GET /api/account` 自身返回 423 时经 `api.js:69` 触发重复 `locked()` 与额外 `/api/account` 刷新循环｜对应 V2 A1 事件来源与刷新收敛约束。
02. **验证状态与严重程度**：验证状态：【已复现】；严重程度：【严重】。
03. **受影响分支、提交号、对照版本、补丁 SHA-256 及应用顺序**：`gemini/r3-account-forms` @ `0a9f2a3d609cd27f724a75d500eb4ce5c84e4707`；补丁 `patches/a1-pr19-account-events.patch`（SHA-256: `881d48ebcf9cd5085a5e7e4679530f5e8008b4bb3dad8c8830303b5a4e6c0d5c`，应用顺序 `1`）。
04. **涉及文件、函数或方法、关键行号范围（相对 `0a9f2a3`）**：`ui/src/api.js` L69；`ui/src/account-lock.mjs` `refresh()` L200-L208 与 `locked()` L304-L315。
05. **前置状态、输入、进程与线程关系、触发窗口、注入点及环境**：`AccountProvider` 已挂载并订阅 `cage-account-locked`，`GET /api/account` 返回 `HTTP 423`；Node 24.22.3 真实 `api.js` + `account-lock.mjs`。
06. **最短复现步骤、单条命令、种子、输入文件和事件顺序**：
    - 步骤：执行 `ctrl.refresh()` 发起 `GET /api/account`，响应 `423`；观察 `cage-account-locked` 派发次数与额外 `/api/account` 请求数。
    - 单条命令：`python3 replay_case.py --root . --run-id batch-r4-after-0014 --seed 2026121802`
07. **预期结果及判据来源**：`/account` 自身的 423 应由 `refresh()` 捕获并直接处理，不得再经 `cage-account-locked` 触发二次 `refresh()` 放大请求。
08. **实际结果、出现频率、影响范围、恢复方式和是否可逆**：修前 `0a9f2a3` 每次 `GET /account` 返回 423 都会同步触发 `locked()` 再发一次 `GET /account`（实测 `extraFetches=2`），且使 `account-lock.mjs:200-208` 成为生产死代码；100% 必现。
09. **脱敏证据**：`evidence/batch-r4-before.log`、`evidence/batch-r4-after-v2.log`、`evidence/batch-r8-stress-100k.log`（D2 `api_get_account_guard` 3,500/3,500 PASS）。
10. **根因及因果证据**：`api.js:69` 仅排除了 `path.startsWith("/client/")`，未排除 `path === "/account"`。在 `api.js` 排除 `path === "/account"` 并在 `locked()` 双重防卫 `detail?.path !== "/account"` 后，额外请求降为 `0`。
11. **可落地的修复建议**：`api.js` 对 `path === "/account"` 与 `/client/*` 不派发 `cage-account-locked`；`account-lock.mjs` 的 `locked()` 若收到 `detail?.path === "/account"` 不再触发二次 `refresh()`。
12. **新增回归测试**：`cases/a1_controller_driver.mjs`（R4 `api_account_423_no_spin`）、`cases/v2_stress_100k.mjs`（D2 `api_get_account_guard` 3,500 组）。
13. **复验记录**：反重力独立本人复跑；修前失败 → 修后 R4 15/15、R8 D2 21,000/21,000 全绿。
14. **阻断判定、负责人与解除阻断最少证据**：已修复并随 A1 补丁一并验证；负责人：反重力。
