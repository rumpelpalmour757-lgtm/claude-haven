# RESUME — V2 十轮独立验收

当前：第一轮，环境与版本核对已落盘；尚未完成第一轮简报和第二轮。

固定工作区：`v2-ten-rounds/`；WSL 路径 `<home>/v2-ten-rounds`。git 裸对照仓库 `~/r3/base`（只读用途，已 fetch）。工具：WSL Ubuntu 24.04.4 x86_64、Go1.26.10、Node22.19.0（非要求24）、Python3.12.3、git2.43.0。

已完成命令与证据：
- `scripts/round1-env.sh $ROOT` → `evidence/round1/environment.txt`、`tool-*.txt`、`repo-state.txt`、`commit-*.txt`、`ref-*.txt`、`round1-SHA256SUMS.txt`。
- `scripts/round1-diffs.sh $ROOT` → `versions.json`、`evidence/round1/diffs/*`、`diffs-SHA256SUMS.txt`。

版本清单：`versions.json`。W32 与当前 #18 分支头均为 `4a97141a3abaf4bc02fc527aca965766313ee589`；main = `b516291f98568bb664dceef5e000d6a6deaa6501`。所有清单提交对象检查为0。

已排除/注意：`_output/linux-deps/mihomo` 未在固定版本中检出；真正核心需从授权工作流/构建产物取得，不能用假响应替代。Node24 不可用。此前 DeepSeek 所有通过结论按 V2 撤销，除非能在本工作区提供同版本同输入同断言同环境的原始证据。

下一批：
1. 完成第一轮台账与简报，逐文件读完 round1 full diffs（重点 W24→W25→W26→W32 的 browser-profiles 和 test-proxy-core）。
2. 第二轮调用顺序/状态断言；同时三方向并行准备，但网络503优先。
3. 第三轮下载 W25 工作流日志，获取 mihomo，冷启动交错复现9个503。

恢复前检查：`git -C ~/r3/base status --porcelain` 应只显示该裸对照仓库中已有工作目录，不改正式分支；所有新 worktree 放 `~/r3/v2-*`。不得 push/PR/merge/release。
