# Haven VM · 反重力 Antigravity 十轮强制修复与验收总报告（V2）

> 生成时间（UTC）：`2026-12-17T19:59:22Z` ｜ 时区：`Asia/Shanghai (UTC+08:00)` ｜ 独立复跑声明：**本报告全部实测结果均为反重力本人独立执行与本人复跑，尚未收到 Duet 或其他人的外部独立回传；允许进入隔离整合测试不等于批准合并或正式发布。**

---

## 第一页：中文总结论（A1 / A2 / A3 分别判定）

### 一、分项准入判定

| 验收对象 | 固定基线 | 交付形态 | 独立判定 | 核心结论（含旧工作区、误锁、输入残留、提示误报、跨目标副作用） |
|---|---|---|---|---|
| **A1（#19 账号页与事件归属）** | `gemini/r3-account-forms` @ `0a9f2a3` | `patches/a1-pr19-account-events.patch` (`881d48ebcf9c...`) | **通过（允许进入隔离整合测试）** | 修前复现最终 401 后旧工作区暴露 2 帧并触发服务端动作、同连接 A→B 旧 423 误锁 B 并清空输入/夺走焦点、`/account` 423 递归刷新循环，且 105K 压测抓出同账号解锁前旧 401 误清已解锁会话（`F-A1-05`）。修后：**0 帧旧工作区暴露、0 次错误锁定、0 次输入残留或误清空、当前真实 423 立即锁定**；`account-lock.test.mjs` **34/34**、`npm test` **506/506**、`lint` **0**、`build` **36/36**；真实 Chromium **60/60 + 1,000/1,000** 与 **60 分钟连续稳定性**全部通过。 |
| **A2（#18 档案提示与脱敏）** | `fix/browser-profiles-audit` @ `4a97141` | `patches/a2-pr18-profile-notices.patch` (`400f5598418a...`) | **通过（允许进入隔离整合测试）** | 修前 `4a97141` 对任意 HTTP 200 关窗无条件提示“已关闭环境并加密保存 Cookie”，忽略 `running` 缺失/`runtime_unavailable`/`cookie_save_error`，并直出含空格路径/URL/凭据。修后（含 R6 抓出并修复 E11 碎词残留）：**0 次虚假 Cookie 保存误报、0 处敏感路径/URL/凭据泄露**、列表/卡片/Toast 一致、640px/960px@150%/1280px 断点及键盘可达；`browser-profile-notices.test.mjs` **20/20**、`npm test` **451/451**、`lint` **0**、`build` **36/36**、R6 驱动 **32/32**、R6 Chromium **8/8**、D4 **21,000/21,000** 全绿。另有 4 处 Go 后端缺口（`F-A2-05`）转交**缪斯**。 |
| **A3（#18 上传窗口，只验不改）** | `fix/browser-profiles-audit` @ `4a97141`（只读） | `upload-cases.json` + `cases/v2_upload_a3_driver.mjs` + `evidence/a3-upload-observations.json` | **阻断（禁止进入整合）** | **未收到 Gemini G2 上传补丁与 Gemini `upload-cases.json`**（`R7-A3-G2-CANDIDATE` 如实记为 `blocked`）。对干净 `#18` (`4a97141`) 真实 Chromium 20 项只读验收实测 **6 通过 / 14 失败**：`browser-uploads.jsx` 忽略全部失败回执体仍调用 `finish=1` 并误报“所选文件已交给应用”（`F-A3-01`）；原生路径双击重入触发服务端 `cancel` 且选文件中切 A→B 产生**跨目标错误交付并污染 B 弹窗**（`F-A3-02`）；网页路径失败 `cancel` 后仍解锁控件允许对作废请求 ID 重选（`F-A3-03`）。已核实干净 `#18` 不含 `BATCH_UPLOAD_ACTION_TEXT`（0 `ReferenceError`）。全部缺陷已附最小复现脚本转交 **Gemini**。 |

### 二、V2 第 02 节四项必答问题

1. **① 失效回复抵达后，是否曾有哪怕一帧显示、暴露或允许操作旧工作区？**
   - 修前（`0a9f2a3`）：**是**。真实 Chromium `MutationObserver` 捕捉 `exposedWorkspaceFrames = 2` 且 T3 点击实际命中服务端 `/api/workspace/action`（`actionHitsAtT3 = 1`）。
   - 修后（A1 v2 `881d48eb...`）：**否**。T0–T4 全链路（含暂停下一次自动刷新窗口）在 60 组编号窗口交错、1,000 轮浏览器状态切换与 21,000 组控制器压测中均实现 `exposedWorkspaceFrames = 0`、`wsDomPresent = false`、`actionHitsAtT3 = 0`；负对照 `NEG-1`/`NEG-2` 证实监测器对 1 帧闪现与视觉遮挡后回车穿透均可变红拦截。
2. **② 同一连接上切换账号后，旧事件能否清掉新输入、改变焦点、误锁界面？真实锁定还能否正常触发？**
   - 修前（`0a9f2a3`）：**能误锁且清输入丢焦点**（真实 Chromium `t2Ws=false, t2Input=null, t2ActiveId=""`）。
   - 修后（A1 v2）：**不能误锁、不清输入、不夺焦点**（A→B、A→B→A、同账号重登、换连接、`api()` 与 `uploadFile()` 两条路径全部保留 `t2Ws=true, t2Input="KEEP_ME_TYPING", t2ActiveId="ws-input"`）；同时当前有效账号真实 `423`（`POS-3`）立即遮挡工作区，同账号锁屏内重复 `423`（`POS-2`）保持 `accountFormScope` 不清用户输入，未归属裸事件维持保守锁定（不误判开放）。
3. **③ 档案关闭、Cookie 落盘、配置已生效，这三件事各自有什么证据？**
   - **档案关闭**：须同时满足新鲜 `GET /browser-profiles` 刷新中 `ready===true`、`!runtime_unavailable`、目标档案存在且 `typeof running === "boolean" && running === false`（严禁把缺失/`null` 的 `running` 推断为 `false`）。
   - **Cookie 落盘**：仅在档案已确认关闭 + `POST /close` 回执 `{ok:true, id===targetId}` + 关闭前确认运行中（`wasRunning===true`）+ 无 `cookie_save_error`/`cookie_save_error_code` + 无刷新失败/过期时，才显示“已关闭环境并加密保存 Cookie”；其余分别明确提示“关闭结果未确认”“环境仍在运行”“已关闭，但 Cookie 保存失败”“已关闭，Cookie 未确认”或“该环境未在运行，无需保存 Cookie”。
   - **配置已生效**：仅在 `running===true` 且非 `runtime_unavailable` 时展示后端实报的 `runtime_timezone` / `runtime_language` / `runtime_locale` 并与配置值并列对照标出漂移；停止态仅标明“已生效: 未运行（仅显示配置）”，绝不为后端未确认的 WebGL/Canvas/audio 字段伪造“已生效”。
4. **④ 两条上传路径失败时，窗口显示什么，用户还能点什么，接收端实际发生了什么？**
   - 在干净 `#18` (`4a97141`) 只读实测中：当返回 HTTP 200 的 `{ok:false}`/`false`/`{error}`/`null`/`{code:507}`/缺 `received` 时，网页与原生路径均**零错误提示（`alerts=[]`）**、却向接收端发出 **`finishCount=1`** 并显示误导文案“所选文件已交给应用”；当 HTTP 500 或断线报错时，窗口发出 `cancelCount=1` 却保持弹窗开启并把 `<input type="file">` 恢复为 `disabled=false` 允许继续对作废请求 ID 选文件；原生选择器打开期间双击触发 `midCancel=1` 且切 A→B 后接收端实际收到 `nativeUploadCount=1, finishCount=1`（跨目标污染）。

### 三、观察间隔、窗口环境与模拟边界（强制披露）

- **观察点与采样频率**：
  - R2/R5 交错测试固定 `T0→T1→T2→T3→T4` 观察点，通过本地 HTTP 控制服务端暂缓下一次 `/api/account` 回包留出真实检查窗口（未删除生产轮询），并挂接 DOM `MutationObserver` 逐变更监测（注：静态截图仅作佐证，不以截图缺帧替代 `MutationObserver` 观测；**截图不等于后端授权证据**）。
  - R8 连续稳定性测试：**预热 30 秒 + 正式持续 3,600 秒（60 分钟，每 30 秒采样 1 次，共 `120` 份正式采样，按 5 分钟汇总为 `12` 个窗口）+ 静置 GC 回收 30 秒**。
- **窗口与测试环境**：Windows 11 x64，Node `v24.22.3`，Python `3.12`，Vite `8.3.5`，React `19.3.1`，Playwright Chromium 1248 无头真实渲染引擎（视口 `1280×800`、`640×800`、`960×860 @ DPR 1.5`）。
- **模拟边界（如实边界，不冒充真机/原生）**：
  - 本次验证覆盖了**真实构建的前端 React 组件、真实控制器、真实 `api.js`、真实 `window` 事件分发与真实 Chromium DOM/焦点/键入/内存引擎**；
  - 以下边界使用可控本地替身：`fetch`/`XMLHttpRequest` 本地回环控制服务、`window.cageNativeBridge`（模拟 `refreshSession` / `chooseUploadFiles` / `uploadHostFiles`，非真实桌面 WebView2/WKWebView 壳体与真实 OS 原生文件对话框）；
  - A1（#19）与 A2/A3（#18）位于不同 PR 基线，严格分基线独立验证，**不宣称作为同一二进制已完成联合集成通过**；
  - 脱离文档节点采用代理指标 `CDP Performance.Nodes - live document.getElementsByTagName('*').length`（已记录文本/注释节点差异与未在 30s 周期内做全堆快照的盲区）。

---

## 四、十轮总览与硬指标机器复算结果

`python3 verify_evidence.py --root .` 退出码：**`0`**（`material_complete = True`）。

| V2 硬指标 | 验收门槛 | 机器复算实测值 | 达标状态 |
|---|---:|---:|---|
| 按业务语义去重首次验收场景总数 | `>= 100,000` | **`106,278`** | 达标 |
| Domain 1: `401_renew` 去重数 | `>= 10,000` | **`21,175`** | 达标 |
| Domain 2: `423_event_source` 去重数 | `>= 10,000` | **`21,416`** | 达标 |
| Domain 3: `session_switch_forms` 去重数 | `>= 10,000` | **`21,506`** | 达标 |
| Domain 4: `profile_notices_errors` 去重数 | `>= 10,000` | **`21,040`** | 达标 |
| Domain 5: `upload_window_receipts` 去重数（只读基线） | `>= 10,000` | **`21,021`** | 达标 |
| 真实控制器+事件传播 / 真实组件挂载去重数 | `>= 10,000` | **`85,246`**（控制器+事件 63,000+，组件/CDP 22,000+） | 达标 |
| 状态切换 / 回包乱序 / 重复动作轮次 | `>= 5,000` | **`11,060`** | 达标 |
| 本地真实 Chromium 引擎运行实构 UI 轮次 | `>= 1,000` | **`1,068`**（含 60/60 编号矩阵） | 达标 |
| 3 项高风险三因素交叉矩阵 | 100% 无空格 | **420/420 + 700/700 + 525/525** | 达标 |
| 1/10/100/1000 挂载卸载监听器回收 | 0 重复/0 泄漏 | **4/4 PASS（`refreshesFired=1`, `listenerDelta=0`）** | 达标 |
| 60 分钟连续真实 Chromium 稳定性采样（30s） | `>= 120` 份 | **`120` 份**（堆增长 `0.59 MB`，监听器增量 `0`，异常 `0`） | 达标 |
| 7 项强制负对照全部变红 + 5 项正对照全绿 | 7 RED + 5 GREEN | **`7/7` RED + 5/5 GREEN** | 达标 |
| 冻结后 `SHA256(plan_sha + run_id)` 抽查重放 | 每类 >= 20 条, 0 矛盾 | **`107` 条重放，`0` 矛盾**（`--seed 2026121802`） | 达标 |
| `verify_evidence.py --self-test` 5 项篡改自检 | 5/5 拒绝 | **5/5 拒绝（退出码 0）** | 达标 |

---

## 五、逐轮执行明细

| 轮次 | 主题 | 实际执行数 | Pass | Fail | Blocked | 证据核查状态 |
|---:|---|---:|---:|---:|---:|---|
| 第 01 轮 | 建立真实版本与界面基线 | 4 | 4 | 0 | 0 | [rounds/01/LEDGER.md](rounds/01/LEDGER.md) |
| 第 02 轮 | 可控事件顺序与双轨测试通道 | 5 | 3 | 2 | 0 | [rounds/02/LEDGER.md](rounds/02/LEDGER.md) |
| 第 03 轮 | 最终 401 后旧状态反弹复现与修复 | 33 | 25 | 8 | 0 | [rounds/03/LEDGER.md](rounds/03/LEDGER.md) |
| 第 04 轮 | 423 真实事件分发与同连接跨账号隔离 | 45 | 35 | 10 | 0 | [rounds/04/LEDGER.md](rounds/04/LEDGER.md) |
| 第 05 轮 | 真实 Chromium 窗口 60 组交错与 1,000 轮实测 | 1120 | 1120 | 0 | 0 | [rounds/05/LEDGER.md](rounds/05/LEDGER.md) |
| 第 06 轮 | #18 档案提示与脱敏（关窗与 Cookie 分离） | 112 | 76 | 36 | 0 | [rounds/06/LEDGER.md](rounds/06/LEDGER.md) |
| 第 07 轮 | #18 上传窗口只读独立验收（不改产品代码） | 21 | 6 | 14 | 1 | [rounds/07/LEDGER.md](rounds/07/LEDGER.md) |
| 第 08 轮 | 105,000 组五类压测 + 挂载泄漏 + 60 分钟连续窗口稳定性 | 105128 | 100664 | 4464 | 0 | [rounds/08/LEDGER.md](rounds/08/LEDGER.md) |
| 第 09 轮 | 7 项强制负对照 + 5 项正对照 + 107 条 SHA-256 确定性抽查 + 3x3 复验 | 131 | 118 | 13 | 0 | [rounds/09/LEDGER.md](rounds/09/LEDGER.md) |
| 第 10 轮 | 干净试装、全套回归、证据核查与独立解压自验 | 3 | 3 | 0 | 0 | [rounds/10/LEDGER.md](rounds/10/LEDGER.md) |

---

## 六、第八轮 60 分钟连续真实 Chromium 稳定性（12 个 5 分钟窗口）

- 预热（30s，另计）末基线：堆 `3.1 MB`，监听器 `156`
- 静置 GC 回收（30s，另计）末态：堆 `3.69 MB`，监听器 `156`，净增长 `heapGrowthMB = 0.59 MB`，`listenerDelta = 0`，总混合操作 `11503` 次，控制台异常 `0`。
- 注：该 60 分钟运行启动于 A1 候选 v1（`eb6b4681...`），随后 R8 105K 压测发现并修复了 2 行 `F-A1-05` 守卫形成最终 A1 v2（`881d48eb...`），所有单元测试（34/34）、UI 全套（506/506）、105K 压测（D1/D2/D3 63,000/63,000）、R3/R4/R9 及 R10 干净克隆实测均基于最终 A1 v2 验证通过。

| 5分钟窗口 | 累计秒数 | 样本数 | 窗口末堆内存(MB) | 峰值堆内存(MB) | 活跃监听器 | 活跃Timer最大(T/I) | 在途请求 | 脱离节点代理 | 窗口请求数 | P50(ms) | P95(ms) | 异常数 |
|---:|---:|---:|---:|---:|---:|---|---:|---:|---:|---:|---:|---:|
| WIN-01 | 300s | 10 | 3.34 | 4.46 | 156 | 1/0 | 0 | 22 | 1155 | 0.1 | 0.24 | 0 |
| WIN-02 | 600s | 10 | 3.44 | 4.73 | 156 | 1/0 | 0 | 22 | 1156 | 0.08 | 0.18 | 0 |
| WIN-03 | 900s | 10 | 3.48 | 4.53 | 156 | 1/0 | 0 | 22 | 1146 | 0.09 | 0.18 | 0 |
| WIN-04 | 1200s | 10 | 3.5 | 4.09 | 156 | 1/0 | 0 | 22 | 1168 | 0.05 | 0.1 | 0 |
| WIN-05 | 1500s | 10 | 3.67 | 4.14 | 158 | 1/0 | 0 | 25 | 1168 | 0.04 | 0.11 | 0 |
| WIN-06 | 1800s | 10 | 3.6 | 4.99 | 156 | 1/0 | 0 | 22 | 1164 | 0.04 | 0.14 | 0 |
| WIN-07 | 2100s | 10 | 3.64 | 4.37 | 156 | 1/0 | 0 | 22 | 1165 | 0.04 | 0.14 | 0 |
| WIN-08 | 2400s | 10 | 3.66 | 3.91 | 156 | 1/0 | 0 | 22 | 1166 | 0.04 | 0.13 | 0 |
| WIN-09 | 2700s | 10 | 3.67 | 4.1 | 156 | 1/0 | 0 | 22 | 1167 | 0.04 | 0.1 | 0 |
| WIN-10 | 3000s | 10 | 3.67 | 4.38 | 156 | 1/0 | 0 | 22 | 1164 | 0.05 | 0.13 | 0 |
| WIN-11 | 3300s | 10 | 3.68 | 4.87 | 156 | 1/0 | 0 | 23 | 1153 | 0.07 | 0.14 | 0 |
| WIN-12 | 3600s | 10 | 3.69 | 5 | 156 | 1/0 | 0 | 22 | 1147 | 0.08 | 0.13 | 0 |

---

## 七、3×3 交叉复验汇总与 Duet 复核入口

| 缺陷编号 | 领域 | 3前置 × 3种子 修前复现 | 修后复现 |
|---|---|---:|---:|
| `F-A1-01-401-REBOUND` | A1 | `9/9` | `0/9` |
| `F-A1-02-423-STALE-LOCK` | A1 | `9/9` | `0/9` |
| `F-A1-05-SAME-ACCT-LATE-401` | A1 | `0/9` | `0/9` |
| `F-A2-01-FALSE-COOKIE-SAVED` | A2 | `9/9` | `0/9` |
| `F-A2-02-SPACE-PATH-LEAK` | A2 | `9/9` | `0/9` |
| `F-A3-01-IGNORES-RECEIPT-BODY` | A3 (Read-Only Baseline 4a97141) | `9/9` | `N/A (A3 read-only; G2 patch not received — handoff to Gemini)` |

- **Duet 两套旧回复顺序与可复制重放指令**：见 [replay/duet-two-sequences.md](replay/duet-two-sequences.md)。
- **补丁施加说明**：见 [patches/APPLY.md](patches/APPLY.md)。
- **修前/修后/负对照逐项对照表**：见 [proof.tsv](proof.tsv)。
- **全部 14 字段缺陷与转交清单**：见 [findings/ALERT-P0-SUMMARY.md](findings/ALERT-P0-SUMMARY.md) 及 `findings/F-*.md`。
