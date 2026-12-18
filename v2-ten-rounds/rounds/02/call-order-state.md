# 调用关系与状态表（第二轮，基于源码静态阅读；执行结果待各线回填）

对象：W25=f5f7815b502ffd070f0ffeebbf00d87f56f1d441（503失败版）、W32=4a97141a3abaf4bc02fc527aca965766313ee589。源码快照见 `../cases/sources/`；逐行覆盖见 `../audit-prior/call-order-network.md`。

## 1. 网络协议入口调用顺序

| 阶段 | W25/W32 入口与状态读取 | 校验/排队 | 执行 | 写盘 | 回执 | 清理 | 重试/恢复 |
|---|---|---|---|---|---|---|---|
| 1 | `node scripts/test-proxy-core.mjs <core> [--lifecycle]`，argv解析 | core缺失/未知参数→exit2 | — | — | usage | — | 无 |
| 2 | `testProxyCore()`：`copyFileSync(core,mihomo)`+`chmod755` | 文件存在/可执行 | `mkdtempSync`临时目录 | core副本、`go test -c`二进制 | — | `finally rmSync` | 无 |
| 3 | `suitesFor`：managedproxy(全部)/workbench(^TestProxyImport) | 普通 `go test` 跳过需核心的测试；`CAGE_PROXY_INTEGRATION=1`、`CAGE_LINUX_INTEGRATION=1` | `go test -c` 编译包 | 二进制 | `result.status` | — | 无 |
| 4 | `managedproxy` 测试：`protocolCases` 9协议读入端口/节点 | `reserveTestMixedPort` 每协议占端口 | `startProtocolCore` 启动服务端 | `config.yaml`、`core.log` | waitForProtocol 轮询15s | cleanup kill+wait+close | 无业务重试 |
| 5 | 生成配置读取 `Load(profile)` / `Runtime` | importer拒绝本机节点→测试改写server=127.0.0.1 | 客户端 core 启动 | client `core.log` | `API(ctx,GET /proxies/Group)` 轮询 | cleanup | 无 |
| 6 | 每个子用例 `GET /proxies/:id/delay?timeout=5000&url=回环204` | `err!=nil || delay<=0` → 失败并打印双端日志 | 回环 `httptest.NewServer` 204 | 无 | 子用例结果 | server.Close | 无 |
| 7 | `skippedForCore(output)` 解析 TAP | reason含 bundled 的 SKIP 视为失败 | — | — | throw | — | 无 |
| 8 | `run()` `spawnSync(maxBuffer 256MiB)` | `result.error` throw | — | stdout/stderr缓存 | 通过计数 regex | — | 无 |
| 9 | `--lifecycle` Linux | `CAGE_LINUX_INTEGRATION=1`，注释要求物理网卡 | 仅managedproxy | — | — | — | 无 |
| 10 | 失败路径 | build status!=0 throw | — | 临时目录 | — | finally rmSync | 无重试，失败即退出 |

## 2. 状态变化与锁

| 状态/资源 | 读写点 | 持有者/锁 | 取消/迟到 | 反例 |
|---|---|---|---|---|
| `ports`/`reservations` | 端口创建、listener绑定 | 测试；先reserve后release再server bind | 另进程抢占端口→listener wait 15s失败 | 并发两个test-proxy-core；端口池耗尽 |
| server/client `core.log` | `startProtocolCore`写；`protocolLogTail`只读 | cmd进程；cleanup kill+wait | 早退后日志尾部可能显示不同失败 | 核心启动失败/配置错误 |
| 目标回环服务器 | `httptest`启动、handler计数未显式断言 | t.Cleanup | 503 若来自控制接口则目标可能0请求 | 目标端口占用、返回非204 |
| 控制API `API(...)` | GET delay、Group轮询 | context 1min/timeout5s query | 控制接口503是响应，不一定目标未收 | mock API 200→不能证明目标到达 |
| 临时目录/二进制 | copy、build、rm | test | 删除失败仍可能留下目录 | 只读tmp、磁盘满 |

## 3. 可执行断言与反例映射

| 约束 | 反例 | 测试编号 |
|---|---|---|
| 9个协议均应携带请求且回环目标收到204 | 单协议失败；目标未收到；delay=0；API503 | N-503-01..09 |
| 真实核心确实启动 | `CorePath`存在但非可执行/版本不符；fake响应 | N-503-00 |
| 9子用例逐个有PASS/FAIL/SKIP | 汇总数掩盖单子例；零用例 | N-503-SUM |
| 冷启动3次交错，波动扩10次 | 同一副本重复启动，被误当独立 | N-503-COLD |
| 条件一次一改 | 同时改Node/核心/资源限额 | N-503-COND |
| 失败样本可重放 | 只有种子没有输入/事件序 | N-503-REPLAY |
