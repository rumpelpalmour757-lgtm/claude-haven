当前第9轮｜已实跑：131｜有效去重：5｜新发现：NEG-2 CDP 回车修正并复跑达成 7/7 变红、5/5 通过、107/107 零矛盾｜失败：13｜跳过：0｜受阻：0｜距目标还差：0（本轮门槛已满足）｜证据路径：evidence/batch-r9-neg-pos-v2.log; evidence/batch-r9-neg-pos.log; evidence/batch-r9-spotcheck.log

# 第 09 轮台账：7 项强制负对照 + 5 项正对照 + 107 条 SHA-256 确定性抽查 + 3x3 复验

| 字段 | 实际记录值（由原始日志重算） |
|---|---|
| 轮次 | 第 9 轮 |
| 版本组合 | `pr19-orig/a1 + pr18-orig/a2/a3` |
| 测试编号 | `R9-NEG-CONTROLS-7, R9-SPOTCHECK-20X5` |
| 执行环境 | Node 24.22.3 + Python 3.12 + Chromium CDP |
| 计划最低样本数 | `112` |
| 有效唯一场景数（首次验收口径） | `5` |
| 实际执行总数 | `131` |
| 通过数 (`pass`) | `118` |
| 断言失败数 (`fail`) | `13` |
| 执行错误数 (`error`) | `0` |
| 跳过数及逐项原因 (`skip`) | `0`（无跳过） |
| 受阻数 (`blocked`) | `0` |
| 未执行数 (`not_run`) | `0` |
| 复跑次数 (`is_rerun=true`) | `107` |
| 单项耗时之和 / 平均耗时 | `sum=170764.0 ms` / `avg=1303.542 ms`（并行墙钟时间见对应批次日志） |
| 关联问题编号 | NEG-2 CDP 回车修正并复跑达成 7/7 变红、5/5 通过、107/107 零矛盾 |
| 证据相对路径 | `evidence/batch-r9-neg-pos-v2.log`, `evidence/batch-r9-neg-pos.log`, `evidence/batch-r9-spotcheck.log` |
| 未覆盖项 / 边界说明 | 无额外遗漏，详见总报告边界说明。 |
| 下一轮首条命令 | `powershell -File cases/r10_clean_verify.ps1 -Root . -Seed 2026121803` |
