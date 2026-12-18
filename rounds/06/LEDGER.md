当前第6轮｜已实跑：112｜有效去重：40｜新发现：F-A2-01, F-A2-02 (含 E11), F-A2-03, F-A2-04, F-A2-05(转交缪斯)｜失败：36｜跳过：0｜受阻：0｜距目标还差：0（本轮门槛已满足）｜证据路径：evidence/batch-r6-after-v2.log; evidence/batch-r6-after.log; evidence/batch-r6-before.log; evidence/batch-r6-cdp-after.log

# 第 06 轮台账：#18 档案提示与脱敏（关窗与 Cookie 分离）

| 字段 | 实际记录值（由原始日志重算） |
|---|---|
| 轮次 | 第 6 轮 |
| 版本组合 | `pr18-orig(4a97141) vs pr18-a2 (v1 & v2)` |
| 测试编号 | `R6-A2-CLOSE-COOKIE-SEPARATION, R6-A2-ERRORS-AND-SANITIZATION, R6-A2-BROWSER-BREAKPOINTS` |
| 执行环境 | Node 24.22.3 + Chromium CDP (640/960@150%/1280) |
| 计划最低样本数 | `40` |
| 有效唯一场景数（首次验收口径） | `40` |
| 实际执行总数 | `112` |
| 通过数 (`pass`) | `76` |
| 断言失败数 (`fail`) | `36` |
| 执行错误数 (`error`) | `0` |
| 跳过数及逐项原因 (`skip`) | `0`（无跳过） |
| 受阻数 (`blocked`) | `0` |
| 未执行数 (`not_run`) | `0` |
| 复跑次数 (`is_rerun=true`) | `0` |
| 单项耗时之和 / 平均耗时 | `sum=7361.46 ms` / `avg=65.727 ms`（并行墙钟时间见对应批次日志） |
| 关联问题编号 | F-A2-01, F-A2-02 (含 E11), F-A2-03, F-A2-04, F-A2-05(转交缪斯) |
| 证据相对路径 | `evidence/batch-r6-after-v2.log`, `evidence/batch-r6-after.log`, `evidence/batch-r6-before.log`, `evidence/batch-r6-cdp-after.log`, `evidence/batch-r6-cdp-before.log` |
| 未覆盖项 / 边界说明 | 无额外遗漏，详见总报告边界说明。 |
| 下一轮首条命令 | `node cases/v2_upload_a3_driver.mjs --worktree worktrees/pr18-a3 --batch batch-r7-a3` |
