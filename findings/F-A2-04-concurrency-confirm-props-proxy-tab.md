# F-A2-04：档案面板并发控制、确认弹窗属性名与代理设置路由缺陷

01. **唯一问题编号、简短标题、对应业务约束**：`F-A2-04`｜标量 `actingId` 并发串扰、无刷新序列护栏、`onConfirm` 属性错名（`message`/`confirmLabel`）、代理节点跳错 `"proxy"` 页签与初始失败空态误显｜对应 V2 第六轮防重复点击、状态隔离与键盘可达性约束。
02. **验证状态与严重程度**：验证状态：【已复现】；严重程度：【严重】。
03. **受影响分支、提交号、对照版本、补丁 SHA-256 及应用顺序**：`fix/browser-profiles-audit` @ `4a97141a3abaf4bc02fc527aca965766313ee589`；补丁 `patches/a2-pr18-profile-notices.patch`（SHA-256: `400f5598418a281a22351727000c54c33422fd361574fab77ec3c837789dd4d9`，应用顺序 `1`）。
04. **涉及文件、函数或方法、关键行号范围（相对 `4a97141`）**：`ui/src/browser-profiles.jsx`（`actingId` 状态、`refresh()`、8s 轮询 `useEffect`、`handleRotate()`、`handleDelete()`、`"代理节点"` 按钮、列表图标按钮、空状态分支）。
05. **前置状态、输入、进程与线程关系、触发窗口、注入点及环境**：连续点击同一档案关闭按钮、并发操作档案 A/B、点击旋转/删除确认弹窗、点击“代理节点”、初次加载报错；Chromium CDP。
06. **最短复现步骤、单条命令、种子、输入文件和事件顺序**：
    - 单条命令：`node cases/a2_profiles_cdp.mjs --worktree worktrees/pr18-a2 --phase candidate`（用例 `R6-CDP-07` & `R6-CDP-08`）及 `node --test worktrees/pr18-a2/ui/src/browser-profile-notices.test.mjs`。
07. **预期结果及判据来源**：同档案连击关闭仅发出 1 次 `POST /close`；档案 A 操作不影响档案 B；`onConfirm` 传递 `main.jsx` 约定的 `body`/`confirm`；“代理节点”跳转 `"network"`；图标按钮具备 `aria-label`；首次加载失败不显示“还没有浏览器环境档案”。
08. **实际结果、出现频率、影响范围、恢复方式和是否可逆**：修前上述 5 处缺陷全部存在于 `4a97141`；修后连击 3 次仅发 `closeCalls=1`、结构断言 100% 通过、键盘 Tab/Enter 可达。
09. **脱敏证据**：`evidence/batch-r6-cdp-after.log`（`R6-CDP-07` & `R6-CDP-08` PASS）、`worktrees/pr18-a2/ui/src/browser-profile-notices.test.mjs` L814-L854。
10. **根因及因果证据**：单标量 `actingId` + 缺失 `refreshSeqRef`/`mountedRef` + 调用约定错配。改为 `actingIds` `Set` + `actingIdsRef` + `refreshSeqRef` + 按档案隔离的 `profileNotices` 后全部解决。
11. **可落地的修复建议**：已全部落入 `patches/a2-pr18-profile-notices.patch`。
12. **新增回归测试**：`ui/src/browser-profile-notices.test.mjs` 结构回归测试 + `cases/a2_profiles_cdp.mjs` R6-CDP-07/08。
13. **复验记录**：反重力独立本人复跑；全绿通过。
14. **阻断判定、负责人与解除阻断最少证据**：已修复并验证；负责人：反重力。
