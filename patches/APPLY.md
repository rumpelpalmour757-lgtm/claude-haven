# 补丁清单与干净基线施加说明

所有补丁均为 UTF-8 无 BOM、LF 换行、最小改动范围，仅修改各自授权文件，禁止混用或叠加 `#13` 全量差异与 `#19` 增量。

## 1. A1（#19 账号页与事件归属补丁）

- **文件**：`patches/a1-pr19-account-events.patch`
- **适用干净基线**：`gemini/r3-account-forms` @ `0a9f2a3d609cd27f724a75d500eb4ce5c84e4707`
- **修改范围（仅 4 文件）**：
  - `ui/src/account-lock.mjs`
  - `ui/src/account-lock.test.mjs`
  - `ui/src/api.js`（仅限会话与 423/401 事件归属，不破坏已有调用方）
  - `ui/src/account.jsx`
- **干净施加与回归命令**：
  ```bash
  git checkout 0a9f2a3d609cd27f724a75d500eb4ce5c84e4707
  git apply --check patches/a1-pr19-account-events.patch
  git apply patches/a1-pr19-account-events.patch
  node --test ui/src/account-lock.test.mjs
  cd ui && npm test && npm run lint && npm run build
  ```

## 2. A2（#18 浏览器档案提示与脱敏补丁）

- **文件**：`patches/a2-pr18-profile-notices.patch`
- **适用干净基线**：`fix/browser-profiles-audit`（第 32 批） @ `4a97141a3abaf4bc02fc527aca965766313ee589`
- **修改范围（仅 3 文件）**：
  - `ui/src/browser-profile-notices.mjs`（新增）
  - `ui/src/browser-profile-notices.test.mjs`（新增）
  - `ui/src/browser-profiles.jsx`
- **干净施加与回归命令**：
  ```bash
  git checkout 4a97141a3abaf4bc02fc527aca965766313ee589
  git apply --check patches/a2-pr18-profile-notices.patch
  git apply patches/a2-pr18-profile-notices.patch
  node --test ui/src/browser-profile-notices.test.mjs
  cd ui && npm test && npm run lint && npm run build
  ```

## 3. A3（#18 上传窗口独立验收 — 只验不改）

- **不产出任何上传产品补丁**（严格遵守职责边界：`browser-uploads.jsx` 只读）。
- Gemini 的 G2 上传候选补丁与 Gemini 版 `upload-cases.json` 本轮未收到，已明确记录为 `blocked`（`R7-A3-G2-CANDIDATE`）。
- 交付物为独立合成样本 `upload-cases.json`、真实 Chromium 验收脚本 `cases/v2_upload_a3_driver.mjs`、观测表 `evidence/a3-upload-observations.json` 与截图 `evidence/shots/A3-*.png`。
