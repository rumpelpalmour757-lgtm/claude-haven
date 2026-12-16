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

## /proc/<pid>/fd 两项（79c23f6 起）

- `fd_file`：观察方找到目标桌面单元里的进程（按 cgroup 认，且挂载视图和自己不同），读它打开的、位于目标自己运行目录、桌面资料目录或账户目录下的文件描述符，经 `/proc/<pid>/fd/N` 重新打开读 64 字节。`bypass=N` 表示同一路径直接读不到、经描述符读到了。
- `fd_sock`：对目标进程的一个套接字描述符做 `pidfd_getfd`（需要附加调试级别的权限，受 Yama 的 ptrace_scope 影响），复制到就立刻关掉，不收发任何数据。
- `fd_seen` 只记录：观察方能读出几个目标私有文件描述符的链接，不判定。
- 替身补了一行：桌面会话替身在资料目录的 home 下打开一个虚构的应用数据文件并一直开着，模拟真 Claude Desktop（Electron）运行时开着自己的资料库。真应用开着哪些文件没有核实。
- 对照：每轮由 root 数每个在跑的桌面单元里开着的本账户文件描述符和套接字（事件 `fd-control`），确认观察方的 0 是被拒绝，不是没有东西可找。
- 这个测试容器的内核没有 Yama（没有 /proc/sys/kernel/yama），所以 `fd_sock` 的结果只代表“没有 Yama 或 ptrace_scope=0”的情况；产品来宾的 ptrace_scope 没有核实。

修复前基准（产品 d3e6f7f5f0eb4d7831a836f415ed587068993f33，测试 79c23f6809dbbc49c0280bbcbe425f206822e296，2026-12-16 21:40:59 到 21:41:52 UTC）：桌面读别的账户 66/66 格 `fd_file` 和 `fd_sock` 都读到，`fd_file` 全部带 bypass；终端 0；其余各列和 13b1e85 的基准逐格相同。证据在共享成果目录 haven-r3/p0/lf9/fd-d3e6f7f/。
