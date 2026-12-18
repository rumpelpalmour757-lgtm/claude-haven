# V4 第三项：Windows 回滚 C7/C8 拆分（静态审计 + 可执行脚本交付，未实测）

范围：本文件只做代码静态审计、已有测试/脚本审查，并交付可在获授权可还原 Windows 测试机执行的脚本与断言。**本主机未执行任何真实安装、升级、卸载或系统登记读写**；所有涉及注册表、安装目录、进程的场景均标注“未执行原因”。仅写 `v2-ten-rounds/line-combos/`，未 push/PR/merge/release。

## 0. 版本、来源与线索

- 固定对照基线 `private/desktop-integration` = `8c552b1a10fd3d20bd894a5322255b8cd3133def`。
- #22 远端实际头（`git ls-remote` 只读核对，`evidence/v4-remote-heads.txt`）：`refs/heads/gemini/haven-0.2.6-optimizations` = `ba24d15f17d77fcd9d37ad05a3c1b3786666753d`（历史记录里的旧头 61c… 未采用；本地 `versions.json` G 字段一致）。
- 依赖（`r3-report/pr-inventory.md`，`evidence/v4-deps.txt` 已复核对象与祖先关系）：
  - #3 `claude/windows-ci-go-tests` `09739122e45dcb4627e8aaadaea9d1713900e36c`：Windows Go 测试同步（改 `internal/cage/identity_markers_test.go`、`internal/workbench/agent*_test.go`、`diagnostics_test.go`）。
  - #4 `claude/windows-installer-strict-owner` `570cb81fb78a592916637590a382af4b489fdd11`：安装器 SID 属主校验（`desktop/windows/UpdateInstaller.cs` +34/-1）。
  - #5 `claude/windows-rollback-scope` `16597fe03a23c36cdbfa175d69306f00bf5f0b7f`：回滚只停当前账号程序（`UpdateInstaller.cs`、`UpdateRecovery.cs`、`test-windows-update-flow.ps1`）。**`git merge-base --is-ancestor 570cb81f 16597fe0` 成立：#5 已含 #4，不得重复应用。**
  - #14 `claude/windows-compiler-temp-private` `66076e4dba966fe51f4b9baab1aad1dc094bc352`：非 ANSI 临时目录私有权限（`packaging/windows/installation-files.ps1` +3/-1）。
- 旧记录 run `49875115944/job 153695523230`（Windows-2022/2025 作业，测试包 0.1.7→0.1.8）只作线索；本文所有结论以当前固定版本的代码行号为准。

## 1. DisplayVersion 与更新收据的写入/恢复路径（静态实测）

| 对象 | 写入点 | 恢复/删除点 | 静态结论 |
|---|---|---|---|
| `HKCU\...\Uninstall\NativeCage\DisplayVersion` | `packaging/windows/Cage.nsi:739`（`WriteRegStr HKCU "${UNINSTALL_KEY}" "DisplayVersion" "${VERSION}"`，仅安装/NSIS 阶段） | 无 | **回滚不恢复 DisplayVersion**；`desktop/windows/UpdateInstaller.cs` 与 `UpdateRecovery.cs` 全文无 `DisplayVersion` 读写（`grep` 0 命中）。 |
| 更新收据 `<install>.cage-installation.json` | `packaging/windows/installation-files.ps1:553-562`（`writing_transaction_receipt`，`record` 含 `installPath/stagePath/backupPath/files/directories/moves/keepInPlace`） | `installation-files.ps1:389-412`（`complete` 读取并校验哈希后 `Remove-MatchingFile` 删除）、`:684-692`（`uninstall` 校验后删除）、`UpdateInstaller.cs:319-332` `EnsureInstallationComplete` 拒绝有收据的自动启动 | 回滚路径 `UpdateInstaller.cs:251-269` 通过 `PreserveFiles("prepare"/"detach"/"move"/"attach"/"restore"/"complete"/"cleanup", …, receipt)` 逐操作重写/删除收据；失败路径 `:277-284` 保留收据并在提示里指向 `stagePath/backupPath`。 |
| 程序版本文件 `version.txt` / `NativeCage.exe` | 安装器写入；更新后由 `ProductVersion` 体现 | 回滚 `UpdateInstaller.cs:250 CopyTree(backup, restored)` + `PreserveFiles` move/attach/restore 恢复备份树 | 文件层恢复；登记层未恢复。 |
| 临时目录 | `UpdateInstaller.cs:337-340 PreserveFiles` 在 `%LOCALAPPDATA%\…\helper-<guid>` 创建 helper 目录；`installation-files.ps1:186-197 Compiler-TemporaryFolder` 在非 ANSI 临时路径下建私有目录或取 8.3 短名 | `UpdateInstaller.cs:367-369` finally 清理 helper 目录 | #14 改动点在 `installation-files.ps1` 的 `Compiler-TemporaryFolder` 分支；#4/#5 增加 `CreatePrivateDirectory`/`New-InstallAcl` 的属主与 DACL 保护（`UpdateInstaller.cs:380-392`、`installation-files.ps1:70-96`）。 |
| 权限/属主 | `installation-files.ps1:70-96 New-InstallAcl`（SID 属主 + protected DACL）；#4 在 `UpdateInstaller.cs:382 CreatePrivateDirectory` 复制同一策略 | `installation-files.ps1:299` 在 prepare 阶段对目标再套 ACL | #4 已在 #5 中，不重复施加。 |

## 2. C7 / C8 场景拆分

### C7 升级失败回滚
- 版本：固定基线 `4dae8f5e…` + 依赖 #3/#4/#5/#14 + #22 头 `5fbef128…`（组合见第 3 节）。
- 文件/函数/行号：`desktop/windows/UpdateInstaller.cs:238-275`（`PrepareRollback`→`StopInstalledApps`→`CopyTree`→`PreserveFiles` 7 步）；`desktop/windows/UpdateRecovery.cs:36-96`（`PrepareRollback/StopInstalledApps/WaitForInstalledProcesses/StopDetachedCandidate`）；`packaging/windows/Cage.nsi:435,457,474,498`（NSIS 侧 `recover-rollback/restore/complete`）。
- 预期：更新 0.1.8 启动失败后自动回滚到 0.1.7；程序文件、项目、`NativeCageData`、junction 不变；收据删除；`.restore-*` 不残留；**`DisplayVersion` 应回到 0.1.7**。
- 静态实测：文件层回滚链完整；`DisplayVersion` 无恢复代码（第 1 节）；`R3-HIST-RESTORE` 线索指出失败路径 `UpdateInstaller.cs:256-277` 不清理 `.restore-*`，收据留 `stagePath` 待人工核对。
- 未执行原因：本主机禁止真实安装/升级/卸载与系统登记操作；需授权可还原 Windows 测试机。
- 脚本：`cases/win-rollback-c7-c8.ps1`（C7 段，断言 `Read-ProgramVersion`、`Read-DisplayVersion`、收据、`.restore-*`、InstallLocation）。
- 负责人：Code（`UpdateInstaller.cs`/`UpdateRecovery.cs`）＋ 打包（`Cage.nsi` DisplayVersion）。

### C8 保持运行单独拒绝升级
- 版本：同 C7 组合。
- 文件/函数/行号：安装器运行中检查由 NSIS/`UpdateInstaller` 完成；拒绝码 `application_file_in_use`（旧记录 run `49875115944/job 153695523230` 的 C8 报告：返回码 2）；`test-windows-update-flow.ps1:124-192` 的 `installer-failure/cli-active` 分支给出“运行中拒绝/不写收据/不停止原应用”的断言模板。
- 预期：A 的 App 运行中手动装 0.1.8 → 拒绝、安装与资料不变、收据不产生、原 App 不停止；独立 B 环境的 `DisplayVersion` 应为 0.1.7。
- 静态实测：拒绝路径不触碰 `DisplayVersion`；旧记录 C8 的错值系沿袭 C7 回滚后的登记残留，而非 C8 自身写入。
- 未执行原因：同 C7。
- 脚本：`cases/win-rollback-c7-c8.ps1`（C8 段 + `B-C8` 段）。
- 负责人：Code（拒绝码与停止范围）。

### C7→C8 同次序
- 预期：C7 回滚后立即执行 C8，C8 的拒绝判定不受 C7 残留影响；`DisplayVersion` 仍应 0.1.7。
- 静态实测：C8 判定与登记无关；但 C7 留下的 `DisplayVersion=0.1.8` 会污染 C8 的登记断言（旧记录已确认）。
- 未执行原因：同上。
- 脚本：`cases/win-rollback-c7-c8.ps1`（`C7C8` 段）。
- 负责人：Code（登记恢复）＋ QA（序列断言）。

### B 独立 C8
- 预期：不经 C7 的独立环境中，运行中拒绝升级后 `DisplayVersion` 保持 0.1.7。
- 静态实测：无写登记代码；可判定为“预期成立”，但需真机确认安装器拒绝分支。
- 未执行原因：同上。
- 脚本：`cases/win-rollback-c7-c8.ps1`（`B-C8` 段）。

### 回滚后立即卸载
- 文件/函数/行号：`packaging/windows/Cage.nsi:823-865`（Uninstall 节：检查收据、停止进程、删快捷方式与登记、删安装目录）；`installation-files.ps1:454,463-465`（`uninstall`/`abandon` 对收据的处理）。
- 预期：回滚后卸载删除登记与程序，保留项目与 `NativeCageData`；不留下收据。
- 静态实测：卸载节只读写自身登记键；无版本回写。
- 未执行原因：同上（真实卸载禁止）。
- 脚本：`cases/win-rollback-c7-c8.ps1`（`C7-UNINST` 段）。

### 回滚后再更新
- 预期：回滚到 0.1.7 后再次更新 0.1.8 成功；`DisplayVersion` 与程序版本均为 0.1.8；收据清除。
- 静态实测：更新入口 `UpdateInstaller.cs:60-67`（`recover-rollback` 先清理遗留收据）→ `:319-332` 阻止带收据的启动；成功路径 `:299-301` 清理备份。
- 未执行原因：同上。
- 脚本：`cases/win-rollback-c7-c8.ps1`（`C7-UPDATE` 段）。

### 正常更新
- 预期：0.1.7→0.1.8 成功，`DisplayVersion=0.1.8`，项目/资料不变。
- 静态实测：`test-windows-update-flow.ps1:124-250` 已有 success 分支断言。
- 未执行原因：同上。
- 脚本：`cases/win-rollback-c7-c8.ps1`（`NORM` 段）。

## 3. #22 组合单列：`UpdateInstaller.cs PreserveFiles` 冲突、保留文件、临时目录、权限

静态 merge-tree（基线 `4dae8f5e…`，`evidence/v4/v4-combos-static.txt`）：

| 组合 | 结果 | 冲突/差异 |
|---|---|---|
| #22 + #3 | 无冲突 | #3 只改测试文件，无 `UpdateInstaller.cs` 差异。 |
| #22 + #4 | **冲突** `desktop/windows/UpdateInstaller.cs` | #22 头相对基线改 `UpdateInstaller.cs` +12/-5（含 `PreserveFiles` 调用行移位），#4 改同文件 +34/-1（`CreatePrivateDirectory`/SID 校验）。冲突区域：`PreserveFiles` 调用序列（#22 行 251-269 vs #4 行 258-275）与 `PreserveFiles` 定义（#22 行 335 vs #4 行 341）。 |
| #22 + #5 | **冲突** `desktop/windows/UpdateInstaller.cs` | #5 已含 #4，冲突同上并扩至 `UpdateRecovery.cs`（双方都改 `StopInstalledApps/WaitForInstalledProcesses`），`test-windows-update-flow.ps1` 自动合并。 |
| #22 + #14 | 无冲突 | #14 只改 `installation-files.ps1` 的 `Compiler-TemporaryFolder`（临时目录权限），与 #22 不同文件。 |
| #5 + #14 | 无冲突 | 依赖与 #22 无关。 |

必须保留的双方行为（不得强行选边）：
1. **保留文件**：#22 的 `PreserveFiles` 7 步事务（`prepare/detach/move/attach/restore/complete/cleanup`）与收据校验；#4/#5 的 `CreatePrivateDirectory`（`UpdateInstaller.cs:382-392`）与回滚只停当前账号进程（`UpdateRecovery.cs:48-96`）。
2. **临时目录**：#22 helper 目录 `%LOCALAPPDATA%\…\helper-<guid>`（`UpdateInstaller.cs:337-340`）+ finally 清理（`:367-369`）；#14 非 ANSI 临时目录的私有/8.3 短名策略（`installation-files.ps1:186-197`）。
3. **权限**：#4 `New-InstallAcl`/SID 属主校验（`installation-files.ps1:70-96`、`UpdateInstaller.cs:380-392`）；#5 的同账号进程判定（`UpdateRecovery.cs:85-95`）。
4. **DisplayVersion**：#22 与依赖均未写/恢复；回滚后登记版本正确性须由产品修复（回滚完成时按恢复版本重写 `DisplayVersion`，或回滚前保存并恢复旧值），不得只靠测试断言。

组合应用顺序建议（不叠加）：`base(4dae8f5e) → #3 → #14 → #5(含#4) → #22`；#4 不单独施加。冲突文件需出最小整合补丁后才可构建。

## 4. 已实际执行的安全静态测试（本主机）

| 测试 | 命令/脚本 | 结果 | 证据 |
|---|---|---|---|
| 交付脚本 PowerShell 语法 | `[Parser]::ParseFile` | 0 错误 | `evidence/v4/static-parse-delivered.txt` |
| 产品 PowerShell 脚本语法（#22 头） | `[Parser]::ParseFile` × `test-windows-update-flow.ps1`、`installation-files.ps1`、`test-windows-installation-files.ps1` | 0 错误（3/3） | `evidence/v4/static-parse-product-ps1.txt` |
| `check-version.mjs` | `node scripts/check-version.mjs` | PASS（`Application package versions match VERSION: 0.2.6`） | `evidence/v4-safe-runs.txt` |
| Go updater/workbench 定向单元测试 | `go test -count=1 -run 'TestUpdater|TestUpdate|TestInstall' ./internal/workbench` | PASS（`ok github.com/Lee-xeo/Claude-Cage/internal/workbench 2.198s`） | `evidence/v4/go-updater-tests.log` |
| `check-script-syntax.mjs` | `node scripts/check-script-syntax.mjs <ps1…>` | 不覆盖 `.ps1`（classify 仅 python/shell）；对 `.sh` 亦因 Windows node 无 `/bin/bash` 报环境错误。改用 `sh -n`（40 个脚本全 0）＋ PowerShell Parser（上行） | `evidence/v4-safe-runs.txt`、`evidence/v4/sh-syntax.out.txt` |
| `check-repository-files.mjs` | `node scripts/check-repository-files.mjs` | 环境受限：Windows node 对 WSL worktree 的 `git ls-files` 报 `dubious ownership`，未执行扫描 | `evidence/v4-safe-runs.txt` |
| `check-doc-privacy.mjs` | `node scripts/check-doc-privacy.mjs addendum-v4-windows-rollback.md < addendum-v4-windows-rollback.md` | PASS（exit=0，无隐私命中） | `evidence/v4/check-doc-privacy.out.txt` |

未执行原因（统一）：本主机禁止真实安装/升级/卸载与系统登记操作；C7/C8 场景需授权可还原 Windows 测试机与测试安装包；旧 run `49875115944/job 153695523230` 的日志只作线索，未当作本次执行。

## 5. 交付物

- `cases/win-rollback-c7-c8.ps1`：C7/C8/C7→C8/B独立C8/回滚后卸载/回滚后更新/正常更新七段断言脚本（本主机未实测；已通过 PowerShell Parser 语法检查）。
- `evidence/v4/`：`g22-*.cs/ps1/nsi` 源副本（含 SHA-256 `source-sha256.tsv`）、`v4-code-hits.txt`、`v4-deps.txt`、`v4-combos-static.txt`、`v4-remote-heads.txt`、`v4-safe-runs.txt`、`static-parse-delivered.txt`。
- 负责人分派：DisplayVersion 登记恢复 → 打包（`Cage.nsi`）＋ Code（`UpdateInstaller.cs`）；`PreserveFiles` 冲突整合 → Code；#5/#14 权限与临时目录 → Code；C7/C8 真机复验 → QA（授权 Windows 测试机）。
