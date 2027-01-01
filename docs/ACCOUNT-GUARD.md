# 专用账户自动保护（试用分支）

这套保护只给一个新建的本机标准账户使用。请保留原有日常账户。安装会限制专用账户下所有能按用户识别的出站连接，包括普通浏览器、更新程序和命令行。请先装好所需客户端和 Python，再安装规则。无需导出日常账户的登录状态。

**适用范围。** Windows 使用 WFP 在应用发起连接时核对账户 SID。macOS 使用 PF 按用户编号核对 TCP 和 UDP。专用账户只保留到本机保护端口的 TCP 连接，保护服务通过另一个受限系统身份运行。它只代理清单内域名的 HTTPS CONNECT。应用不支持显式代理、请求不在清单内或依赖其他本机端口时，功能可能不可用。请勿把系统代理、日常代理配置或旧的整机断网开关切到这个入口。

**边界。** 按账户过滤无法归属系统服务代发的 DNS 等请求，macOS 还不涵盖没有用户归属的协议。其他用户的程序也能访问本地监听端口。启动握手可核对服务身份，普通 HTTPS 客户端不会逐次验证这份握手。需要可信的本机、服务、安装介质和上游。出口检查只核对测试站的观测值。它无法证明远端上游对每个业务域名使用同一路径。故障检测有采样间隔，管理员撤销系统规则、改动系统服务或重新加载 PF 都可能影响隔离。请在专用账户彻底退出后维护规则。

## 先准备

- 目标始终是台北（Asia/Taipei，UTC+8），并且自动时区关闭。启动器和服务都不会更改整机设置。系统不在台北、自动时区开启或无法确定锁定状态时，保护保持关闭。需要让日常账户保留其他系统时区的电脑不适合这套模式。
- 预先提供一条独立、可信、可以在切换账户后继续工作的本机 HTTP CONNECT 代理。它必须运行在专用账户之外。不要用同一个监听端口做上游。虚拟网卡仍由原软件管理。不要在专用账户里启动第二套 TUN 或改动日常账户路由。
- 使用经过核实的完整源码。在管理员拥有、普通用户不能改写的本地目录运行安装命令。后台程序只安装固定清单里的文件。首次配置需要输入上游端口和固定公网 IPv4，后者不会回显。配置及随机生成的启动密钥保存在本机受限目录，不放在仓库里。保持电脑和本机代理可信。
- 桌面端支持原版应用的常用安装目录。命令行支持用户目录下的原生 Claude 安装。浏览器使用专用账户下的 Google Chrome 和单独的数据目录。启动前先完全退出专用账户里原有的同类程序。安装或更新所需的离线包应提前准备。

## Windows

1. 使用管理员账户创建名为 `HavenProtected` 的新本机标准用户。将账户的 **Description（描述）** 设为 `Claude Haven dedicated account`。不要重命名已有账户。安装 64 位 Python 3.10 或更新版本（含 Tk，面向所有用户安装到 Program Files）。先在专用账户里装好客户端，再注销。
2. 管理员在源码目录打开 PowerShell，按顺序运行下面两行。每行成功才执行下一行。第二行会创建名为 `ClaudeHavenAccountGuard` 的开机任务，使用本地服务身份运行。它不会安装旧版整机规则。

```powershell
py -3 -I -S -B windows_haven.py --install
py -3 -I -S -B haven_service.py --install
```

3. 登录专用账户，双击 [Start-Haven.cmd](../Start-Haven.cmd)。也可以用原来的 [Start-Check.cmd](../Start-Check.cmd)，专用账户会自动进入保护窗口。日常账户仍打开只读体检。

规则由 Windows 基本筛选引擎持久保存。开机早期、该引擎无法运行或账户被替换时，不要启动应用。

## macOS

1. 新建标准用户，账户短名为 `havenprotected`，全名为 `Claude Haven dedicated account`。使用 python.org 面向全机安装的 Python 3.10 或更新版本（含 Tk）。登录专用账户安装客户端，再注销。以下命令都由另一个管理员执行。
2. 安装只接受可核实的系统默认 PF 配置，遇到自定义规则会拒绝。它会在 PF 启动文件中加入独立规则段，创建一个启动时申请 PF 启用引用的任务。安装不会在使用中的系统里清空或重载规则。运行下行后重启电脑。

```sh
sudo /Library/Frameworks/Python.framework/Versions/Current/bin/python3 -I -S -B macos_haven.py --install
```

3. 重启后回到管理员账户，在源码目录依次运行下面两行。第一行未通过就停止。第二行安装独立的 launchd 守护任务。管理员进程只核对规则和时区，网络监听进程降权到 nobody。

```sh
sudo /Library/Frameworks/Python.framework/Versions/Current/bin/python3 -I -S -B macos_haven.py --verify
sudo /Library/Frameworks/Python.framework/Versions/Current/bin/python3 -I -S -B haven_service.py --install
```

4. 登录专用账户，双击 [Start-Haven.command](../Start-Haven.command)。若解压工具丢失执行权限，在源码目录用 `/bin/sh Start-Haven.command`。系统更新、第三方防火墙或网络管理软件可能改变 PF 规则，请重新核对。

## 日常使用

保护窗口打开后自动检查专用身份及规则，与本机服务核对本次启动，检查台北时区及出口。确认前无法启动客户端。可以选择桌面、命令行或专用 Chrome。命令行也可直接运行 `python3 -B haven_start.py cli`（Windows 用 `py -3`）。

保留保护窗口或命令行。正常时约每 30 秒复核代理出口，失效时约每 5 秒重试。系统规则和台北时区另行复核。核对失败会关闭代理连接，重新通过后可以新建连接。外部中断的请求需要客户端重试。最后一个启动窗口关闭后，在最长约 35 秒内停止转发。账户出站规则仍在。保护入口不切换线路、不重启内核、不修改时区。请先退出客户端再关窗口。

若一直未就绪，请先核对时区及自动开关、专用账户名称、完整规则、上游端口及出口是否仍可用。仅测试站异常也会暂停放行。不要用关闭防护或开启直连来修复。可在日常账户使用 [只读排查](PROTECTION.md) 查虚拟网卡、休眠和换网。

## 卸载或更新

先完全注销专用账户。保留原来的账户名称、描述和用户编号，使用同一个管理员安装路径与 Python 解释器。在源码目录先移除后台服务，成功后再移除账户规则。只更新服务代码时保留规则，重新安装后台服务即可。安装程序不会覆盖已有目录。

Windows 管理员执行

```powershell
py -3 -I -S -B haven_service.py --remove
py -3 -I -S -B windows_haven.py --remove
```

macOS 管理员执行

```sh
sudo /Library/Frameworks/Python.framework/Versions/Current/bin/python3 -I -S -B haven_service.py --remove
sudo /Library/Frameworks/Python.framework/Versions/Current/bin/python3 -I -S -B macos_haven.py --remove
```

macOS 移除账户规则后必须重启再使用或删除该账户。只完成第一步规则安装时，直接使用对应的规则移除命令。解除规则后专用账户可直接联网。
