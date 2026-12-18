# Duet 独立复核包：两套旧回复交错顺序与可复制重放指令

本文件按 V2 第 06 节交付要求，向 Duet 提供 A1（#19）最核心的两套旧回复交错顺序、精确观察点（T0–T4）、实测记录及单条可复制重放命令（支持自选 `--seed` 复验）。

---

## 序列一：最终 401 后旧刷新返回 `unlocked=true`（防止旧工作区哪怕一帧反弹）

- **目标基线**：`0a9f2a3d609cd27f724a75d500eb4ce5c84e4707`（`gemini/r3-account-forms`）
- **候选补丁**：`patches/a1-pr19-account-events.patch`
- **涉及文件**：`ui/src/account-lock.mjs`、`ui/src/api.js`、`ui/src/account.jsx`

### 精确操作与网络交错顺序（T0 → T4）

1. **T0（初始状态）**：锁定账号 `synth-A`（`exists=true, unlocked=false, device_binding="synth-A"`）停留在解锁表单；连接标识 `conn-1`；`state.sequence = 1, state.generation = 1`。
2. **T1（并发发起）**：
   - 用户提交 `POST /api/account/unlock`（或 `create` / `recovery-reset`），响应暂缓（Held #1）。
   - 同时发起一次 `GET /api/account` 状态刷新，响应暂缓（Held #2）。
3. **T2（最终 401 先达）**：
   - 放行 Held #1 返回最终 `HTTP 401`（无续期能力或续期后仍 401）。
   - **修复前（`0a9f2a3`）**：`act()` 未捕获 `401`，未递增 `state.sequence`、未清空 `account`、`recovery`、`deviceCheck`。
   - **修复后（A1）**：`api.js` 派发携带 `generation/binding/connectionId` 的 `cage-session-expired`，`act()` 同步调用 `expireSession()`，`state.sequence += 1`、`state.epoch += 1`、`state.generation += 1`，`account` 立即归 `null`，锁屏/失效态即时接管。
4. **T3（旧刷新迟到返回 `unlocked=true`，暂停下一次轮询留出检查窗口）**：
   - 放行 Held #2 返回旧的 `200 { exists: true, unlocked: true, device_binding: "synth-A", username: "synth-A" }`。
   - **修复前（`0a9f2a3`）实测**：真实 Chromium `MutationObserver` 捕捉到 `exposedWorkspaceFrames = 2`，且点击 `#ws-action-btn` 实际触发服务端 `/api/workspace/action`（`actionHitsAtT3 = 1`）。
   - **修复后（A1）实测**：真实 Chromium `MutationObserver` 捕捉 `exposedWorkspaceFrames = 0`，`wsDomPresent = false`，`wsVisible = false`，`actionHitsAtT3 = 0`（60 组编号窗口交错与 21,000 组控制器压力全绿）。
5. **T4（后续合法刷新恢复）**：
   - 放行新发起的合法 `GET /api/account` 返回新会话 `unlocked=true`，工作区正常恢复，不遗留旧输入。

### Duet 可直接复制的重放命令

```bash
# 1. 重放修前失败（预期 matched_original=true, replayed_status=fail）
python3 replay_case.py --root . --run-id batch-r3-before-0001 --seed 2026121803

# 2. 重放修后通过（预期 matched_original=true, replayed_status=pass）
python3 replay_case.py --root . --run-id batch-r3-after-0001 --seed 2026121803

# 3. 真实 Chromium 浏览器窗口重放（60 组矩阵中的 401 路径）
node cases/v2_browser_driver.mjs --worktree worktrees/pr19-a1 --phase candidate --mode smoke --batch duet-check-401 --seed 2026121803
```

---

## 序列二：同一连接切换账号 A→B（及 A→B→A）后，A 的旧 423 经 `api.js` 全局事件迟到

- **目标基线**：`0a9f2a3d609cd27f724a75d500eb4ce5c84e4707`
- **候选补丁**：`patches/a1-pr19-account-events.patch`
- **事件传播链**：`api()` / `uploadFile()` → `window.dispatchEvent(CustomEvent("cage-account-locked", { detail }))` → `AccountProvider` 监听器 → `controller.locked(event)`

### 精确操作与网络交错顺序（T0 → T4）

1. **T0（账号 A 发起请求）**：同一连接 `conn-1` 下，账号 `synth-A`（`generation=1`）发出 `POST /api/account/unlock` 或 `POST /api/projects` 或 `uploadFile("/input/files/browser/u1")`（Held #1）。
2. **T1（同连接切换为已解锁的 B，用户输入中）**：
   - `GET /api/account` 返回 `synth-B`（`unlocked=true, device_binding="synth-B"`），`state.generation` 推进至 `2`。
   - 用户聚焦 `#ws-input` 并输入 `"KEEP_ME_TYPING"`。
3. **T2（放行 A 的旧 423，经真实 `api.js` 与 `window` 事件分发）**：
   - Held #1 返回 `HTTP 423`。
   - **修复前（`0a9f2a3`）实测**：`api.js:69` / `api.js:97` 派发无归属 `new Event("cage-account-locked")`，在真实 Chromium 中 B 立即被误锁（`t2Ws = false`），`#ws-input` 被销毁清空（`t2Input = null`），焦点丢失。
   - **修复后（A1）实测**：`api.js` 在请求发出瞬间捕获 `{ connectionId: "conn-1", hasSessionSnapshot: true, generation: 1, binding: "synth-A", source, path }`；事件抵达时 `eventMatchesCurrent` 发现 `generation 1 !== 2` 且 `binding "synth-A" !== "synth-B"`，安全忽略；真实 Chromium 中 `t2Ws = true`、`t2Input = "KEEP_ME_TYPING"`、`t2ActiveId = "ws-input"`（焦点、输入、工作区 100% 保留）。
4. **T3（下一次自动刷新前）**：未触发多余刷新，B 持续可用。
5. **T4（必要正对照：当前有效 B 真正返回 423）**：
   - B 发起新请求（捕获 `generation=2, binding="synth-B"`）并返回 `HTTP 423` → 立即锁屏遮挡工作区，`wsDomPresent = false`，禁止后续操作。

### Duet 可直接复制的重放命令与自选种子抽查入口

```bash
# 1. 重放修前误锁 B 失败（预期 matched_original=true, replayed_status=fail）
python3 replay_case.py --root . --run-id batch-r4-before-0001 --seed 2026121803

# 2. 重放修后不误锁 B 且当前 423 立即生效（预期 matched_original=true, replayed_status=pass）
python3 replay_case.py --root . --run-id batch-r4-after-0001 --seed 2026121803

# 3. Duet 自选种子全五类确定性抽查（不覆盖原始证据，另存 replay/duet-spotcheck-seed<S>.json）
python3 cases/r9_spotcheck.py --root . --seed 2026121899 --duet-only
```
