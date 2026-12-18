# V2-ACCT-001 — A 的迟到 423 在切到 B 后把 B 锁住

01 唯一问题编号与标题：V2-ACCT-001，A 请求解锁迟到 423 锁住当前已解锁的 B。对应业务约束：第七轮“同一连接内 A 请求解锁，切到已解锁的 B 后，A 才返回 423；旧事件不得锁住 B”。
02 验证状态：【已复现】。严重程度：【严重】。它不是后端跨账号读写，而是前端把无归属的 423 应用到当前账号。
03 受影响分支与提交：claude/r3-account-network 及其对照。完整提交号：PR19 `23631e914e1b8c18c055a21445c258bd917c7e64`；PR13 `7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f`。两版均复现。补丁 SHA-256：无，本次未修改产品代码。
04 涉及文件与函数：`ui/src/account-lock.mjs`，`createAccountController` 的 `locked()` 与 `refresh()`；对照行范围为该提交版本文件约 237–251 行。测试文件：`cases/ui-pr19/v2-account-late.test.mjs`。
05 前置状态、输入与触发窗口：A 处于解锁状态；A 的 `unlock` 请求已发出但未返回；同一连接的状态刷新先显示 B 已解锁；随后 A 的请求返回 423；全局错误处理调用 `locked()`。注入点是受控 API 的 deferred promise，不使用固定睡眠。
06 最短复现步骤与命令：在 `v2-ten-rounds/line-accounts` 下运行 `node --test cases/ui-pr19/v2-account-late.test.mjs`，或 `node --test cases/ui-pr13/v2-account-late.test.mjs`。失败用例名为“V2 A unlock returning 423 after B is shown must not lock B after the refresh”。
07 预期结果与判据来源：A 的迟到 423 不得改变 B 的界面状态；刷新后 B 仍保持解锁。判据来自第七轮任务原文“旧事件不得锁住 B”。
08 实际结果、频率、影响范围、恢复方式：4/4 次运行失败，PR19 与 PR13 各 2 次。失败断言为“late A 423 locked B”。影响为切换账号后出现错误的锁定界面；后续刷新可恢复，但期间 B 被错误锁住。
09 脱敏证据：退出码 1；TAP 输出见 `evidence/ui-pr19/v2-account-late.tap.txt` 与 `evidence/ui-pr13/v2-account-late.tap.txt`。无真实账号、密钥或个人目录内容。
10 根因与因果证据：现象是 423 被应用到当前账号；根因是 `locked()` 不记录 423 所属请求/账号，直接把 `state.unlocked` 置为 false 并刷新当前账号。修复效果未证实，本次未修改产品代码。分类：产品缺陷。
11 修复建议：在 `act()` 或 API 错误处理中携带发起时的 `binding` 与 `epoch`；`locked()` 仅当 423 属于当前 `binding` 时生效，否则只丢弃该旧请求。对跨账号迟到错误显示“账号已切换”，不得改当前界面。兼容性风险：必须保留真实当前账号锁定仍生效。
12 新增回归测试：`cases/ui-pr19/v2-account-late.test.mjs` 的 A→B 用例；核心断言是切换后所有帧中 B 不得变为 `unlocked:false`，刷新后仍为 B 解锁。反例是 B 真实锁定时必须仍显示锁定。
13 复验记录：复验人 v2-accounts；PR19 与 PR13 各运行 2 次；均失败；未独立复验。
14 判定：阻止 PR19 与 PR13 进入隔离整合。建议负责人：账号页与错误提示（反重力）。解除阻断所需最少证据：同版修复后该用例通过，并补“当前账号真实锁定仍生效”的对照通过。
