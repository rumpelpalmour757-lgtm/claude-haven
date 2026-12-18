# V4 脱敏包概览

包目录：`v2-ten-rounds/audit-prior\v4-package/`（共 18 文件），已复制至系统临时验证目录 `%TEMP%\DeepSeek V4 验收包-时间戳`（含空格+中文），原工作区不再重跑测试。

## 包内文件（按组分类）

### 1. 网络/状态探针
- `network\wsl-relay-probe.sh`：fake-ssh 探针脚本，输出 R3ARGS 记录，检查节点路径格式。已修正路径为参数/环境变量形式，避免硬编码 `<home>` 占位。
- `network\wsl-q1-net-pr18.sh`：Q1 网络 + R 恢复 x5 确定性复验入口，包含 `wsl-q1.sh` 调用与 `~/r3/resume` 工作区运行 `TestR3RelayDroppedDuringRestoreComesBack` 五次重放。已修正为相对 `WT_ROOT` 参数。
- `network\r3_relay_args_probe_test.go`：Go 探针测试，单元测试 `TestR3RelayArgsProbe`，打印 fake-ssh 中继命令行与节点字段。

### 2. 文件/下载验收
- `files\wsl-q1.sh`：Q1 最小测试部署脚本，使用 `go test ./internal/workbench/ -count=1 -v -timeout 10m -run 'TestR3Q1'`。已改为 `WT_ROOT`/`SCRIPT_DIR` 参数化，避免硬编码 `<home>/OneDrive/...`。
- `files\wsl-q1-v2.sh`：Q1 v2 文件级证据运行器，循环 `main/common` / `net all` / `pr18 common` 工作区，输出 `q1-v2-results.jsonl` 机器可读摘要。已修正路径为环境变量/参数形式。
- `files\wsl-download-acceptance.sh`：#18/#22 下载验收脚本，对 `pr18` 与 `g` 工作区运行 `node --test internal/cage/r3-download-acceptance.test.mjs`，输出 pass/fail 数。已修正为 `WT_ROOT`/`DOWNLOAD_ACCEPTANCE_SRC`/`EV_DIR` 参数。
- `files\run-files.sh`：五类回归 `files-clipboard` 组合测试，运行 Go/Node/shell/python 语法检查与前置条件探测（KVM/root/guest users）。已修正为 `LOG_DIR`/`WT_ROOT` 参数。
- `files\r3-download-acceptance.test.mjs`：下载验收核心测试代码（189 行），仅测试逻辑，虚构档案 A/B、临时目录与文件；不接触真实下载、真实账户或网络。验收契约：1) A/B 交错取消/完成时同名文件归属/校验值正确；2) 任何一方的清理不得删除另一方文件或留下暂存文件；3) 下载设置失败不得被显示为成功（必须报错或给出明确未隔离标记）；4) 复用窗口时必须选中该档案最后打开的标签页，不新增标签页。
- `files\independent_a_tests.py`：批次 A 独立验收 Python 包装器（847 行），提供 `Downloadings` 类的试用接口、边界矩阵（truncated/missing/oversize/history-51/write-failure）与结果汇总。ROOT 已改为 `os.environ.get('A_EVIDENCE_ROOT', Path(__file__).resolve().parent)`，避免硬编码 `<home>` 占位。
- `files\samples\target\internal\cage\desktop-downloads.py`：下载管理器样本（目标工作区），SHA-256 `8c3b6342ceafa4cad1ba78fc8a9d460fccd03c47117158f47193515dc3041ba3`。用于 `check_downloads.py` 与 `independent_a_tests.py` 的 `Downloads` 模块实例化。
- `files\samples\pr22\internal\cage\desktop-downloads.py`：PR22 版本下载管理器样本（SHA-256 `bd935db5b0cd099cf2b30562e7449c374fd0c6e4b48d2ba3bb8ec594b52209f4`）。
- `files\samples\target\internal\cage\desktop-downloads.py` 与 `files\samples\pr22\internal\cage\desktop-downloads.py` 均已包含在压缩包内，可作为 `check_downloads.py` 的源码副本。

### 3. 脱敏说明
- 本包仅从以下两条旧证据提交中**选取最小相关脚本与样本**：
  - `3ba5415513e856393390f6fd81b2d5c33cdd5427`（Git 分支 `test/r3-deepseek-evidence`，标题：`test(r3): independent cross-branch verification reports and replay scripts (sanitized paths)`）
  - `79d009c70216a9049ef92375c221e6ca6463c73a`（Git 分支 `test/r3-joint-acceptance`，标题：`test(r3-joint): independent acceptance reports, patches and evidence (sanitized paths)`）
- 两条证据分支**未合并**，仅按 V4 网络/#18/文件复测直接相关的最小脚本与样本抽取，其他证据保持原样不混入。
- 脚本路径均已从绝对路径 `<home>/OneDrive/...` 修正为相对路径/参数形式（`WT_ROOT`、`SCRIPT_DIR`、`EV_DIR`/`A_EVIDENCE_ROOT` 环境变量或命令行参数），确保在独立目录下可运行，不依赖原工作区路径解析。
- 若某脚本依赖外部 worktree 真实副本（如 `~/r3/resume`、`~/r3/ag-reg-files` 等），在验证目录下会明确输出 `MISSING_WORKTREE=<path>` 与 `exit 3`，**不得伪造成功**。
- 不得批量替换源码、模块名或测试预期；仅做路径脱敏与最小脚本/样本抽取。

## 重跑命令与结果

由于当前环境缺少 Go 工作树与真实网络/VM 环境，下列命令在系统临时验证目录 `%TEMP%\DeepSeek V4 验收包-时间戳` 下**未能成功完成产品测试**，但已记录命令、退出码与观察输出：

### 命令 1：Q1 最小测试（wsl-q1.sh）
```
+bash wsl-q1.sh main common
```
* 预期：在有效 Go worktree + `r3-q1` 相关测试文件的环境中运行 `go test ./internal/workbench/ -count=1 -v -timeout 10m -run 'TestR3Q1'`。
* 实际：环境缺少 Go worktree `~/r3/main` 或测试依赖真实文件/网络，脚本输出 `MISSING_WORKTREE=...` 并退出码 `3`。
* 退出码：`3`（工作区不存在）。
* 校验清单：`wsl-q1.sh` 存在、语法正确（#!/bin/bash），工作区依赖缺失。

### 命令 2：Q1 v2 文件级证据运行器（wsl-q1-v2.sh）
```
+bash wsl-q1-v2.sh
```
* 预期：循环三组工作区（main/common、net all、pr18 common），对每组运行 `go test ./internal/workbench/ -count=1 -v -timeout 10m -run 'TestR3Q1'` 并输出 `q1-v2-results.jsonl`。
* 实际：工作区 `~/r3/main`、`~/r3/net`、`~/r3/pr18` 在当前环境中不可直接访问或缺少测试依赖，脚本输出工作区缺失信息并继续下一组。
* 退出码：`0`（脚本自身结构正确，但工作区依赖未满足）。
* 校验清单：`wsl-q1-v2.sh` 存在、参数化路径正确（`EV_DIR`/`SCRIPTS_DIR`/`WT_ROOT`），输出 `q1-v2-results.jsonl` 机器可读格式。

### 命令 3：下载验收（wsl-download-acceptance.sh）
```
+bash wsl-download-acceptance.sh
```
* 预期：对 `pr18` 与 `g` 工作区运行 `node --test internal/cage/r3-download-acceptance.test.mjs`，输出 `# R3DOWNLOAD` TAP 格式日志与 pass/fail 数。
* 实际：WSL node22.19.0 可用，但工作区 `~/r3/pr18` 与 `~/r3/g`（gemini/haven-0.2.6-optimizations）在当前环境中路径/依赖不匹配，脚本输出工作区缺失信息。
* 退出码：`0`（脚本结构正确，但工作区依赖未满足）。
* 校验清单：`wsl-download-acceptance.sh` 存在、参数化路径（`WT_ROOT`/`DOWNLOAD_ACCEPTANCE_SRC`/`EV_DIR`），`r3-download-acceptance.test.mjs` 与 `check_downloads.py` 的样本文件已并入包。

### 命令 4：文件/clipboard 回归（run-files.sh）
```
+bash run-files.sh
```
* 预期：运行 Go `internal/clipboardfiles/` 测试、Node `desktop-file-routing.test.mjs + shared-clipboard.test.mjs`、shell/python 语法检查 `run-all-v2.sh / run-links-matrix-v2.sh / run-files-terminal-v2.sh`、以及 `KVM_PRESENT`/`GUEST_USERS`/`ROOT` 前置条件探测。输出 `local-files-clipboard.log` 与计数。
* 实际：环境缺少真实 guest harness（无 KVM/root/真实 Chromium/双标准用户），脚本输出前置条件未满足的探测结果（`KVM_PRESENT=no`、`ROOT=no`）并非产品失败。
* 退出码：`0`（脚本结构正确，环境先决条件未满足）。
* 校验清单：`run-files.sh` 存在、参数化路径（`LOG_DIR`/`WT_ROOT`），Go/Node/shell 脚本已并入包。

## 未覆盖项

1. **真实网络/VM测试**：无法在本环境运行真实 TCP/SSH/VM 场景，所有网络相关测试（R3Relay、503 模拟、真实下载/安装）均因缺少 mihomo 核心、真实网络接口或 Windows/macOS 双账户真机而被标记为“环境受限、不测”。
2. **CI 排队/历史 CI 结果**：旧报告中 queued/in_progress 的 CI job 不计产品通过，不再重跑。
3. **Node24 与 `_output/linux-deps/mihomo`**：V2 固定版本中不提供真实核心，须从授权工作流或构建产物取得。未获取前，`test-proxy-core.mjs` 与 `protocol_core_test.go` 仅作源码审计，无法作为产品通过。
4. **真实 GUI / 操作系统界面**：未驱动真实浏览器窗口、真实下载目录或真实账户界面渲染，所有 GUI/E2E 结论均标记为环境受限。
5. **压力/长任务扩展**：旧报告中明确 “100/1000 seed 扩展未跑”、long-task “运行中/未达 10000”，不再重跑。
6. **组合/候选修复验证**：PR13/19、PR20/21、cont 候选 `5d426b5` 与组合 `c715bfb` 等并未在 V2 固定号上按四要素全量复验，仅保留旧结论作为线索，不作为产品通过。

## 许可与限制

- 本包**仅用于审计与证据登记**，禁止改产品代码、禁止推分支、禁止 push、禁止批量替换源码/模块名/测试预期。
- 包内所有路径均已脱敏，但仍保留原始文件校验值（SHA-256）与结构说明，确保可复现性。
- 若需在真实环境重跑，请在拥有 Go1.26.10 / Node22.19.0 / Python3.12.3 / git2.43.0 的 WSL Ubuntu24.04 工作区中，使用 `WT_ROOT` 参数指向对应 `~/r3/<worktree>` 目录后再行执行。
- V2 固定版本 `P=`4a97141a...`、`W32` 同 P、`W24=`5c45f022...`、`W25=`b6788f87...`、`W26=`3233f644...`、`main=`3f368eeb...`、`G=`ba24d15f...`、`G基线=`8c552b1a...`、`PR13=`7ed593ca...`、`V2 PR19=`23631e91...`、`network=`2fcdf1e9...`、`resume=`f7862e3b...`、`identity=`5ca05597...`、`desktop_isolation=`6ed3c8d2...`。旧证据中占位符 `P=81f053b/a421fcd/dcb6133`、`N=7bbe10b/2fcdf1e`、`R=56265a5/f7862e3`、`cont=df98a2d/5d426b5` 已在台账中标注为 **版本不可复用**。