# F-A3-04：【受阻记录】未收到 Gemini G2 上传候选补丁与 `upload-cases.json`（含 `BATCH_UPLOAD_ACTION_TEXT` 核实结果）

01. **唯一问题编号、简短标题、对应业务约束**：`F-A3-04`｜未收到 Gemini G2 上传补丁与 Gemini 版 `upload-cases.json`，G2 候选验收记为受阻；同时实测核清干净 `#18` 基线不含未定义符号 `BATCH_UPLOAD_ACTION_TEXT`｜对应 V2 第五条（严禁以受限充通过）与第七轮。
02. **验证状态与严重程度**：验证状态：【环境受限】（缺上游候选补丁输入）；严重程度：【阻塞】（仅针对 G2 候选准入判定）。
03. **受影响分支、提交号、对照版本、补丁 SHA-256 及应用顺序**：目标基线 `fix/browser-profiles-audit` @ `4a97141a3abaf4bc02fc527aca965766313ee589`；缺失文件：Gemini G2 上传补丁及 Gemini `upload-cases.json`（已检索本地工作区、附件目录、`origin/test/r3-joint-acceptance` 与全部远端分支，均不存在）。
04. **涉及文件、函数或方法、关键行号范围**：`ui/src/browser-uploads.jsx`（L1-L121 只读基线检查）。
05. **前置状态、输入、进程与线程关系、触发窗口、注入点及环境**：检查仓库分支及本地工作目录；在干净 `#18` (`4a97141`) 上通过真实 Chromium 挂载 `BrowserUploads` 并触发 HTTP 500 错误路径以核查 `BATCH_UPLOAD_ACTION_TEXT` 符号引用异常。
06. **最短复现步骤、单条命令、种子、输入文件和事件顺序**：
    - 单条命令：`python3 replay_case.py --root . --run-id batch-r7-a3-G2-BLOCKED --seed 2026121802`
    - 符号检查命令：`python3 replay_case.py --root . --run-id batch-r7-a3-A3-STATIC-08-BATCH-UPLOAD-ACTION-TEXT --seed 2026121802`
07. **预期结果及判据来源**：V2 第五条与第七轮：未收到 G2 补丁时不得伪造通过，须先建现有基线行为与可重放合成样本（`upload-cases.json`），明确标出 G2 候选未测，并核对 `BATCH_UPLOAD_ACTION_TEXT`。
08. **实际结果、出现频率、影响范围、恢复方式和是否可逆**：
    - `R7-A3-G2-CANDIDATE` 如实记为 `status="blocked"`（退出码 0 归档但禁止宣称 G2 通过）。
    - `A3-STATIC-08-BATCH-UPLOAD-ACTION-TEXT` 实测证实：干净 `#18` (`4a97141`) 全仓与 `browser-uploads.jsx` 均无 `BATCH_UPLOAD_ACTION_TEXT` 符号，挂载及触发 500 错误均 `exceptions=0`（无 `ReferenceError`）；该符号报错仅可能存在于尚未送达的 Gemini G2 候选补丁中，收到后将用同脚本立刻复验。
    - 已尝试恢复方式：完整检索本地所有分支、暂存区、附件压缩包及远端跟踪分支确认确实未送达；已先完成全部 20 项干净基线真实 Chromium 实测与 21,000 组 D5 基线覆盖作为替代基线交付。
09. **脱敏证据**：`evidence/batch-r7-a3.log`、`evidence/a3-upload-observations.json`、`upload-cases.json`。
10. **根因及因果证据**：外部上游交付缺失（环境/输入受限），非测试框架缺陷。
11. **可落地的修复建议（转交 Gemini / GPT）**：请 Gemini 提交针对 `4a97141` 的 G2 上传补丁与 Gemini 版 `upload-cases.json`；收到后即可用 `cases/v2_upload_a3_driver.mjs` 在干净 `#18` 副本上直接执行独立窗口复验并与本包 `upload-cases.json` 交叉比对。
12. **新增回归测试**：`upload-cases.json`（20 组标准格式合成样本）+ `cases/v2_upload_a3_driver.mjs`。
13. **复验记录**：反重力独立本人复跑；`batch-r7-a3-G2-BLOCKED` 经 R9 抽查重放匹配 `blocked == blocked`。
14. **阻断判定、负责人与解除阻断最少证据**：【阻塞 A3/G2 进入整合】；负责人：【Gemini】提供 G2 补丁与用例表 → 【反重力】复跑 `cases/v2_upload_a3_driver.mjs` 全部 20/20 通过且零 `ReferenceError`。
