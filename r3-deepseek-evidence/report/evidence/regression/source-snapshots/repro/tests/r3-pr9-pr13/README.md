# R3 独立测试：#9 与 #13（锁定或退出时保存失败）

仅测试，不合并。分支 `test/r3-pr9-pr13-*`，起点为联合提交
`5e531deb10578b24c197db1633a593fdfacdf45e`。没有修改任何业务代码或已有测试。
所有账户、密码和恢复密钥都是虚构的测试数据。

这些测试写的是**期望行为**。在 5e531de 上有几项会失败，失败就是复现结果，
不是测试写错；修复后应全部通过。

## 文件

| 文件 | 层级 | 检查什么 |
|---|---|---|
| `internal/workbench/r3_lock_save_failure_test.go` | Go 后端，任何平台 | 保存失败时进程是否已锁定（R3-L1 锁定，R3-L2 退出），用不可写的账户目录模拟保存失败 |
| `internal/workbench/r3_lock_full_disk_linux_test.go` | Go 后端，Linux | 真的把磁盘写满（小 tmpfs）再锁定或退出；重启后“记住我”是否还能免密打开（R3-L3、R3-L4），以及保存成功的对照组 |
| `tests/r3-pr9-pr13/run-go-full-disk.sh` | 脚本 | 在私有挂载命名空间里挂 2 MiB tmpfs 跑上面的测试，并把真实 HTTP 往返存成样例 |
| `ui/src/r3-lock-save-failure.test.mjs` | 前端账户状态逻辑 | A 组：锁屏是否告诉用户“未保存、重启后需核实”，刷新后是否还在，是否不显示给另一账户；B 组：断网、重连、切换账户、挂起、重启（423）后旧工作台和旧恢复密钥是否不再出现；C 组：固定种子的随机顺序（仅限锁定相关操作） |
| `tests/r3-pr9-pr13/render-lock-screen.mjs` | 页面渲染（jsdom 模拟） | 用真实的 AccountProvider、AccountGate、AccountMenu，回放 Go 后端录下的样例，像用户一样点菜单，记录页面上出现的文字 |
| `ui/src/r3-lock-failure-kinds.test.mjs` | 前端账户状态逻辑 | K 组：区分“后台已确认保存失败”（400 加保存失败原文）和“断线后状态未知”（请求没有回复）。前者要说未保存并提醒重启后核实，后者不能写成保存失败；两者提示不能相同；警告只给对应账户；正常轮询保留，被成功的锁定取代后消失 |
| `ui/src/r3-terminal-reconnect-end.test.mjs` | 终端流 | 重连等待期间会话结束，不应再连一次。只对含自动重连的版本有意义（`<wsl-user>/r3-resume-recovery`）；5e531de 没有自动重连，T1 对照组会失败，T2 因此通过不算数 |
| `tests/r3-pr9-pr13/render-forms.mjs` | 页面渲染（jsdom 模拟） | 用真实 AccountProvider、AccountGate 和 DiagnosticBoundary：锁屏密码框和恢复表单在状态换成另一账户后是否还留着输入；恢复页上状态读取返回 401（含续期后仍 401）是否崩成“工作台显示遇到异常”；单次 423 的对照 |
| `tests/r3-pr9-pr13/forms-verdicts.mjs` | 判定 | 读 render-forms 的结果文件，按期望行为给每个场景判通过、失败或未跑；缺文件或中途出错算未跑，不算通过 |
| `tests/r3-pr9-pr13/fixtures/<提交>/` | 样例 | 由 Go 测试在对应提交上录下的真实请求和回复 |

## 命令

```sh
# 后端（任何平台；Linux 下不设 R3_FULL_FS_DIR 时满盘用例会跳过并注明）
go test -count=1 -run TestR3 -v ./internal/workbench/

# 后端满盘（Linux，需 root 或可用用户命名空间），同时录样例
tests/r3-pr9-pr13/run-go-full-disk.sh /tmp/r3-fixtures

# 前端逻辑（在 ui 目录）
node --test src/r3-lock-save-failure.test.mjs
# 只重跑某个随机种子
R3_FIRST_SEED=5 R3_RANDOM_RUNS=1 node --test src/r3-lock-save-failure.test.mjs
# 把随机失败的步骤写成 JSON
R3_FAILURES_OUT=/tmp/r3-failures node --test src/r3-lock-save-failure.test.mjs

# 页面渲染模拟（需 npm ci；jsdom 不在仓库依赖里，用 R3_JSDOM 指向装有 jsdom 的目录）
R3_JSDOM=/dir/that/has/node_modules/jsdom tests/r3-pr9-pr13/run-render.sh ui tests/r3-pr9-pr13/fixtures/5e531de /tmp/r3-render
# 两类失败的区分（在 ui 目录）
node --test src/r3-lock-failure-kinds.test.mjs
# 终端重连等待期间会话结束（在含自动重连的版本的 ui 目录）
node --test src/r3-terminal-reconnect-end.test.mjs
# 表单与 401/423 页面模拟；场景：switch-login switch-recovery renew-401 plain-401 single-423 lock-401
R3_JSDOM=/dir/that/has/node_modules/jsdom node tests/r3-pr9-pr13/render-forms.mjs ui switch-login /tmp/r3-forms.json
# 为复测 PR #19 新增的场景：same-login same-recovery switch-back-login offline-login 423-then-switch
# 判定（结果文件名为 <目录>/<前缀>-<场景>.json）
node tests/r3-pr9-pr13/forms-verdicts.mjs /tmp/r3-forms-dir mybuild
```

## 局限

- jsdom 没有排版和绘制，也不是桌面应用。它只说明 React 把哪些文字放到了页面上。
  真机（Windows、macOS 桌面应用）结果另列，没跑就写“未测”。
- 前端逻辑测试里，锁屏显示什么是按 `account.jsx` 的 AccountGate 写的模型；
  渲染模拟用的是真实组件，两者结论一致才算数。
- 随机顺序测试只覆盖一个页面里的锁定、挂起、退出、生成恢复密钥和状态刷新。
  跨模块（登录、锁定、重连）的随机属性测试归 #7 的测试会话。
- 虚拟机暂停不等于整机睡眠；这里的“挂起”只是后端的 `/account/suspend`。
