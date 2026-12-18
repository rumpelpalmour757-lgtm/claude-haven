# RESUME — V2 账号线中断状态

已落盘：cases 中精确提交抽取的产品 UI 代码、自定义 Go/UI 断言、日志证据、findings V2-ACCT-001..006、rounds/07 与 rounds/09 台账、replay 脚本、README。

已完成：PR19 核心 Go 15 项（13 pass / 1 top-level skip / 0 fail，另有 2 subtest skip）；PR19 自定义 Go 2 顶层 5 子项全 pass；PR19 现有 UI 20 项 19 pass / 1 环境 fail；PR19 与 PR13 自定义 UI 各 4 项全 fail；状态切换 5000 轮/10000 次 pass；重型集成 1000 轮 pass；并发 1/2/4/8 pass。

补跑完成：七版本自定义 Go 矩阵已按单版本分批完成。PR19/PR13/identity/desktop/network/resume/p0_test 均为 exit=0、顶层 2/2 pass、子项 5/5 pass、失败 0；汇总见 `rounds/09/final-matrix.tsv`。首次长矩阵中断记录仍保留为历史证据。

剩余未跑：除 PR19 外的核心 Go 矩阵与逐版 UI 原始日志。恢复前检查：精确 HEAD 用 `git -C ~/r3/v2-acct-<name> rev-parse HEAD` 核对；只读工作树状态；不碰其他 agent 目录。下一条命令：`wsl -d Ubuntu-24.04 -- bash v2-ten-rounds/line-accounts/scripts/run-single-matrix.sh <name> <40-char-commit>`，每版本一批。
