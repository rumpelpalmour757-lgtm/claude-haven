# F-A2-05：【转交缪斯】#18 档案 Go 后端协议与错误翻译缺口（只读核查，未修改后端）

01. **唯一问题编号、简短标题、对应业务约束**：`F-A2-05`｜`internal/workbench` 档案后端存在 `ENOSPC` 关闭后网络链路未清理、原始宿主机路径泄露、UTF-8 字节截断及 3 条下载隔离错误未映射｜对应 V2 职责边界（发现后端缺口仅交证据与最小反例，严禁擅自改后端）。
02. **验证状态与严重程度**：验证状态：【代码推断】（第一轮逐行静态核查 Go 源码确认，未改后端未跑 Go 单测）；严重程度：【严重】。
03. **受影响分支、提交号、对照版本、补丁 SHA-256 及应用顺序**：`fix/browser-profiles-audit`（#18 第 32 批） @ `4a97141a3abaf4bc02fc527aca965766313ee589`；无反重力后端补丁（只读转交）。
04. **涉及文件、函数或方法、关键行号范围（相对 `4a97141`）**：
    - `internal/workbench/browser_profiles.go`：`closeBrowserProfile()`、`ensureAccountNetworkKind()`、`sanitizeGuestRuntime()`
    - `internal/workbench/browser_client.go`：`known` 错误文案翻译表与 HTTP 507 映射逻辑
    - `internal/workbench/browser_profiles_http.go`：关闭与列表 JSON 序列化字段。
05. **前置状态、输入、进程与线程关系、触发窗口、注入点及环境**：客机磁盘满（`ENOSPC`/`EDQUOT`/HTTP 507）关闭运行中档案；或宿主机网络初始化报错；或客机返回含中文的多字节运行态文案；或触发客机下载目录隔离失败。
06. **最短复现步骤、单条命令、种子、输入文件和事件顺序**：静态代码核对路径见 `scope.tsv`（`internal/workbench/browser_profiles.go` 与 `browser_profiles_http.go`）；由缪斯在 Go 后端单测中以 `507/ENOSPC` 关闭响应与中文多字节字符串构造单测验证。
07. **预期结果及判据来源**：窗口已关闭但 Cookie 保存遇 `ENOSPC` 时，后端仍应停止对应账户网络链路；后端不得向上透传原始宿主机路径；字符串截断须按 `[]rune` 而非 raw byte；所有客机下载隔离错误均应映射到明确中文文案。
08. **实际结果、出现频率、影响范围、恢复方式和是否可逆**：
    - (a) `closeBrowserProfile` 通过字符串匹配 `"已关闭"` 决定是否调用 `stopAccountNetworkLinkKind`，而 `browser_client.go` 将 HTTP 507 翻译为不含 `"已关闭"` 的文案，导致磁盘满关窗后网络链路遗漏清理。
    - (b) `ensureAccountNetworkKind` 报错直接拼接宿主机路径（前端 A2 已做脱敏兜底，但后端仍建议源头抑制）。
    - (c) `sanitizeGuestRuntime` 按字节偏移截断字符串，可能将中文多字节 UTF-8 截断产生乱码替换符。
    - (d) 3 条客机下载隔离错误文本缺失于 `browser_client.go` `known` 映射表。
09. **脱敏证据**：`scope.tsv`（Round 1 逐行代码阅读覆盖表）及前端兜底证明 `evidence/batch-r6-after-v2.log`。
10. **根因及因果证据**：后端错误分支依赖中文子串判断状态而非结构化布尔字段，且字符截断未按 rune 边界处理（静态代码已定位，待后端单测复验）。
11. **可落地的修复建议（转交缪斯）**：
    - 将关闭结果改为结构化字段（如 `window_closed: bool`, `cookie_saved: bool`, `cookie_save_error_code: string`），按结构化标志触发 `stopAccountNetworkLinkKind`；
    - 剔除 `ensureAccountNetworkKind` 错误中的原始宿主机路径；
    - 将 `sanitizeGuestRuntime` 改为按 `utf8.RuneCountInString` / `[]rune` 截断；
    - 补齐 `browser_client.go` `known` 映射表中缺失的 3 条下载隔离错误中文提示。
12. **新增回归测试**：由缪斯在 `internal/workbench/browser_profiles*_test.go` 补充（反重力严守边界未改 Go 源码）。
13. **复验记录**：待缪斯修复后由后端单测与前后端联调复验。
14. **阻断判定、负责人与解除阻断最少证据**：不阻塞前端 A2 补丁本身（前端已做好脱敏和双态兜底），建议在 `#18` 整合前由【缪斯】修复并提交 Go 单测通过证据。
