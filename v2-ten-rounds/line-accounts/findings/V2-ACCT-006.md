# V2-ACCT-006 — 七版本自定义矩阵已补跑完成，核心矩阵仍未逐版执行

01 唯一问题编号与标题：V2-ACCT-006，固定版本自定义矩阵首次执行受阻，后续已单版本补跑完成；核心 Go 矩阵仍未逐版执行。对应业务约束：第十轮“按具体版本分别给出准入判定；关键证据不足不得准入”。
02 验证状态：【环境受限】。严重程度：【阻塞】（对准入判定而言）。
03 受影响分支与提交：候选完整提交号为 identity `5ca05597f249dc524af96d3cc362ce5ece32513a`；desktop `d3e6f7f5f0eb4d7831a836f415ed587068993f33`；network `7bbe10bc571fef2539b32fc22a303a8ae3adae64`；resume `56265a5eb2bb2a2a8f7a3b982418b8720a178abe`；p0_test `5752c1fb1e1875b1d2fe96573646f7bd1f868b2a`；PR13 `7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f`；PR19 `23631e914e1b8c18c055a21445c258bd917c7e64`。补丁 SHA-256：无。
04 涉及文件与函数：无产品函数；执行脚本为 `scripts/run-version-matrix.sh`，证据目录为 `evidence/versions/`。
05 前置状态、输入与触发窗口：七个 worktree 均按精确提交建立；PR19 的自定义用例完成后，Windows Job runner 以 exit 1073807364 退出，矩阵中断。
06 最短复现步骤与命令：`wsl -d Ubuntu-24.04 -- bash v2-ten-rounds/line-accounts/scripts/run-version-matrix.sh`。
07 预期结果与判据来源：七个版本均完成同断言自定义 Go 用例与核心 Go 用例；判据来自第十轮按版本判定要求。
08 实际结果、频率、影响范围、恢复方式：长矩阵尝试 1 次并中断；随后按单版本分批补跑 7 次，PR19/PR13/identity/desktop/network/resume/p0_test 的自定义 Go 矩阵均为 exit=0、顶层 2/2 pass、子项 5/5 pass、失败 0。核心 Go 矩阵仅 PR19 有完整原始证据，其余 6 个版本仍未执行。
09 脱敏证据：首次长矩阵退出码 1073807364，记录在 `evidence/versions/23631e914e1b8c18c055a21445c258bd917c7e64/custom.log`；补跑证据为各版本 `evidence/versions/<40位提交号>/custom-matrix.log`、`custom-matrix.exit`、`custom-matrix.meta.txt`，汇总在 `rounds/09/final-matrix.tsv`。无产品日志泄露。
10 根因与因果证据：现象为 Windows Job runner 进程异常退出；根因未证实，不能归咎产品。分类：环境限制/证据不足。
11 修复建议：核心 Go 矩阵如需逐版判定，继续沿用 `scripts/run-single-matrix.sh` 的单版本模式，每批 1 个版本并立即落盘；不要把中断记为通过。
12 新增回归测试：无需新增；`cases/v2_account_line_test.go` 已是同版本同断言脚本。
13 复验记录：复验人 v2-accounts；PR19/PR13/identity/desktop/network/resume/p0_test 各 1 次单版本补跑，全部通过；未独立复验。
14 判定：自定义 Go 矩阵的证据不足项已解除；但 PR19/PR13 仍有 V2-ACCT-001/002/003 产品失败，不能进入隔离整合；identity/desktop/network/resume/p0_test 仅完成自定义 Go 矩阵，核心 Go 与 UI 逐版判定仍缺证据，仍暂缓。建议负责人：如需逐版核心判定，lead 分配稳定执行环境后由 v2-accounts 分批补跑。解除所需最少证据：每个候选完整 core.log 与 UI 对应版本原始日志，且失败样本有同判据对照。
