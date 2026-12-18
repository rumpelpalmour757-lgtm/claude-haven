当前第1轮｜已实跑：4｜有效去重：0｜新发现：F-A1-01..04, F-A2-01..05, F-A3-01..04 (静态定位)｜失败：0｜跳过：0｜受阻：0｜距目标还差：0（本轮门槛已满足）｜证据路径：evidence/batch-r1.log

# 第 01 轮台账：建立真实版本与界面基线

| 字段 | 实际记录值（由原始日志重算） |
|---|---|
| 轮次 | 第 1 轮 |
| 版本组合 | `0a9f2a3 + 4a97141 (clean baselines)` |
| 测试编号 | `R1-ENV-01, R1-PR19-BASE, R1-PR18-BASE, R1-VERIFIER-SELF` |
| 执行环境 | Win11 + Node 24.22.3 + Python 3.12 |
| 计划最低样本数 | `4` |
| 有效唯一场景数（首次验收口径） | `0` |
| 实际执行总数 | `4` |
| 通过数 (`pass`) | `4` |
| 断言失败数 (`fail`) | `0` |
| 执行错误数 (`error`) | `0` |
| 跳过数及逐项原因 (`skip`) | `0`（无跳过） |
| 受阻数 (`blocked`) | `0` |
| 未执行数 (`not_run`) | `0` |
| 复跑次数 (`is_rerun=true`) | `0` |
| 单项耗时之和 / 平均耗时 | `sum=45073.0 ms` / `avg=11268.25 ms`（并行墙钟时间见对应批次日志） |
| 关联问题编号 | F-A1-01..04, F-A2-01..05, F-A3-01..04 (静态定位) |
| 证据相对路径 | `evidence/batch-r1.log` |
| 未覆盖项 / 边界说明 | 无额外遗漏，详见总报告边界说明。 |
| 下一轮首条命令 | `node cases/a1_controller_driver.mjs --worktree worktrees/pr19-a1 --phase candidate --round 2 --batch batch-r2-ctrl` |
