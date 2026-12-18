当前第2轮｜已实跑：5｜有效去重：3｜新发现：F-A1-01, F-A1-02 (真实 Chromium 复现)｜失败：2｜跳过：0｜受阻：0｜距目标还差：0（本轮门槛已满足）｜证据路径：evidence/batch-r2-cdp-after.log; evidence/batch-r2-cdp-before.log; evidence/batch-r2-ctrl.log

# 第 02 轮台账：可控事件顺序与双轨测试通道

| 字段 | 实际记录值（由原始日志重算） |
|---|---|
| 轮次 | 第 2 轮 |
| 版本组合 | `pr19-orig(0a9f2a3) vs pr19-a1` |
| 测试编号 | `R2-HARNESS-CTRL, R2-HARNESS-BROWSER` |
| 执行环境 | Node 24.22.3 + Chromium CDP 1280x800 |
| 计划最低样本数 | `2` |
| 有效唯一场景数（首次验收口径） | `3` |
| 实际执行总数 | `5` |
| 通过数 (`pass`) | `3` |
| 断言失败数 (`fail`) | `2` |
| 执行错误数 (`error`) | `0` |
| 跳过数及逐项原因 (`skip`) | `0`（无跳过） |
| 受阻数 (`blocked`) | `0` |
| 未执行数 (`not_run`) | `0` |
| 复跑次数 (`is_rerun=true`) | `0` |
| 单项耗时之和 / 平均耗时 | `sum=1001.15 ms` / `avg=200.23 ms`（并行墙钟时间见对应批次日志） |
| 关联问题编号 | F-A1-01, F-A1-02 (真实 Chromium 复现) |
| 证据相对路径 | `evidence/batch-r2-cdp-after.log`, `evidence/batch-r2-cdp-before.log`, `evidence/batch-r2-ctrl.log` |
| 未覆盖项 / 边界说明 | 无额外遗漏，详见总报告边界说明。 |
| 下一轮首条命令 | `node cases/a1_controller_driver.mjs --worktree worktrees/pr19-orig --phase before --round 3 --batch batch-r3-before` |
