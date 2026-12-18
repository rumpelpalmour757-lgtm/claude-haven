# V2 重放入口

按方向选择；每条命令在干净目录执行，保留退出码、stdout/stderr 与状态前后对照。路径相对本工作区。网络样本含真实 mihomo v1.19.33（SHA-256 `817f50b3ac6a8b1c4360c5cf2961906057f3a883d970ebbcb0028a01632b620f`）。

## 网络

```bash
# 匹配成功样本（串行）
bash line-network/scripts/run-timeline.sh timeline-versions w25 all 0 16384 20 2
# 失败样本（受控并行）
bash line-network/scripts/run-timeline.sh cond-parallel2 w25 all 1 16384 20 2
```
失败/成功样本目录：`line-network/replay/first-failure-parallel-w25/`、`line-network/replay/matched-success-serial-w25/`。

## 文件与下载

```bash
python3 -I line-files/replay/v2-files-a.py
node line-files/replay/v2-files-b.mjs .
node line-files/replay/v2-files-cd.mjs .
node line-files/replay/v2-files-stress.mjs .
```

## 账号

```powershell
pwsh -File line-accounts/replay/replay-late-account.ps1
```
正向对照：`wsl -d Ubuntu-24.04 -- bash line-accounts/scripts/run-single-matrix.sh <version>`。

## 组合与压力

组合重放是命令清单，不是单个脚本：逐条执行 `line-combos/replay/round04-replay.md` 中的编号命令（含 `scripts/run-batch-fast.sh`、`correct-conflicts.sh`、`apply-pairs*.sh`）。

```bash
python3 line-stress/scripts/stress_ledger.py --base line-stress --phase replay --case-id S1810-a33f5071262c611c449c41ce --seed 2028121820
```

其他失败样本用 `line-stress/results/replay-map.csv` 的 `replay_command` 列；其中绝对路径需替换为当前工作区下的 `line-stress`。

所有重放使用虚构账号与临时文件；不得指向真实下载目录、真实账户或外部服务。
