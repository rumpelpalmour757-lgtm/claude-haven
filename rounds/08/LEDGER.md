当前第8轮｜已实跑：105128｜有效去重：105124｜新发现：F-A1-05 (105K 压测新抓出并在 A1 v2 修复验证)｜失败：4464｜跳过：0｜受阻：0｜距目标还差：0（本轮门槛已满足）｜证据路径：evidence/batch-r10-mount1000-a1v2.log; evidence/batch-r8-mount1000.log; evidence/batch-r8-stability-60m.log; evidence/batch-r8-stress-100k.log

# 第 08 轮台账：105,000 组五类压测 + 挂载泄漏 + 60 分钟连续窗口稳定性

| 字段 | 实际记录值（由原始日志重算） |
|---|---|
| 轮次 | 第 8 轮 |
| 版本组合 | `pr19-a1 + pr18-a2 + pr18-a3(read-only)` |
| 测试编号 | `R8-STRESS-100K-5DOMAINS, R8-MOUNT-UNMOUNT-1000, R8-STABILITY-60MIN` |
| 执行环境 | Node 24.22.3 + Playwright Chromium CDP (3600s sustained) |
| 计划最低样本数 | `100124` |
| 有效唯一场景数（首次验收口径） | `105124` |
| 实际执行总数 | `105128` |
| 通过数 (`pass`) | `100664` |
| 断言失败数 (`fail`) | `4464` |
| 执行错误数 (`error`) | `0` |
| 跳过数及逐项原因 (`skip`) | `0`（无跳过） |
| 受阻数 (`blocked`) | `0` |
| 未执行数 (`not_run`) | `0` |
| 复跑次数 (`is_rerun=true`) | `0` |
| 单项耗时之和 / 平均耗时 | `sum=3607075.8 ms` / `avg=34.311 ms`（并行墙钟时间见对应批次日志） |
| 关联问题编号 | F-A1-05 (105K 压测新抓出并在 A1 v2 修复验证) |
| 证据相对路径 | `evidence/batch-r10-mount1000-a1v2.log`, `evidence/batch-r8-mount1000.log`, `evidence/batch-r8-stability-60m.log`, `evidence/batch-r8-stress-100k.log` |
| 未覆盖项 / 边界说明 | 真实 WebView2/WKWebView 桌面原生壳体与真实桌面 OS 文件对话框使用可控桥接模拟；G2 上传候选未送达记为受阻。 |
| 下一轮首条命令 | `node cases/v2_neg_controls.mjs --root . --batch batch-r9-neg-pos-v2` |
