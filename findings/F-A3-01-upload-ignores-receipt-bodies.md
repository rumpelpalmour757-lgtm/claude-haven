# F-A3-01：【转交 Gemini】上传窗口忽略传输与结束回执内容，明确失败仍调用 `finish` 并误报“已交给应用”

01. **唯一问题编号、简短标题、对应业务约束**：`F-A3-01`｜网页与原生两条上传路径均忽略 `uploadFile` / `uploadHostFiles` / `finish` 返回体，导致 `{ok:false}`、`false`、`null`、`{error}`、`{code:507}`、缺 `received`、同名缺大小全部调用 `finish=1` 并误报已交付｜对应 V2 第七轮 A3 验收约束与验收问题④。
02. **验证状态与严重程度**：验证状态：【已复现】（真实 Chromium CDP 14/20 失败 + R8 D5 4,464/21,000 失败）；严重程度：【阻塞】。
03. **受影响分支、提交号、对照版本、补丁 SHA-256 及应用顺序**：`fix/browser-profiles-audit`（#18 第 32 批） @ `4a97141a3abaf4bc02fc527aca965766313ee589`；反重力按规则严格只读（`worktrees/pr18-a3` 零修改），未收到 Gemini G2 补丁。
04. **涉及文件、函数或方法、关键行号范围（相对 `4a97141`）**：`ui/src/browser-uploads.jsx` `select()` L46-L60 与 `choose()` L76-L80。
05. **前置状态、输入、进程与线程关系、触发窗口、注入点及环境**：实际构建的 `BrowserUploads` React 组件运行于真实无头 Chromium CDP；本地测试服务对 `/api/input/files/...` 或 `uploadHostFiles` / `finish` 返回 HTTP 200 的非成功回执体（`{ok:false}`、`false`、`{error:"..."}`、`null`、`{code:507}`、`{ok:true,received:[]}`、`{ok:true,received:[{name:"dup.bin"}]}`）。
06. **最短复现步骤、单条命令、种子、输入文件和事件顺序**：
    - 步骤：挂载 `BrowserUploads` → 选择合成文件 → 传输接口返回 HTTP 200 `{ok:false}` → 观察服务端 `finishCount` 与 `onStatus` 文本。
    - 单条命令：`python3 replay_case.py --root . --run-id batch-r7-a3-A3-WEB-03-UPLOAD-OK-FALSE --seed 2026121802`
    - 合成样本表：`upload-cases.json`（`A3-WEB-03` 至 `A3-WEB-09`、`A3-NATIVE-03` 至 `A3-NATIVE-05`）。
07. **预期结果及判据来源**：V2 第七轮：明确失败回执后 `finish` 次数必须为 `0`，不得提示“所选文件已交给应用”；缺少确认项或同名缺大小应显示结果待核实；合法 `{ok:true}`（无 `id`）按入口协议正常通过（`A3-WEB-02-OK-NO-ID` 已证通过）。
08. **实际结果、出现频率、影响范围、恢复方式和是否可逆**：
    - 真实 Chromium 实测 100% 必现（10/10 坏回执用例全败，3×3 复现率 9/9）：全部发出 `finishCount=1` 且触发 `onStatus("所选文件已交给应用，请在应用中确认上传结果")`，零错误提示（`alerts=[]`）。
    - 不可逆风险：用户误以为文件已提交给目标应用，实际客机或目标未成功接收。
09. **脱敏证据**：`evidence/a3-upload-observations.json`、`evidence/batch-r7-a3.log`、`evidence/shots/A3-WEB-03-UPLOAD-OK-FALSE.png`、`evidence/shots/A3-WEB-04-FINISH-FALSE.png`、`evidence/batch-r8-stress-100k.log`（D5 4,464/21,000 FAIL）、`evidence/batch-r9-neg-pos-v2.log`（NEG-6 RED, POS-5 GREEN）。
10. **根因及因果证据**：根因（已证实，产品缺陷）：`browser-uploads.jsx` 仅 `await uploadFile(...)`、`await native("uploadHostFiles", ...)`、`await api(action("finish"), body)`，完全丢弃返回值，未检查 `ok === false`、`error`、`code`、`null`/`false`、以及 `received` 列表与文件大小核对。
11. **可落地的修复建议（转交 Gemini）**：在上传结果判定中显式校验每一步回执；区分“明确失败（`finish=0`，展示脱敏错误并禁止误报）”“结果待核实（不盲目重传）”与“已确认交付”；保持符合入口协议的无 `id` `{ok:true}` 合法路径通过。
12. **新增回归测试**：反重力已交付永久只读验收脚本 `cases/v2_upload_a3_driver.mjs` 与 20 组标准合成样本 `upload-cases.json`，可直接对 Gemini G2 补丁一键复验。
13. **复验记录**：反重力独立在真实 Chromium 复跑 `batch-r7-a3`（6/20 PASS, 14/20 FAIL, 1 BLOCKED）+ R9 抽查重放完全一致（0 矛盾）。
14. **阻断判定、负责人与解除阻断最少证据**：【阻塞整合】；负责人：【Gemini】；解除阻断最少证据：交付可施加到干净 `#18` (`4a97141`) 的 G2 补丁及 Gemini `upload-cases.json`，并在反重力真实 Chromium 驱动 `cases/v2_upload_a3_driver.mjs` 中全部 20/20 通过。
