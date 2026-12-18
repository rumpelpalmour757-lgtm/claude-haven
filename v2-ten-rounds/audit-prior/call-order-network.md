# W25 网络核心调用链草稿（供 lead round2 合并）

状态：**静态逐行阅读草稿，未执行 Go/Node**。只读文件：

- `v2-ten-rounds/cases/sources/W25/internal/managedproxy/protocol_core_test.go`，338 行，SHA-256 `866f84fd7ef8189ea5c506c2fb99f4c5c18769e790d23b1df6ad10f2d8f14487`。
- `v2-ten-rounds/cases/sources/W25/scripts/test-proxy-core.mjs`，100 行，SHA-256 `f406aff1bed7fed9a3c55585d282a090b62afaa9ddd5d5458e7de7f16af7eadb`。
- W32 同名两文件哈希与 W25 完全相同；差异说明见 `evidence/protocol-source-hashes.txt`。

## 十阶段调用链

| 阶段 | 触发点（文件:行） | 实际动作 | 状态/证据 |
|---|---|---|---|
| 1 触发入口 | `test-proxy-core.mjs:86-99`；`protocol_core_test.go:136-139` | CLI `node scripts/test-proxy-core.mjs <mihomo> [--lifecycle]` 解析首个非 `--` 参数为 core，未知 flag 直接 usage/exit2；导出函数 `testProxyCore(core, {lifecycle, log})`。Go 测试入口 `TestCoreCarriesEveryProtocol` 必须 `CAGE_PROXY_INTEGRATION=1` 才执行，否则 skip。 | Node24 不可用，V2 最多 Node22.19.0；`--lifecycle` 另需 Linux 物理网卡，容器不适用。 |
| 2 状态读取 | `test-proxy-core.mjs:21-30,55-64`；`protocol_core_test.go:140-177,193-211` | `suitesFor()` 读取 lifecycle 模式；`CorePath()` 读取随包 core；`Load(profile)` 读取档案状态；`protocolCases` 定义 9 种协议；`httptest` 建立目标/REALITY 借用服务；`reserveTestMixedPort` 预留 9 个端口。 | 缺 core 时 Go skip；Node 把这种 skip 视为失败而非静默通过。 |
| 3 校验 | `test-proxy-core.mjs:35-47,66-78`；`protocol_core_test.go:162-177,218-223,227-240` | `skippedForCore()` 解析 `=== RUN` / `--- SKIP` 与 bundled 原因；`build.status!==0` 报错；Go 侧 `yaml.Unmarshal` 校验 listener/node，导入后 `Runtime()` 产出配置，再把配置反解并把 `server` 改写为 loopback；`/proxies/<id>/delay` 结果要求 `Delay>0`。 | 校验失败时输出完整 stdout/stderr 与 core 日志尾部。 |
| 4 排队 | `test-proxy-core.mjs:64-80`；`protocol_core_test.go:158-176,231-241` | Node 串行遍历 `suitesFor()`（managedproxy 先，workbench 后；`--lifecycle` 只跑 managedproxy）；Go 先串行注册 9 个 listener，临时持有全部端口，再统一释放，随后 `t.Run` 逐协议执行。 | 无并行队列；端口释放到 core 绑定之间仍有被其他进程抢占的窗口（源码注释已承认）。 |
| 5 执行 | `test-proxy-core.mjs:49-53,65-71`；`protocol_core_test.go:177,224-240,246-268` | `spawnSync("go test -c")` 编译测试二进制；在包目录以 `-test.v -test.count=1 [-test.run=...]` 执行；Go 侧 `startProtocolCore()` 用 `exec.Command(core, "-d", dir, "-f", path)` 分别启动 server/core 与 client/core，再通过 Cage `API()` 打 `/proxies`。 | `context.WithTimeout(..., time.Minute)` 限定请求阶段；`waitForProtocol` 15s 等待监听/API 就绪。 |
| 6 写盘 | `test-proxy-core.mjs:57-61`；`protocol_core_test.go:153-154,246-260,307-337` | Node 建 `proxy-core-*` 临时目录，复制 core 为 `mihomo[.exe]` 并 chmod755；Go 写 `cert.pem`/`key.pem`、server `config.yaml`、client `config.yaml` 与 `core.log`；`Write()` 是产品写盘入口。 | 所有写盘均在临时目录；不写真实用户目录。 |
| 7 回执 | `test-proxy-core.mjs:71-79,94-99`；`protocol_core_test.go:227-241,281-285` | Go 子测试 PASS/FAIL 与 `R3RESULT` 类日志由 stdout/stderr 回收；Node 统计 `--- PASS:` 数并打印 `managedproxy: N passed against the bundled core`；CLI 成功 exit0、失败 exit1、usage exit2；失败时 `protocolLogTail()` 打印 client/server core 最后12行。 | `Delay>0` 是“core 真的带流量”的正向回执；空跑或 skip 不算通过。 |
| 8 清理 | `test-proxy-core.mjs:81-83`；`protocol_core_test.go:145,151,177-182,262-267` | Node `finally` 中 `rmSync(folder,{recursive:true,force:true})`；Go `t.Cleanup` 关闭 target/borrowed server、kill core 进程、wait、关闭日志；`t.TempDir()` 自动回收。 | 清理与是否失败无关；失败时仍保留日志尾部输出。 |
| 9 重试 | `test-proxy-core.mjs:73-78`（无自动重试）；`protocol_core_test.go:270-279` | Node 对每个 suite 只执行一次，失败即抛；Go 的 `waitForProtocol` 以 20ms 间隔轮询直至 15s deadline，`waitForProtocol` 是就绪等待而非业务重试。`freeLocalPort/reserveTestMixedPort` 只选端口，不重试绑定冲突。 | V2 要明确：503 场景若需“交错重启后恢复”，不能在现有脚本中自动重试，须由 lead round2 指定新增入口。 |
| 10 恢复 | `test-proxy-core.mjs:62-64,81-83`；`protocol_core_test.go:178-182,224-241,266,281-285` | 环境通过 `CAGE_PROXY_INTEGRATION=1` / `CAGE_LINUX_INTEGRATION=1` 传递；测试失败后依赖日志尾部与清理退出，不自动回滚产品状态；core 进程由 cleanup kill；下一次执行重新建临时目录、重新复制 core、重新写配置。 | 缺 core 的 skip 被 Node 转失败，是防“静默跳过”的恢复护栏；真实 503 恢复仍需 mihomo 真实核心与交错重启用例。 |

## 线性调用序列

```text
CLI/导出入口
  → suitesFor(lifecycle) 选择 suite
  → mkdtemp + copyFileSync(core) + chmod
  → spawnSync("go test -c") 编译二进制
  → 执行二进制（CAGE_PROXY_INTEGRATION=1）
      → TestCoreCarriesEveryProtocol
          → CorePath / Load / protocolCases / reserveTestMixedPort
          → 写 cert+key+server config
          → startProtocolCore(server) → waitForProtocol(listeners)
          → Import 9 nodes → Runtime → 改写 server=127.0.0.1 → 写 client config
          → startProtocolCore(client) → waitForProtocol(API /proxies)
          → t.Run 每协议 → API(/proxies/<id>/delay) → Delay>0
          → t.Cleanup: close servers / kill core / close logs
  → skippedForCore(stdout) 检查 bundled skip
  → status!=0 或 skipped 非空 ⇒ log(output)+throw
  → 否则打印 PASS 计数
  → finally: rmSync(temp)
```

## 缺口

1. 两个 W25 源文件不包含账户网络故障、`accountNetworkLink` 状态机或 503 交错重启逻辑；本链只覆盖“协议核心是否带流量”的测试入口。账户侧队列/恢复链需 lead 合并 `net_resume` 差异与 v2-network 执行结果。
2. `_output/linux-deps/mihomo` 在 V2 固定版本中缺失；未取得真实核心前，以上链只能审计，不能作为产品通过。
3. Node24 不可用，V2 实际为 Node22.19.0；`--lifecycle` 需物理网卡，容器/WSL 环境不能直接 Claim 通过。
4. 源码没有显式“失败后重试业务请求”；若 round2 要验证重试/恢复，必须新增可暂停/可交错脚本并记录新输入，不得复用旧 5/5、6/6 或 8/8。
