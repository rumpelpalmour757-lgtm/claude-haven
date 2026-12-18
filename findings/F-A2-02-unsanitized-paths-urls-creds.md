# F-A2-02：档案错误提示未脱敏，残留含空格路径、盘符、文件名、URL、查询串与凭据标记

01. **唯一问题编号、简短标题、对应业务约束**：`F-A2-02`｜原始错误文本未经脱敏直出界面，暴露宿主机/客机含空格路径、盘符、文件名、URL 查询串及凭据，且初版脱敏曾遗留碎词残留（E11）｜对应 V2 第六轮脱敏与可操作中文回退约束。
02. **验证状态与严重程度**：验证状态：【已复现】；严重程度：【阻塞】。
03. **受影响分支、提交号、对照版本、补丁 SHA-256 及应用顺序**：`fix/browser-profiles-audit` @ `4a97141a3abaf4bc02fc527aca965766313ee589`；补丁 `patches/a2-pr18-profile-notices.patch`（SHA-256: `400f5598418a281a22351727000c54c33422fd361574fab77ec3c837789dd4d9`，应用顺序 `1`）。
04. **涉及文件、函数或方法、关键行号范围（相对 `4a97141` / A2 补丁）**：`ui/src/browser-profiles.jsx` `catch` 错误渲染处；`ui/src/browser-profile-notices.mjs` `sanitizeProfileErrorText()`、`isSafeActionableChinese()`。
05. **前置状态、输入、进程与线程关系、触发窗口、注入点及环境**：接口返回含空格 Windows 路径（`C:\Program Files\My App\secret file.db`）、POSIX 路径（`/Users/synth user/Application Support/...`）、UNC 路径、盘符 `D:\`、裸文件名 `cookies.sqlite`、带 `token=` 查询串 URL、`Bearer` JWT、Basic 认证 `user:pass@host` 或空错误详情。
06. **最短复现步骤、单条命令、种子、输入文件和事件顺序**：
    - 单条命令：`python3 replay_case.py --root . --run-id batch-r6-before-0025 --seed 2026121802`
07. **预期结果及判据来源**：V2 第六轮 & 第九轮 NEG-7：不得残留含空格路径前半或后半截、盘符、文件名、网址、查询串或凭据；错误详情缺失或剔除后不成句时，给出固定可执行中文核对步骤，绝不拼接原始错误回退。
08. **实际结果、出现频率、影响范围、恢复方式和是否可逆**：
    - 修前（`4a97141`）：完整暴露所有原始路径/URL/凭据（3×3 复现 9/9）。
    - A2 候选 v1（`32b26fd2...`）：独立驱动 `batch-r6-after` 抓出 `E11`（`"D:\ 磁盘上的 cookies.sqlite 和 secret.key 损坏"` 剔除后残留不通顺碎词 `"磁盘上的 和 损坏"`，31/32 通过，1 失败）。
    - A2 候选 v2（`400f5598...`）：`isSafeActionableChinese` 拒绝剔除后带中文断词空洞的文本并统一回退至固定可执行中文核对提示，`batch-r6-after-v2` 32/32 PASS，R6 CDP 8/8 PASS，R8 D4 21,000/21,000 零泄露 PASS。
09. **脱敏证据**：`evidence/batch-r6-after.log`（保留 E11 历史捕获证据）、`evidence/batch-r6-after-v2.log`（32/32 PASS）、`evidence/batch-r6-cdp-after.log`、`evidence/batch-r9-neg-pos-v2.log`（NEG-7 证实按空白截断的劣质正则会被检出变红）。
10. **根因及因果证据**：`4a97141` 直接透传 `err.message`；引入线性时间非回溯路径/URL/凭据脱敏流水线 + 残余泄露二次复检 + 断词空洞回退守卫后彻底根除。
11. **可落地的修复建议**：统一经 `sanitizeProfileErrorText()` 过滤所有档案异常（关闭错误、打开错误、加载错误、`cookie_save_error`、`session_override_error`、`navigation_error`、`downloads_reason`），禁止任何原始 `err.message` 直出 DOM 或 Toast。
12. **新增回归测试**：`ui/src/browser-profile-notices.test.mjs`（含含空格 Windows/UNC/POSIX 路径、E11 回归、合法中文保留测试）、`cases/a2_profiles_driver.mjs`（E01-E16）、`cases/v2_neg_controls.mjs`（NEG-7）。
13. **复验记录**：反重力独立本人复跑；3×3 修前 9/9 → 修后 0/9；D4 21,000/21,000 零泄露。
14. **阻断判定、负责人与解除阻断最少证据**：修前【阻塞整合】，修后已消除阻断；负责人：反重力。
