# V4 第二项 #18 交错顺序（line-files 附录）

范围：只写 `v2-ten-rounds/line-files/` 与 WSL 自建 `~/r3/v2-files-*`。未改产品代码，未 push/PR/merge/release。附件二原文不在指定路径；按 lead 消息全文执行，步骤编号以本附录为准。

## 版本（开工 fetch 实测）

GitHub fetch 时间 `2026-12-18T04:20:46Z`，远端 `# pr18 head/merge` 与分支头见 `evidence/raw/v4/profile-interleavings/remote-head.txt`（SHA-256 `e1957f8f64506bf2d5b1a5bd8a435af143bc848fc756cfba4c7656350528ed26`）。

| 口径 | 完整提交号 | 说明 |
|---|---|---|
| 任务快照 = 开工远端实际最新头 | `3c1f2e077fbc0bb57109cbe509eb5dcfef376bf0` | wave43 提交；开工时已是 `refs/pull/18/head` 与 `fix/browser-profiles-audit` 头 |
| lead 开工时实际（旧） | `d5fb764cb3ebf640e4a1b4f827124de9fc36c0a4` | wave35 提交，无 wave43 测试 |
| GitHub 临时合并版（另记，不混为分支） | `69db29319db67038aedbfdda70b6465c1e9e3454` | `refs/pull/18/merge`，`Merge 3c1f2e0… into cd0fd5f…` |

`browser-profiles.mjs`：snapshot/temp-merge 均为 `f0736df801a7fd1ebe55a415cb9fdf553df608ffb6e52bbf26960894805ad880`；start 为 `6aeaba96b6bd51d929eef51e03785f3583d42d9a841fe3a566308b16d63aa5ec`。`browser-profiles.test.mjs`：snapshot/temp-merge `09f4d4c797e01d9a4da1fc3a0d681e3169b78587b8607b60b6e302dc55ddffaf`；start `584c8ed5a61316324c0d9ac6c217551d91324027cf90c42ba17e93abc355ceae`。详见 `source-hashes.txt`（`8fc3806b383f32710d051a0f788d419da0f11ba57890c3a766d122085919d3c1`）、`versions.tsv`。

## 基线：`node --test internal/cage/browser-profiles.test.mjs`（原始输出保留）

Windows Node 22.19.0，WSL 隔离 worktree，相对路径运行；日志在 `evidence/raw/v4/profile-interleavings/baseline-*.tap.txt`，汇总 `baseline-summary.tsv`，wave17/wave43 切片 `baseline-*-wave17-wave43.txt`。全部 exit=1。

| 版本 | tests | pass | fail | wave17 | wave43 |
|---|---|---|---|---|---|
| snapshot `3c1f2e0` | 100 | 85 | 15 | 4/4 ok（#38–41） | 3/7 ok：#94 fail、#95 ok、#96 fail、#97 fail、#98 fail、#99 ok、#100 ok |
| start `d5fb764` | 76 | 68 | 8 | 4/4 ok | 无 wave43 用例（该版本早于 wave43） |
| temp-merge `69db293` | 100 | 84 | 16 | 4/4 ok | 3/7 ok（同 snapshot 的 profiles/test 文件，差异在合并基线其他用例） |

wave43 #96/#97/#98 在本机为 Windows 临时目录符号链接 `EPERM` 环境失败（日志原文保留）；#94 为真实时序失败（shutdown summary 未按 deadline 返回）。基线其余失败（#3、#23、#25、#28、#29、#37、#46、#52 等）在三版本重复出现，未在本附录展开归因。

## 独立交错测试（附件四组）

 harness：`replay/v4-profile-interleavings.test.mjs`（SHA-256 `51689c2470616ac1361470097636c6c8fc6a2177dd1a6caebbbd3dbb5a48ee07`），runner `replay/v4-run-interleavings.sh`。真实 `ProfileBrowser`/`AccountLoginCookies` 与临时文件；CDP 与 cookie-save 边界用可控门（deferred）暂停/改序。每组含正常对照（排队时 stale / 显式保存 / 切换时 B 正常关闭 / 有效下载目录）在先、改序在后；种子 `2026121801/02/03`；逻辑时钟以事件序为准。日志为每版本每种子一份 TAP：`v4-{snapshot,start,temp-merge}-<commit>-<seed>.tap.txt`（9 份，哈希见文末 manifest）。新 manager 同进程重读只记为 reopen-readback，不声称进程/整机重启。

### G1 保存已开始时退出超时 — FAIL（全部版本）

- 对照（排队时超时/stale）：close 在 dispose 门暂停期间排队的 open，stale 翻转后被 `browser_stale` 拒绝、无新 context、档案不存在 — 三版本 9/9 通过。
- 改序：A 的 persist 已读旧 jar 并卡在 save 门时调用 `shutdown()`（snapshot/temp-merge `shutdownTimeoutMs=200`），再改活 jar 为 `A-newer-<seed>` 后放行旧保存，reopen 读回。
  - snapshot/temp-merge：deadline 内返回 summary，A 记 failure、B 记 closed（未误报、未拖住 B），但读回为 `A-old-<seed>` — **旧保存覆盖较新活 jar**。3/3 种子、两版本复现。唯一失败子项 `no-old-over-new`。
  - start：`shutdown()` 无 deadline，900ms watchdog 内不返回；放行后 summary 谎报 A/B 均 clean closed，同样旧覆盖新。4 个子项全失败，3/3 种子。
- 最早问题：无 deadline 的 shutdown 悬挂最早见 start `d5fb764`（snapshot wave43 已修）；旧盖新残留最早见 start、snapshot/temp-merge 仍在。
- 建议负责人：Muse（shutdown/persist 代际守卫）。

### G2 连续写入失败耗尽重试后再次明确保存 — snapshot/temp-merge PASS，start FAIL

- 序列：活 jar v1 → 显式 `persistCookiesLocked` 连续失败（ENOSPC 替身）→ 等有界重试耗尽（snapshot 6 次尝试、错误seq 1→6、错误提示在列）→ 恢复可写并改活 jar 为 v2 → 再次显式保存成功 → 300ms 后读回仍 v2、尝试数不再增加（7→7）、`list()` 错误已清除且与磁盘一致。
- snapshot/temp-merge：3/3 种子通过；连续相同错误文本经 seq 递增区分，无漏报。
- start：`persistCookiesLocked` 失败后不排重试（尝试数停在 1）、且无 `cookieSaveErrorSeq`（null）— 同样错误文本无法区分新旧失败 episode；显式保存恢复本身可用（v2 落盘、错误清除），失败点仅重试排程与 seq。3/3 种子。
- 最早问题：start `d5fb764`；snapshot（wave40 排程 + wave43 seq/预算重置）已修。
- 建议负责人：Muse（persist 重试预算/错误序列）。

### G3 关闭/删除/轮换中切换档案 — PASS（全部版本）

- 切换：A close 卡在 dispose 门时 B 改活 jar 并正常 close；放行后 A 读回关闭快照、B 读回切换后值、B 同名文件哈希不变。
- 轮换改序：A rotate 卡在 dispose 门时 stale 翻转 → `browser_stale`，jar 未被擦（仍为上一持久值）；重试 rotate 成功擦除；重复 `remove(A)` 幂等且不触碰 B 同名文件（哈希不变）。
- 三版本 ×3 种子全通过。无新缺陷；建议负责人：Muse（回归保持）。

### G4 下载目录校验/禁用下载失败 × 新窗口/复用窗口 — PASS（全部版本）

- 新窗口有效目录：仅 `allowAndName` 到 `profile-<id>` 目录，从不允许共享根。
- 复用窗口：叶目录被普通文件替换且 `deny` 抛错 → 复用被拒、窗口已关闭、无后续 `allowAndName`（snapshot 为 deny-first 后关闭并报错；start 同样关闭）。
- 新窗口校验失败（叶为普通文件、deny 可用）：打开为 `downloads_isolated=false, downloads_denied=true`，仅 deny、无 allow，文件不会落共享目录。
- 符号链接叶：本机创建 junction 成功（已记录）；未再对其做 open 行为断言（基线 wave43 符号链接子测见上，EPERM 环境失败）。
- 三版本 ×3 种子通过。建议负责人：Muse（回归保持）。

## 计数总览

| 口径 | pass | fail | skip |
|---|---|---|---|
| 交错组运行（3 版本×3 种子×4 组=36） | 24 | 12 | 0 |
| 其中 snapshot / temp-merge | 各 9/12 | 各 3/12（仅 G1 旧盖新） | 0 |
| 其中 start | 6/12 | 6/12（G1 全子项 + G2 重试/seq） | 0 |
| 基线 browser-profiles.test（另列，不计入上行） | 85/100、68/76、84/100 | 15、8、16 | 0 |

## 未测项

真实 Chromium/VM/SIGTERM 宿主强杀与整机重启、真实页面下载落盘（CDP 为替身）、Linux 原生 Node24（本机 Windows Node 22.19.0 经 WSL 路径运行）、符号链接叶的 open 行为断言、基线 EPERM 子测的 Linux 复跑、多进程重启读回（本附录为同进程新 manager 重读）。worktree 洁净已核（`git status --porcelain` 空、临时测试文件已移除）；未改产品代码。

## 重放

```bash
wsl.exe -d Ubuntu-24.04 -e bash v2-ten-rounds/line-files/replay/v4-baseline-tests.sh   # 基线（需先 fetch 并建 V4 worktree，见 v4-fetch-github.sh / v4-setup-versions.sh）
wsl.exe -d Ubuntu-24.04 -e bash v2-ten-rounds/line-files/replay/v4-run-interleavings.sh  # 交错 9 份日志
```

关键哈希：independent test `51689c24…ee07`；runner `f4f4e224…4b36`；baseline runner `8a22160f…3636`；9 份交错 TAP 与其余证据哈希见 `evidence/SHA256SUMS.txt`（本附录落盘后全量重生成）。
