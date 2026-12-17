# PR #20 / #21 独立验收报告

## 范围与环境
- 任务: 独立核对 PR #20/#21 与 R/N/cont/I 分支兼容性；只读产品代码，未推送/合并/发布。
- 环境: WSL Ubuntu 24.04.4 LTS, Linux 6.6.87.2-microsoft-standard-WSL2 x86_64, git 2.43.0, go1.26.10 linux/amd64, node v22.19.0, gcc 13.3.0。详见 evidence/environment.txt。
- 提交: PR20 68b1e3eddab9f609652a4194727e7076ca79adc9 (base 56265a5eb2bb2a2a8f7a3b982418b8720a178abe); PR21 725d8febb345224f141dc175485d8d67dc81438e (base d3e6f7f5f0eb4d7831a836f415ed587068993f33); R=56265a5eb2bb2a2a8f7a3b982418b8720a178abe; N=7bbe10bc571fef2539b32fc22a303a8ae3adae64; cont=df98a2d645c641e060a0c8bb431e02355e1de613（候选，未视为已合并）。
- 专用 detached worktree: ~/r3/ag20, ~/r3/ag21, ~/r3/ag20combo, ~/r3/ag21combo；未触碰 lead 的 worktree。
- 注：仓库另有 7bbe10b 提交，与指定 N 提交的 tree 均为 5e4bbfd251ca72c8cfc2691560d7e095c97f964e，内容等价；本次以 lead 指定的 2fcdf1e9 为 N。

## 逐项结果
### A. PR #20 终端自动重连二次校验
- 提交: 68b1e3eddab9f609652a4194727e7076ca79adc9（父 56265a5eb2bb2a2a8f7a3b982418b8720a178abe）
- 变更: ui/src/terminal-stream.mjs:47-57；ui/src/terminal-stream.test.mjs:1-10, 364-403。
- 预期: 定时器触发时再次检查 visible/ended；会话在回退期间结束后不自动重连；已完成会话的首次历史回放和手动 reconnect 仍可用；原自动重连/取消/结束语义不回退。
- 实际（运行验证）:
  - 命令: ~/node-v22.19.0-linux-x64/bin/node --test ~/r3/ag20/ui/src/terminal-stream.test.mjs
  - 结果: exit 0；10 tests, 10 pass, 0 fail, 0 skipped, 164.744825 ms；证据 node-pr20.log。
  - 命令: ~/node-v22.19.0-linux-x64/bin/node --test ~/r3/ag20combo/ui/src/terminal-stream.test.mjs
  - 结果: exit 0；10 tests, 10 pass, 0 fail, 0 skipped, 116.739373 ms；证据 node-finalcombo.log。
- 静态审查，未运行：visible 二次校验位于 timer callback（line 53），onclose 仍在 249-258 判定 live 并 scheduleRetry；setVisible(false) 在 270-275 已 cancelRetry，因此新增的 visible 判断是防御性冗余，不改变当前公开 API 行为。手动 reconnect 路径不检查 ended，fixture 测试 379-403 明确覆盖“历史回放/手动重连不受影响”。建议负责人：PR20 作者（UI 终端流）。

### B. #21 默认账户/独立桌面归属回归测试
- 提交：725d8febb345224f141dc175485d8d67dc81438e（base d3e6f7f5f0eb4d7831a836f415ed587068993f33），仅新增 internal/workbench/r3_account_scope_regression_test.go，313 行，2 个测试函数（line 10, line 133）。未改产品逻辑。
- 运行命令（每个 worktree 先执行 mkdir -p internal/workbench/web; printf html stub > internal/workbench/web/index.html）：
  cd <worktree> && /usr/local/go/bin/go test ./internal/workbench -run '^TestR3(DefaultAccount|IndependentDesktop)ScopeOwnershipStartupAndWrongIdentityRejection$' -count=1 -v
- 预期/实际：2 tests, 2 PASS, 0 FAIL, 0 SKIP。
  - 独立 #21（I base, worktree ag21）：exit 0，0.109s，证据 go-pr21.log。
  - I+N+cont（worktree ag21combo, commit 1b96d05a6fe0db02f71544ebb524b3488728cb55）：exit 0，2/2 PASS，0 fail，0 skip，4.716s，证据 go-p21comb.log。
  - 全量组合 #20+cont+N+#21（worktree ag20combo, commit 3392191cfbe0d127472e50d70554f91d43fd6980）：exit 0，2/2 PASS，0 fail，0 skip，0.144s，证据 go-finalcombo.log。
- 静态审查，未运行：断言覆盖 default/独立桌面两类环境的 owner identity、LOGIN_OWNER、ACCOUNT_BROWSER、confinement 参数顺序、错误身份拒绝、多账号拒绝、probe 失败 fail-closed、未授权桌面不调用 desktopAction。与 I/N/R/cont 组合无断言放宽，未见测试互相覆盖。

### C. R/N/cont 连接恢复与 #20 兼容性
- R=56265a5eb2bb2a2a8f7a3b982418b8720a178abe，N=7bbe10bc571fef2539b32fc22a303a8ae3adae64，cont=df98a2d645c641e060a0c8bb431e02355e1de613（按任务说明，不视为已合并）。
- 静态审查，未运行：
  - #20 只在 scheduleRetry 的 setTimeout 回调入口增加第二个 visible/ended 复检，不改 connect/restore/pause/replay 逻辑；setVisible(false) 仍取消 timer（terminal-stream.mjs line 270-275），手动 reconnect 仍可访问已结束会话（测试 line 379-403），因此与 R 的连接恢复、N 的命名空间清理和 cont 的 relay 恢复回退修正没有行为冲突。
  - R 的 relay 恢复请求保留在 account_network.go:370；cont 的 backoff/round 修正在 account_network_recovery.go:41-129；N 的 namespace 清理保留在 account_network.go:628,697,770-780；I 的 confinement 包装保留在 account_network.go:484,503,556+。组合树中三者同时存在。
- 运行（全量组合 worktree ag20combo）：cd ~/r3/ag20combo && /usr/local/go/bin/go test ./internal/workbench -run 'TestAccountRelay|TestAttachRestoresRelays' -count=1 -v
  - 预期/实际：4 tests, 4 PASS, 0 FAIL, 0 SKIP，exit 0，0.444s，证据 go-relay-finalcombo.log。

### D. merge-tree / detached worktree 组合验证
- merge-base 检查：PR20 base 是 PR20 祖先；PR21 base 是 PR21 祖先；cont 含 R 但不含 N；N 不含 R/I；PR20/PR21 分叉于 5e531deb10578b24c197db1633a593fdfacdf45e。
- git merge-tree --write-tree 结果（exit 0，输出仅 tree id，无 conflict blocks；证据 merge-*.txt）：
  - PR20+cont: 5963a962c41c747928c3a3c55a45d5ca4f65606b
  - PR20+N: 02ea7f18d262affcdb37d98fda46aeb395d3d01a
  - PR21+cont: 8f851fd7fb6cd4fd4835b62b1ff7fe06fdbc9f3f
  - PR21+N: 27a8f4a04c4d56cd3d7b92ea7e2a1d67f96791d8
  - PR20+PR21: 85f573b56cca69cba35d534e2d1db01132918e61
  - PR20+cont+N: 86e96775f0e1d0b51e0ce92f8f7db123c3ca3f06
  - PR21+cont+N: 0085881a005424b880aae62fb8c5bbf7d9da1104
  - PR20+cont+N+#21: 09f5b06ba8a8221107ae29bd82a8bca827ff9537
- 验证提交（本地 detached，仅对象，不改分支/PR、未推送/合并）：ag21combo 1b96d05a6fe0db02f71544ebb524b3488728cb55；ag20combo 3392191cfbe0d127472e50d70554f91d43fd6980。
- 文件重叠清单（静态审查，未运行；combine tree 自动合并成功，仍需保留两侧行为）：
  1. internal/workbench/account_network.go：R 增加 relay 非预期退出后的 restore 请求；N 增加 dropAccountNetwork 及多处 exit 清理；I 增加 confinement scope 和 wrapAccountNamespace 可变参数。最终树中 line 370, 628, 697, 770, 484, 503, 556+ 均保留。建议负责人：R/N/I 网络与隔离 owner 联合复核。
  2. internal/workbench/account_network_recovery.go：R 新增恢复器；cont 修正 round 内请求与成功重置 backoff；N/I 未改该文件。建议负责人：cont/R owner。
  3. ui/src/terminal-stream.mjs：PR20 增 timer 复检；R base 已有自动重连逻辑；N/cont/I/#21 未改该文件。建议负责人：PR20 owner。
  4. internal/workbench/r3_account_scope_regression_test.go：#21 新增测试文件，不改产品；与其他 PR 无文件冲突。建议负责人：#21/I owner。

## 失败/跳过与退出码
- 所有上述实际运行均 exit 0；无失败用例、无跳过用例。未保留失败退出码，因为没有失败发生。
- 未对未指定组合重复他人同版本同输入同环境的检查。

## 剩余风险
- 静态审查，未运行：visible 在 timer 触发时的复检没有独立测试直接注入“timer 存活但 visible=false”的状态；公开 setVisible(false) 会取消 timer，因此当前风险低，但若未来另有路径改变可见性需补直接测试。
- 静态审查，未运行：account_confine_test.go 的 isolation 相关变更来自 I/c40aae8 分支，组合树自动合并，但本次只跑 Go 层 #21 测试与 relay 测试，未运行 Linux root 命名空间/Python confinement 全量 CI。
- cont 候选修复仅作为组合输入验证，未视为已合并；合并顺序变化理论上可能产生不同冲突呈现，本次按 PR head + cont + N + PR21 顺序验证。
- N 的指定提交 2fcdf1e9 与仓库中 7bbe10b 内容 tree 相同，本报告以指定 SHA 为准。
EOF
