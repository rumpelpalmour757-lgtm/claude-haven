# Haven Local 0.5.0 修订 3 构建说明

不需要独立环境包。保留内置采集代码、来源声明与许可证。测试和打包均在普通账户下执行。

本源码以 product 为 Go 模块根，随包提供 vendor 和许可证。测试用 Go 1.26.12、Linux、Python 3、pexpect 和支持 C17 的编译器。终端、Windows 管理端和 Mac 系统扩展分别构建。请在解压副本中执行，构建会写入测试日志和 obj 目录。首次原包校验应在构建前完成。

## 在 Linux 上复现测试和生成平台包

```sh
set -eu
sh verify05.sh > release-build.log 2>&1
python3 -B pack05.py

```

编译前确认 obj 和上级 output 为可信的本地构建目录。打包脚本输出到上级 output 目录，会覆盖同名归档。测试或源文件发生变动后，须复核打包脚本内的测试数量与文件清单。重新生成的源包中包含新的测试日志。保留 LICENSES、NOTICES.txt、README.md、TESTS.md、CONTROL.md。

## 平台差异

- Windows 的 HavenLocal.exe 和 HavenGuard.exe 分别由 product 和 product/cmd/HavenGuard 编译，另含 ARM64 版。仅后者在手动提权、核对主账户和目标并确认后修改专属 WFP 对象。项目没有提供发行者签名。正式分发前由签名方在可信环境签名并更新校验清单。
- Mac 的 HavenLocal 是双架构主程序。mac-filter 是独立工程。进入 mac-filter 在授权的开发 Mac 上先执行 bash build.sh --compile-only，签名、描述文件、公证和部署说明见该目录 README.md。上面的 Linux 构建不会生成或安装可用的系统扩展。
- 从 v0.7.0 网络环境包引入的模块仅供普通菜单 10 调用。不会自动改时区、设备标识、登录状态或代理。网络策略由本版专用管理组件独立实现。


可选的发布方校验只用于普通版菜单 18。在运行验证脚本前同时设置 HAVEN_TEAM 和 HAVEN_MANAGER_ID 才会写入两种 Mac 架构。前者为十位团队编号，后者是开发者指明的完整宿主标识，必须以 .havenlocal.filter 结尾。两项均留空时由操作者在每次核对时独立提供。该校验不代替签名、公证、系统授权和真机验收。

源码包在 product 内含项目依赖，重建无需联网。日志的耗时随机器变化。若要验证变更，先核对 SHA256SUMS.txt，勿使用旧的构建日志打包。请勿在测试人员共用的可写目录构建或运行提权组件。
