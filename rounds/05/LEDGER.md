当前第5轮｜已实跑：1120｜有效去重：1060｜新发现：无新缺陷（60/60 + 1,000/1,000 全绿，0 帧暴露）｜失败：0｜跳过：0｜受阻：0｜距目标还差：0（本轮门槛已满足）｜证据路径：evidence/batch-r10-matrix60-a1v2.log; evidence/batch-r5-matrix60.log; evidence/batch-r5-rounds1000.log

# 第 05 轮台账：真实 Chromium 窗口 60 组交错与 1,000 轮实测

| 字段 | 实际记录值（由原始日志重算） |
|---|---|
| 轮次 | 第 5 轮 |
| 版本组合 | `pr19-a1 (built React UI)` |
| 测试编号 | `R5-BROWSER-60-MATRIX, R5-BROWSER-1000-ROUNDS` |
| 执行环境 | Playwright Chromium CDP (1280x800 & 640x800) |
| 计划最低样本数 | `1060` |
| 有效唯一场景数（首次验收口径） | `1060` |
| 实际执行总数 | `1120` |
| 通过数 (`pass`) | `1120` |
| 断言失败数 (`fail`) | `0` |
| 执行错误数 (`error`) | `0` |
| 跳过数及逐项原因 (`skip`) | `0`（无跳过） |
| 受阻数 (`blocked`) | `0` |
| 未执行数 (`not_run`) | `0` |
| 复跑次数 (`is_rerun=true`) | `0` |
| 单项耗时之和 / 平均耗时 | `sum=67140.8 ms` / `avg=59.947 ms`（并行墙钟时间见对应批次日志） |
| 关联问题编号 | 无新缺陷（60/60 + 1,000/1,000 全绿，0 帧暴露） |
| 证据相对路径 | `evidence/batch-r10-matrix60-a1v2.log`, `evidence/batch-r5-matrix60.log`, `evidence/batch-r5-rounds1000.log` |
| 未覆盖项 / 边界说明 | 真实 WebView2/WKWebView 桌面原生壳体与真实桌面 OS 文件对话框使用可控桥接模拟；G2 上传候选未送达记为受阻。 |
| 下一轮首条命令 | `node cases/a2_profiles_driver.mjs --worktree worktrees/pr18-orig --phase before --batch batch-r6-before` |
