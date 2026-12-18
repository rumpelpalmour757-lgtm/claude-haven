# F-A3-02：【转交 Gemini】原生上传选择器双击重入取消活请求，切 A→B 导致跨目标交付与污染

01. **唯一问题编号、简短标题、对应业务约束**：`F-A3-02`｜原生路径 `choose()` 在 `chooseUploadFiles` 期间未禁用按钮且无请求归属守卫，导致双击触发服务端 `cancel`、切目标 A→B 后 A 的文件被上传并调用 `finish` 且污染 B 的弹窗｜对应 V2 第七轮跨目标隔离约束。
02. **验证状态与严重程度**：验证状态：【已复现】（真实 Chromium CDP 稳定复现并截图）；严重程度：【阻塞】。
03. **受影响分支、提交号、对照版本、补丁 SHA-256 及应用顺序**：`fix/browser-profiles-audit` @ `4a97141a3abaf4bc02fc527aca965766313ee589`（只读基线，未修改）。
04. **涉及文件、函数或方法、关键行号范围（相对 `4a97141`）**：`ui/src/browser-uploads.jsx` `choose()` L71-L86 与 `<button className="primary" disabled={Boolean(progress)}>` L98。
05. **前置状态、输入、进程与线程关系、触发窗口、注入点及环境**：原生桥接可用（`nativeAvailable() === true`），用户点击“选择本机文件”打开原生选择器期间（`progress` 仍为 `""`）：(a) 再次点击按钮；(b) `requests` 从 A（`req-nat-A`）切换为 B（`req-nat-B`）后 A 的选择器返回选中结果；真实 Chromium CDP + 可控 `window.cageNativeBridge`。
06. **最短复现步骤、单条命令、种子、输入文件和事件顺序**：
    - 单条命令（双击重入）：`python3 replay_case.py --root . --run-id batch-r7-a3-A3-NATIVE-06-DOUBLE-CLICK-REENTRANCY --seed 2026121802`
    - 单条命令（A→B 跨目标）：`python3 replay_case.py --root . --run-id batch-r7-a3-A3-NATIVE-07-SWITCH-A-TO-B-WHILE-PICKER-OPEN --seed 2026121802`
07. **预期结果及判据来源**：V2 第七轮：选择器打开期间二次点击须被防重入禁用，不得取消首个有效请求；从 A 切到 B 后，A 的迟到选择结果必须被丢弃，不得调用 `uploadHostFiles` / `finish` 或修改 B 的进度与提示。
08. **实际结果、出现频率、影响范围、恢复方式和是否可逆**：
    - `A3-NATIVE-06` 实测：`chooseCalls=2`、`midCancel=1`（第二次点击遭原生桥接拒接后进入 `catch` 直接向服务端发出 `POST /browser/upload-cancel` 取消了正在进行的首次请求！）。
    - `A3-NATIVE-07` 实测：切到 B 后 A 的选择器返回，仍然执行了 `nativeUploadCount=1`、`finishCount=1`，且 B 的弹窗显示进度 `hasProgress=true` 并弹出 `onStatus("所选文件已交给应用...")`！100% 必现，属于严重跨目标错误交付（不可逆）。
09. **脱敏证据**：`evidence/a3-upload-observations.json`（`A3-NATIVE-06` & `A3-NATIVE-07`）、`evidence/shots/A3-NATIVE-06-DOUBLE-CLICK-REENTRANCY.png`、`evidence/shots/A3-NATIVE-07-SWITCH-A-TO-B-WHILE-PICKER-OPEN.png`。
10. **根因及因果证据**：`choose()` 仅在 `await native("chooseUploadFiles")` 返回之后才调用 `setProgress(...)`，期间按钮未禁用；且未用 `useRef` 跟踪当前活跃 `request.id`/代次，导致组件已切换至 B 后旧闭包仍继续执行 `uploadHostFiles`、`finish` 与 `setProgress`/`onStatus`。
11. **可落地的修复建议（转交 Gemini）**：在进入 `choose()` 第一行即设置单飞锁（如 `choosingRef`/`busy`）禁用按钮，记录 `activeRequestId` 与 `generation` 并在每个 `await` 后与最新 ref 比对；若已切换目标或卸载，立即丢弃旧结果且绝不向新目标写入进度或调用 `uploadHostFiles`/`finish`。
12. **新增回归测试**：`cases/v2_upload_a3_driver.mjs`（`A3-NATIVE-06`、`A3-NATIVE-07`）+ `upload-cases.json`。
13. **复验记录**：反重力在真实 Chromium 实测并经 R9 抽查重放复现一致；说明：原生选择器为可控 `window.cageNativeBridge` 替身，未驱动真实桌面 OS 文件对话框。
14. **阻断判定、负责人与解除阻断最少证据**：【阻塞整合】；负责人：【Gemini】；解除阻断最少证据：G2 补丁在 `cases/v2_upload_a3_driver.mjs` 中使 `A3-NATIVE-06` 与 `A3-NATIVE-07` 均返回 PASS 且 `nativeUploadCount=0, finishCount=0`（A→B 切换）。
