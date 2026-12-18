# V4 网络增量复测首报

**状态：本轮在隔离 Linux 环境（Ubuntu-24.04 WSL2 x86_64）下完成 W25 十次独立冷启动，全部 exit 0；在直接运行底层测试二进制 `TestCoreCarriesEveryProtocol` 时，9 个子项全部 PASS，0 FAIL/0 SKIP。未在本地复现历史 W25 CI 串行 9/9 api.http-503。

**实际提交、平台、核心版本和哈希、冷启动次数**：
- 提交：`f5f7815b502ffd070f0ffeebbf00d87f56f1d441`（W25 历史失败版）
- 平台：Linux Ubuntu-24.04 WSL2 x86_64，Node v22.19.0，Go toolchain /usr/local/go go1.26.10
- 核心版本与哈希：mihomo v1.19.33，压缩包 SHA-256 `386508bfb1c72c43b6a0eda73708ecdce82546581b0ebcb16366c53757c622b6`，解压后二进制 SHA-256 `817f50b3ac6a8b1c4360c5cf2961906057f3a883d970ebbcb0028a01632b620f`
- 冷启动次数：W25 十次独立冷启动（v4-w25-cold-1 至 v4-w25-cold-10），全部 exit=0，通过 `node scripts/test-proxy-core.mjs _output/linux-deps/mihomo --lifecycle`。管理代理 448 项通过计数与否。

**9 个子项各自 pass/fail/skip**：
- vless-reality-vision：PASS
- vless-reality-no-fingerprint：PASS
- vless-ws-tls：PASS
- vmess-grpc-tls：PASS
- vmess-ws：PASS
- trojan：PASS
- hysteria2：PASS
- tuic：PASS
- shadowsocks：PASS
- 计数：PASS=9 FAIL=0 SKIP=0
- 是否再见 503：否。全部 10 次冷启动 exit 0，直接二进制测试全部 9 子项 PASS，未观测到 api.http-503。

**首次失败与相邻成功记录**：
- 由于本轮全部通过，未出现失败。历史首次失败见 W25 CI `platforms / linux-integration` run `50083954409/job/154412710809`（2026-12-17），九个 `TestCoreCarriesEveryProtocol/*` 均因 `api.http-503` 失败，最终 `managedproxy: tests failed against the bundled core`，退出码 1。本地 10 次全通过，已复现原始故障向相反结果。

**GitHub 69db293 448 通过只证明该次运行不能解释历史**：
- GitHub 临时合并版本 `69db29319db67038aedbfdda70b6465c1e9e3454` 上 `platforms / linux-integration` job `154888157705` 显示 `managedproxy: 448 passed against the bundled core`，结论：`conclusion=success`。仅证明该次特定运行结果，不能替代独立复测，也不能说明旧故障的根因。历史 W25 CI 失败记录保存于 `evidence/w25-ci-log.body.txt` 与 `evidence/ci-excerpts/w25-excerpt.txt`。

**首报摘要**：
在满足脚本要求的隔离 Linux 环境，仅用本地回环测试服务的条件下，W25 十次独立冷启动全部成功，直接运行 `TestCoreCarriesEveryProtocol` 九子项均 PASS，未再见 503。这与历史 CI 9/9 全失败形成反证，表明故因可能与 CI 环境（ runner 网络/资源条件、真实核心连接受 runner 条件影响、测试日志尾部复用导致未展示独立目标证据）有关，而非产品代码缺陷。建议后续用 Duet 独立复测 mihomo 并发 delay 状态，或提供明确的 CI 环境差异证据。

**新增证据路径**：
- 10 次冷启动元数据：`rounds/04/v4-w25-cold-{1,2,...,10}/meta.txt`
- 二进制测试输出：`rounds/04/direct-original-w25-v8/stdout-full-test-v.log`（PASS 9/9）
- 脱敏 CI 摘录：`evidence/ci-excerpts/w25-excerpt.txt`
- 完整历史证据：`evidence/w25-ci-log.body.txt`，`evidence/ci-excerpts/SOURCES.txt`
- SHA256 清单：`rounds/04/SHA256SUMS`

**未完成项**：
- 10 次冷启动已完成；未对每个子用例单独记录目标 204 命中计时时间线；未对并行并发 delay 进行受控反例注入。