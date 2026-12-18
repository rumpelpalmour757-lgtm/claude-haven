# Haven VM · 反重力 Antigravity 十轮强制修复与验收 V2 交付包

本目录为严格脱敏、独立可复算、可重放的 V2 十轮验收交付包，不包含整库克隆、真实账号、个人目录或任何凭据。

## 环境与依赖

- **操作系统**：Windows 11（本地 Chromium CDP 浏览器引擎实测）
- **Node.js**：`v24.22.3`（原生 `node --test`、Vite `8.3.5`、ESLint `10.14.0`、React `19.3.1`）
- **Python**：`3.12+`（仅使用标准库，无第三方 pip 依赖）
- **Chromium**：本地 Playwright Chromium 引擎（无头真实渲染、DOM、事件、焦点、键入与性能采样）
- **基线仓库**：`https://github.com/rumpelpalmour757-lgtm/claude-haven`（仅只读使用，所有改动限制在干净基线补丁内）

## 首条验证命令（只读重算与防篡改校验）

```bash
# 1. 验证归档文件完整性（所有文件 SHA-256，不含 SHA256SUMS 自身）
sha256sum -c SHA256SUMS

# 2. 独立只读核查全部 10 轮台账、去重覆盖、负对照与硬指标（必须返回 0）
python3 verify_evidence.py --root .

# 3. 核查程序 5 项篡改自检（删行/重复/改哈希/失败翻通过/跳过翻通过均须拒绝）
python3 verify_evidence.py --self-test
```

## 单例重放与 Duet 换种子抽查（需要本地隔离副本 worktrees/）

```bash
# 准备隔离只读基线与候选副本（详见 patches/APPLY.md）后：
python3 replay_case.py --root . --run-id batch-r3-before-0001 --seed 2026121802
python3 replay_case.py --root . --run-id batch-r3-after-0001 --seed 2026121802
python3 replay_case.py --root . --run-id batch-r4-before-0001 --seed 2026121802
python3 replay_case.py --root . --run-id batch-r4-after-0001 --seed 2026121802
python3 cases/r9_spotcheck.py --root . --seed 2026121899 --duet-only
```

## 目录说明

- `REPORT.md`：一页中文总结论（分判 A1/A2/A3）、四问直答、逐轮实测数据与模拟边界
- `versions.json`：7 个固定提交、工具链、补丁 SHA-256 与基线对照
- `scope.tsv`：逐文件代码阅读范围、行号与盲区
- `plan.jsonl` / `plan.sha256`：开工冻结的 26 项必测清单及摘要
- `runs.jsonl` / `runs.index.json` / `evidence/shards/`：逐条机器写入的原始执行记录（含 105,000+ 去重场景、1,060 真实 Chromium 轮次、120 份 60 分钟采样）
- `verify_evidence.py` / `replay_case.py`：只读证据核查器与白名单单例重放器
- `patches/`：`a1-pr19-account-events.patch`、`a2-pr18-profile-notices.patch` 及 `APPLY.md`
- `proof.tsv`：修前 / 修后 / 负对照逐项证据表
- `combinations.csv`：分支与补丁组合验证矩阵
- `upload-cases.json`：A3 上传窗口 20 组脱敏合成样本
- `findings/`：全部发现的 14 字段规范记录及转交清单（Claude Code / 缪斯 / Gemini）
- `rounds/01` 至 `rounds/10`：十轮独立台账与首行简报
- `replay/`：冻结清单摘要、确定性抽查结果与 Duet 两套旧回复交错重放说明

## 清理方式

本交付包解压在独立临时目录中运行，验证结束后直接删除该临时目录即可，不修改宿主任何系统配置或仓库远端。
