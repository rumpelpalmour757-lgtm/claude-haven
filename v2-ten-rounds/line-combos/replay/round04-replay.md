# 第 04 轮组合线重放入口

环境：WSL `Ubuntu-24.04`（`wsl.exe -d Ubuntu-24.04`），工作区根 `<home>`，本线根 `v2-ten-rounds/line-combos`。全部命令在 `v2-ten-rounds/line-combos` 相对路径下以 `wsl -d Ubuntu-24.04 -e sh ./v2-ten-rounds/line-combos/scripts/<脚本>` 形式调用。

依赖记录：
- go1.26.10（`/usr/local/go/bin/go`）、git2.43.0、python3.12.3、Windows node22.19.0；Node24 不可用。
- 裸镜像 `~/r3/v2-combo-mirror.git`，13 份独立 worktree `~/r3/v2-combo-work/<name>`（索引 `evidence/worktrees/index.tsv`）。
- web stub：`internal/workbench/web/index.html`，SHA-256 见 `evidence/go-*.log.stub.txt`；不注入 stub 时 `go build ./...` 因 `//go:embed web/*` 失败（F-02）。
- 补丁：本地从 parent..HEAD 生成的识别用 diff `evidence/patches/*.patch`，SHA-256 与父提交在 `evidence/patch-sha256.tsv`；未收到外部全量/增量离线补丁，未做叠加。
- 端口：本线 Go 包级测试与纯内存 Node 断言未监听端口；无跨组合端口冲突。每组合独立 worktree/日志。

可复制命令（按复现顺序）：
1. `wsl.exe -d Ubuntu-24.04 -e sh ./v2-ten-rounds/line-combos/scripts/probe.sh`
2. `wsl.exe -d Ubuntu-24.04 -e sh ./v2-ten-rounds/line-combos/scripts/make-worktrees.sh`
3. `wsl.exe -d Ubuntu-24.04 -e sh ./v2-ten-rounds/line-combos/scripts/run-go.sh main ./internal/workbench`
4. `wsl.exe -d Ubuntu-24.04 -e sh ./v2-ten-rounds/line-combos/scripts/run-go.sh p18 ./internal/cage`
5. `& "C:\Program Files\nodejs\node.exe" cases\combo18-interface.mjs tmp\p18-cage`
6. `wsl.exe -d Ubuntu-24.04 -e sh ./v2-ten-rounds/line-combos/scripts/interface-check.sh`
7. `wsl.exe -d Ubuntu-24.04 -e sh ./v2-ten-rounds/line-combos/scripts/combos-and-patches.sh`
8. `wsl.exe -d Ubuntu-24.04 -e sh ./v2-ten-rounds/line-combos/scripts/summarize-conflicts.sh`

固定种子/输入：`cases/combo18-interface.mjs` 使用 GUID `11111111-1111-4111-8111-111111111111`、`22222222-2222-4222-8222-222222222222`、`33333333-3333-4333-8333-333333333333`；合成 staged source `hello world`、`late`、`only-original`、`abc`；事件顺序见 F-01 字段 06。

应用顺序记录：13 个单候选为 detached checkout；16 个两两组合各执行 `merge-tree --write-tree --merge-base=b516291f98568bb664dceef5e000d6a6deaa6501 A B` 与 `B A`；全链路/整合副本/全量-vs-增量等价仅设计，未施加。

## 补测与补丁施加（第二轮执行）
9. `wsl.exe -d Ubuntu-24.04 -e sh ./v2-ten-rounds/line-combos/scripts/run-batch-fast.sh pr19 identity isolation`
10. `wsl.exe -d Ubuntu-24.04 -e sh ./v2-ten-rounds/line-combos/scripts/run-batch-fast.sh network resume testp0`
11. `wsl.exe -d Ubuntu-24.04 -e sh ./v2-ten-rounds/line-combos/scripts/run-batch-fast.sh testfiles deskint h19doc`
12. `wsl.exe -d Ubuntu-24.04 -e sh ./v2-ten-rounds/line-combos/scripts/run-batch-fast.sh g22 pr13`
13. `wsl.exe -d Ubuntu-24.04 -e sh ./v2-ten-rounds/line-combos/scripts/correct-conflicts.sh`
14. `wsl.exe -d Ubuntu-24.04 -e sh ./v2-ten-rounds/line-combos/scripts/apply-pairs.sh`
15. `wsl.exe -d Ubuntu-24.04 -e sh ./v2-ten-rounds/line-combos/scripts/apply-pairs-incremental.sh`
16. `wsl.exe -d Ubuntu-24.04 -e sh ./v2-ten-rounds/line-combos/scripts/apply-pairs-am.sh`
17. `wsl.exe -d Ubuntu-24.04 -e sh ./v2-ten-rounds/line-combos/scripts/apply-pairs-on-heads.sh`
18. `wsl.exe -d Ubuntu-24.04 -e python3 ./v2-ten-rounds/line-combos/scripts/rebuild-combinations.py`

补测说明：每批 2–3 个候选的短前台作业；`run-go.sh` 记录每次 web stub SHA-256、build_exit 与 test_exit；定向正则日志名带 `-targeted<hash8>` 以保留完整套件日志。补丁施加使用 4 种方式（全量基线补丁、增量 `git apply --3way`、`git am --3way format-patch`、在第一候选 head 上施加第二补丁），各覆盖 4 种顺序；全部冲突/失败分类见 F-05。冲突纠正使用未截断的 merge-tree 输出并按冲突阶段 3 计数，见 F-03。
