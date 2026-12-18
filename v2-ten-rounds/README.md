# V2 独立验收工作区

本工作区保存 2026-12-18 十轮验收的原始证据、测试补丁、重放入口与逐轮台账。所有结论仅基于实际执行的记录；历史 DeepSeek、GPT、Claude、Gemini、CI 与提交说明只作线索。未见同版本、同输入、同断言、同环境原始证据的旧“通过”一律撤销，列为待复验。

环境：WSL Ubuntu 24.04.4 / x86_64 / 20 CPU / 7.94 GiB / Go 1.26.10 / Node 22.19.0 / Python 3.12.3 / git 2.43.0。Node 24 不可用；核心二进制 `_output/linux-deps/mihomo` 在固定版本中不存在，须从授权工作流或构建产物取得，不得用假响应替代。

## 首条命令（复现第一轮环境检查）

```bash
bash <home>/v2-ten-rounds/scripts/round1-env.sh <home>/v2-ten-rounds
bash <home>/v2-ten-rounds/scripts/round1-diffs.sh <home>/v2-ten-rounds
```

清理：仅删除本工作区自建临时目录与 worktree，不删除仓库、远程或用户数据。禁止推送、PR、合并、发布或远程构建。
