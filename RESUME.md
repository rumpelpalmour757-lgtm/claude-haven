# Haven VM V2 断点接续与复核说明（RESUME.md）

- **状态**：`ALL_10_ROUNDS_COMPLETE (verify_evidence.py EXIT 0)`
- **相对根目录**：`.`（本交付包根目录；独立隔离副本位于本地临时目录 `worktrees/`，不含任何个人路径）
- **冻结清单 SHA-256**：`7f0e2453bfc677c781a01ab84b2a846673758785a863a1c45011732fc7a6f21d`（`plan.jsonl`）
- **交付补丁校验值**：
  - `patches/a1-pr19-account-events.patch`（基线 `0a9f2a3`）：`881d48ebcf9cd5085a5e7e4679530f5e8008b4bb3dad8c8830303b5a4e6c0d5c`
  - `patches/a2-pr18-profile-notices.patch`（基线 `4a97141`）：`400f5598418a281a22351727000c54c33422fd361574fab77ec3c837789dd4d9`
- **工具链**：Node `v24.22.3`、Python `3.12`、Vite `8.3.5`、React `19.3.1`、ESLint `10.14.0`、Playwright Chromium 1248
- **已执行种子**：`2026121801`、`2026121802`、`2026121803`
- **已完成核心里程碑**：
  - 有效去重首次验收场景：`106278`（门槛 `>= 100,000`）
  - 五大业务域去重数：`401_renew=21175`, `423_event_source=21416`, `session_switch_forms=21506`, `profile_notices_errors=21040`, `upload_window_receipts=21021`
  - 真实控制器/组件去重数：`85246`（门槛 `>= 10,000`）
  - 状态切换/乱序/重复轮次：`11060`（门槛 `>= 5,000`）
  - 真实 Chromium 浏览器轮次：`1068`（含 60 组编号矩阵，门槛 `>= 1,000`）
  - 60 分钟连续浏览器稳定性采样：`120` 份 30s 采样（门槛 `>= 120`）
  - 7 项强制负对照全部变红：`NEG-1, NEG-2, NEG-3, NEG-4, NEG-5, NEG-6, NEG-7`
  - 107 条确定性 SHA-256 抽查重放矛盾数：`0`
- **唯一待外部输入受阻项**：`R7-A3-G2-CANDIDATE`（未收到 Gemini G2 上传补丁与 Gemini `upload-cases.json`）
- **恢复/复核首条命令**：
  ```bash
  python3 verify_evidence.py --root .
  python3 replay_case.py --root . --run-id batch-r3-before-0001 --seed 2026121802
  ```
