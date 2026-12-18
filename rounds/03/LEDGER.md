当前第3轮｜已实跑：33｜有效去重：11｜新发现：F-A1-01, F-A1-04｜失败：8｜跳过：0｜受阻：0｜距目标还差：0（本轮门槛已满足）｜证据路径：evidence/batch-r3-after-v2.log; evidence/batch-r3-after.log; evidence/batch-r3-before.log

# 第 03 轮台账：最终 401 后旧状态反弹复现与修复

| 字段 | 实际记录值（由原始日志重算） |
|---|---|
| 轮次 | 第 3 轮 |
| 版本组合 | `pr19-orig vs pr19-a1 (v1 & v2)` |
| 测试编号 | `R3-401-CREATE-REBOUND, R3-401-UNLOCK-REBOUND, R3-401-RESET-REBOUND, R3-401-RENEW-MATRIX` |
| 执行环境 | Node 24.22.3 real api.js + EventTarget |
| 计划最低样本数 | `14` |
| 有效唯一场景数（首次验收口径） | `11` |
| 实际执行总数 | `33` |
| 通过数 (`pass`) | `25` |
| 断言失败数 (`fail`) | `8` |
| 执行错误数 (`error`) | `0` |
| 跳过数及逐项原因 (`skip`) | `0`（无跳过） |
| 受阻数 (`blocked`) | `0` |
| 未执行数 (`not_run`) | `0` |
| 复跑次数 (`is_rerun=true`) | `0` |
| 单项耗时之和 / 平均耗时 | `sum=117.41 ms` / `avg=3.558 ms`（并行墙钟时间见对应批次日志） |
| 关联问题编号 | F-A1-01, F-A1-04 |
| 证据相对路径 | `evidence/batch-r3-after-v2.log`, `evidence/batch-r3-after.log`, `evidence/batch-r3-before.log` |
| 未覆盖项 / 边界说明 | 无额外遗漏，详见总报告边界说明。 |
| 下一轮首条命令 | `node cases/a1_controller_driver.mjs --worktree worktrees/pr19-orig --phase before --round 4 --batch batch-r4-before` |
