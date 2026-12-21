# Haven Local 开发与验证

本目录独立维护 Windows 和 macOS 本机版，当前候选版本为 0.5.0 修订 3。用户登录单独的本地系统账户运行程序。仓库根目录的 Go 工程属于虚拟机版，根目录的测试结果不能用来判断本机版是否通过。

| 要改的功能 | 从这里看 |
| --- | --- |
| 本机终端菜单、账户检查及工具 | [product/main.go](product/main.go)、[product/go.mod](product/go.mod) |
| Windows 管理端、规则登记与撤回 | [HavenGuard](product/cmd/HavenGuard/)、[lockplan](product/internal/lockplan/)、[userblock](product/internal/userblock/) |
| macOS 管理端和网络过滤扩展 | [mac-filter](mac-filter/) |
| 双账户真机验收 | [验收说明](LAB.md)、[核对表](ACCEPTANCE.html)、[证据检查](native-check/evidence.py) |

## 先验证代码

在 Linux 上使用 Go 1.26.12、Python 3、pexpect、Bash 和支持 C17 的编译器。以下命令从仓库根目录运行，在临时副本中构建，避免旧日志和产物混入提交。Go 依赖已经随源码保留。

```sh
set -eu
work="$(mktemp -d)"
cp -R local "$work/local"
cd "$work/local"
sh verify05.sh > release-build.log 2>&1 || { tail -n 60 release-build.log; exit 1; }
tail -n 15 release-build.log
python3 -B pack05.py
printf '构建输出位于 %s/output\n' "$work"
```

快速测试可从仓库根目录执行 `(cd local/product && GOTOOLCHAIN=local GOPROXY=off go test -mod=vendor -count=1 ./...)`。完整流程另做竞态检查、跨平台编译和模拟验证。详见 [构建说明](BUILD.md) 和 [测试范围](TESTS.md)。

## 发布前要补的验证

这是测试源码。Windows 需要验证真实账户、系统规则的写入和撤回。macOS 主程序无法独自提供网络过滤，扩展需要在 Mac 上单独构建、签名、获准并加载。两端都要在测试机上分别记录主用户和工作用户的实际结果，覆盖重启、休眠唤醒和恢复。不要在日常设备上试用网络限制。提交问题时请去掉个人目录、账号标识、日志原文及真实网络配置。

## 源码来源

导入自 Haven-Local-0.5.0-r2-Source.zip，原归档 SHA-256 为 `5458c1529fc07ba1edae053af477384e1cd2d79c792efeb4f71cfb2c43f7f09a`。原归档中的构建日志、测试输出以及相应的校验清单由构建过程重新生成，未纳入版本控制。[来源声明](NOTICES.txt) 和 [第三方许可](LICENSES/) 随代码保留。后续更新本机版请以 main 的 local/ 目录为准。
