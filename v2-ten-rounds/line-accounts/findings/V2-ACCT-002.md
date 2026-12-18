# V2-ACCT-002 — 操作最终 401 后旧 unlocked=true 重新显示工作区

01 唯一问题编号与标题：V2-ACCT-002，创建/重置期间最终 401 后，旧状态读取把工作区重新显示。对应业务约束：第七轮“创建、解锁、重置密码期间发起状态刷新，先让操作收到最终 401，再返回旧的 unlocked=true；旧状态不能重新显示工作区”。
02 验证状态：【已复现】。严重程度：【阻塞】。
03 受影响分支与提交：PR19 `23631e914e1b8c18c055a21445c258bd917c7e64`；PR13 `7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f`。两版均复现。补丁 SHA-256：无，本次未修改产品代码。
04 涉及文件与函数：`ui/src/account-lock.mjs` 的 `refresh()`、`locked()` 与状态序列；测试 `cases/ui-pr19/v2-account-late.test.mjs`。
05 前置状态、输入与触发窗口：A 已解锁；`recovery-generate` 或 `recovery-reset` 在途；操作先收到 401；随后 `/account` 状态读取返回旧 `unlocked=true`。用受控 Promise 排序，不用睡眠。
06 最短复现步骤与命令：`node --test cases/ui-pr19/v2-account-late.test.mjs`；失败用例“V2 final 401 then stale unlocked=true cannot restore recovery-generate result or workspace”与 recovery-reset 同名用例。
07 预期结果与判据来源：401 后不得因旧状态读取重新显示工作区或恢复密钥页；判据来自第七轮任务原文。
08 实际结果、频率、影响范围、恢复方式：PR19 2/2、PR13 2/2 失败，断言“old unlocked=true restored the workspace”。影响为会话失效后错误露出工作区，属于任务明确列出的整合阻断项。
09 脱敏证据：退出码 1；`evidence/ui-pr19/v2-account-late.tap.txt`、`evidence/ui-pr13/v2-account-late.tap.txt`。
10 根因与因果证据：现象是 401 后的读取仍可应用旧 `unlocked=true`；根因是控制器没有单调的“会话已失效/当前 epoch 不可恢复”状态，`locked()` 触发的刷新可重新打开工作区。修复未实施，分类产品缺陷。
11 修复建议：在最终 401 时使当前 `sequence/epoch` 永久失效，直到新的明确登录/解锁成功；`refresh()` 对该 epoch 返回的旧视图一律丢弃；恢复密钥页同样受此门控。兼容性风险：合法新会话必须能通过新的登录动作重新打开，不能永久锁死。
12 新增回归测试：同上 401 用例；核心断言为 401 后所有帧不得出现 `device_binding=A && unlocked=true`，恢复密钥保持 null。反例是合法新登录后刷新应恢复。
13 复验记录：复验人 v2-accounts；PR19/PR13 各 2 次；均失败；未独立复验。
14 判定：阻止 PR19 与 PR13 进入隔离整合。建议负责人：账号页与错误提示（反重力），后端会话失效语义由账号后端（Claude Code）确认。解除阻断所需最少证据：修复后两版同用例通过，且合法新会话恢复用例通过。
