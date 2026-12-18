# V2-ACCT-003 — create/unlock 的 401 后旧 unlocked=true 同样回写

01 唯一问题编号与标题：V2-ACCT-003，create/unlock 在最终 401 后接受旧 unlocked=true。对应业务约束：第七轮“创建、解锁……期间……最终 401……旧状态不能重新显示工作区”。
02 验证状态：【已复现】。严重程度：【阻塞】。
03 受影响分支与提交：PR19 `23631e914e1b8c18c055a21445c258bd917c7e64`；PR13 `7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f`。补丁 SHA-256：无。
04 涉及文件与函数：`ui/src/account-lock.mjs` 的 `act()` 与 `refresh()`；测试 `cases/ui-pr19/v2-account-late.test.mjs`。
05 前置状态、输入与触发窗口：create 或 unlock 请求先收到 401；随后旧 `/account` 返回 `unlocked=true`。受控 Promise 排序。
06 最短复现步骤与命令：`node --test cases/ui-pr19/v2-account-late.test.mjs`；失败用例“V2 create/unlock follow-up after session 401 cannot apply a stale unlocked=true reply”。
07 预期结果与判据来源：会话 401 后旧状态不得重新打开 A；判据来自第七轮任务原文。
08 实际结果、频率、影响范围、恢复方式：PR19 与 PR13 均失败，断言“create wrote stale unlocked=true”。影响同 V2-ACCT-002，入口不同，保留独立样本。
09 脱敏证据：退出码 1；`evidence/ui-pr19/v2-account-late.tap.txt`、`evidence/ui-pr13/v2-account-late.tap.txt`。
10 根因与因果证据：与 V2-ACCT-002 同一根因（401 后的读取未失效），但入口为 create/unlock，不能只修 recovery 路径。修复未实施。分类产品缺陷。
11 修复建议：将 401 的 epoch 失效逻辑放在统一 API 错误处理，不区分 create/unlock/reset；任何旧 epoch 的 `/account` 视图均丢弃。兼容性风险：首次创建账户成功后的合法刷新必须仍能显示。
12 新增回归测试：同上 create/unlock 用例；核心断言为 401 后所有帧不得出现 A 解锁。反例是合法 create/unlock 成功后刷新可显示。
13 复验记录：复验人 v2-accounts；PR19/PR13 各 2 次；均失败；未独立复验。
14 判定：阻止 PR19 与 PR13 进入隔离整合。建议负责人：账号页与错误提示（反重力）。解除阻断所需最少证据：修复后该入口与 recovery 入口同时通过，合法登录对照通过。
