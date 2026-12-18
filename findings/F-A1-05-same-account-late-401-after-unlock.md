# F-A1-05：105K 压力测试新发现 — 同账号解锁前发起的旧操作迟到 401 误清已解锁新会话

01. **唯一问题编号、简短标题、对应业务约束**：`F-A1-05`｜同账号由锁屏解锁（`false→true`）后，解锁前发起的旧 `act()` 迟到返回 401 时绕过 `epoch` 守卫误清已解锁会话｜对应 V2 第三轮约束（“已经失效的旧请求也不能清空新登录账号”）。
02. **验证状态与严重程度**：验证状态：【已复现】（由 Round 8 105,000 组去重压力测试首次捕获 400/21,000 失败）；严重程度：【阻塞】。
03. **受影响分支、提交号、对照版本、补丁 SHA-256 及应用顺序**：
    - 首次出现版本：A1 候选第 1 版（基于 `0a9f2a3` + `eb6b4681f591cde7d126614024942b1a57673a10e4e92affd26e7b9041a44d03`）
    - 修复版本：A1 候选第 2 版 `patches/a1-pr19-account-events.patch`（SHA-256: `881d48ebcf9cd5085a5e7e4679530f5e8008b4bb3dad8c8830303b5a4e6c0d5c`，应用顺序 `1`）。
04. **涉及文件、函数或方法、关键行号范围（相对 A1 候选补丁）**：`ui/src/account-lock.mjs` `beginOperation()` L78 与 `act()` 401 `catch` 分支 L354。
05. **前置状态、输入、进程与线程关系、触发窗口、注入点及环境**：账号 `synth-A` 处于锁定态（`generation=1, epoch=1`）；旧 `act("unlock")` 滞留；期间同账号 `synth-A` 通过刷新变为 `unlocked=true`（`generation=2, epoch=1`）；随后旧 `act("unlock")` 返回 `401`。
06. **最短复现步骤、单条命令、种子、输入文件和事件顺序**：
    - 步骤：锁定 `synth-A` → 发起 `act("unlock")` 滞留 → 合法 `refresh()` 返回同账号 `synth-A` `unlocked=true` → 放行旧 `act("unlock")` 返回 `401`。
    - 单条命令：`node --test worktrees/pr19-a1/ui/src/account-lock.test.mjs`（用例 `"late 401 from pre-unlock operation on same account does not wipe newly unlocked session"`）。
07. **预期结果及判据来源**：V2 第 03 节第三轮：同账号或不同账号的新已解锁会话不得被更早代次发起的迟到 401 清空。
08. **实际结果、出现频率、影响范围、恢复方式和是否可逆**：
    - A1 候选 v1：Domain 1 压测 `400/21,000` 组（全部命中 `synth-A>synth-A | late_401_new_login`）被误清为 `account=null`。
    - A1 候选 v2：Domain 1 `21,000/21,000 PASS`（`0` 失败），`account-lock.test.mjs` `34/34 PASS`，`npm test` `506/506 PASS`。
09. **脱敏证据**：`evidence/batch-r8-stress-100k.log`（D1 21,000/21,000 PASS）、`worktrees/pr19-a1/ui/src/account-lock.test.mjs` L512-L554、`evidence/cross-repro-3x3.json`。
10. **根因及因果证据**：根因（已证实，A1 v1 增量实现遗漏）：`observeStatus()` 在同账号 `false→true` 解锁时有意保持 `state.epoch` 不变（避免影响恢复密钥流程），仅推进 `state.generation += 1`；但 A1 v1 的 `act()` 401 `catch` 仅检查 `operationCurrent(state, operation)`（只比对 `epoch` 未比对 `generation`），导致旧 `act()` 迟到 401 越过解锁边界。在 `beginOperation` 记录 `generation` 并在 401 `catch` 校验 `operation.generation === state.generation` 后彻底消除且零回归。
11. **可落地的修复建议**：`beginOperation` 返回 `{ epoch: state.epoch, generation: state.generation, binding: state.binding, action }`；`act()` 的 401 `catch` 增加 `operation.generation === state.generation` 守卫。
12. **新增回归测试**：`ui/src/account-lock.test.mjs` 第 34 条单元测试 + `cases/v2_stress_100k.mjs` D1 `late_401_new_login` 3,000 组。
13. **复验记录**：反重力独立本人复跑；A1 v2 补丁上 R3 11/11、R4 15/15、R8 D1 21,000/21,000、R9 12/12 全绿。
14. **阻断判定、负责人与解除阻断最少证据**：已在最终交付的 A1 v2 补丁（`881d48eb...`）中修复并验证；负责人：反重力。
