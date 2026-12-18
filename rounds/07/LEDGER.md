当前第7轮｜已实跑：21｜有效去重：20｜新发现：F-A3-01, F-A3-02, F-A3-03, F-A3-04 (均转交 Gemini)｜失败：14｜跳过：0｜受阻：1｜距目标还差：1项受阻（R7-A3-G2-CANDIDATE 未收到 Gemini G2 补丁）｜证据路径：evidence/batch-r7-a3.log

# 第 07 轮台账：#18 上传窗口只读独立验收（不改产品代码）

| 字段 | 实际记录值（由原始日志重算） |
|---|---|
| 轮次 | 第 7 轮 |
| 版本组合 | `pr18-a3(4a97141 read-only); G2 blocked` |
| 测试编号 | `R7-A3-UPLOAD-WEB-AND-NATIVE, R7-A3-G2-CANDIDATE` |
| 执行环境 | Playwright Chromium CDP (web + simulated native bridge) |
| 计划最低样本数 | `21` |
| 有效唯一场景数（首次验收口径） | `20` |
| 实际执行总数 | `21` |
| 通过数 (`pass`) | `6` |
| 断言失败数 (`fail`) | `14` |
| 执行错误数 (`error`) | `0` |
| 跳过数及逐项原因 (`skip`) | `0`（无跳过） |
| 受阻数 (`blocked`) | `1`（R7-A3-G2-CANDIDATE 未收到 Gemini G2 上传补丁与 Gemini upload-cases.json） |
| 未执行数 (`not_run`) | `0` |
| 复跑次数 (`is_rerun=true`) | `0` |
| 单项耗时之和 / 平均耗时 | `sum=4494.4 ms` / `avg=214.019 ms`（并行墙钟时间见对应批次日志） |
| 关联问题编号 | F-A3-01, F-A3-02, F-A3-03, F-A3-04 (均转交 Gemini) |
| 证据相对路径 | `evidence/batch-r7-a3.log` |
| 未覆盖项 / 边界说明 | 真实 WebView2/WKWebView 桌面原生壳体与真实桌面 OS 文件对话框使用可控桥接模拟；G2 上传候选未送达记为受阻。 |
| 下一轮首条命令 | `node cases/v2_stress_100k.mjs --root . --batch batch-r8-stress-100k` |
