# B 独立验收报告（joint-b，标签更正版）

更正：本报告已将 N/P 映射改正。N = `<wsl-user>/r3-account-network` = `7bbe10bc571fef2539b32fc22a303a8ae3adae64`；P = `fix/browser-profiles-audit` = `dcb61338128cb08f00f7bf5856239973442608fa`。原证据文件曾按相反标签命名，现已重命名并使表格与日志一致；测试代码、输入、结果未改。P 分支基线 `b516291f98568bb664dceef5e000d6a6deaa6501` 不是本任务的 main 标签；任务 B 的对照起点仍为 `5e531deb10578b24c197db1633a593fdfacdf45e`。负责人 joint-b；未推送、未合并、未发布、未改产品代码。

## 0. 先交结论：N+P 状态与最早版本

### N+P 最新提交仍冲突，不能构建/测试

命令：

```bash
git -C ~/.../<wsl-user>-haven merge-tree --write-tree --messages \
  dcb61338128cb08f00f7bf5856239973442608fa \
  7bbe10bc571fef2539b32fc22a303a8ae3adae64
```

退出码：`1`。冲突文件：`README.md`、`internal/workbench/browser_profiles_http.go`。虚拟树：`67b648abc4e4feea99ea69fe6261ca617448e86b`。证据：`merge-tree-np.txt`。默认 merge-base 为 `1b0ef86e0612b49cc7ea3e36f43c133b313b777a`；N 与对照起点 `5e531de` 的 merge-base 也是 `1b0ef86`，P 与 `5e531de` 的 merge-base 才是 `5e531de`。任务 B 用 `5e531de` 作对照起点可以，但它不是 N 的祖先。

冲突函数与双方必须保留行为（不选择任何一方）：

| 函数 | N=2fcdf 侧必须保留 | P=dcb613 侧必须保留 |
|---|---|---|
| `updateBrowserProfile` | 清空专属出口前调用 `dropAccountNetwork(ctx,id)`；失败返回 409 且“暂未更改出口”，不能先落盘；停止环境时不应因不可达 guest 卡住。 | 写入时校验 exit policy（`validateProfileExitPolicy`）；Git 三方合并已自动合入 N 的出口清理与 P 的校验。 |
| `deleteBrowserProfile` | 清理专属网络命名空间失败时返回 409 并保留宿主档案，提示需重连/停止环境；删除前 guest API 失败不应继续删宿主记录。 | guest 未确认关闭时 fail closed；先调用 `/profile-delete` 再删宿主记录；宿主保存失败时明确提示“客机数据已清除，但宿主档案保存失败，请重试删除”。 |

`internal/workbench/browser_profiles_http.go` 的代码冲突只落在 `deleteBrowserProfile`（虚拟树第 697–718 行），证据 `merged-conflicted-browser_profiles_http.go`。没有解决冲突，所以不运行 N+P 测试，也不推断组合后的运行时状态。

**N+P 删除失败后的电脑端档案 / 虚拟机文件 / 实际连接 / 界面提示：未定义、不可取证。** 最新 N+P 不是可编译版本；必须人工解决冲突后重跑。各分支单独可取证结论：

| 分支/路径 | 电脑端档案 | VM 文件 | 实际连接 | 提示 |
|---|---|---|---|---|
| N=2fcdf，连接清理失败 | 保留 | 已删（guest `/profile-delete` 先执行） | 已断（`dropAccountNetwork` 先删 link） | HTTP 409：“无法移除该浏览器环境的专属网络，请重新连接环境或先停止环境，再删除”；不宣称数据已删 |
| P=dcb613，宿主保存失败 | 保留 | 已删 | 已停（`stopAccountNetworkLink`） | HTTP 400：“客机数据已清除，但宿主档案保存失败，请重试删除” |
| N=2fcdf 与 P=dcb613，guest 已删但回复丢失 | 保留 | 已删 | 仍在（guest API 出错即 return，未到停链路） | HTTP 400 通用错误，要求导出诊断包 |

重试不扩大损失只在“宿主保存失败”路径有证据；连接清理失败与回复丢失后的重试未取证。

### 最早查实版本（代码归属已更正）

| 归属 | 行为 | 最早完整提交号 | 说明 |
|---|---|---|---|
| N=2fcdf | 在 `updateBrowserProfile` / `deleteBrowserProfile` 引入 `dropAccountNetwork` 与 409 清理失败提示 | `7bbe10bc571fef2539b32fc22a303a8ae3adae64` | `Remove an account's namespace whenever its exit ends`；`git log -S dropAccountNetwork`、`-S 暂未更改出口` 在该分支命中此提交。 |
| P=dcb613 | guest 删除先于宿主保存 | `5e531deb10578b24c197db1633a593fdfacdf45e` | 该顺序在对照起点已存在，P=dcb613 继承；它不是 P 新引入的，更不是 N 的提交。 |
| P=dcb613 | fail-closed guest ready 与“客机数据已清除，但宿主档案保存失败，请重试删除”提示 | `cf098a880954ef379d46bdca737f23dfb8e4e47a` | 属 #18 / P 历史；`git log -S guestProfileReady`、`-S 客机数据已清除` 命中。`81f053b...`、`a421fcd...` 是后续 P 历史，仅作对照，未重放。 |

## 1. 标签更正与测试注入复核

- 旧证据目录 `joint-b-N` 实际 HEAD 是 `dcb613...`（正确 P），旧 `joint-b-P` 实际 HEAD 是 `2fcdf...`（正确 N）。因此原报告“BASE/N 在 drop-reject 返回 200”应更正为“BASE 与 P(dcb613) 返回 200”；N(2fcdf) 的 drop-reject 两用例返回 409、全部通过。测试运行的是正确 SHA，只是标签写反，不需要重新跑。
- `drop-reject` 注入没有伪造清理失败：测试只写真实 `cage-running.json`（`pid=<test pid>, started=""`）使 `vmAlive` 为真，并预置内存链路用于观察；没有 mock `dropAccountNetwork`，也没有让 `guest()` 直接返回错误。
- N=2fcdf 生产路径：`dropAccountNetwork()` 删除内存 link 后执行 `s.guest(ctx, "if test -e /run/netns/net-<id>; then sudo ip netns del net-<id>; fi")`；`guest()` 走 `s.link().Run()`，测试环境无真实 guest link 因而报错，触发 409。这是生产失败路径，不是测试工具误判。
- BASE/P(dcb613) 返回 200 是因为这两个版本没有在 delete/update 中调用 `dropAccountNetwork`，不是注入失效。证据：`branch-mapping-check.txt`、`drop-reject-injection-check.txt`、`dropAccountNetwork_N_excerpt.txt`。

## 2. 测试环境、补丁与输入

- 环境：WSL `Ubuntu-24.04`，`/usr/local/go/bin/go version` = `go1.26.10 linux/amd64`。
- 工作树：按 SHA 标识；只复制测试文件与 `internal/workbench/web/index.html` 占位，不改产品代码。
- A = `a1b2c3d4e5f6a1b2c3d4e5f6`（编号 1）；B = `11223344556677889900aabb`（编号 2）；出口节点 X = `b2c3d4e5f6a1b2c3d4e5f6a7`。
- lead 补丁 SHA-256：`r3_q1_delete_consistency_test.go` = `8a8bb32d20f51383737954802f4327afe10b1d8c44b3346346f71e4906385944`；`r3_q1_drop_reject_test.go` = `8fd2c3105f61b24fd18891e82a4894d3bafe87dfc33873df59eba869b05cbc2e`。
- 同输入命令：`go test ./internal/workbench/ -count=1 -v -timeout 10m -run TestR3Q1`；补充观察：`go test ./internal/workbench/ -count=1 -v -timeout 10m -run '^TestJointBReplyLostKeepsLink$'`。
- 驱动脚本已按正确标签重写：`run_q1_replay.sh`、`run_reply_link.sh`；总哈希清单 `SHA256SUMS.txt`。

## 3. 重放总表（N/P 已对调）

| 版本 | 完整提交号 | 环境/证据类型 | 命令 | 输入/顺序 | 预期 | 实际 | 次数 | 用例数 | PASS | FAIL | SKIP | 耗时 | 退出码 | 日志 |
|---|---|---|---|---|---|---|---:|---:|---:|---:|---:|---:|---:|---|
| BASE | `5e531deb10578b24c197db1633a593fdfacdf45e` | Linux WSL detached worktree / go test | 同上 | 2 个补丁按同一 SHA-256 复制；web stub 后运行 | 8 用例覆盖 5 实验 | 6 PASS，2 FAIL | 1 | 8 | 6 | 2 | 0 | 3151 ms | 1 | `BASE.go-test.log` |
| N | `7bbe10bc571fef2539b32fc22a303a8ae3adae64` | 同上 | 同上 | 同上 | 8 用例覆盖 5 实验 | 8 PASS | 1 | 8 | 8 | 0 | 0 | 3056 ms | 0 | `N.go-test.log` |
| P | `dcb61338128cb08f00f7bf5856239973442608fa` | 同上 | 同上 | 同上 | 8 用例覆盖 5 实验 | 6 PASS，2 FAIL | 1 | 8 | 6 | 2 | 0 | 2859 ms | 1 | `P.go-test.log` |
| N+P | 无（冲突） | git merge-tree / 静态冲突取证 | `git merge-tree --write-tree --messages N P` | 最新 N、最新 P | 组合可合并 | 退出码 1；README 与 browser_profiles_http 冲突 | 1 | 不适用 | 不适用 | 不适用 | 不适用 | 不适用 | 1 | `merge-tree-np.txt` |
| 回复丢失链路补测 | BASE/N/P | Linux WSL detached worktree / go test | 补测命令 | 同一 guest 回复丢失注入；A/B 各一条链路 | 记录实际链路 | 三版本均 PASS：A 档案在、A VM 文件 ABSENT、A 链路仍在；B 不变 | 各 1 | 各 1 | 各 1 | 0 | 0 | 13770/14192/13817 ms | 0 | `BASE.reply-link.log`、`N.reply-link.log`、`P.reply-link.log` |

## 4. 五个实验逐项表（标签已更正）

> guest 是文件树 + 链路模型，没有 UI 窗口对象；“窗口”均记为未建模/未取证。A/B 编号测试文件为 `r3_q1_delete_consistency_test.go` 与 `r3_q1_drop_reject_test.go`，补充观察文件 `r3_joint_reply_lost_link_test.go`。

| 实验 / 编号测试 | 版本 | 请求前与出错后取证（A 设置 / 文件 / 连接 / 提示） | 重启后 / 重试后 | B 的文件哈希、任务、窗口 | 预期 vs 实际；分类 |
|---|---|---|---|---|---|
| 1 拒绝关闭旧窗口：`TestR3Q1DeleteGuestRefusesWindowClose` | BASE/N/P 均 PASS | 请求前 A/B 档案在、A VM 文件存在、A 链路在；guest wipe 前返回 500。出错后 HTTP 400 通用清理失败提示；A 档案、A 文件哈希、A 链路均不变；无宿主保存。 | 该用例未单独重启/重试；无 save 调用。 | B 档案在，B `treeHash` 前后相等；窗口未建模。 | 完全未生效，实际一致。 |
| 2 连接清理失败（删除）：`TestR3Q1DeleteConnectionCleanupRejected` | BASE/P **FAIL**；N PASS | 请求前 A/B 档案、文件、链路均在，VM 标记运行。N 出错后 HTTP 409，提示“无法移除该浏览器环境的专属网络，请重新连接环境或先停止环境，再删除”，不含“已清除/已删除”；A 档案保留、A VM 文件 `ABSENT`、A 链路已断、guest delete 1 次。BASE/P 实际 HTTP 200 `{"ok":true}`，记录被删（误报成功）。 | N 重启后 A 档案仍在、A 文件仍 `ABSENT`；清理失败后的重试未测。 | B 档案/文件哈希不变，B 链路未误断；窗口未建模。 | N 为部分完成且已提示；BASE/P 为误报成功。 |
| 2 连接清理失败（更新）：`TestR3Q1UpdateConnectionCleanupRejectedKeepsSettings` | BASE/P **FAIL**；N PASS | A 原设置 `ProxyNodeID=X`、notes=`备注-旧`，请求清空出口。N 出错后 HTTP 409“无法移除该浏览器环境的专属网络，暂未更改出口”；A notes 与 ProxyNodeID 不变、guest 文件不变；该用例未断言 A 链路。BASE/P 实际 HTTP 200，notes 改为 `备注-新` 且出口被清空。 | 未测重启/重试。 | B notes 仍 `B-备注`，B 文件哈希不变；窗口未建模。 | N 为设置完全未生效且提示正确；BASE/P 为误报成功。 |
| 3 宿主保存失败（删除）：`TestR3Q1DeleteSaveFailsAfterGuestWipe` | BASE/N/P 均 PASS | 档案目录符号链接使 save 失败。P 出错后 HTTP 400“客机数据已清除，但宿主档案保存失败，请重试删除”；BASE/N 为 HTTP 400 `private storage must be a real directory`。三版本 guest delete 1 次、A VM 文件 `ABSENT`、A 宿主档案保留、A 链路已停。 | 重启后 A 档案仍在、A 文件仍 `ABSENT`；解除故障重试见实验 5。 | B 档案/文件哈希不变，B 链路未受影响；窗口未建模。 | 部分完成且已提示；仅提示文案按分支不同。 |
| 4 客机已删但回复丢失：`TestR3Q1DeleteReplyLostAfterWipe` + `TestJointBReplyLostKeepsLink` | BASE/N/P 均 PASS | guest wipe 后返回 500。出错后 HTTP 400 通用清理失败提示；A 宿主档案保留、A VM 文件 `ABSENT`、A 链路仍在（补测实测 `A_link=true`）。补测哈希：A `5e2c9d4e46f439f4e199217307d6223fc78caa8080285c855ca3b0216a6d2636` → `ABSENT`；B `497bb937bbca474b46aa47bf2efb0a427561de0ed6c9f542e089c0e38fc8e141` → 同值。 | 重启后 A 档案仍在、A 文件仍 `ABSENT`；解除故障重试未测。 | B 档案仍在、B 文件哈希不变、B 链路仍在；窗口未建模。 | 部分完成且已提示；VM 数据在该模型中未恢复。 |
| 5 同一次删除重试：`TestR3Q1DeleteSaveFailThenRetryClears` | BASE/N/P 均 PASS | 第一次宿主 save 失败：A 档案保留、A VM 文件已删、A 链路停。解除故障后重试：HTTP 200，A 档案消失，guest delete 累计 2 次。 | 重试后 A 文件仍 `ABSENT`；未观察到 B 变化。 | B 档案仍在、B 文件哈希不变；窗口未建模。 | 重试恢复；未扩大损失。 |
| 5 同一次更新重试：`TestR3Q1UpdateSaveFailsThenRetryAppliesOnce` | BASE/N/P 均 PASS | 第一次 save 失败：A notes 仍 `备注-旧`、A 链路未停、guest delete 0 次。解除故障后重试：HTTP 200，A notes 变为 `备注-新`。 | 未测重启；重试只生效一次。 | B notes 仍 `B-备注`，B 文件哈希不变；窗口未建模。 | 重试恢复；未扩大损失。 |

## 5. 未测项

1. N+P 组合构建与测试（最新 N+P 仍冲突，必须人工解决后重跑）。
2. 连接清理失败后的“解除故障重试”与回复丢失后的“解除故障重试”。
3. 实验 1 重启后取证；实验 2 更新分支的重启后与链路断言；所有实验的真实 GUI 窗口状态。
4. `81f053b...` / `a421fcd...` 只做 P 侧历史定位，未作为验收版本重放。
