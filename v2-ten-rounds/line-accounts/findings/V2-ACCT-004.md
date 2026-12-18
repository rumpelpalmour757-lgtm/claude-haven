# V2-ACCT-004 — 已抽取 UI 样本中的翻译用例缺少语言目录

01 唯一问题编号与标题：V2-ACCT-004，翻译回归用例因抽样目录缺少 `internal/uilocale/languages.json` 而失败。对应业务约束：第九轮“分清测试样本生成失败和实际产品断言失败”。
02 验证状态：【环境受限】。严重程度：【轻微】。
03 受影响分支与提交：PR19 `23631e914e1b8c18c055a21445c258bd917c7e64`；PR13 `7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f`。补丁 SHA-256：无。
04 涉及文件与函数：`ui/src/account-operation.test.mjs` 的“the stale-key notices are translated in every catalog”；依赖 `internal/uilocale/languages.json`，该文件未随本次最小 UI 抽样复制。
05 前置状态、输入与触发窗口：从精确提交抽取 `account-lock.mjs` 与 `account-operation.test.mjs` 到独立目录运行，未复制语言资源目录。无并发或时钟因素。
06 最短复现步骤与命令：`node --test cases/ui-pr19/account-operation.test.mjs`，观察第 20 个用例 ENOENT。
07 预期结果与判据来源：完整产品工作树中语言资源存在时该用例应通过；判据来自测试自身读取路径。
08 实际结果、频率、影响范围、恢复方式：PR19 与 PR13 各 1 次失败，错误为 ENOENT；19/20 其他 UI 用例通过。补复制完整 `internal/uilocale` 后即可复测；不是账号逻辑失败。
09 脱敏证据：`evidence/ui-pr19/v2-account-late.tap.txt` 中本次未重跑该用例；先前完整运行输出在会话记录中，未落盘原始 TAP。该项证据不足，不能作为产品通过或失败依据。
10 根因与因果证据：现象为文件路径不存在；根因是抽样不完整，不是产品断言。修复效果未证实。分类：测试样本/环境限制。
11 修复建议：把精确提交下的 `internal/uilocale/languages.json` 与相关目录复制到 `cases/ui-pr19` 和 `cases/ui-pr13` 对应相对位置后重跑；不得放宽断言。
12 新增回归测试：无需新增产品测试；补的是样本完整性检查。
13 复验记录：复验人 v2-accounts；PR19/PR13 各运行一次完整 UI 用例，均 19 pass/1 env fail；未独立复验。
14 判定：不作为产品缺陷单独阻断；但在补齐样本并重跑前，不能声称 UI 套件全绿。建议负责人：账号页与错误提示（反重力）负责补样本，QA 复跑。解除所需最少证据：完整样本下该用例通过的原始 TAP。
