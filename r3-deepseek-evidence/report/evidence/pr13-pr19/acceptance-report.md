# PR #13 / PR #19 独立验收报告（账户锁定关系）

生成时间：2026-12-17 03:45 +08:00（Asia/Taipei）  
执行者：独立验收 agent `pr13-pr19`  
仓库：`https://github.com/rumpelpalmour757-lgtm/<wsl-user>-haven`

## 1. 版本与环境

| 角色 | 分支 | 完整提交号 | 直接父提交 | 主题 |
|---|---|---|---|---|
| base | `private/desktop-integration` | `8c552b1a10fd3d20bd894a5322255b8cd3133def` | `83ea4591e7670797c6d640bb1340385e574db291` | Point desktop updates and origin tests at the renamed <wsl-user>-haven repository |
| PR #13 | `<wsl-user>/ui-lock-cover` | `7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f` | `4f0b30851886987a0e0de0346d8838d6391f8819` | Cover a locked account the way the controller shows it |
| PR #19 | `gemini/r3-account-forms` | `0a9f2a3d609cd27f724a75d500eb4ce5c84e4707` | `7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f` | fix(ui): scope AccountGate and AccountRecovery forms by session/account and separate 401 from 423 |

环境：WSL `Ubuntu-24.04`，Linux `6.6.87.2-microsoft-standard-WSL2`，git `2.43.0`，Node `v22.19.0`（`<wsl-home>/node-v22.19.0-linux-x64/bin/node`），Go `go1.26.10`，gcc `13.3.0`。

独立 worktree（只读产品代码，未改产品逻辑）：
- `<wsl-home>/r3/ag13base` @ base
- `<wsl-home>/r3/ag13head` @ PR #13 head
- `<wsl-home>/r3/ag19head` @ PR #19 head

证据目录：`<home>\OneDrive/<docs>\deepseek-harness\default-workspace\r3-report\evidence\pr13-pr19\`

## 2. 重放命令

```bash
# 版本与依赖
git -C <wsl-home>/r3/base merge-base --is-ancestor 8c552b1a10fd3d20bd894a5322255b8cd3133def 7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f
git -C <wsl-home>/r3/base merge-base --is-ancestor 7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f 0a9f2a3d609cd27f724a75d500eb4ce5c84e4707
git -C <wsl-home>/r3/base merge-tree --write-tree 8c552b1a10fd3d20bd894a5322255b8cd3133def 0a9f2a3d609cd27f724a75d500eb4ce5c84e4707
git -C <wsl-home>/r3/base diff --check 7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f 0a9f2a3d609cd27f724a75d500eb4ce5c84e4707

# 差异
git -C <wsl-home>/r3/base diff --stat 8c552b1a10fd3d20bd894a5322255b8cd3133def 7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f
git -C <wsl-home>/r3/base diff --stat 7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f 0a9f2a3d609cd27f724a75d500eb4ce5c84e4707
git -C <wsl-home>/r3/base diff --stat 8c552b1a10fd3d20bd894a5322255b8cd3133def 0a9f2a3d609cd27f724a75d500eb4ce5c84e4707

# 代码级测试（每个 worktree 先放 gitignore 占位 index.html）
mkdir -p <worktree>/internal/workbench/web
printf '<!doctype html><title>test stub</title>\n' > <worktree>/internal/workbench/web/index.html
cd <worktree>/ui
<wsl-home>/node-v22.19.0-linux-x64/bin/node --test src/account-lock.test.mjs src/account-operation.test.mjs

# 独立最小测试（证据目录内，不写产品代码）
<wsl-home>/node-v22.19.0-linux-x64/bin/node --test \
  <home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-report/evidence/pr13-pr19/independent-pr19-behavior.test.mjs
```

## 3. 逐项验收

> 未运行图形界面/端到端。凡涉及 UI 行为判断均标注“**静态审查，未运行**”；代码级测试均实际运行并记录数量、失败数、跳过数、耗时与退出码。

| 项 | 版本 | 预期 | 实际 | 结论 | 证据 | 建议负责人 |
|---|---|---|---|---|---|---|
| 分支依赖与叠加 | #13 / #19 | #19 以 #13 head 为父，形成正确叠加；可无冲突合并到 base | `pr19_parent = 7ed593c…`，`merge-base(base,#13)=base`，`merge-base(base,#19)=base`；`git merge-tree --write-tree base #19` 退出码 0，树 `fa2308ca91f8c2b47d6c3b421468d842a919bb13` 与 #19 树一致 | 通过 | `commit-metadata.txt`、`base-merge-pr19.merge-tree.txt` | lead / 集成负责人 |
| 重复修改与覆盖 | #13→#19 | #19 只增量修改 #13 触及文件，不覆盖/删除 #13 功能 | #19 改 3 文件：`account-lock.mjs`、`account-lock.test.mjs`、`account.jsx`，均为 #13 已改文件的子集；`account-lock.test.mjs` 仅新增 59 行，无删除；#13 的 13 个 locale 文件与 `account-operation.test.mjs` 在 #19 中保持不变 | 通过（静态审查，未运行） | `base-to-pr13.stat.txt`、`pr13-to-pr19.stat.txt`、`base-to-pr19.stat.txt`、`pr13-to-pr19.diff.txt` | Claude（#13）、rumpelpalmour757-lgtm（#19） |
| |
| 锁定 UI 显示 / 实际状态重读 | #13 保留到 #19 | 锁定时隐藏用户名/头像/迁移信息、要求重新认证；覆盖后只由后续 status read 决定实际状态 | #13 新增 `lockedView`（隐藏 `username`/`avatar`/迁移详情，`require_authentication=true`），`lockAccount` 先覆盖再请求，失败后 `reconcile` 重新读状态；#19 未删除该逻辑，并在 `refresh` 423 分支复用 `lockedView` | 通过（静态审查，未运行）；代码级用例通过 | `snapshots/pr19.ui_src_account-lock.mjs:22-33,183-219,251-260`；`snapshots/pr13.ui_src_account-lock.mjs:28-39,177-205`；`pr13.targeted.tap`、`pr19.targeted.tap` | Claude（#13）、rumpelpalmour757-lgtm（#19） |
| |
| 登录与恢复表单清空 | #19 | 会话/账户变化或成功登录后清空敏感输入；恢复模式不串账户 | `accountFormScope` 由 `epoch:binding:mode` 组成；`AccountSignInForm`/`AccountRecovery` 用 `key={formScope}` 强制重挂载；formScope 变化时清 busy/error/自动解锁标记/recovery 模式；成功登录清密码/确认密码；恢复重置用 `startedScope` 防止跨账户回写 | 通过（静态审查，未运行）；代码级用例通过 | `snapshots/pr19.ui_src_account-lock.mjs:71-81`；`snapshots/pr19.ui_src_account.jsx:130-134,189-255,330-398,446-454,530-568`；`pr19.targeted.tap` | rumpelpalmour757-lgtm（#19） |
| |
| 401 / 423 路径分离 | #13→#19 | #13 中 401 与 423 都清空账户属于遗漏；#19 应分离：401 结束会话，423 保留锁定账户视图与绑定 | #19 `refresh` catch 明确拆分：401 调用 `observeStatus(null)` 并清 `account/recovery/deviceCheck`；423 仅在从 unlocked 转入 locked 时 `epoch++`/invalidate，随后 `setAccount(lockedView)` 且保留绑定；同账户重复 423 不换 scope | 通过；#19 修复了 #13 的遗漏 | `snapshots/pr19.ui_src_account-lock.mjs:193-212`；`snapshots/pr19.ui_src_account-lock.test.mjs:347-404`；`independent-pr19-behavior.tap` | rumpelpalmour757-lgtm（#19） |
| |
| 空格/冲突检查 | #13→#19、base→#19 | 无 whitespace error，无合并冲突 | 两次 `git diff --check` 退出码 0；`merge-tree` 退出码 0 | 通过 | `pr13-to-pr19.diff-check.txt`、`base-to-pr19.diff-check.txt`、`base-merge-pr19.merge-tree.txt` | lead / 集成负责人 |

## 4. 测试结果（实际运行）

| 运行项 | 命令 | 用例数 | 通过 | 失败 | 跳过 | 耗时 | 退出码 |
|---|---|---:|---:|---:|---:|---:|---:|
| PR #13 定向代码测试 | `node --test src/account-lock.test.mjs src/account-operation.test.mjs` @ `ag13head/ui` | 47 | 47 | 0 | 0 | wall 614 ms；Node 493.099478 ms | 0 |
| PR #19 定向代码测试 | 同上 @ `ag19head/ui` | 49 | 49 | 0 | 0 | wall 632 ms；Node 390.257226 ms | 0 |
| 独立最小行为测试 | `node --test evidence/.../independent-pr19-behavior.test.mjs` | 1 | 1 | 0 | 0 | wall 436 ms；Node 198.467665 ms | 0 |

说明：
- PR #19 相对 #13 新增 2 个代码级用例，正好对应 `accountFormScope` 稳定性与 401/423 分离；原有 47 个用例全部保留。
- 独立最小测试使用虚构账户 `fictional-binding-a` / `fictional-user`，无网络、无真实凭据、无产品代码写入。
- 未运行 Go 测试：两 PR 的差异仅在 `ui/`，不涉及 Go 代码。

## 5. 涉及文件与行号（以 PR #19 head 为主）

### `ui/src/account-lock.mjs`
- `22-33` `lockedView`：锁定视图隐藏用户名/头像/迁移信息，`require_authentication=true`。
- `43-52` `beginRead` / `observeStatus`：状态重读与 epoch 失效。
- `71-81` `accountFormScope`（#19 新增）：`epoch:device_binding:mode`。
- `183-212` `refresh`：#19 将 401 与 423 分离。
- `215-219` `cover`：锁定/退出前覆盖工作区与恢复密钥页。
- `244-246`、`251-260`：失败后重新读取状态并决定是否恢复工作区。
- `276-295` `act`：写操作用 epoch/binding 判定是否过期。

### `ui/src/account.jsx`
- `130-134` Provider 暴露 `formScope` / `beginFormOperation` / `isFormOperationCurrent`。
- `189-255` `AccountSignInForm`（#19 抽出）：登录/创建表单；成功后 `246-249` 清空密码；`228`/`232`/`234`/`241` 用 operation current 防串账户回写。
- `330-398` `AccountGate`：#19 用 `recoveringScope` 与 `formScope` 控制恢复模式；`342-348` scope 变化时清空本地状态；`361`/`376` 保留 `require_authentication` 门禁。
- `446-454` 登录表单 `key={formScope}`。
- `530-568` `AccountRecovery`：恢复表单 `key={formScope}`，`549-556` 用 `startedScope` 防跨账户回写。
- `434-435`（PR #19 diff 行 923-924）保留 #13 的通知本地化显示。

### 测试与差异证据
- `ui/src/account-lock.test.mjs`（#19）`347-404`：新增 2 个用例。
- `ui/src/account-operation.test.mjs`：#19 未改，仍通过。
- 13 个 locale 文件：#13 修改，#19 未改，翻译完整性用例通过。

## 6. 分支依赖与冲突清单

| 关系 | 结果 |
|---|---|
| #19 base = #13 head | 是，`pr19_parent = 7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f` |
| base → #13 祖先关系 | 是 |
| base → #19 祖先关系 | 是 |
| #13 → #19 祖先关系 | 是 |
| base 与 #19 合并模拟 | 无冲突，`merge-tree` 退出码 0，结果树等于 #19 树 |
| #13 与 #19 文本重叠 | 3 个文件重叠，但 #19 为增量叠加，无功能覆盖 |
| 独立新增文件 | #13 新增 `account-lock.mjs` 与 2 个测试；#19 无新增产品文件 |
| 冲突需人工处理 | 无 |

## 7. 结论与建议

- 结论：**通过独立验收**。#19 以 #13 为 base 是正确叠加；未发现互相覆盖、重复实现或产品逻辑回退。
- #13 的遗漏：原 `refresh` 将 401 与 423 同样处理为 `setAccount(null)`；#19 已修正为 401 清会话、423 保留锁定账户视图与绑定。这是关键且正确的补充。
- 建议：按 base → #13 → #19 顺序集成；发布前由 UI 负责人做一次真实界面冒烟（本报告为静态审查 + 代码级测试，未做 GUI 验证）。
- 负责人建议：#13 `Claude`；#19 `rumpelpalmour757-lgtm`；集成放行 `lead`。

## 8. 剩余风险

1. UI 渲染、React 重挂载、原生 `workbenchReady`/trusted-login 交互未做运行时验证；相关结论为**静态审查，未运行**。
2. PR #19 对 `account.jsx` 有 327 行增量改动（抽出 `AccountSignInForm` 并 scope-key 化），虽代码测试通过，仍需人工 UI 冒烟确认视觉与焦点行为。
3. 多语言目录完整性由代码级用例覆盖，但未做人工译文/RTL 视觉检查。
4. 若未来新增状态变更错误地增加 `epoch`，会主动清空表单；这是当前设计的预期行为，但需在后续改动中保持该约定。

---

证据文件清单见同目录；所有脚本保留失败退出码，测试日志为原始 TAP。
