# F-A3-03：【转交 Gemini】网页上传失败取消服务端请求后仍重新启用控件，且完成后未关闭弹窗与重置 `<input>`

01. **唯一问题编号、简短标题、对应业务约束**：`F-A3-03`｜网页路径失败已发送 `cancel` 后仍保持弹窗打开并重新启用 `<input type="file">`，诱导用户对已作废请求 ID 重选；断线后无待核实状态；`hidden` 为单字符串而非集合｜对应 V2 第七轮验收问题④。
02. **验证状态与严重程度**：验证状态：【已复现】（真实 Chromium CDP `A3-WEB-10`、`A3-WEB-11` 复现）；严重程度：【严重】。
03. **受影响分支、提交号、对照版本、补丁 SHA-256 及应用顺序**：`fix/browser-profiles-audit` @ `4a97141a3abaf4bc02fc527aca965766313ee589`（只读基线，未修改）。
04. **涉及文件、函数或方法、关键行号范围（相对 `4a97141`）**：`ui/src/browser-uploads.jsx` L9（`const [hidden, setHidden] = useState("")`）、L58-L69（`select()` 完成及 `catch`）、L100-L107（`<input type="file">` 未按 `request.id` key 重置也未清空 `event.target.value`）。
05. **前置状态、输入、进程与线程关系、触发窗口、注入点及环境**：网页上传路径（`nativeAvailable() === false`），传输遭遇连接中断（`A3-WEB-10`）或 HTTP 500（`A3-WEB-11`）；真实 Chromium CDP。
06. **最短复现步骤、单条命令、种子、输入文件和事件顺序**：
    - 单条命令：`python3 replay_case.py --root . --run-id batch-r7-a3-A3-WEB-10-DISCONNECT-LATE-RECEIPT --seed 2026121802`
07. **预期结果及判据来源**：V2 第七轮：目标已接收但回复断线时不得盲目重传且须明确“结果待核实”；若服务端请求已 `cancel` 作废，弹窗应阻止继续对该作废请求 ID 上传并引导用户重新在目标应用触发上传。
08. **实际结果、出现频率、影响范围、恢复方式和是否可逆**：
    - `A3-WEB-10`（断线）实测：`cancelCount=1`，但 `modalOpen=true` 且 `fileInputDisabled=false`，同时在模拟断线重放期间客户端继续保持可重选状态（`guestReceived=3`）。
    - `A3-WEB-11`（HTTP 500）实测：`cancelCount=1` 后 `setProgress("")` 重新解锁 `<input type="file">`（`fileInputDisabled=false`），用户再次选文件将发往已被后端取消的失效 `request.id`。
    - 另：`select()` 成功路径（`A3-WEB-02`）虽输出 `onStatus` 但未调用 `setHidden(request.id)`，弹窗保持 `modalOpen=true` 且 `fileInputDisabled=true` 直至外部轮询移除 `requests`。
09. **脱敏证据**：`evidence/a3-upload-observations.json`（`A3-WEB-02`, `A3-WEB-10`, `A3-WEB-11`）、`evidence/batch-r7-a3.log`。
10. **根因及因果证据**：`catch` 块在 `await api(action("cancel"), body)` 后清空 `progress` 却不标记该 `request.id` 已终止；成功路径遗漏 `setHidden(request.id)`；`hidden` 仅存单一字符串导致多请求队列中隐藏第二个请求会令第一个已隐藏请求重新冒出。
11. **可落地的修复建议（转交 Gemini）**：将 `hidden` 改为 `Set`（按 `request.id` 追踪已关闭/作废请求）；对已 `cancel` 的请求禁用文件选择并仅提供关闭按钮；为断线/回复丢失建立“结果待核实”终态，避免自动或误导性盲目重传；对 `<input type="file">` 绑定 `key={request.id}` 并在 `onChange` 后重置 `value`。
12. **新增回归测试**：`cases/v2_upload_a3_driver.mjs`（`A3-WEB-10`、`A3-WEB-11`）+ `upload-cases.json`。
13. **复验记录**：反重力在真实 Chromium 复跑证实；待 Gemini 提交 G2 补丁后复验。
14. **阻断判定、负责人与解除阻断最少证据**：【阻塞整合】；负责人：【Gemini】；解除阻断最少证据：G2 补丁通过 `A3-WEB-10` 与 `A3-WEB-11` 且零回归。
