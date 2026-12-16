# R3-LF-9 lifecycle matrix (Haven R3 P0-2, independent test, test branch only)

Not business code. Runs in a throwaway Linux test container as root, with
fictional accounts and stand-ins only. Never point it at a personal machine
or a real account.

`run.sh COMMIT OUT_DIR` checks the product out at COMMIT into a new temporary
copy, prints the product's own commands for four fictional accounts
(`zz_r3_lf9_dump_test.go.txt`, copied into the temporary copy only), and runs
`run-matrix.py`:

- A, B: own exit (routed terminal, Desktop scope `node-<id>`); S, S2: shared network.
- Terminals run the product's confined command (account-confine.py, PID
  namespace, account group); the harness stops if a terminal is not confined.
- Desktops start, stop and delete through the product's
  `linux-account-desktop.sh`; systemd is replaced by `unit-emu.py`, which
  applies the unit's mount, network, group and credential properties and fails
  on any property it does not know. The session program is replaced by
  `session-standin.sh` (real Xauthority, password, vnc-password, Xtigervnc
  socket, session bus, and the version's real file broker).
- Order: Desktop A; terminals A1 B1 S1 S21; Desktops B S S2 (R1); new
  terminals (R2); every Desktop restarts (R3); terminals frozen while Desktop A
  restarts (R4); A leaves, residue check (R5); isolation set-up failure for a
  terminal and a Desktop, then A starts again (R6).
- `probe.py` (from every terminal and from inside every Desktop) records for
  each target Desktop: runtime folder, password, vnc-password, Xauthority,
  account.json, X display with the target's key, VNC socket, session bus
  (real handshake), files.sock upload, the target account's credential
  stand-in, and the same through other processes' views (`/proc/<pid>/root`)
  and environments. It never records secret values.

Output: `results.jsonl` (one line per observer, target and round),
`summary.md`, `leaks.md`, `checks.json` (exit, residue, set-up failure),
`run.log`, `versions.txt` (product and test commits).

## 产品自带隔离测试（验收第 10 点）

`run-product-tests.sh <完整产品提交> <输出目录>`：在新的临时副本里跑产品自带的 5 个隔离 Go 测试文件（按文件里的 Test 函数名精确匹配）和 account_confine_test.py，记录两边提交号、通过、失败、跳过数，跑完删掉副本。跳过和零用例不算通过。
