# V4 增量复测汇总（独立验收）

生成：2026-12-18 12:55（Asia/Taipei）。范围：追加单 V4 的四项。只用隔离副本、合成账号、临时文件和本地回环；未改产品代码，未合并、未发布。以下都以实际执行记录为准，未执行项不记通过。

## 1. Linux 九个协议同轮 503（先报）

- **对象**：W24 `aaa96e84c8b3322805498896b4d6cc0f2ab1bcd9`、W25 `f5f7815b502ffd070f0ffeebbf00d87f56f1d441`、W26 `d2ed0397c0188b0ab472b9334acc5ecad5c06a97`、W32 `4a97141a3abaf4bc02fc527aca965766313ee589`。
- **环境**：Ubuntu 24.04 WSL2 x86_64；Go 1.26.10；Node v22.19.0；真实 mihomo v1.19.33，压缩包 SHA-256 `386508bfb...`，二进制 SHA-256 `817f50b3ac6a8b1c4360c5cf2961906057f3a883d970ebbcb0028a01632b620f`。
- **W25 冷启动**：10 次独立冷启动全部 exit 0，`managedproxy: 448 passed against the bundled core`。W24/W26/W32 各 3 次交错冷启动也全部通过，合计 12/12。
- **九个子项**：直接运行底层测试观察器，`TestCoreCarriesEveryProtocol` 九个子项全部 PASS（0 FAIL、0 SKIP）；四版各 cold 9 + ready 9 共 72 条延迟时间线，目标命中记录完整。
- **是否再见 503**：串行生命周期本轮未复现。受控并行 2-round 19 次中出现 1 次 `vless-ws-tls_ready` 的 `api.http-503`，为独立偶发样本，20 rounds/180 与 8 rounds/72 均通过。
- **第一次失败/相邻成功**：历史 W25 CI 失败记录为 `platforms / linux-integration` 的 `protocol_core_test.go`，九个 `/delay` 均 503；相邻成功为 W24/W26/W32 本地各 448 passed 日志。证据：`line-network/evidence/w25-ci-log.body.txt`、`ci-excerpts/w25-excerpt.txt`、`rounds/04/v4-w25-cold-{1..10}/meta.txt`、`rounds/04/direct-original-w25-v8/stdout-full-test-v.log`。
- **GitHub 临时合并 `69db29319db67038aedbfdda70b6465c1e9e3454` 的 448 通过**只证明该次运行结果，不能解释历史 9×503，也不能替代独立复测。
- **结论**：历史 9×503 根因仍待验证；不能把延长等待或本轮未复现写成修复。负责人：Duet 独立复测网络核心与 CI/本地环境差异。

## 2. #18 四组交错顺序

- **对象**：#18 远端最新头 `3c1f2e077fbc0bb57109cbe509eb5dcfef376bf0`（任务快照与远端一致）；开工实际版本另记，GitHub 临时合并版本单独记录，未混算。
- **基线**：`node --test internal/cage/browser-profiles.test.mjs`。snapshot 85/100、start 68/76、temp-merge 84/100；wave17 均 4/4。基线子测中 Windows 符号链接 EPERM 属环境失败，单列。
- **交错**：36 组运行（3 版本 × 3 种子 × 4 组），pass 24、fail 12、skip 0。
  - **G1**：snapshot/temp-merge 在保存已开始后退出超时，退出结果返回后旧保存写回旧数据（旧盖新），B 未被拖住；start 另有 shutdown 无 deadline 悬挂。最早出错 start `d5fb764`。负责人：Muse。
  - **G2**：snapshot/temp-merge 通过；start 在连续写入失败耗尽重试后，再次保存不排重试、无 seq，3/3 失败；最早 `d5fb764`，wave40+wave43 已修。
  - **G3**：切换档案/旧请求返回、rotate stale 不擦 jar、B 同名文件哈希不变，全部通过。
  - **G4**：下载校验/禁用失败的新窗口与复用窗口行为通过；符号链接叶未做 open 断言。
- **重放**：`bash v2-ten-rounds/line-files/replay/v4-run-interleavings.sh`；测试 `line-files/replay/v4-profile-interleavings.test.mjs`；证据 `line-files/evidence/raw/v4/profile-interleavings/`。
- **未测**：真实 Chromium、VM、SIGTERM 强杀、整机重启、真实下载落盘、Node24、符号链接叶 open 断言。

## 3. Windows 回滚 C7/C8 拆分

- **静态审计**：`DisplayVersion` 仅由 `packaging/windows/Cage.nsi:739` 写入，回滚无登记恢复路径，故 C7 回滚后登记版本仍为新版；更新收据由 `packaging/windows/installation-files.ps1:553-562` 写入并在完成/卸载阶段校验、清理，`UpdateInstaller.cs:238-284` 保留失败收据与 `.restore-*`。
- **C7/C8**：C7 升级失败回滚应恢复文件、项目、NativeCageData、junction、收据和登记 `DisplayVersion=0.1.7`；C8 保持运行拒绝升级不写收据、不停止原应用；C7→C8 序列会残留登记偏差，B 独立 C8 不应受影响。七段脚本在 `line-combos/cases/win-rollback-c7-c8.ps1`。
- **依赖**：#5 已含 #4（祖先已核验，不重复施加）；#22 与 #4/#5 在 `desktop/windows/UpdateInstaller.cs` 的 `PreserveFiles` 冲突；#22 与 #3/#14 无冲突。建议顺序 `base→#3→#14→#5(含#4)→#22`。
- **已跑**：交付脚本和 3 个产品 PS1 解析 0 错误、40 个 shell `sh -n` 0 错误、`check-version.mjs` PASS、Go updater 定向单测 PASS、隐私文档检查 PASS。
- **未测**：真实 Windows 测试机的七段安装/升级/卸载、DisplayVersion 读取、双标准用户、`.restore-*` 失败路径、冲突文件真实整合。本主机未实测；负责人：打包+Code（登记恢复）、Code（PreserveFiles 冲突）、QA（真机复验）。

## 4. 可复跑脱敏包

- 仅从 `test/r3-deepseek-evidence` 的 `3ba5415513e856393390f6fd81b2d5c33cdd5427` 与 `test/r3-joint-acceptance` 的 `79d009c70216a9049ef92375c221e6ca6463c73a` 提取最小脚本和样本，不合并证据分支。
- 路径改为 `WT_ROOT`、`SCRIPT_DIR`、`EV_DIR`、`A_EVIDENCE_ROOT` 等参数；导出副本脱敏，不替换源码、模块名和测试预期。
- 在含空格和中文的干净临时目录完成离线重跑检查；依赖 worktree 的命令明确记录 `MISSING_WORKTREE`，不伪造成功。包说明：`audit-prior/addendum-v4-package.md`；包内容 `audit-prior/v4-package/`。
- 未测：依赖真实 worktree/产品二进制的完整重跑。

## 交付与判定

- 机器可读增量：`results-v4.csv`；完整包：`v2-ten-rounds.zip`、`SHA256SUMS`（交付前重新校验）。
- **不能进入整合**：#18 G1/G2 仍有失败；Windows 回滚七段未实测；网络历史 9×503 根因待验证。
- 建议接收方：网络交 Duet；#18 交错交Muse；Windows 回滚交打包/Code/QA；脱敏包交审核方。
