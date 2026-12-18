# V2 账号与桌面切换线状态（中断交接）

## 结论
PR19 `23631e914e1b8c18c055a21445c258bd917c7e64` 与 PR13 `7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f` 均不得进入隔离整合：迟到 423 会锁住切换后的 B；最终 401 后旧 `unlocked=true` 可重新显示工作区。其余候选未完成同断言矩阵，证据不足。

## 环境
WSL Ubuntu-24.04、Go 1.26.10、Node 22.19.0。精确提交 worktree 位于 `~/r3/v2-acct-pr19`、`~/r3/v2-acct-pr13`、`~/r3/v2-acct-identity`、`~/r3/v2-acct-desktop`、`~/r3/v2-acct-network`、`~/r3/v2-acct-resume`、`~/r3/v2-acct-p0test`。仅建立临时 `internal/workbench/web/index.html` 占位资源以满足 `go:embed`，未改产品逻辑。

## 首条命令
- 最短失败复现：`pwsh -File v2-ten-rounds/line-accounts/replay/replay-late-account.ps1`
- Go 正向对照：`wsl -d Ubuntu-24.04 -- bash v2-ten-rounds/line-accounts/scripts/run-custom-go.sh`
- 重型与并发：`wsl -d Ubuntu-24.04 -- bash v2-ten-rounds/line-accounts/scripts/run-heavy-concurrent.sh`

## 清理
只删除本线自建 `~/r3/v2-acct-*` worktree 和本目录临时产物。禁止 push/PR/merge/release。
