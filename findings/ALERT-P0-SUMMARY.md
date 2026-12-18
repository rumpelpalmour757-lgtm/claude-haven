# 高优先级 P0 缺陷快报与跨团队转交总览

> 按 V2 第 06 节快报规范：凡涉及跨账号影响（旧 423 误锁 B、旧 401 清除新登录）、旧工作区反弹暴露、错误交付/虚假成功（档案 Cookie 误报、上传失败仍报已交付）或敏感路径泄露，均单独出具高优先级快报并留存最小可重放样本。

## 一、反重力已亲自修复并验证的 P0/P1 缺陷（A1 & A2）

| 编号 | 归属 | 严重度 | 状态 | 简述 | 补丁 |
|---|---|---|---|---|---|
| `F-A1-01` | A1 (#19) | 阻塞 | 已复现 → 已修复并验证 | 最终 401 后旧 `/account` 刷新返回 `unlocked=true` 导致旧工作区重新挂载暴露 2 帧并可执行操作 | `patches/a1-pr19-account-events.patch` |
| `F-A1-02` | A1 (#19) | 阻塞 | 已复现 → 已修复并验证 | 同连接 A→B / A→B→A / 重登 / 换连接后，旧 423 经 `api.js` 无归属事件误锁 B、清空输入并夺走焦点 | `patches/a1-pr19-account-events.patch` |
| `F-A1-03` | A1 (#19) | 严重 | 已复现 → 已修复并验证 | `GET /api/account` 返回 423 触发 `api.js:69` 同步递归死循环刷新 | `patches/a1-pr19-account-events.patch` |
| `F-A1-04` | A1 (#19) | 严重 | 已复现 → 已修复并验证 | `renewSession()` 原生桥接异常无 `status=401`，导致失效会话不清空 | `patches/a1-pr19-account-events.patch` |
| `F-A1-05` | A1 (#19) | 阻塞 | 105K 压测新发现 → 已修复并验证 | 同账号锁定→解锁（`false→true`）未推升 `epoch`，导致解锁前发起的旧操作迟到 401 误清已解锁新会话 | `patches/a1-pr19-account-events.patch` |
| `F-A2-01` | A2 (#18) | 阻塞 | 已复现 → 已修复并验证 | `POST /close` 返回 200 时无条件提示“已关闭环境并加密保存 Cookie”（含 `running` 缺失、仍在运行、未运行空关、保存失败等） | `patches/a2-pr18-profile-notices.patch` |
| `F-A2-02` | A2 (#18) | 阻塞 | 已复现 → 已修复并验证 | 错误详情直出含空格路径、盘符、文件名、URL、查询串及凭据标记（含 R6 复核新抓出的碎词残留 E11） | `patches/a2-pr18-profile-notices.patch` |
| `F-A2-03` | A2 (#18) | 严重 | 已复现 → 已修复并验证 | `runtime_unavailable`、配置/已生效区域漂移、`downloads_denied` 与 CHIPS 提示缺失，列表/卡片/Toast 不一致 | `patches/a2-pr18-profile-notices.patch` |
| `F-A2-04` | A2 (#18) | 严重 | 已复现 → 已修复并验证 | 标量 `actingId` 并发串扰、无刷新序列护栏、`onConfirm` 属性名错误（`message`/`confirmLabel`）、代理设置跳错页签（`"proxy"`） | `patches/a2-pr18-profile-notices.patch` |

## 二、跨团队转交清单（严守边界，未擅自修改他人文件）

| 编号 | 转交对象 | 严重度 | 验证状态 | 简述与解除阻断最少证据 |
|---|---|---|---|---|
| `F-A3-01` | **Gemini** | 阻塞 | 已复现（真实 Chromium 14/20 失败） | `browser-uploads.jsx:46-80` 忽略 `uploadFile`/`uploadHostFiles`/`finish` 返回值，`{ok:false}`/`false`/`null`/`{error}`/`{code:507}`/缺 `received` 均调用 `finish=1` 并误报“所选文件已交给应用”；需提交 G2 补丁并通过 `cases/v2_upload_a3_driver.mjs` 20/20 全绿 |
| `F-A3-02` | **Gemini** | 阻塞 | 已复现（真实 Chromium 跨目标交付） | 原生选择器 `choose()` 无重入锁、无 `AbortController`、无 `request.id` 归属守卫：双击触发服务端 `cancel`；选文件中切 A→B 后 A 的文件被上传并调用 `finish` 且污染 B 的弹窗；需在 G2 补丁中加单飞与请求归属校验 |
| `F-A3-03` | **Gemini** | 严重 | 已复现（真实 Chromium） | 网页路径完成后未关闭/隐藏弹窗、未重置 `<input type="file">`；失败 `cancel` 后端请求后仍重新启用控件允许对已作废请求 ID 重复选文件；`hidden` 仅为单字符串而非 `Set` |
| `F-A3-04` | **Gemini / GPT** | 阻塞 | 环境受限（未收到 G2 补丁） | 本轮未收到 Gemini G2 上传补丁及 Gemini `upload-cases.json`，`R7-A3-G2-CANDIDATE` 如实记为 `blocked`；同时实测证实干净 `#18` (`4a97141`) 不含未定义符号 `BATCH_UPLOAD_ACTION_TEXT`（0 `ReferenceError`） |
| `F-A2-05` | **缪斯（Muse）** | 严重 | 代码推断（静态核对 Go 后端） | `internal/workbench/browser_profiles.go` 与 `browser_profiles_http.go`：`ENOSPC`/`EDQUOT` 时因文案未含“已关闭”跳过网络链路清理；`ensureAccountNetworkKind` 暴露原始宿主机路径；`sanitizeGuestRuntime` 按字节切片可能截断中文 UTF-8；3 条下载隔离错误未纳入中文映射表 |
| `Claude Code` | **Claude Code** | 提示（无阻断前端） | 协议边界说明 | 前端 A1 已通过单调 `generation` + `binding` + `connectionId` 完成事件归属防护，但在未携带响应头/会话代次的极端同进程多标签竞争下，若后端在 `423`/`401` 响应体或头中返回权威 `session_epoch`/`device_binding` 将进一步增强端到端契约（非当前阻塞项） |
