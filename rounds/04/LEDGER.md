当前第4轮｜已实跑：45｜有效去重：15｜新发现：F-A1-02, F-A1-03｜失败：10｜跳过：0｜受阻：0｜距目标还差：0（本轮门槛已满足）｜证据路径：evidence/batch-r4-after-v2.log; evidence/batch-r4-after.log; evidence/batch-r4-before.log

# 第 04 轮台账：423 真实事件分发与同连接跨账号隔离

| 字段 | 实际记录值（由原始日志重算） |
|---|---|
| 轮次 | 第 4 轮 |
| 版本组合 | `pr19-orig vs pr19-a1 (v1 & v2)` |
| 测试编号 | `R4-423-SAMECONN-A-TO-B, R4-423-REAL-CURRENT-POS, R4-423-FULL-MATRIX` |
| 执行环境 | Node 24.22.3 real api.js + uploadFile + EventTarget |
| 计划最低样本数 | `16` |
| 有效唯一场景数（首次验收口径） | `15` |
| 实际执行总数 | `45` |
| 通过数 (`pass`) | `35` |
| 断言失败数 (`fail`) | `10` |
| 执行错误数 (`error`) | `0` |
| 跳过数及逐项原因 (`skip`) | `0`（无跳过） |
| 受阻数 (`blocked`) | `0` |
| 未执行数 (`not_run`) | `0` |
| 复跑次数 (`is_rerun=true`) | `0` |
| 单项耗时之和 / 平均耗时 | `sum=137.98 ms` / `avg=3.066 ms`（并行墙钟时间见对应批次日志） |
| 关联问题编号 | F-A1-02, F-A1-03 |
| 证据相对路径 | `evidence/batch-r4-after-v2.log`, `evidence/batch-r4-after.log`, `evidence/batch-r4-before.log` |
| 未覆盖项 / 边界说明 | 无额外遗漏，详见总报告边界说明。 |
| 下一轮首条命令 | `node cases/v2_browser_driver.mjs --worktree worktrees/pr19-a1 --phase candidate --mode matrix60 --batch batch-r5-matrix60` |
