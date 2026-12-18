# F-A2-03：运行态不可用、配置与已生效区域混淆及列表/卡片/Toast 提示缺失

01. **唯一问题编号、简短标题、对应业务约束**：`F-A2-03`｜未处理 `runtime_unavailable`、未区分配置值与已生效运行时值、未在列表/卡片/Toast 同步呈现运行告警｜对应 V2 第六轮约束与验收问题③。
02. **验证状态与严重程度**：验证状态：【已复现】；严重程度：【严重】。
03. **受影响分支、提交号、对照版本、补丁 SHA-256 及应用顺序**：`fix/browser-profiles-audit` @ `4a97141a3abaf4bc02fc527aca965766313ee589`；补丁 `patches/a2-pr18-profile-notices.patch`（SHA-256: `400f5598418a281a22351727000c54c33422fd361574fab77ec3c837789dd4d9`，应用顺序 `1`）。
04. **涉及文件、函数或方法、关键行号范围**：`ui/src/browser-profiles.jsx`（卡片视图、列表视图、顶部状态条）；新增 `ui/src/browser-profile-notices.mjs` `describePanelRuntimeState()`、`describeProfileEffectiveRegion()`、`describeProfileRuntimeNotices()`、`mergeProfileRuntimeSnapshot()`、`formatProfileNoticesToast()`。
05. **前置状态、输入、进程与线程关系、触发窗口、注入点及环境**：接口返回 `runtime_unavailable: true`、`session_override_error`、`navigation_error`、`runtime_locale` 与手动配置不一致、`downloads_denied: true`、`dropped_partitioned_cookies > 0`；真实 Chromium 640px / 960px@150% / 1280px 视口。
06. **最短复现步骤、单条命令、种子、输入文件和事件顺序**：
    - 单条命令：`node cases/a2_profiles_cdp.mjs --worktree worktrees/pr18-orig --phase before --batch repro-a2-03`
07. **预期结果及判据来源**：V2 第六轮：`runtime_unavailable` 不得显示绿色就绪与 `0` 运行中；配置时区/语言与已生效时区/语言/区域必须清晰分栏且停止态不得伪造“已生效”；卡片、列表、Toast 提示一致、去重且在不同断点可达。
08. **实际结果、出现频率、影响范围、恢复方式和是否可逆**：修前 `4a97141` 在 `runtime_unavailable=true` 时仍显示绿色就绪、`0` 运行中，完全忽略 `session_override_error`/`navigation_error`/`runtime_locale`/`downloads_denied`/`dropped_partitioned_cookies`；真实 Chromium R6 CDP 修前 5/8 失败 → 修后 8/8 通过。
09. **脱敏证据**：`evidence/batch-r6-cdp-before.log`、`evidence/batch-r6-cdp-after.log`、`evidence/shots/R6-A2-candidate-04-list-view.png`、`evidence/shots/R6-A2-candidate-05-narrow640.png`、`evidence/shots/R6-A2-candidate-06-zoom150.png`。
10. **根因及因果证据**：`4a97141` 前端未消费后端新增运行态告警与 `runtime_*` 字段。补丁接入统一视图模型并在卡片/列表/Toast 共享去重渲染后 8/8 CDP 与 21,000/21,000 D4 全部通过。
11. **可落地的修复建议**：保持配置值与运行态 `runtime_timezone`/`runtime_language`/`runtime_locale` 分离显示；绝不为后端未确认的指纹项（WebGL/Canvas/audio_description）伪造“已生效”。
12. **新增回归测试**：`ui/src/browser-profile-notices.test.mjs`、`cases/a2_profiles_cdp.mjs`（R6-CDP-04/05/06）。
13. **复验记录**：反重力独立本人复跑；真实 Chromium 640px / 960px@150% / 1280px 全绿。
14. **阻断判定、负责人与解除阻断最少证据**：已修复并验证；负责人：反重力。
