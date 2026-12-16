# Haven 第三轮：链接与文件归属独立测试（仅测试，不合并）

这里的脚本只用于第三轮独立测试 #1、#2、#6、#8、#11，不改任何业务代码。只能在一次性的 Linux 测试机或容器里以 root 运行：脚本会建用户 `cage`、`cage-browser`，写 `/etc/sudoers.d/r3-cage`，替换 `/usr/local/bin/xdg-open` 和 `/usr/bin/gio`，建网络命名空间和 cgroup。不要在个人电脑或真实客户机上运行。所有账户 id、链接和令牌都是虚构的。

## 需要

Ubuntu 24.04 或同类系统，root，`iproute2`、`jq`、`util-linux`（unshare、nsenter、setpriv）、`python3`、`node`（在 `/usr/bin/node`）、Go。cgroup 测试需要可写的 `/sys/fs/cgroup/unified`（cgroup v2）和 `/sys/fs/cgroup/systemd`。

## 准备

```
sudo ./setup-guest-users.sh
./prepare-version.sh <修复前工作树> ./<修复前标签>.wrap.txt
./prepare-version.sh <修复后工作树> ./<修复后标签>.wrap.txt
```

`prepare-version.sh` 用该版本自己的 `wrapAccountNamespace` 导出出口终端外壳（命令位置为 R3SENTINEL），结束后把工作树恢复原样。

## 链接矩阵（#2、#6，以及 #11 对链接的影响）

```
sudo ./run-all.sh <修复前标签> <修复前工作树> <修复后标签> <修复后工作树> links.jsonl
```

两个版本 × 新虚拟机（有 open.sock）和旧虚拟机（没有 open.sock）× 29 个场景。每行记录实际打开的窗口、渠道、路由、账户、退出码和报错。浏览器端：open.sock 跑被测版本原样的 openServer 处理函数；18500 控制口是记录窗口的替身。

## 文件服务（#1）

```
sudo ./run-files-cgroup.sh <标签> <工作树>/internal/cage/desktop-files.py files.jsonl
sudo ./run-files-terminal.sh <标签> <工作树>/internal/cage/desktop-files.py ./<标签>.wrap.txt files-terminal.jsonl
```

第一条在真实 cgroup 里从不同单元连桌面 A 的文件服务；第二条从账户 B 的出口终端连 `/run/desktop-<A>/files.sock`。

## 终端隔离（#11）

```
sudo ./run-m6.sh <标签> ./<标签>.wrap.txt m6.jsonl
```

## 剪贴板文件名（#8）

`internal/clipboardfiles/zz_r3_names_repro_test.go` 只用修复前后都有的函数，修复前会失败、修复后通过。`zz_r3_names_property_test.go` 只适用于修复后版本，种子默认 20261216，可用 `R3_SEED=<数字>` 重放。

```
go test -count=1 -v ./internal/clipboardfiles
```
