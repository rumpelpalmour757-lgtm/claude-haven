# Haven VM 第三轮：给 Claude Code 的交接（独立复核反馈原文 + Duet 测试新发现）

- 写于 2026-12-17 01:10（台北时间），由 Duet 独立测试会话整理。只用虚构账户和临时目录，文中没有任何凭据或真实个人信息。
- 本文件在测试分支 test/r3-handoff 上，从 5e531deb10578b24c197db1633a593fdfacdf45e 分出，只新增这一个文件，不改业务代码，不开 PR，不进 main 或 private/desktop-integration。
- 第一部分是用户转来的独立复核反馈，原样照录。第二部分是 Duet 各测试会话的新发现，按优先级排列，每项都以原测试报告为准。
- 所有发现都是云端模拟或云端虚拟机上的结果。Windows 11 双用户、Apple 芯片 Mac、Intel Mac 真机和整机休眠一律未测，下文不再逐项重复这句话。
- **第二次提交（v2）写于 2026-12-17 02:30（台北时间）**：补进 c40aae8 复测、#7 三个种子、S6、性能复验的新结果，加“分工更正”一节，总表同步更新；原“待补”两项已换成正式内容。第一部分没有改动。
- **第三次提交（v3）写于 2026-12-17 02:44（台北时间）**：补进 #5、#14 兼容测试的 R3-514-F5、R3-514-F6（负责方 Code）；按统筹的确认更新“分工更正”；R3-LF-9、R3-LF-10 加上 d3e6f7f 的复测结果。第一部分没有改动。
- **第四次提交（v4）写于 2026-12-17 02:48（台北时间）**：在总表和 P0 最前面补进 #7 测试会话新发现的重大问题 R3-7-NOID（负责方 Code，属 #7 登录检查）。其余内容没有改动。
- **第五次提交（v5）写于 2026-12-17 02:52（台北时间）**：R3-7-NOID 补上云端结果，本地和云端 Linux、Windows 都复现。其余内容没有改动。
- **第六次提交（v6）写于 2026-12-17 02:59（台北时间）**：补进历史问题测试会话第二轮报告里“需要转给 Code”的 10 项（第 6 项按 F3、F4、F6 拆成 3 条，共 12 条，编号 R3-HIST-*），负责方按所在代码分；这一批的优先级是 Duet 按影响初定的，原报告没有定级。其余内容没有改动。
- **第七次提交（v7）写于 2026-12-17 03:02（台北时间）**：R3-7-NOID 补上第二个入口“新开 Claude 终端”（同一原因，这个入口连默认登录检查都不做，两个入口要一起修）。其余内容没有改动。
- **第八次提交（v8）写于 2026-12-17 03:13（台北时间）**：补进 Gemini #19、反重力 #20 的独立复测结果（云端模拟通过，R3-913-9、913-10、913-11 对应的问题已修），加两条给 Code 的说明 R3-1920-1（#19 和 #13 改同一组文件，#13 更新后要重新整合再测）、R3-1920-2（#19 改了 423 的处理，请 Code 和复核一并看）。其余内容没有改动。
- **第九次提交（v9）写于 2026-12-17 03:55（台北时间）**：双 P0 专项开始后，R3-LF-9 改由 Code 在 claude/r3-lf9-runtime 上修。补进 R3-LF-9 在 d3e6f7f 上的生命周期矩阵基准（修复前，供修复后对照），并新交一项 R3-LF9-PROC：桌面进程经 /proc/<pid>/root 进入别的账户的文件视图，只靠挂载隐藏的修复挡不住。其余内容没有改动。
- **第十次提交（v10）写于 2026-12-17 04:52（台北时间）**：新交一项 R3-LF9-BOUND（性能兼容测试会话在真 systemd 上发现）：主桌面绑定到账户后起不来，原因在 d3e6f7f 的隔离属性里，要和 R3-LF-9、R3-LF9-PROC 一起修。R3-LF-9 补上兼容测试的真 systemd 印证和会话总线跟 dbus 版本有关的说明。其余内容没有改动。
- **第十一次提交（v11）写于 2026-12-17 05:15（台北时间）**：R3-LF9-PROC 补上真 systemd 的确认（性能兼容测试会话，Debian 13.8 虚拟机）：两个账户的桌面互相经 /proc 读到运行资料、凭据替身、会话总线和账户编号，8 项全部失败；账户终端读不到。其余内容没有改动。
- **第十二次提交（v12）写于 2026-12-17 05:30（台北时间）**：加一节“修复线程的 LF-9 原因分析（v12 参考，不是修复）”，摘录本项目修复线程对 R3-LF-9、R3-LF9-PROC、R3-LF9-BOUND 的原因分析和三个修复方案，供 Code 参考。这一节不是测试结果，Duet 没有为它跑新测试。其余内容没有改动。
- **第十三次提交（v13）写于 2026-12-17 06:26（台北时间）**：统筹批准把“一机一号”（每个环境只用一个账号）加进 P0-2 的测试范围后，Duet 在 d3e6f7f 上把第二个账号可能进入同一环境的各条入口走了一遍：新加一节“一机一号”和 5 条 R3-ONEENV-*；R3-7-NOID 补第三个入口（主机 cage 命令行）；R3-LF9-PROC 补 /proc/<pid>/fd 的结果。其余内容没有改动。
- 修复建议都是测试方读代码后的推测，**未经验证**，请 Code 自行判断。修好后请回传完整提交号、草稿 PR 和测试包 SHA-256，Duet 用同一套用例复测；新提交出现后旧结论不沿用。

## 总表

状态：“已交”指此前已经转给 Code；“新交”指通过本文件第一次交出；“v2 新交”指本文件第二次提交新加的；“v3 新交”指第三次提交新加的；“v4 新交”指第四次提交新加的；“v6 新交”指第六次提交新加的；“v7 补”指第七次提交给已有条目补的内容；“v8 新交”指第八次提交新加的，“v8 复测”指第八次提交给已有条目补的复测结果；“v9 新交”指第九次提交新加的，“v9 基准”指第九次提交给已有条目补的修复前基准；“v10 新交”指第十次提交新加的，“v10 补”指第十次提交给已有条目补的内容；“v11 补”指第十一次提交给已有条目补的内容；“v12 参考”指第十二次提交加的参考分析，不是测试结果，也不是修复；“v13 新交”指第十三次提交新加的，“v13 补”指第十三次提交给已有条目补的内容；“撤回”指已确认是测试误判，不用处理。状态里的“复测”都是 Duet 在云端模拟上的结果，不是真机。负责方以下文“分工更正”为准：“修复线程”指本项目的线程“让 nativecage 能正式使用”，“Code”指用户的 Code 会话“Haven VM 第三轮修复验证”。

| 编号 | 优先级 | 一句话 | 负责方 | 状态 |
|---|---|---|---|---|
| R3-7-NOID | P0（账户隔离） | 环境删掉自己的账号后，新任务和新开的 Claude 终端都跳过身份校验，用登录目录里的其他账号（包括另一环境的主人账号）启动 | Code | v4 新交（重大问题）；v5 本地和云端 Linux、Windows 都复现；v7 补新开终端入口，同一原因，两个入口要一起修；v13 补：主机 cage 命令行是第三个入口，同一原因，要一起修 |
| R3-U24-1 | P0 | Ubuntu 24.04 上 Linux 桌面窗口每次启动都以 SIGTRAP 退出 | Code | 新交；v2 原因已核实 |
| R3-LF-9 | P0 | c40aae8：桌面比别的账户终端晚启动时，它的运行文件夹（密码文件、会话总线）别的账户终端能读能连 | Code（v9 起，claude/r3-lf9-runtime） | v2 新交（重大问题）；v3 复测 d3e6f7f 仍在；v9 基准：d3e6f7f 生命周期矩阵，晚启动、重启、恢复三种顺序都复现；v10 补：真 systemd（Debian 13 虚拟机）印证，会话总线能否直连跟来宾 dbus 版本有关 |
| R3-LF9-PROC | P0（账户隔离） | 桌面单元没有自己的进程编号空间，任何桌面进程都能经 /proc/<pid>/root 读到别的账户的运行资料和凭据、连上别人的会话总线，和启动顺序无关 | Code（同 R3-LF-9） | v9 新交（重大问题，影响范围待 Code 确认）；v11 补：真 systemd（Debian 13.8 虚拟机）上成立，两个方向 8/8 失败；v13 补：经 /proc/<pid>/fd 也能重开别的账户开着的文件、复制它的套接字（模拟，66/66） |
| R3-LF9-BOUND | P0（启动失败） | d3e6f7f：主桌面绑定到账户后每次都起不来（退出码 1，“图形会话未能启动”），因为隔离属性把主桌面自己要写的 desktop-password 也屏蔽了 | Code（同 R3-LF-9） | v10 新交（不跨账户，正常功能被挡住；LF-9 修复的验收要包括它） |
| R3-ONEENV-CCS | P1 | 启动命令是 ccs 时，固定了主人的环境里新任务不带身份，绕过一机一号 | Code | v13 新交（固定了主人的环境里要不要允许 ccs，请 Code 判断） |
| R3-ONEENV-MRESUME | P1 | 手机恢复一条带别的身份的旧会话记录时，不做终端那样的恢复检查，启动命令带着别的身份 | Code | v13 新交 |
| R3-ONEENV-LOCKOUT | P1 | 账号面板登录了别的身份被拒后，提示笼统、目录不丢、待定登录不清，环境主人自己也登不回来，取消也清不掉 | Code | v13 新交（不跨账户，正常功能被挡） |
| R3-ONEENV-DESK | P2 | 未绑定的默认桌面启动前不核对环境主人；监视器停下桌面后不告诉用户 | Code | v13 新交 |
| R3-ONEENV-MSG | P3 | 两处拒绝的提示没说出是因为一机一号 | Code | v13 新交 |
| R3-LF-1 | P0 | 旧虚拟机（没有 open.sock）里，共用终端用 `--route-id A` 能打开账户 A 的窗口 | 修复线程 | 已交；复测 8b503ff、c40aae8 已修好 |
| R3-LF-2 | P0 | 账户 B 的出口终端能列出桌面 A 的文件请求并把文件送进桌面 A | 修复线程 | 已交；复测 8b503ff 仍能投进 1 个，c40aae8 已修好 |
| R3-LOG-1 | P1 | 8bf07d9：跨日或已写满的 events.jsonl 被占用时，占用期间的新日志全部丢失 | 修复线程 | 新交；v2 补三平台验收（能启动通过、不漏记失败、能恢复通过） |
| R3-RLY-1 | P1 | 56265a5（含 bb1f9eb）：一轮恢复进行中另一条连接断开，这条连接再也不会恢复 | 修复线程 | 新交；v2 云端也复现，共 4/4 |
| R3-RLY-2 | P1 | 56265a5：连接接连断开时，恢复等待一路翻倍，从 5 秒涨到 65 秒 | 修复线程 | v2 新交 |
| R3-7-SEEDS | P1 | #7 三个种子：20261217 两个版本都失败（真实冲突后 A 仍显示可用，任务仍交给 A），另两个只在 5e531de 失败 | Code | v2 正式内容（原“待补”） |
| R3-7d | 待确认 | 未核实身份的账户重连或换终端后，读到 A 的检查仍会停掉会话 | Code | v2 新交，请 Code 确认 |
| F-N1 | P1 | 7bbe10b：浏览器环境改出口被拒或保存失败时，提示说未更改，已打开环境的出口其实已断 | 修复线程 | 新交 |
| R3-LF-3 | P1 | 旧虚拟机里账户终端的链接全部失败，只有 sudo 英文报错，没有升级提示 | 修复线程 | 已交；复测 c40aae8 仍未修 |
| R3-LF-5 | P1 | 5e531de：别的账户的出口终端仍能连上桌面 A 的会话总线 `/run/desktop-<A>/bus`（影响未测） | 修复线程 | 新交；复测 c40aae8 桌面先启动时已挡住，晚启动的见 R3-LF-9 |
| R3-LF-6 | P1 | 旧虚拟机里共用终端的元数据地址 http 仍能经 18500 控制口打开，绕过 #6 的检查 | 修复线程 | 新交；复测 c40aae8 打开 0 次（被 R3-LF-3 的 sudo 失败挡下） |
| R3-913-7 | P1 | 7ed593c：“后台已确认保存失败”和“断线后结果未知”用同一句提示，也不提醒重启后重新核实 | Code | 新交 |
| R3-913-8 | P1 | A 的锁定或退出失败提示会留在 B 的锁屏上 | Code | 新交 |
| R3-913-9 | P1（涉及账户隔离） | 换成另一账户后，锁屏密码框和恢复表单仍保留上一账户的输入 | Gemini、反重力 | 新交；v8 复测：#19（0a9f2a3）云端模拟已修，#13 更新后 #19 要重新整合再测（见 R3-1920-1） |
| R3-913-10 | P1 | 恢复页上状态读取遇到 401 时，整个工作台崩成“显示遇到异常” | Gemini、反重力 | 新交；v8 复测：#19（0a9f2a3）云端模拟已修，#13 更新后 #19 要重新整合再测（见 R3-1920-1） |
| R3-514-S6 | P2（安装升级） | #5、#14：更新助手读到 READY 后应用不回话，390 秒后仍不退出，留下本次备份 | Code | v2 正式内容（原“待补”） |
| R3-514-H1 | P2（测试问题） | 自带更新测试 test-windows-update-flow.ps1 两处读输出没有时限，助手不回话时一直卡住 | Code | v2 新交 |
| R3-514-X3 | 观察项 | A 的安装程序占着全局安装锁时，B 装到自己的新目录直接返回 2 | Code 或 GPT 判断 | v2 新交 |
| R3-514-F5 | P2（安装升级、回滚） | 更新到 0.1.8 后启动失败、自动回滚到 0.1.7，Windows 卸载项的 DisplayVersion 仍是 0.1.8 | Code | v3 新交 |
| R3-514-F6 | P3（观察项） | App 运行时静默卸载被正确拒绝，但诊断文件停在 running，不写原因 | Code | v3 新交 |
| R3-LOG-4 | P2 | 8bf07d9：日志被锁时 macOS 和 Ubuntu 导出诊断包整体失败 | 修复线程 | v2 新交 |
| R3-LOG-2 | P2 | cleanup_test.go 第 108 行在 Info() 出错时直接判通过 | 修复线程 | 新交 |
| R3-LOG-3 | P2 | 被占用的过期日志超过上限时，程序先删掉最新的活动日志，删了也降不到上限 | 修复线程 | 新交 |
| F-N2 | P2 | 浏览器环境保存失败时，界面直接显示英文底层错误和本机配置目录路径 | 修复线程 | 新交 |
| F-N3 | P2（待验证） | 删除浏览器环境时清理被拒，访客里的环境数据可能已经先删了 | 修复线程 | 新交 |
| R3-913-11 | P2 | 终端等待重连期间会话已结束，到点后仍多连一次 | Gemini、反重力 | 新交；v8 复测：#20（68b1e3e）云端模拟已修 |
| R3-1920-1 | 说明（不是新缺陷） | #19 和 Code 将要更新的 #13 改同一组文件，#13 更新后 #19 要重新整合，整合版用同一套用例再测，现有结论不能沿用 | Code（#19 归 Gemini） | v8 新交 |
| R3-1920-2 | 说明（待复核） | #19 把 423 的处理从清空账户视图改成显示上一账户的锁定视图（不带用户名），和 #13 的锁定逻辑在同一处 | Code、GPT 复核 | v8 新交 |
| R3-LF-4 | P2 | CI 没有工作流运行 guest-opener.test.mjs 和 desktop-files.test.py | Code（它自己分支的 CI） | 已交；修复线程的 c40aae8 已接入 |
| R3-LF-7 | P2 | 新虚拟机里被拦下的链接只返回 node 原始堆栈，没有中文提示 | 修复线程 | 新交；复测 c40aae8 仍在 |
| R3-LF-8 | P2（仅记录） | #8 修复后零宽字符等不可见字符仍能做文件名 | Code（待定） | 新交 |
| R3-LF-10 | P2（测试问题） | c40aae8 的 TestSharedNetworkAccountCommandIsConfined 把用法说明里的 `--desktop` 当成参数，CI linux/debian 因此失败 | 修复线程 | v2 新交；v3 复测 d3e6f7f 已改好这项测试 |
| R3-HIST-F3 | P1（初定） | 中继上游没有认证：同一虚拟机用户在独立网络空间里不带凭据也能经 `/tmp/socket-*` 连出去 | 修复线程 | v6 新交 |
| R3-HIST-F4 | P1（初定） | 账户桌面共用一个 Linux 用户，A 的桌面单元能读 B 的桌面密码和授权文件（和 R3-LF-9、LF-5 同根） | 修复线程 | v6 新交 |
| R3-HIST-A7 | P1（初定） | 审计 7：V1 旧格式工作区不迁移、不换主密钥，旧主密钥仍能打开保险箱 | Code | v6 新交 |
| R3-HIST-A2 | P1（初定） | 审计 2：Linux 上开启“记住我”后，明文文件加 account.json 能离线恢复主密钥 | Code | v6 新交 |
| R3-HIST-F6 | P2（初定） | 删除账户、撤销账号浏览器、删除浏览器环境都不删 `net-<id>`；改登录草稿出口时旧中继也不停 | 修复线程 | v6 新交 |
| R3-HIST-18500 | P2（初定） | 端口 18500 的令牌路径不检查账户和出口是否匹配，route 是 A、账户是 B 时 B 的 Cookie 走 A 的出口 | 修复线程 | v6 新交 |
| R3-HIST-L6 | P2（初定） | 反复交换 Downloads 目录和符号链接，保存下载仍能读到主机文件 | Code | v6 新交 |
| R3-HIST-L5 | P2（初定） | 通用写文件 writePrivate 改名后不同步目录 | Code | v6 新交 |
| R3-HIST-RESTORE | P2（初定） | Windows 回滚中途失败会留下 `.restore-<id>` 旧程序目录，没人清理也不提示 | Code | v6 新交 |
| R3-HIST-L18 | P3（初定） | 主桌面被阻止、默认已删除且无实例这两种情况，点左栏没有任何提示 | Code | v6 新交 |
| R3-HIST-A1UI | P3（低风险） | 审计 1 界面：退出后 `/account` 仍是解锁时，界面回到工作区且没有提示 | Code | v6 新交 |
| R3-HIST-I10 | P3（低风险） | 休眠：未交出的暂停提议正好到 10 秒上限时进入“未知”，和 3 到 10 秒时回到活动不一致 | Code | v6 新交 |
| R3-PERF-W2 | 撤回 | Windows 关掉第二个窗口后剩一个 ncage.exe | 无 | 撤回：测试误判 |

优先级按用户定的口径：P0 是账户隔离、数据安全、启动闪退；P1 是休眠唤醒、后台任务连续性、运行稳定性；P2 是安装升级、回滚、资源占用和提示文字。R3-913 系列在原报告里标为“中”或“低”，这里分别暂列 P1、P2；R3-913-9 涉及账户隔离，请负责方评估是否按 P0 处理。R3-7-SEEDS 按 #7 测试会话的判断列 P1（R3-7b 是 P1 级状态错误）。

## 分工更正（v2）

Code 会话读了 v1 后指出负责方写错了，用户在 Code 会话里确认了更正（本节据项目统筹转述）。v1 里“Code 在 claude/r3-account-isolation 推了……”等说法不对，以本节为准。

- claude/r3-account-isolation、claude/r3-startup-stability、claude/r3-account-network、claude/r3-resume-recovery 四个分支不是 Code 会话“Haven VM 第三轮修复验证”做的，是本项目的修复线程“让 nativecage 能正式使用”做的。
- 修复线程负责：R3-LF-1、LF-2、LF-3、LF-5、LF-6、LF-7，R3-LOG-1、LOG-2、LOG-3，F-N1、F-N2、F-N3，R3-RLY-1。v2 新加的 R3-LF-9、LF-10、LOG-4、RLY-2 也归修复线程，统筹已确认。
- Code 会话负责：#7（含 R3-7-SEEDS、R3-7d，v4 新加的 R3-7-NOID），#9、#13 的 R3-913-7 和 913-8，#5、#14（含 R3-514-S6、H1、X3，v3 新加的 F5、F6），R3-U24-1 Ubuntu 24.04 闪退（在 claude/r3-ubuntu2404-launch 上修），R3-LF-4 中与它自己分支相关的 CI 接入；R3-LF-8 待定。
- v6 新加的历史问题第二轮 12 条按所在代码分：账户网络、出口中继、18500、账户桌面隔离相关的 R3-HIST-F3、F4、F6、18500 归修复线程；R3-HIST-A7、A2、L5、L6、L18、RESTORE、A1UI、I10 归 Code 会话。原报告把 56265a5 写成“Code 最新分支”，按本节更正，claude/r3-resume-recovery 是修复线程的分支。
- R3-913-9、913-10、913-11 归 Gemini 的 PR #19 和反重力的 PR #20。v8：两个 PR 独立复测通过（云端模拟），给 Code 的两点说明见 R3-1920-1、R3-1920-2。
- Code 会话另推了 files.sock 的备选修复 claude/r3-files-owner 9e7af798d82623719d08dbb7fd7f542a9df8f9b2，只覆盖 files.sock，不覆盖会话总线、VNC 和 X 授权，不建 PR，以 claude/r3-account-isolation 为主。Duet 没有测这个备选分支。
- Duet 测上面四个分支的结果交给项目统筹，由统筹转给修复线程。
- v9：用户启动双 P0 专项（2026-12-17 03:11 台北时间）后，修复线程停下了账户隔离相关的产品改动。R3-7-NOID 由 Code 在 claude/r3-noid-identity 上修，R3-LF-9 和 v9 新加的 R3-LF9-PROC 由 Code 在 claude/r3-lf9-runtime 上修。Duet 测这两个分支的结果交给项目统筹，由统筹转给 Code。截至本次提交，这两个分支还不在远端。
- v10：R3-LF9-BOUND 和 R3-LF-9 在同一个文件（account-isolation.sh）里，归 Code，在 claude/r3-lf9-runtime 上一起修。截至本次提交（20:50 UTC），Code 的修复分支仍不在远端。
- v11：R3-LF9-PROC 的真 systemd 确认由性能兼容测试会话跑，结果经统筹转来；修复后它会在新提交上重跑同一探测，并同时启动绑定账户的主桌面（R3-LF9-BOUND）。截至 21:14 UTC，Code 的修复分支仍不在远端。
- v12：修复线程在 21:27 UTC 交了停工回报和 LF-9 原因分析（只有分析，没有新的产品改动），摘要见第二部分“修复线程的 LF-9 原因分析”。LF-9、LF9-PROC、LF9-BOUND 仍归 Code，在 claude/r3-lf9-runtime 上修；选哪个方案由 Code 决定。截至 21:14 UTC 最后一次查，Code 的修复分支仍不在远端。
- v13：一机一号的各条入口都归 Code。R3-7-NOID 的第三个入口和原来两个入口一起在 claude/r3-noid-identity 上修；R3-ONEENV-CCS、MRESUME、LOCKOUT、MSG 在账号选择、登录和浏览器代码里，DESK 在桌面代码里，放哪个分支由 Code 定。截至 22:25 UTC，Code 的两条修复分支仍不在远端。

---

## 第一部分：独立复核反馈原文

以下是用户转来的文件“Haven-VM-Claude-R3-复核反馈.txt”，原样照录，一字未改。

````text
Haven VM｜测试包 #0 复核反馈，请 Claude Code 与 Duet 接续
2026-12-17 00:15（台北时间）的检查快照
https://github.com/rumpelpalmour757-lgtm/claude-haven

先复验启动与账户网络的新提交。保留 #0 作修复前对照。未经我明确同意，不合并、不发布、不向 main 或 private/desktop-integration 推送。已有分支继续使用，测试材料只用虚构账户和临时目录。

一、复验新启动修复 8bf07d9，优先补当前日志被占用的测试

分支 claude/r3-startup-stability，旧版本 b7ebfcf 相对 #0 只增加了 8 个测试文件。Windows 2025 已复现两项失败。
https://github.com/rumpelpalmour757-lgtm/claude-haven/actions/runs/49838870109/job/153568048315

• TestUndeletableExpiredLogDoesNotStopDiagnostics 在 cleanup_test.go 第 46 行记录失败。
• TestControllerStartsWithUndeletableExpiredLog 在 control_startup_logs_test.go 第 79 行确认控制服务就绪前以状态码 1 退出。
• 查看 internal/diagnostics/store.go 第 136–139 行和 internal/workbench/server.go 第 213–217 行。过期日志被占用导致清理失败，阻止服务启动。这是已复现的一条故障路径，用户设备上的闪退还缺对应现场日志。

更新到 8bf07d91ae7cff825bdfbc40a717944bf9bdb7af 后，代码已经改为跳过无法删除的文件、计入容量、排除过期导出，并允许服务继续启动。新工作流还在跑，失败的旧记录不算新版结果。
https://github.com/rumpelpalmour757-lgtm/claude-haven/actions/runs/49842937870

我用 Linux 临时副本单独测试了日志清理和写入，模拟系统拒绝删除或改名。已轮换的旧文件删不掉时，其余文件能清理并继续记录，超限时能拒绝写入。但若被占用的是跨日的 events.jsonl，清理后仍可能在 store.go 第 385 行改名失败，首条新日志写不进去。它不等于窗口仍会退出。测试用简化的文件权限与锁，未运行完整客户端。请在 Windows 与 macOS 用真实文件占用复验，明确降级提示与解除占用后的自动恢复，避免丢掉新日志或突破容量。容量测试 cleanup_test.go 第 108 行也请显式检查 Info() 失败。Linux 会跳过仓库这组原生文件占用测试。

二、核查账户网络 7bbe10b 与后台恢复

旧版 c10beda 的 Linux 作业有 11 个模拟用例失败，涉及隔离、变更或删除账户及浏览器配置后旧连接未清理。最新 7bbe10bc571fef2539b32fc22a303a8ae3adae64 已统一连接校验并补了清理逻辑，请在该版本重跑相同测试，不要将旧版 11 项失败当作新版结论。
https://github.com/rumpelpalmour757-lgtm/claude-haven/actions/runs/49840375660/job/153572955308

另补两组故障测试。account_network.go 的 dropAccountNetwork 会先取消连接，再请求清理。请验证清理遭拒时，原账户的配置、可用性和提示是否一致。浏览器配置和待登录账户会先调整连接再保存，请模拟磁盘写入失败，核对旧设置是否仍可用、是否安全恢复，另一账户不应受影响。当前为代码审查提出的待测项。

claude/r3-resume-recovery @ bb1f9eb 已改终端前端，账户后台恢复只补了模拟测试。请复测连接恢复后仍属原账户、任务进度连续、没有漏做或重复执行。仅数重启次数不够。请 Duet 独立复验并写明是否真机。
https://github.com/rumpelpalmour757-lgtm/claude-haven/actions/runs/49839957065

三、补足 #9、#13 锁定失败提示，核对表单状态

#13 @ 7ed593c 的 47 项账户测试通过，模拟保存失败后再刷新，锁屏上已有通用提示。我把独立测试分支 9d3856a 的 ui/src/r3-lock-save-failure.test.mjs 原样分别对照 #0 和 7ed593c，两个版本均为 16/21。A1、A2、A3、A5、C2 失败，C2 首个失败种子为 5。C1 的 400 个种子均通过。失败用例集中在两个问题上。

• 已明确保存失败时，提示没有讲清重启后需重新核实。A1、A2、A3、C2 对提示文字有要求。要区分后台已确认保存失败与断线后状态未知，不能把所有连接错误写成保存失败。
• A5 显示 A 的退出失败提示会留在 B 的锁屏。我另用实际 React 组件与虚构回复模拟，锁定和退出两类提示都会留到 B。请按账户和会话管理，只给对应账户显示，正常轮询时保留有效警告。
https://github.com/rumpelpalmour757-lgtm/claude-haven/tree/9d3856a6604a165b51b8842e1a77a66937d99285/tests/r3-pr9-pr13

另测出恢复表单及普通登录框在切换账户后仍保留输入。模拟续期后仍返回 401 时恢复页读空账户报错。单次 423 后重读同一账户未触发该报错。终端原有 8 项测试通过，但重连倒计时内会话结束会多连一次。我已为 Gemini 和反重力备好表单与终端的复现材料，交接时确认最新分工，避免重复改动。以上测试使用虚构数据、模拟页面或连接，尚未证实用户真机串号。
https://github.com/rumpelpalmour757-lgtm/claude-haven/pull/13

四、请修正 #0 清单并交下一轮证据

• #0 是 5e531deb10578b24c197db1633a593fdfacdf45e。复核时，17 个草稿里 16 个最新提交已包含。#13 只到 aad0782，缺 4f0b308 和 7ed593c。把“各自最新”改成逐项记录打包时的提交号。R3 分支也未包含。
• 两个 Windows 安装包产物保留 3 天，12 月 19 日约 21:43 和 21:44（台北时间）过期。7 天是空闲测试报告的保留期。说明中的两个安装程序 SHA-256 与报告一致。我没有下载五套安装程序逐个重算。
• #13 单分支没有包含 #3、#4。两个 Windows 更新任务停在目录属主检查，Windows 和 Linux 的旧 Go 测试也失败，Linux 还在旧的进程退出测试超时。与 #3、#4 处理的旧问题一致，不能据此认定为锁屏改动新引入。请用确实覆盖这些修改的同一版本复测，不放宽属主校验。
https://github.com/rumpelpalmour757-lgtm/claude-haven/actions/runs/49838252990
• 请回传每项修复的完整提交号、对应测试链接、失败与跳过项，下一份测试包附版本清单和校验值。区分云端模拟、Windows 11 双用户、macOS 实机和整机休眠。缺少设备就标待验证。保留草稿，交回独立复核。
````

---

## 第二部分：Duet 测试会话的新发现

每项按同一格式写：编号、版本、环境、最短复现、预期与实际、证据摘要、测试分支和提交号、修复建议（未验证）、未测项。环境分三类：云端模拟（容器或托管机器上的模拟来宾、模拟页面）、云端真实占用（云端 Windows 虚拟机上由另一个进程真实占用文件）、真机（本轮没有）。

### P0

#### R3-7-NOID 环境删掉自己的账号后，新任务和新开的 Claude 终端跳过身份校验，用登录目录里的其他账号启动（v4 新交，重大问题；v7 补终端入口）

两个入口原因相同，要一起修：新任务入口调用了默认登录检查，但检查报的错被丢掉；新开终端入口根本不调用这个检查。下面先写新任务入口（v4、v5 的内容，未改动），再写 v7 补的终端入口。

- **版本**：5e531deb10578b24c197db1633a593fdfacdf45e、8c552b1a10fd3d20bd894a5322255b8cd3133def（private/desktop-integration 头）、d3e6f7f5f0eb4d7831a836f415ed587068993f33（claude/r3-account-isolation 头）都复现，每个版本 2 项失败、3 项对照通过。三个版本的代码行号相同。
- **环境**：模拟测试（Go 单元测试直接调用产品函数），只用虚构账号。本地和云端 Linux、Windows 都复现。本地 Linux：确定性测试和 1000 种子属性测试都复现。云端（GitHub 托管机器，仍是模拟）：1000 种子属性测试在 ubuntu-24.04 和 windows-2025 上，两个版本都得到同样的 20 个种子（5e531de 用 test/r3-pr7-stale-login-check 的测试提交 57e6a78e2e66a60483b225b48b42659cfd059da9，d3e6f7f 用 test/r3-pr7-xmod-on-isolation 的测试提交 9c181fffda3015b3fe104e13a42c3683c5ac693b）；Linux 云端 300 种子竞态检测没有数据竞争。确定性测试只在本地跑过。macOS 云端还在排队，真机未测。
- **发现方式**：#7 测试会话的跨模块随机顺序属性测试，1000 个种子里有 20 个出现（其中 7 个种子登录目录里是另一环境的主人账号，其余是陌生账号），随后用确定性测试复现。
- **最短复现**：1. 独立账号环境 B 已固定给账号 B（account-owner.json 指向 B）。2. 没有运行中的终端时删除 B 的账号（删除成功，账号列表变空，固定记录不变）。3. 环境 B 的登录目录里变成另一个身份（另一环境的主人 A，或陌生账号 C）。4. 在 B 新开一个任务（手机会话或新会话，launcher = claude）。
- **预期与实际**：预期拒绝启动，或者带上 B 的身份交给客体端校验（ACCOUNT_SUBJECT=B）。实际上默认登录检查已经报“此环境已绑定其他 Claude 身份，请在「独立账号环境」打开对应环境”，但这个错误被丢掉；选择为空，启动命令是普通 `claude`，不带 ACCOUNT_SUBJECT，客体端包装器不做身份比对，任务在 A（或 C）的登录上启动。监视器下一次检查时会停掉这个终端（属性测试里“真实冲突未拦下”为 0），但在那之前任务已经用别的身份运行。
- **代码位置（代码核对，三个版本相同）**：internal/workbench/mobile_cli.go 第 108 行选择为空（账号列表已空）；第 116 行 `inspectClaudeDefault` 出错时直接跳过，选择保持为空；第 49 行选择为空时启动命令是普通 `claude`。新开 Claude 终端的入口见下面“v7 补：新开终端入口”，已单独测，同一原因。
- **证据摘要**：TestR3NoIdentityLaunchAfterDelete 在三个版本上都是 2 项失败（登录目录是另一环境主人 A、是陌生账号 C）、3 项对照通过（账号保留未参与、账号保留已参与、账号删除但登录仍是 B 本人）。两项失败的启动命令都是 `python3 -I -c <包装器> claude --session-id …`，没有 ACCOUNT_SUBJECT；对照里 B 本人的那项带 `env ACCOUNT_SUBJECT=<subject>`。Duet 链接测试会话在隔离副本（d3e6f7f 加这一个测试文件，跑完已删掉副本）里独立重跑，结果相同。云端属性测试：5e531de 运行 49874812629，d3e6f7f 运行 49874806615，ubuntu-24.04 和 windows-2025 作业的汇总都是 no-identity-launch 20 个种子，和本地一致（两次运行的 macOS 作业还在排队）；检查器自检 10/10 通过，串账户 0，真实冲突未拦下 0。
- **测试分支和提交号**：test/r3-no-identity-launch 97c86f3ca6644ed77178865a217044442eff0c45（基于 5e531de，只加 internal/workbench/r3_no_identity_launch_test.go，SHA-256 9910c8cdfa058fa72da9f11851c04ec9752853e08075d80eacd447bccf9d4942）。运行：`go test ./internal/workbench/ -run '^TestR3NoIdentityLaunchAfterDelete$' -v`。
- **修复建议（未验证）**：环境已固定给某个账号时，账号选择为空或默认登录检查出错都应拒绝启动并给出提示，不能退回普通 `claude`；或者始终带上环境固定账号的 ACCOUNT_SUBJECT，交给客体端比对。新开终端的入口要一起修，见下面终端入口的建议。
- **未测项**：macOS 云端（排队中）和真机；确定性测试没在云端跑；删除环境账号后客体端登录目录是否仍保留可用的登录；在 B 的终端里登录 A 后，手机新会话和新终端是否真的以 A 启动，从启动到被停之间能做多少事；新开 Claude 终端入口的未测项见下面。

**v7 补：新开终端入口**

- **版本**：5e531deb10578b24c197db1633a593fdfacdf45e 和 d3e6f7f5f0eb4d7831a836f415ed587068993f33（claude/r3-account-isolation 头）都复现，每个版本 2 项失败、4 项对照通过；#7 测试会话在 d3e6f7f 上做了 5 轮竞态检测，没有数据竞争。
- **环境**：模拟测试（Go 单元测试直接调用产品的 createTerminal），只用虚构账号和临时目录。环境“运行中”用本进程的运行记录代替；客体端换成一个只记录命令、不执行任何命令的替身 ssh，从记录里读终端真正下发的启动命令。本地 Linux 复现。云端：两个入口的测试已加到 test/r3-pr7-stale-login-check（bd0b0d03aa8155d3b08de8ee5b672ca144c93dfb，基于 5e531de）和 test/r3-pr7-xmod-on-isolation（2521ea0ce0a6e5ca65f2fd92468a5dfc294c59df，基于 d3e6f7f），在 Linux、Windows（只有新任务入口，终端测试依赖 Unix）、Intel macOS 上排队，结果还没出来。真机未测。
- **最短复现**：1. 独立账号环境 B 固定给账号 B，没有运行中的终端时删除 B 的账号。2. 环境 B 的登录目录变成另一环境的主人 A，或陌生账号 C。3. 在 B 新开 Claude 终端（启动命令 claude，不指定账号）。
- **预期与实际**：预期拒绝打开，或者带上 B 的身份交给客体端校验（ACCOUNT_SUBJECT=B）。实际上终端正常打开，会话通道的启动前缀是普通 `["claude"]`，终端命令里没有 ACCOUNT_SUBJECT，会话记录的账号为空，客体端用登录目录里的 A（或 C）启动。
- **对照组（都按预期）**：账号保留并参与调度、登录目录是 B：启动前缀是 `["env","ACCOUNT_SUBJECT=<B>","/usr/local/libexec/claude-account","run","default"]`，带身份校验。账号保留、登录目录是 A（参与或不参与调度）：拒绝打开，提示“暂无可分配的 Claude 账号”。账号删除、登录目录是 B 本人：普通 `claude` 打开，没有校验，但身份就是 B，不算串号。
- **代码位置（代码核对）**：terminal_service.go 的 createTerminalLocked 调 selectTerminalClaudeAccount，返回空选择；cli_channel.go 的 prepareTerminalConversation 再调 mobileLaunchArgs，空选择得到普通 `claude`。这条路径不调用默认登录检查。
- **证据摘要**：TestR3NoIdentityTerminalAfterDelete 在两个版本上都是 2 项失败（登录目录是另一环境主人 A、是陌生账号 C）、4 项对照通过。#7 测试会话日志：logs/no-identity-terminal-local-5e531de.log、no-identity-terminal-local-d3e6f7f.log、no-identity-terminal-local-race-x5-d3e6f7f.log。Duet 链接测试会话在隔离副本（d3e6f7f 加这一个测试文件，跑完已删掉副本）里独立重跑，结果相同：失败的两项启动前缀都是 `"prefix":["claude"]`，终端账号和会话记录账号都为空。
- **测试分支和提交号**：test/r3-no-identity-launch 7d2c2481d5389851f90a60d3236bbf1b2153c2b1（基于 5e531de，加 internal/workbench/r3_no_identity_terminal_test.go，SHA-256 61cd32962084ce8372dd78bbe4daed793e18d98bcb33a3a80b54bd32d4e4c718；这个文件只能在 macOS 和 Linux 编译，替身 ssh 依赖 Unix）。同一分支上新任务入口的测试文件没变。运行：`go test ./internal/workbench/ -run '^TestR3NoIdentityTerminalAfterDelete$' -count=1 -v`。
- **修复建议（未验证，#7 测试会话读代码的判断）**：在两个入口共用的账号选择处处理，环境已固定给某个账号而账号列表为空时，拒绝打开或绑定环境主人的身份（带 ACCOUNT_SUBJECT 交给客体端比对），这样新任务和新开终端两个入口一起覆盖。只修新任务入口里被丢掉的错误，终端入口仍然会出问题。
- **未测项（终端入口）**：云端三个平台的结果（排队中）；Windows 上终端入口的测试编译不了，没有覆盖；真机上删除账号后在 B 的终端里登录 A，再新开终端，实际以谁的身份启动、到被监视器停下前能做多少事。

**v13 补：第三个入口（主机 cage 命令行），以及一机一号测试里的独立复现**

- **版本和平台**：产品 d3e6f7f5f0eb4d7831a836f415ed587068993f33；本机 Linux 容器，单元和模拟；测试和日志同下文“一机一号”一节开头（test/r3-p0-lf9 30c1894038919dc16aedaf78c6118dc3d72a1713）。
- **主机 cage 命令行（1-new-task/host-cli-default-after-owner-deleted，1/1 失败）**：环境固定给主人，主人的账号已删，默认登录目录换成另一个身份。cliDefaultAccount 不报错，选择为空，来宾启动参数是普通 `["claude"]`，没有 ACCOUNT_SUBJECT。
- **原因（读代码已核对，修复未验证）**：host_cli_accounts.go 第 203 到 210 行调 selectClaudeAccount；claude_accounts.go 第 534 到 536 行账号列表为空时返回空选择，不看环境是否已固定。这是新任务、新开终端之外的第三个入口，同一原因。如果照上面的建议在共用的账号选择处修，三个入口能一起覆盖。
- **重合的两项**：新任务入口（1-new-task/after-owner-deleted-host-overlaps-R3-7-NOID）和手机新任务（1-new-task/mobile-new-task-after-owner-deleted）在这套测试里也各 1/1 失败，现象和上面一样（新任务返回 200，启动的是普通 claude，没有 ACCOUNT_SUBJECT）。不是新问题，只是又一次独立复现。
- **等下一版复测的事项**：这三个用例要变成拒绝并说明原因，或者绑定环境主人的身份；“删除后同一身份重新加回”的对照（5-readd/same-identity-after-delete-panel-login）要仍然成功。

#### R3-U24-1 Ubuntu 24.04 上 Linux 桌面窗口每次启动都以 SIGTRAP 退出

- **版本**：基线 5e531deb10578b24c197db1633a593fdfacdf45e 的 Linux 安装包（联合运行 49803459678 的 cage-linux-amd64-test 产物）。修复版还没测，Code 还没给修复版提交号和安装包。
- **环境**：云端 GitHub 托管 ubuntu-24.04，xvfb。两轮各开 3 次，6 次全部失败。同样步骤在 ubuntu-22.04 上正常。
- **最短复现**：在 Ubuntu 24.04 上安装基线 deb，先启动后台并登录虚构测试账户，再运行 `cage-desktop --smoke-test`。
- **预期与实际**：预期窗口打开并加载工作台。实际 3 到 5 秒后以 SIGTRAP 退出。
- **证据摘要**：两次作业日志里各有 12 行 `bwrap: setting up uid map: Permission denied`，紧接着 `ERROR **: Failed to fully launch dbus-proxy: Child process exited with code 1`，第二次作业的结果里 6 次都记为 `"signal": "SIGTRAP"`（第一次作业的结果行没有记录信号名）。ubuntu-22.04 的两次作业里没有这一行。
- **测试分支和提交号**：test/r3-perf-stability，b7c4a0c539787492923a41910f9fb5a60a46d1f3（运行 49844040593，作业 153585144215）和 76ba458b4d059066b90cd3da20afa066425b3d45（运行 49845966247，作业 153592020115）。两个作业整体显示成功，是因为测试工具只记录结果不让作业失败，崩溃在作业日志的结果行里。
- **修复建议（未验证）**：推测是 Ubuntu 24.04 默认用 AppArmor 限制非特权用户命名空间，WebKitGTK 沙箱要靠 bwrap 建命名空间，而安装包没带 AppArmor 配置。建议给 cage-desktop 单独加一个允许 userns 的 AppArmor 配置，并在 CI 里加一项 Ubuntu 24.04 的窗口启动检查。不建议关掉 WebKit 沙箱。性能测试会话下一轮会在云端记录 userns 相关内核设置来核实这个推测。
- **原因核实（v2）**：性能测试会话在云端记录了内核设置，上面的推测成立。ubuntu-24.04：`kernel.apparmor_restrict_unprivileged_userns=1`，`bwrap --unshare-user` 失败，bwrap 和本程序都没有 AppArmor 配置，WebKitGTK 2.52.6。ubuntu-22.04：该设置为 0，bwrap 正常，WebKitGTK 2.50.4。三次运行共打开窗口 12 次，12 次都以 SIGTRAP 退出；22.04 同样步骤通过。来源：共享成果目录 haven-r3/perf-stability/re-verification-2026-12-16.md 第 3 节。Code 在 claude/r3-ubuntu2404-launch 上修，Duet 拿到完整提交号和安装包后复测。
- **未测项**：Ubuntu 24.04 真机；修复版安装包。

#### R3-LF-1 旧虚拟机共用终端用 `--route-id A` 能打开账户 A 的窗口（已交；c40aae8 已修好）

此前已转给 Code（v1 写错了负责方，实为修复线程，见“分工更正”）。修复在 claude/r3-account-isolation：先是 8b503fffeda095217da366f76fb638de0a6ebf46（“Tell the link opener's account from its socket, not the request”），后是 c40aae8d8fb7de461456d509beae8965da8d301f。

- **复测版本（v2）**：程序 8b503ff 和 c40aae8，对照 5e531de。没有拿到安装包或测试包，SHA-256 未核对。
- **环境**：云端模拟。被测程序放在隔离的临时副本里检出，测试文件只在运行时放进去，跑完删掉；测试分支没有合进程序。账户终端命令由被测版本的 Go 代码现场生成，在真实网络命名空间、真实系统用户、sudo 和“禁止提权”下运行；浏览器服务里处理打开请求的函数是被测版本原样代码，浏览器窗口由记录替身代替。两个账户交换角色各跑一遍，新旧虚拟机分开记录。
- **结果**：旧虚拟机共用终端带 `--route-id A` 打开 0 次（5e531de 打开 A 的窗口）。新虚拟机里主桌面冒称账户 A、A 的终端冒称 B，都被拒（400）。归属明确的工作链接、过期登录、登录启动、登录回调、完成登录、空白页，各在本账户窗口经本账户通道打开 1 次；归属不明的冲突链接打开 0 次，提示“无法确认所属账户，请回到原桌面重试”，退出码 3；主桌面链接、登录、空白页正常。8b503ff 和 c40aae8 相同，判为已修好（云端模拟）。
- **剩余**：升级过渡期（浏览器服务还是 5e531de，终端已是新版本）主桌面冒称 A 仍会打开 A 的窗口，这是旧服务的问题，服务升级后消失；旧虚拟机没有升级提示，见 R3-LF-3。
- **证据摘要**：共享成果目录 haven-r3/links-files/evidence/c40aae8/SHA256SUMS.txt，其中 links-c40aae8-old-Aa.jsonl 3e873d4ac88589896316ec949955198a201db08dfb241459e1cd2ea1ea216a3a，links-c40aae8-old-Ab.jsonl c925520101bf27e9c215e55a703826f020387461807d9f0ce7704dd834fecada，links-c40aae8-new-Aa.jsonl a28edd829b1fbddf32d9756b04994ec174cd8d9e9e45d2acc77580217b5f2696，links-c40aae8-new-Ab.jsonl 4f10ab64710b3db3c78e7f0bdbcf977ad17b00574a994f5eeae9a7227b04be8e。8b503ff 的在 evidence/8b503ff/。说明在同目录 04-retest-8b503ff-c40aae8.md。
- **测试分支和提交号**：test/r3-links-files-duet 91f6ccd0fbfe9885af172db04fcf0b2979b391ec（跑 8b503ff）和 a93099b806d4aff39a3bc6e3113f82d3dc604074（跑 c40aae8），`tests/r3-links-files/run-all-v2.sh`。
- **未测项**：真虚拟机、真实 Chromium 窗口、真 systemd 单元。

#### R3-LF-2 账户 B 的出口终端能把文件送进桌面 A（已交；c40aae8 已修好）

此前已转给 Code（实为修复线程负责，见“分工更正”）。

- **复测版本和环境（v2）**：同 R3-LF-1；文件通道用被测版本的 desktop-files.py，带 DESKTOP_ACCOUNT。
- **结果**：桌面先启动时，别的账户终端投文件，8b503ff 和 c40aae8 都拒绝。桌面晚于终端启动时，8b503ff 仍让别的账户终端列出请求并投进 1 个文件（当时已按重大问题报告）；c40aae8 两种顺序都拒绝，投递 0 个，判为已修好（云端模拟）。
- **证据摘要**：files-terminal-c40aae8.jsonl b77781a4f2d3c4fa2168bffb57a938fb7869f5ac47fc9301a8d806c00e728ba9；8b503ff 的在 evidence/8b503ff/。
- **测试分支和提交号**：同 R3-LF-1，`tests/r3-links-files/run-files-terminal-v2.sh` 和 `files-cgroup-server-v2.py`。
- **剩余**：同样是“桌面晚启动”的顺序，桌面运行文件夹里的其他东西仍能被别的账户拿到，见 R3-LF-9。
- **未测项**：真虚拟机、真 systemd 单元。

#### R3-LF-9 c40aae8：桌面比别的账户终端晚启动时，它的运行文件夹别的账户终端能读能连（v2 新交，重大问题）

- **版本**：claude/r3-account-isolation c40aae8d8fb7de461456d509beae8965da8d301f。8b503fffeda095217da366f76fb638de0a6ebf46 相同。
- **环境**：云端模拟（同 R3-LF-1：一次性 Linux 容器，真实网络命名空间和系统用户，终端命令由被测版本现场生成，套上被测版本的 account-confine.py）。桌面运行文件夹用替身：权限 0700、属于同一系统用户，里面放密码文件替身和总线替身。没有起真虚拟机、真 systemd 单元或真 VNC。
- **最短复现**：1. 先开账户 B（独立出口）或共享网络账户 S 的终端。2. 再启动账户 A 的桌面，让 /run/desktop-<A> 在终端启动之后才出现。3. 在 B 或 S 的终端里读 /run/desktop-<A>/ 里的密码文件，并对其中的总线做 AF_UNIX connect。
- **预期与实际**：预期拿不到。实际两个都拿到：密码文件能读，总线能连上。桌面先启动时两个都拿不到（account-confine.py 启动时把已有的 /run/desktop-* 盖住了）。对照：不加隔离的终端（没有账户标记）也能拿到，这是设计内的。
- **证据摘要**：files-terminal-c40aae8.jsonl（sha256 b77781a4f2d3c4fa2168bffb57a938fb7869f5ac47fc9301a8d806c00e728ba9），在共享成果目录 haven-r3/links-files/evidence/c40aae8/，说明在同目录 04-retest-8b503ff-c40aae8.md。account-confine.py 的注释也写了晚启动的桌面不在覆盖范围。发现后已按重大问题报告并停测，没有接着用真 VNC 试。
- **推断影响（未验证）**：linux-account-desktop.sh 第 257 到 278 行里，真桌面的这个文件夹（RuntimeDirectoryMode=0700，所有账户都是同一系统用户 cage）放着 X 授权文件、桌面密码、VNC 密码和 VNC 连接口（`-rfbunixpath`，`-rfbunixmode 0600`，同一系统用户可连）。所以别的账户终端可能看到并操作 A 的桌面。
- **测试分支和提交号**：test/r3-links-files-duet a93099b806d4aff39a3bc6e3113f82d3dc604074，`tests/r3-links-files/run-files-terminal-v2.sh`。
- **修复建议（未验证）**：1. 把桌面运行文件夹放到由 root 建立、只有本账户组能进的上层目录下，让后来出现的文件夹天然进不去；或者 2. 让 VNC 连接口和总线像文件通道一样，核对连接方的账户标记。Code 的 files.sock 备选（claude/r3-files-owner）不覆盖这一项。
- **d3e6f7f 复测（v3）**：claude/r3-account-isolation d3e6f7f5f0eb4d7831a836f415ed587068993f33 只改了 internal/workbench/account_confine_test.go（R3-LF-10）。同一套测试（test/r3-links-files-duet a93099b806d4aff39a3bc6e3113f82d3dc604074）结果和 c40aae8 逐行相同：晚启动桌面的运行文件夹仍能读密码文件替身、连总线替身。这一项仍未修。
- **未测项**：真虚拟机、真 systemd 单元、真 VNC 服务、X 授权文件能否直接用来连显示。
- **d3e6f7f 生命周期矩阵基准（v9，修复前）**：
  - 版本：产品 d3e6f7f5f0eb4d7831a836f415ed587068993f33；测试 test/r3-p0-lf9 13b1e8586e190b80b34224576a05c2aaabd59ac0（`tests/r3-lf9-matrix/run.sh <提交> <输出目录>`），每个版本在新的临时副本里跑，测试分支不合进产品。
  - 环境：云端模拟（一次性 Linux 容器，真内核 6.18）。终端用被测版本自己生成的隔离命令；桌面用被测版本自己的 linux-account-desktop.sh 启动、停止和删除，systemd 换成测试替身 unit-emu.py（照单元属性做挂载、网络命名空间、组和降权，遇到不认识的属性就失败），桌面会话换成替身：真 Xauthority、密码、VNC 密码、真 Xtigervnc 连接口、真会话总线（dbus-run-session）和该版本的文件代理，没有 Claude Desktop。
  - 四个虚构账户：A、B 独立出口，S、S2 共享网络。顺序：桌面 A；四个终端；桌面 B、S、S2（R1）；再开四个终端（R2）；所有桌面重启（R3）；终端冻结时桌面 A 重启再解冻（R4）；A 退出（R5）；隔离准备失败后 A 重新启动（R6）。共 247 格，0 格无结果。
  - 结果（别的账户的终端）：桌面先于终端启动 21 格全部隐藏。桌面晚于终端 48 格、桌面重启 42 格、终端冻结期间重启 6 格，全部读到运行目录、密码、VNC 密码、X 授权、account.json，连得上 VNC 连接口并收到 RFB 握手；共享网络的两个账户之间还能用对方的 X 授权连上显示（20 格）。所以 v2 写的“X 授权文件能否直接用来连显示”在同一网络命名空间里是能。
  - 更正 v2 的一处推断：真会话总线在桌面单元的私有 /tmp 里（dbus-run-session 的 unix:tmpdir=/tmp），别的账户终端直接连不上（0 格）。v2 里能连的是放在运行文件夹里的总线替身。会话总线的问题见 R3-LF9-PROC。
  - 没有回退：files.sock 对别的账户 183 次上传全部拒绝、无一送达（R3-LF-2）；别的账户凭据替身直接读全部拒绝。本账户对照正常：本账户终端读运行资料、X、VNC、文件上传都通过；桌面内全部通过。
  - 退出：停止加删除后，单元、运行目录、桌面资料目录、私有 /tmp、X 服务器、终端进程都不剩。隔离准备失败（打开器目录不属浏览器服务）：终端拒绝进入，提示“账号隔离未能建立：the opener folder does not belong to the browser service”（半中半英）；桌面启动退出码 1，没建单元和运行目录，但脚本没有任何提示。
  - 证据：共享成果目录 haven-r3/p0/lf9/baseline-d3e6f7f/（summary.md、leaks.md、results.jsonl、checks.json、SHA256SUMS）。
- **真 systemd 印证（v10 补，来源：性能兼容测试会话）**：
  - 版本：产品 d3e6f7f5f0eb4d7831a836f415ed587068993f33；测试 test/r3-p0-compat d37f2b46a81b24d0c08794fec413e1511384f93f；运行 https://github.com/rumpelpalmour757-lgtm/claude-haven/actions/runs/49892302346（另两次 49888669488、49890367627 失败项相同）。
  - 环境：GitHub 云端主机上用 KVM 起的 Debian 13 虚拟机（内核 6.12、systemd 257、dbus 1.16），用产品自己的来宾脚本，真 systemd 单元、真 Xtigervnc、真会话总线；应用是替身，不是 Haven 自己建的虚拟机，也不是物理设备。另有 Ubuntu 22.04 模拟（systemd 249、dbus 1.12）。
  - 结果：T12.desk-other、T13.lf9-terminal、T13.lf9-desktop 失败，和矩阵“桌面晚启动”格一致：先启动的桌面或终端读得到后启动的桌面的运行目录，密码、VNC 密码可读，VNC 应答 RFB；files.sock 被对端检查拒绝。
  - 会话总线：Debian 13（dbus 1.16）上是桌面单元私有 /tmp 里的路径套接字，跨账户直接连接 0 次成功，和 v9 一致。Ubuntu 22.04（dbus 1.12）模拟里是抽象套接字，按网络命名空间共享，同一网络命名空间里的别的账户终端和桌面都能直接连上（5 项）。产品来宾是 Debian 13，所以这条目前只是模拟层现象；如果来宾换成旧版 dbus，会话总线就会跨账户可连。Debian 12 未测。
  - 修复建议补（未验证）：给桌面会话的 dbus 明确指定放在私有目录里的路径套接字，不依赖默认地址，这样换来宾版本也不会退回抽象套接字。

#### R3-LF9-PROC 桌面进程经 /proc/<pid>/root 进入别的账户的文件视图，挂载隐藏挡不住（v9 新交，重大问题，影响范围待 Code 确认）

- **问题编号**：R3-LF9-PROC。和 R3-LF-9 同一修复目标（各账户受保护的运行资料互相独立），建议一起修。
- **平台**：云端模拟，Linux（一次性容器，真内核 6.18）。v11 起另有真 systemd 的确认（Debian 13.8 虚拟机，见本节末尾）。真 Claude Desktop、物理设备未测。
- **产品提交**：d3e6f7f5f0eb4d7831a836f415ed587068993f33（修复前）。
- **测试提交**：test/r3-p0-lf9 13b1e8586e190b80b34224576a05c2aaabd59ac0，`tests/r3-lf9-matrix`，探针 probe.py 的 proc_runtime、proc_cred、proc_bus 三项。
- **最短复现**：1. 起账户 A 和账户 B 的桌面（顺序不限），再开 B 的终端。2. 在 A 的桌面单元里（任何一个进程，例如 A 桌面里运行的命令）遍历 /proc/[0-9]*，读 `/proc/<pid>/root/run/desktop-<B 的实例>/password`，读 `/proc/<pid>/root/home/cage/.local/share/workbench/claude-accounts/<B>/` 下的文件，并对 `/proc/<pid>/root/tmp/dbus-*` 做会话总线握手。
- **预期**：A 的桌面碰不到 B 的运行资料、凭据和会话总线。
- **实际**：桌面观察者对别的账户 66 格全部读到：经 B 的桌面进程读到 B 的运行目录和密码；经 B 的终端进程（bash）读到 B 的账户凭据替身；在 B 的会话总线上完成 EXTERNAL 认证并调用成功（auth-ok）；/proc/<pid>/environ 里能看到 B 的账户编号。和启动顺序无关：A 早于 B 启动、挂载已把 B 的运行目录盖住的 33 格也全部读到。终端观察者 0 格（account-confine.py 给终端单独的进程编号空间，看不到别人的进程）。
- **原因（读代码，未验证）**：linux-account-desktop.sh 给桌面单元的属性里没有进程编号空间隔离（没有 PrivatePIDs，也没有 ProtectProc），所有账户的桌面和终端都是同一系统用户 cage、可转储，同用户之间 /proc/<pid>/root 的读权限检查会放行。desktop-files.py 第 380 到 392 行的注释已经写了“同用户能调试本桌面进程的进程挡不住，要靠 ptrace 限制或每个桌面一个用户”，这一条是同一类问题的另一条路，而且绕过的是 LF-9 想补的挂载隐藏。Yama 的 ptrace 限制只管附加调试，不管这种读，挡不住。
- **用例名和失败次数**：run-matrix.py 的桌面观察者格子，修复前 66 格里 66 格读到（R1 到 R6 六轮）。
- **脱敏日志**：haven-r3/p0/lf9/baseline-d3e6f7f/leaks.md（只记读没读到和进程名，不记任何内容；数据全是虚构的）。
- **Actions 链接**：无，本地会话容器模拟。
- **是否影响正常功能**：不影响现在的正常功能；修复（给桌面单独的进程编号空间）有可能影响桌面里需要看到别的进程的功能，修复后要回归本账户桌面、浏览器登录、文件通道。
- **成立前提（请 Code 确认）**：同一来宾系统里同时有两个账户在跑。d3e6f7f 的控制器每个环境只允许一个账号和一个 Desktop（errEnvironmentShared）；多个环境或旧虚拟机的多个账户是否共用同一个来宾系统、同一个 cage 用户，决定这条和 R3-LF-9 的实际影响。
- **建议模块**：internal/workbench/linux-account-desktop.sh、account-isolation.sh（桌面单元属性）。
- **修复建议（未验证）**：1. 给每个桌面单元单独的进程编号空间（systemd 257 起有 PrivatePIDs=yes；旧版本可在会话程序外层用 `unshare --pid --fork --mount-proc`），让桌面看不到别的账户和终端的进程；或者 2. 长期方案：每个账户一个系统用户，同用户放行的问题一起消失。hidepid 和 ProtectProc 对同一用户无效。
- **等下一版复测的事项**：同一矩阵（四个账户、六轮）在 claude/r3-lf9-runtime 的新提交上重跑，proc_runtime、proc_cred、proc_bus、environ 四项对别的账户应全为 0，本账户对照不能变差。
- **真 systemd 确认（v11 补，来源：性能兼容测试会话）**：
  - 版本：产品 d3e6f7f5f0eb4d7831a836f415ed587068993f33；测试 test/r3-p0-proc @ ae7453819c7c3666b7f1eff7ac4f832c0798f4b3（报告副本 741bac6a12fcba23a7865bc1596ded623b8d26ce）。
  - 平台：Debian 13.8 虚拟机（内核 6.12.121，systemd 257，dbus 1.16.6），QEMU/KVM 跑在 GitHub 云主机上；真 systemd 单元，桌面单元、隔离属性、启动脚本都是产品自己的，桌面程序是替身。不是物理设备。
  - Actions 链接：https://github.com/rumpelpalmour757-lgtm/claude-haven/actions/runs/49905177560（作业 153802875471）。
  - 顺序：先起 b 的桌面和 b 的终端，再起 a 的桌面（a 的单元已经把 b 的运行目录盖住，只剩 /proc 这条路）。只跑了这一种顺序。
  - 结果：32 行，19 通过、8 失败、5 只记录、0 出错、0 跳过。a 的桌面读 b、b 的桌面读 a 各 4 项全部失败（用例 PX1、PX3 的 proc-runtime、proc-cred、proc-bus、environ）：经 /proc/<pid>/root 读到 Xauthority、bus-address、VNC 密码文件，vnc.sock 给出 RFB 握手；两份凭据替身都可读；经 /proc/<pid>/root/tmp 在对方会话总线上通过 EXTERNAL 认证，看到对方桌面；/proc/<pid>/environ 里读到对方账户编号。a 的终端读 b 的 4 项全部通过（终端有自己的进程编号空间）。
  - 对照：两个桌面正常功能 12/12 通过；root 对照看得到目标进程，结果有效。a 的桌面直接读 b 的运行目录被拒，说明挂载隐藏本身生效，泄露只走 /proc。经 /proc 去连 files.sock 被对方断开，文件通道没有在这条路上退回（R3-LF-2）。
  - 测试脚本误判（已修，有前后对照）：第一次运行 49903222156（测试 d75cb3958c607d869daf53627fad8bd0f47a84e1）在桌面启动前就写了 .credentials.json 替身，产品按设计拒绝启动，两个桌面都没起来，结果无效；ae74538 改成桌面起来后再写。
  - 脱敏日志：共享成果目录 haven-r3/p0/compat/proc-d3e6f7f/（README.md sha256 c2c255f578430a5536dcbeddd7248e3124e1225e25f9834234844c70308c130d，四个观察方的探测 JSON 只有状态和计数，SHA256SUMS 已核对）。
  - 成立前提补充：这次用产品自己的命令在同一个来宾里起了两个账户桌面，来宾脚本没有拦。控制器实际会不会让两个账户共用一个来宾，仍请 Code 确认。
  - 修复建议补（未验证）：只加 ProtectProc=invisible 不够，因为所有账户是同一个 Linux 用户。PrivatePIDs=yes 是 systemd 257 新加的，Debian 13 自带 257，但还没在来宾里试过；更旧的 systemd 可以照 account-confine.py 用 unshare。
- **经 /proc/<pid>/fd（v13 补，统筹 21:31 UTC 批准加的探测）**：
  - 版本：产品 d3e6f7f5f0eb4d7831a836f415ed587068993f33；测试 test/r3-p0-lf9 79c23f6809dbbc49c0280bbcbe425f206822e296（probe.py 加 fd_file、fd_sock 两项），说明在 83d552bae398f448c3abe9b246e586dd76aefa53 的 README。
  - 平台：本机 Linux 容器模拟（真内核 6.18，没有 Yama），和 v9 基准是同一套矩阵，2026-12-16 21:41 UTC。桌面会话替身起来后打开一个虚构的私有文件并一直开着，模拟 Claude Desktop 一直开着自己的资料文件。
  - 两项探测：fd_file，从桌面经 /proc/<pid>/fd/N 重开别的账户进程开着的私有文件，并确认直接路径读不到；fd_sock，用 pidfd_getfd 复制别的账户进程的一个套接字，复制后立刻关掉，不用它。
  - 结果：桌面观察者对别的账户 66 格（先启动 33、晚启动 12、重启 21）两项都是 66/66 做到；fd_file 的 66 格都是直接路径读不到、经 fd 重开成功。终端观察者 0 格。root 对照每个桌面看得到 6 个进程、2 个它自己的私有文件、7 个套接字，探测有效。其余各列和 v9 基准（13b1e85）逐格相同。
  - 含义（推测，未在来宾验证）：经 fd 重开用的是同一用户读 /proc 的权限，Yama 的 ptrace 限制只管附加调试，管不到这一项，所以只靠挂载隐藏或目录权限挡不住，桌面需要自己的进程编号空间。这和修复线程“方案 B 下 /proc/<pid>/fd 仍可读”的判断一致，但方案 B 本身没测。pidfd_getfd 要附加调试的权限，来宾如果开了 kernel.yama.ptrace_scope=1，可能挡得住 fd_sock；本容器没有 Yama，来宾的设置没核实。
  - 脱敏日志：共享成果目录 haven-r3/p0/lf9/fd-d3e6f7f/（summary.md、leaks.md、results.jsonl，SHA256SUMS 已核对；只记做没做到和进程名，不记文件内容）。Actions 链接：无，本机模拟。
  - 等下一版复测：修复提交上 fd_file、fd_sock 对别的账户都要是 0，和 proc_runtime、proc_cred、proc_bus、environ 一起判。

#### R3-LF9-BOUND 主桌面绑定到账户后起不来：隔离属性把主桌面自己的 desktop-password 也屏蔽了（v10 新交）

- **问题编号**：R3-LF9-BOUND。不跨账户；是隔离改动带进来的正常功能缺陷。和 R3-LF-9、R3-LF9-PROC 改同一个文件，建议一起修。
- **优先级**：P0（Duet 判定）。用户定的 P0 包括启动失败，这一项在两个测试环境里每次都起不来；而且 claude/r3-lf9-runtime 建在 d3e6f7f 上，不修它，LF-9 的修复就没法验收。
- **平台**：Debian 13 虚拟机（GitHub 云端主机上的 KVM，内核 6.12.121，systemd 257，dbus 1.16.6，真 systemd 单元）；Ubuntu 22.04 模拟（systemd 249）。不是 Haven 自己建的虚拟机，不是物理设备，没测 Windows 和 macOS。
- **产品提交**：d3e6f7f5f0eb4d7831a836f415ed587068993f33（修复前）。屏蔽来自 ae793f635375728f585f5be8139da4bcd20ab923（加入 account-isolation.sh）；5e531de 和 8b503ff 没有这个文件，不受影响；c40aae8 已经有这个文件，没单独测。
- **测试提交**：test/r3-p0-compat d37f2b46a81b24d0c08794fec413e1511384f93f（tests/r3-p0-compat/，性能兼容测试会话）。
- **最短复现**：1. 把默认（主）桌面绑定到虚构账户 a（account-isolation.sh 的 bound 类型）。2. 启动 desktop-session.service。3. 看单元结果和日志。
- **预期**：主桌面绑定 a 以后正常启动，a 能进入，b 被拒绝。
- **实际**：启动以退出码 1 结束，提示“图形会话未能启动”。claude-desktop-session.sh 第 40 行写 $HOME/.config/workbench/desktop-password 时报只读文件系统（产品日志过滤把“Read-only”遮成了 [redacted]）。单元的附加属性里有 `InaccessiblePaths=-…/code-server.yaml -…/browser-password -…/desktop-password`。
- **原因（读代码已核对，修复未验证）**：d3e6f7f 的 internal/workbench/account-isolation.sh 第 115 行对所有类型（account、bound、app）都输出这一行，没有像第 105、111 行那样按 bound 区分；而 internal/cage/claude-desktop-session.sh 第 37 到 42 行要用这个文件：没有就在第 40 行生成，第 42 行再读它生成 VNC 密码。
- **用例名和失败次数**：T17.start-bound、T17.running、T17.a-reaches 失败；T17.b-refused、T17.b-bus 因为桌面没起来记为跳过，不算通过。两个环境都是 3/3，三次运行（49888669488、49890367627、49892302346）结果相同。
- **脱敏日志**：共享成果目录 haven-r3/p0/compat/baseline-d3e6f7f/t17-bound-main-desktop-journal-and-unit.txt（sha256 d796e7b8bbd33e277472a102f60bdbb55e3680f05d13116e5957a6b3e9b88427），同目录 README.md 有计数和证据类型。
- **Actions 链接**：https://github.com/rumpelpalmour757-lgtm/claude-haven/actions/runs/49892302346（debian13-kvm 作业 153756517500）。
- **是否影响正常功能**：影响。主桌面一旦绑定账户就用不了。它失败时安全停下，没有波及其他账户。未绑定的主桌面正常（T16 通过）。
- **和 LF-9 修复的关系**：claude/r3-lf9-runtime 很可能带着这个问题。LF-9 的验收要包括“绑定账户的主桌面能启动、本账户能进、别的账户被拒”。LF-9 生命周期矩阵（test/r3-p0-lf9）把桌面会话换成了替身，抓不到这一项，这一项靠兼容测试的 T17 验收。
- **建议模块**：internal/workbench/account-isolation.sh；internal/cage/claude-desktop-session.sh。
- **修复建议（未验证）**：1. bound 类型不屏蔽 desktop-password（这是主桌面自己的密码），account 和 app 类型照旧屏蔽；或者 2. 把主桌面密码挪到单元自己的运行目录，不再放在共享的 $HOME/.config/workbench 下。两种都要保证别的账户桌面仍然拿不到它。
- **等下一版复测的事项**：T17 五项全部重测；同时回归本账户 files.sock、VNC、会话总线、链接、100 次启停，以及 LF-9 矩阵。

### 修复线程的 LF-9 原因分析（v12 参考，不是修复）

本节是本项目修复线程“让 nativecage 能正式使用”写的分析摘要，由统筹转来，供 Code 修 R3-LF-9、R3-LF9-PROC、R3-LF9-BOUND 时参考。它不是修复，也不是测试结果；Duet 没有为它跑新测试。摘要可能有遗漏，以原文为准。

- **原文**：共享成果目录 haven-r3/integrator/2026-12-17-integrator-stop-report-and-lf9.md（修复线程写于 2026-12-17 05:40 台北时间，50 行，sha256 3f5c4d915f248c64f91440177ba571c791c89740ec3f2958c694285e4b48263d）。第 1、2 节是停工状态和已推分支清单，第 3、4 节是下面的分析。
- **停工状态**：修复线程收到 03:15（台北）的分工变更后没有再改产品代码，五个工作目录都没有未推的改动，所以没开 claude/r3-integrator-wip。LF-9、LF9-PROC、LF9-BOUND、LF-3、LF-7 它都没有动过手。
- **原因一（和测试结果一致）**：来宾里所有账户的进程是同一个系统用户。运行目录的 0700 只挡别的用户，挡不住同一个用户，所以隔离只能靠挂载隐藏。
- **原因二（和测试结果一致）**：d3e6f7f 的挂载隐藏在命令启动时列出 /run 下已有的 desktop-* 再逐个盖住（account-confine.py 第 381 行）。之后才启动的桌面只是同一个 tmpfs 里多出的目录项，不是新挂载，挂载传播怎么设都挡不住，早已启动的终端直接看得到。修复线程用这一点解释 LF-9 为什么在晚启动、重启、恢复三种顺序都复现。
- **原因三（和测试结果一致）**：桌面单元没有自己的进程编号空间。同一个用户的进程之间，读 /proc/<pid>/root、cwd、fd、environ 的检查会放行，Yama 只限制附加调试，不限制这类读。这就是 LF9-PROC，和启动顺序无关；终端已经在私有进程编号空间里，所以测到“终端读不到、桌面互相读得到”。
- **原因四（读代码推断，未验证）**：会话总线和 X 可能用抽象套接字。dbus-run-session 默认 unix:tmpdir=/tmp，在较老的 dbus 上落成抽象套接字；X 默认也开抽象套接字。抽象套接字不受挂载和文件权限约束，只受网络空间约束，共享网络的账户之间可以直连；dbus 的 EXTERNAL 认证只看用户编号。Duet 这边的对照：性能兼容测试会话在 Ubuntu 22.04 模拟（dbus 1.12）里看到会话总线是抽象套接字，同一网络空间的别的账户能直连；在 Debian 13 虚拟机（dbus 1.16）里是私有 /tmp 里的路径套接字，直连 0 次（见 R3-LF-9 的 v10 补充）。X 的抽象套接字没有单独测过。
- **原因五（读代码已核对）**：LF9-BOUND 是 ae793f6 的副作用，account-isolation.sh 第 115 行把 desktop-password 一律设为不可访问，主桌面绑定账户后自己也读不到。和本文件 R3-LF9-BOUND 一致。
- **会改变取舍的事实（修复线程读代码得出，Duet 未测）**：产品已经限制每个环境只有一个账号和一个桌面。account_environment.go 的 checkEnvironmentAccounts 在保存和加载时都拒绝第二个账号、第二个桌面和 SwitchPolicy=allow（errEnvironmentShared）；每个独立账号环境有自己的资料目录和自己的 Lima 虚拟机。所以正常流程里两个账号不会同时跑在同一个来宾里，账号之间真正的边界是虚拟机。LF-9 和 LF9-PROC 是测试把两个账号直接放进同一来宾时成立的；这个“一机一号”限制在所有路径上（旧版多账号资料、登录草稿、浏览器环境、应用桌面、恢复）是否都成立，还没有完整测过。这和 R3-LF9-PROC 里“控制器实际会不会让两个账户共用一个来宾，仍请 Code 确认”是同一个问题。
- **方案 A，每个账户的桌面和终端用自己的系统用户**：内核按用户编号拦，后建目录、/proc、调试、信号、dbus 认证一并解决，LF-9、LF9-PROC、HIST-F4 都覆盖；抽象套接字仍要关掉或放进独立网络空间。代价最大：账户资料要按用户重新归属和迁移，要改来宾镜像、sudoers、桌面单元的 User= 和主机共享目录的用户映射，回归面最大。
- **方案 B，root 建、只有本账户组（复用 d3e6f7f 的 wbacct-<id> 组）能进的上层目录**：运行目录、出口套接字、开链接套接字、每账户 /tmp 都放进去。父目录的权限一开始就在，不靠启动时的快照，所以挡得住后建目录；经 /proc/<pid>/root 进入时按访问者的组检查，也挡得住。挡不住 /proc/<pid>/fd 和 environ，所以还要给桌面私有进程编号空间：systemd 的 PrivatePIDs= 要 257 以上（来宾里只有 Debian 13 有），否则在单元的 ExecStart 里用 unshare --pid --mount-proc 启动会话。另外，文件通道的对端检查要放在根进程编号空间里跑或改用 cgroup 判断，否则看不到控制器的连接；会话总线改成这个目录里的路径套接字（unix:dir= 或 unix:path=），X 关掉抽象套接字。信号和调试仍是同用户问题，要核实来宾的 kernel.yama.ptrace_scope。代价中等，在现有架构内完成，不迁移账户资料。
- **方案 C，在 VNC、总线等通道上核对连接方的账户标记**：单项最便宜，但文件本身仍然可读（密码文件、Xauthority 读走后能在别处用），X、音频、剪贴板、code-server 等每个通道都要各补一遍；按 SO_PEERCRED 的 pid 去读 /proc 有 pid 复用竞争。只适合作补充，不适合作主修。
- **修复线程的建议**：1. 当前 P0 用方案 B 加桌面私有进程编号空间，同时修 LF9-BOUND。2. 同等优先级：把“一机一号”做成所有路径都失败即拒绝，补测试，并把旧的其他账户资料移出来宾可见的主目录；修复线程认为这条才是账号之间的主要保证。3. 方案 A 留作长期方案，只在产品以后重新允许同一虚拟机跑多个账号时再做。4. 方案 C 只作补充。
- **未验证的判断（修复线程自己标的）**：抽象套接字、方案 B 下 /proc/<pid>/fd 仍可读、来宾的 ptrace_scope 设置，这三点是读代码和内核规则得出的，没有在真实来宾里验证。修复线程请测试会话在修复后的真 systemd 来宾里一起复测。
- **和 Duet 验收的关系**：不管 Code 选哪个方案，修复提交都在新的临时副本里重跑 LF-9 生命周期矩阵（test/r3-p0-lf9）、/proc 探测（test/r3-p0-proc）和 T17（test/r3-p0-compat）：别的账户格必须全为 0，本账户功能不能变差，绑定账户的主桌面要能启动。现有矩阵和 /proc 探测查的是 /proc/<pid>/root 和 environ，没有单独探测 /proc/<pid>/fd；修复提交到了以后，Duet 会在矩阵里补这一项再跑。“一机一号”是否在所有路径上失败即拒绝，目前不在双 P0 的测试范围里，要不要测请统筹定。

### 一机一号：第二个账号进入同一环境的各条入口（v13 新交，P0-2 新范围）

上一节末尾问“一机一号”要不要测，统筹在 2026-12-17 05:31（台北时间）批准加进 P0-2 的测试范围。Duet 在修复前版本 d3e6f7f 上把可能让第二个账号进入同一环境的入口走了一遍：新任务、新开终端、桌面启动和恢复、登录目录换人、删除账号再加回、两个登录并行，外加账号浏览器和旧版多账号资料。

- **平台**：本机 Linux 容器，单元和模拟。Go 测试直接调用产品函数和 HTTP 处理器，只用虚构账号和临时目录；来宾端换成只记录命令、不执行命令的替身 ssh。没有云端运行，没有真虚拟机；Windows 有意排除（文件头 `//go:build !windows`，不是失败也不是通过），macOS 没跑。
- **产品提交**：d3e6f7f5f0eb4d7831a836f415ed587068993f33（修复前）。
- **测试提交**：test/r3-p0-lf9 30c1894038919dc16aedaf78c6118dc3d72a1713（tests/r3-one-env/r3_one_env_test.go.txt，SHA-256 e32e2e1a84a60119132192de27036c4261afa238e325823825df61897a796618），说明在 5752c1fb1e1875b1d2fe96573646f7bd1f868b2a 的 tests/r3-one-env/README.md。运行 `tests/r3-one-env/run.sh <产品提交> <输出目录>`：它在新的临时副本里只放进这一个测试文件，跑 `go test ./internal/workbench/ -run '^TestR3OneEnv' -count=1 -v`，再用竞态检测跑并行登录两项，跑完删掉副本。
- **结果**：子测试 33 个，19 通过、11 失败、3 跳过（跳过不算通过）；竞态检测 2 个子测试都通过，数据竞争 0。2026-12-16 22:19 至 22:20 UTC。
- **脱敏日志**：共享成果目录 haven-r3/p0/one-env/baseline-d3e6f7f/（go-test.log、go-test-race.log、counts.txt、versions.txt，SHA256SUMS 已核对）。日志里只有虚构账号和临时路径。Actions 链接：无，本机模拟。
- **按设计拒绝了的（19 项通过）**：带别的身份恢复终端会话；终端里登录了别的身份时账号面板说明原因；Code 登录别的身份被拒并丢弃登录目录；未绑定的命令行会话发现别的登录后停下并提示；第二个 Desktop 的三种请求都返回 409；恢复默认 Desktop 在来宾动作前就拒绝；主人桌面在别的 Code 登录下启动被拒；未知桌面编号返回 404；已绑定的默认桌面遇到别的默认登录被拒；目录接口发现桌面里登录了别的身份，返回 502 并停下桌面；会话换号和调度策略四个接口都是 409；调度允许和交接组都是 409；主人已在时面板再登一个账号返回 400；删除后同一身份重新加回成功；删除后别的身份经 Code 登录和默认发现都被拒；两个 Code 登录并行、面板和 Code 并行（只测了面板先完成的顺序）；旧版多账号资料被隔离。拒绝时的提示是“此环境已绑定其他 Claude 身份……”或“每个环境只能使用一个账号和一个 Desktop……”。
- **失败的 11 项**：2 项和 R3-7-NOID 重合（新任务入口、手机新任务），1 项是同一原因的第三个入口（主机 cage 命令行），都写在 R3-7-NOID 的“v13 补”。其余 8 项分成下面 5 条：R3-ONEENV-CCS 1 项、MRESUME 1 项、LOCKOUT 2 项、DESK 2 项、MSG 2 项。
- **跳过的 3 项（要在来宾里测）**：被拒身份的登录目录里有 oauthAccount 时，来宾端 claude-account.py 会不会真的删掉；桌面里登录了别的身份后，VNC、输入和剪贴板转发；插件应用桌面（按设计不带账号）里能不能登录 Claude。
- **这套测试测不到的**：来宾端按 ACCOUNT_SUBJECT 比对身份；真 Claude Desktop 登录；真实并发的命令行进程；面板和 Code 并行时 Code 先完成的顺序。

#### R3-ONEENV-CCS 启动命令是 ccs 时，固定了主人的环境里新任务不带身份（v13 新交）

- **问题编号**：R3-ONEENV-CCS。P1（Duet 初定）：ccs 用自己的配置，配置里如果是别的 Claude 身份，任务就以那个身份在这个环境里跑，绕过一机一号。固定了主人的环境里要不要允许 ccs，请 Code 判断。
- **平台、产品、测试、日志、Actions**：同本节开头。
- **用例和失败次数**：1-new-task/ccs-launcher-owner-enrolled，1/1 失败。
- **最短复现**：1. 环境固定给主人，主人账号还在、参与调度。2. 把 Claude 终端启动命令设成 `ccs work`。3. 新开一个任务，不指定账号。
- **预期**：拒绝并说明原因，或者绑定主人的身份（带 ACCOUNT_SUBJECT 交给客体端比对）。
- **实际**：返回 200，任务启动，账号编号为空，启动命令里没有 ACCOUNT_SUBJECT。
- **原因（读代码已核对，修复未验证）**：terminal_service.go 第 568 到 575 行 selectTerminalClaudeAccount 遇到 `ccs <名字>` 直接返回空选择（ccs 用自己的配置），不看环境是否已固定给某个身份。
- **是否影响正常功能**：如果直接拒绝 ccs，用 ccs 的人在独立账号环境里就不能用它了；要么拒绝并说明，要么只在 ccs 配置的身份和主人一致时放行。
- **建议模块**：internal/workbench/terminal_service.go。
- **修复建议（未验证）**：环境已固定时，ccs 也要走身份比对：拒绝并提示只能用环境主人的账号，或者让客体端在 ccs 启动前核对登录身份。
- **等下一版复测的事项**：同一用例；再加对照：没有固定主人的普通环境里 ccs 仍能正常用。
- **未测项**：来宾端 ccs 实际读哪份配置、以谁的身份运行。

#### R3-ONEENV-MRESUME 手机恢复带别的身份的旧会话记录时，不做终端那样的恢复检查（v13 新交）

- **问题编号**：R3-ONEENV-MRESUME。P1（Duet 初定）：恢复后的启动命令带的是别的身份，来宾登录目录如果正是那个身份，就以它运行；前提是有一条环境固定之前留下的旧手机会话记录。
- **平台、产品、测试、日志、Actions**：同本节开头。
- **用例和失败次数**：1-new-task/mobile-resume-record-with-foreign-subject，1/1 失败。对照 1-new-task/terminal-resume-record-with-foreign-subject（同样的记录从终端恢复）按设计拒绝，通过。
- **最短复现**：1. 环境固定给主人。2. 有一条固定之前保存的手机会话记录，启动命令 claude，账号是默认目录下另一个身份。3. 从手机恢复这条会话。
- **预期**：和终端恢复一样拒绝，提示“此环境已绑定其他 Claude 身份……”。
- **实际**：checkEnvironmentResume 对这条记录报“此环境已绑定其他 Claude 身份，请在「独立账号环境」打开对应环境”，但 prepareMobileLaunch 不报错，启动命令是 `env ACCOUNT_SUBJECT=<另一个身份> /usr/local/libexec/claude-account run default`。
- **原因（读代码已核对，修复未验证）**：mobile_cli.go 第 104 行直接用记录里的账号，第 121 到 123 行只核对启动命令没变，手机这条路径不调用 checkEnvironmentResume；终端恢复在 terminal_service.go 第 372 行调用了它。
- **是否影响正常功能**：修复后，主人本人的旧手机会话要仍能恢复。
- **建议模块**：internal/workbench/mobile_cli.go。
- **修复建议（未验证）**：prepareMobileLaunch 在用记录里的账号之前也调用 checkEnvironmentResume。
- **等下一版复测的事项**：同一用例；再加对照：主人本人的旧手机会话能恢复。
- **未测项**：来宾端拿到别的 ACCOUNT_SUBJECT 后实际怎么做；实际环境里这类旧记录有多少。

#### R3-ONEENV-LOCKOUT 账号面板登录了别的身份被拒后，环境主人自己也登不回来（v13 新交）

- **问题编号**：R3-ONEENV-LOCKOUT。P1（Duet 判定）：不跨账户，被拒的身份没能用起来；但正常功能被挡住，界面上没有出路。
- **平台、产品、测试、日志、Actions**：同本节开头。
- **用例和失败次数**：5-readd/different-identity-after-delete-panel-login 1/1 失败；5-readd/owner-relogin-after-refused-foreign-panel-login 1/1 失败。对照：同样流程改走 Code 登录（5-readd/different-identity-after-delete-code-login）按设计拒绝并丢弃登录目录，通过。
- **最短复现**：1. 环境固定给主人，删除主人的账号。2. 在账号面板发起登录，登录成另一个身份。3. 看面板提示和账号列表。4. 再让主人从面板登录，或在 Code 终端登录。5. 在面板上取消。
- **预期**：第 2 步拒绝并说明“此环境已绑定其他 Claude 身份”，丢弃被拒身份的登录目录，不留待定登录；之后主人能正常登回来。
- **实际**：
  - 第 3 步：提示是笼统的“未能确认 Claude 登录状态，请重新检查账号”；被拒身份的登录目录没丢弃；它作为待定登录留着。
  - 第 4 步：主人从面板登录返回 400“此环境已绑定其他 Claude 身份……”（选账号时又去探那条旧的待定登录）；主人从 Code 终端登录被拒，提示“每个环境只能使用一个账号和一个 Desktop……”（要保存主人账号时那条旧的待定登录还在，1 个账号加 1 条待定登录不符合一机一号的判定）。
  - 第 5 步：取消返回 200，但待定登录还在。主人在界面上没有出路。
- **原因（读代码已核对，修复未验证）**：claude_accounts_http.go 第 478 到 490 行没有把身份不符换成具体提示，只给笼统提示；第 615 到 617 行 checkEnvironmentSubject 报身份不符后直接出错返回，第 599 到 603 行只在没出错时丢弃登录目录，所以目录不丢、待定登录也不清；claude_accounts.go 第 493 到 500 行 selectClaudeAccount 会重新探那条待定登录；account_environment.go 第 106 到 113 行 singleEnvironmentSlot 不允许“1 个账号加 1 条待定登录”，旧的待定登录不清，主人的账号就存不进去；claude_accounts_http.go 第 195 到 197 行（cancelClaudeDraft）取消时在账号列表里找不到这条待定登录，就直接返回成功，不清它。
- **是否影响正常功能**：影响，环境主人被锁在外面。
- **建议模块**：internal/workbench/claude_accounts_http.go、claude_accounts.go、account_environment.go。
- **修复建议（未验证）**：面板登录遇到身份不符时，和 Code 登录一样给具体提示、丢弃登录目录、清掉待定登录；取消要能清掉任何待定登录。
- **等下一版复测的事项**：两个用例；再加对照：之后主人从面板和从 Code 终端各能登回一次。
- **未测项**：来宾端是否真的删掉被拒身份的凭据（见本节开头的跳过项）。

#### R3-ONEENV-DESK 未绑定的默认桌面启动前不核对环境主人；监视器停下桌面后不告诉用户（v13 新交）

- **问题编号**：R3-ONEENV-DESK。P2（Duet 初定）：之后目录接口和监视器会发现并停下，但在那之前桌面已用别的身份起来；停下后用户看不到原因。
- **平台、产品、测试、日志、Actions**：同本节开头。
- **用例和失败次数**：3-desktop/default-desktop-unbound-foreign-default-login 1/1 失败；3-desktop/watcher-detects-foreign-signin-user-told 1/1 失败。对照：默认桌面已绑定时同样情况被拒（3-desktop/default-desktop-bound-foreign-default-login），目录接口返回 502 并停下桌面（3-desktop/catalog-detects-foreign-desktop-signin），都通过。
- **最短复现**：A. 1. 环境固定给主人，主人没绑定默认桌面。2. 默认登录目录换成另一个身份。3. 启动默认桌面。B. 1. 桌面里登录了别的身份。2. 等监视器检查一次。3. 看目录接口和账号面板。
- **预期**：A 启动前拒绝并说明；B 停下桌面，并在界面上说明原因。
- **实际**：A 启动范围只是删掉账户单元配置（`sudo rm -f -- …/40-account.conf …/account-scope`），没有核对，也不报错；B 桌面被停下，但目录接口和账号面板都返回 200，看不到任何说明。
- **原因（读代码，修复未验证）**：desktop_registry.go 第 736 到 742 行没有桌面主人时直接返回，不核对默认登录的身份；desktop_watch.go 第 73 行 inspectDesktops 出错时把错误丢掉，没留给界面。
- **是否影响正常功能**：A 修好后，主人本人登录时未绑定的默认桌面要仍能启动（兼容测试的 T16）。
- **建议模块**：internal/workbench/desktop_registry.go、desktop_watch.go。
- **修复建议（未验证）**：环境已固定时，未绑定的默认桌面启动前也核对默认登录的身份；监视器停桌面时把原因留给目录接口或账号面板。
- **等下一版复测的事项**：两个用例；再加对照：主人本人登录时，未绑定的默认桌面正常启动。
- **未测项**：真 Claude Desktop；VNC、输入和剪贴板转发（本节开头的跳过项）。

#### R3-ONEENV-MSG 两处拒绝的提示没说出原因（v13 新交）

- **问题编号**：R3-ONEENV-MSG。P3：只是提示，拒绝本身是对的。
- **平台、产品、测试、日志、Actions**：同本节开头。
- **用例和失败次数**：
  - 2-new-terminal/shell-foreign-login-new-task-refused-with-reason，1/1 失败：终端里登录了别的身份后，新任务按设计被拒（400），但提示是“暂无可分配的 Claude 账号。请在账号面板检查登录、参与状态和额度重置时间”，没说是因为环境已绑定别的身份；同一时刻账号面板的检测结果说得对。位置：claude_accounts.go 第 589 到 595、641 到 649 行附近。
  - 7-other/account-browser-foreign-or-empty-id，1/1 失败：用另一个账号编号建账号浏览器被拒（400），提示是“请使用独立账号和账号出口创建浏览器”，没说一个环境只能用一个账号。位置：account_browser.go 第 80 行。不带账号编号、只带名称的两种请求都按设计返回 409，提示正确。
- **是否影响正常功能**：不影响。
- **修复建议（未验证）**：改用“此环境已绑定其他 Claude 身份……”或“每个环境只能使用一个账号和一个 Desktop……”。
- **等下一版复测的事项**：这两个用例。

### P1

#### R3-LOG-1 8bf07d9：跨日或已写满的 events.jsonl 被占用时，占用期间的新日志全部丢失

- **版本**：claude/r3-startup-stability 8bf07d91ae7cff825bdfbc40a717944bf9bdb7af。
- **环境**：云端真实占用，Windows Server 2022 和 2025（另一个进程不带 FILE_SHARE_DELETE 打开文件）。另在云端 Ubuntu 24.04 用 chattr +i 模拟占用（不是真实占用）。
- **已验证没问题的部分**：过期日志和跨日日志被占用时，服务都能正常启动和退出，用时 0.2 到 0.4 秒；Code 自己的 3 个测试通过；同一天的日志被占用时追加正常。
- **最短复现**：写一条日志；把 events.jsonl 的修改时间改成昨天；用另一个进程打开它（不带 FILE_SHARE_DELETE）；再写 5 条；解除占用；查看文件内容。另一条路径：日志写满 5 MiB 后被占用，再写 5 条。
- **预期与实际**：预期占用期间新日志不丢，至少保留下来并给出提示。实际 5 条全丢，连“服务启动/停止”和“跳过清理”这条警告本身也丢了；写日志接口只返回写入失败，读取日志信息时也看不出异常。解除占用后能自动恢复，昨天的日志正常改名，总量 298 B，没超上限，但占用期间那 5 条找不回来。写满后被占用的路径同样 5 条全丢。Linux 的 chattr 模拟下同样丢失，而且同一天的追加和导出也会失败；Code 的这组测试在 Linux 上直接跳过。
- **证据摘要**：`rename <logs>\events.jsonl …: The process cannot access the file because it is being used by another process.`，出错位置 store.go 第 385 行。
- **测试分支和提交号**：test/r3-startup-logs 1340e0809041f7e1ac5a3c155feab984c54acae5，运行 49847422565。
- **修复建议（未验证）**：改名失败时继续追加到原文件（Windows 上同一天的文件被占用时追加是成功的），或者改写到一个带时间戳的新文件，并在日志信息里标出异常状态。复核反馈第一节也要求明确降级提示和解除占用后的自动恢复，避免丢掉新日志或突破容量。
- **三项验收（v2，同一程序和测试提交，运行 49847422565）**：
  - 能否启动：通过。Windows Server 2022 和 2025 真实占用 0.2 到 0.4 秒；Ubuntu 24.04 用 chattr +i 模拟锁定，约 80 毫秒；macOS 15 用 chflags uchg 模拟锁定（相当于 Finder 里的“已锁定”），Apple 芯片 88 毫秒、Intel 388 毫秒。
  - 占用期间不漏记：失败。三个平台跨日和写满两条路径都是 5 条全丢；Ubuntu 和 macOS 连同一天的日志也写不进，启动时的“服务启动/停止”记录也丢。
  - 释放后恢复：通过。新日志写入并自动轮转，298 B，在容量内。
  - 用例数：Windows 9 个，6 通过 3 失败；Ubuntu 2 通过 4 失败 3 跳过；macOS 5 通过 4 失败。
  - macOS 和 Ubuntu 测的是“文件被锁定”，比 Windows 的“被另一个进程占用”条件更严，不能直接等同。macOS 上别的程序打开文件并不会挡住改名，没有直接对应。
- **未测项**：Windows 11、Apple 芯片 Mac、Intel Mac 真机。（v1 写的 macOS 云端作业已跑完，结果见上。）

#### R3-RLY-1 56265a5（含 bb1f9eb）：一轮恢复进行中另一条连接断开，这条连接再也不会恢复

- **版本**：claude/r3-resume-recovery 56265a5eb2bb2a2a8f7a3b982418b8720a178abe（含 bb1f9eb5ab66bb0e4459e4d8fb412f31350d804d）。
- **环境**：云端模拟（本地 Linux，模拟来宾，假 ssh）。
- **最短复现**：一轮恢复正在启动某条连接时，让另一条连接断开，而且这一轮已经检查过这条连接。监视每秒跑一轮，等 25 秒。
- **预期与实际**：预期断开的连接在下一轮被恢复。实际 3 次 3 次都再也没有恢复，25 秒后仍没有连接。实际影响：睡眠唤醒或切换网络时各条连接断开有先有后，部分环境会一直没有 DNS 和网络，直到它再断一次、重新附着，或者用户重新打开。
- **证据摘要**：原因是一轮运行期间新来的恢复请求，会在这一轮结束时被清掉（wanted 被设成 false，或设成 failed>0）。
- **已验证没问题的部分（模拟）**：随机顺序测试种子 1 到 4 都通过：恢复的连接都走所属账户当前的节点，没有给闲置或无主的环境建连接，也没有重复连接。
- **测试分支和提交号**：test/r3-relay-restore dd174c165dee34af245be81e442db322e260d4d5，云端运行 49852021438（ubuntu-24.04、macos-15）。
- **v2 补充**：云端 ubuntu-24.04 1/1 也复现，本地 3/3 加云端 1/1，共 4/4。macos-15 云端作业当时在排队，未测。
- **修复建议（未验证）**：加一个请求计数，或者加一个“运行期间又来了请求”的标记；一轮结束时如果有新请求，就保留 wanted 再跑一轮。
- **未测的风险**：恢复成功后退避时间仍然翻倍（v2 已实测，单列为 R3-RLY-2）；来宾里的旧连接可能还占着 53 和 15301 端口，导致新连接握手失败；真实 VM、真实睡眠、Windows 的桥接路径都没覆盖；复核反馈第二节要求的“重连后任务进度连续、没有漏做或重复执行”在真实后台任务上没测。

#### R3-RLY-2 56265a5：连接接连断开时，恢复等待一路翻倍，从 5 秒涨到 65 秒（v2 新交）

- **版本**：claude/r3-resume-recovery 56265a5eb2bb2a2a8f7a3b982418b8720a178abe（含 bb1f9eb5ab66bb0e4459e4d8fb412f31350d804d）。
- **环境**：云端模拟（ubuntu-24.04 托管机器，假 ssh 来宾）。
- **最短复现**：跑 test/r3-relay-restore 的随机顺序测试，种子 3 和 4（10 步，其中同一条连接接连断开几次），记录每次从断开到恢复的时间。
- **预期与实际**：预期每次断开都在几秒内恢复。实际恢复用时依次为 5、10、20、35、65 秒。原因（读代码推测）：每轮恢复成功后等待时间照样翻倍，只有 60 秒内没有新尝试才归零。影响（推测）：睡眠唤醒或网络来回切换时，环境会有一分钟以上没有网络。
- **测试分支和提交号**：test/r3-relay-restore dd174c165dee34af245be81e442db322e260d4d5，云端运行 49852021438。
- **修复建议（未验证）**：恢复成功后把等待时间归零，只在连续失败时翻倍，并设较低的上限。
- **未测项**：macOS 云端（当时在排队）；真实 VM、真实睡眠、Windows 桥接路径。

#### R3-7-SEEDS #7 登录检查三个可重放场景（v2 正式内容，原“待补”）

- **版本**：程序 5e531deb10578b24c197db1633a593fdfacdf45e 和目标分支头 8c552b1a10fd3d20bd894a5322255b8cd3133def。Code 的修复还没有。
- **环境**：云端模拟（访客系统、登录目录、身份探测都是测试替身）。本地指云端容器里的 Linux，在干净的网络命名空间里运行；云端指 GitHub 托管机器。
- **结论先说**：复现的是模拟状态错误，不足以认定真实串号。三个样例里账户列表没有出现 B，账户绑定和固定身份文件没变，任务没有以 B 的身份启动，没有串账户或数据丢失。问题是“谁可用、会话停不停”的状态写错了。
- **步骤用语**：`login A|B` 把环境里的 Claude 登录改成 A 或 B（只有 B 是真实身份冲突）；`check cN start|release` 发起一次登录检查，start 在发起时读，release 在返回时读；`release cN` 让该检查返回；`reconnect` 终端断开重连；`switch` 换终端；`lock`、`unlock` 锁屏和解锁；`settle` 最后一次检查，读当时真实的登录。
- **20261662（未验证绑定）**：最短 8 步：`check c1 release` → `reconnect` → `check c2 start` → `release c2` → `login B` → `release c1` → `login A` → `settle`。只有 5e531de 失败：A 变成“已变更”不可选，会话停止，新任务（指定账号和自动分配）都被拒，提示“所选 Claude 账号需要重新登录”。8c552b1 上 A 可用，但会话仍被停（见 R3-7d）。注意：这个样例单独不能证明“旧结果覆盖新结果”，因为 c1 在第 6 步返回时才读，当时登录确实是 B。干净的证据是确定性用例 TestR3LateLoginCheckDoesNotOverwriteNewerConfirmation：5e531de 8/8 失败，8c552b1 8/8 通过。
- **20261217（已验证绑定，真实身份冲突）**：最短 3 步：`login B`（在旧连接上）→ `reconnect` → `settle`。两个版本都失败：会话停止并提示“这个账号的登录已在其他终端更改……”，但 A 仍显示可用、可选；重新打开原对话、指定 A 新建、自动分配（主账户类）都把任务交给 A，预期身份 A。访客启动器看到登录目录是 B，拒绝启动：“此项目未使用所选 Claude 订阅。请检查项目配置和账号登录状态。”所以不会以 B 的身份运行，但用户能反复在 A 上新建任务，每次被拒。这就是 R3-7b，P1 级状态错误。
- **20261300（已验证绑定）**：最短 8 步：`lock` → `login B` → `unlock` → `check c7 release` → `reconnect` → `release c7` → `login A` → `settle`。只有 5e531de 失败：最新检查已确认 A，A 仍是“已变更”不可选，新任务被拒。8c552b1 正常。这是 R3-7c，可能是“已变更后必须人工重新登录”的设计取舍，请 Code 确认。
- **对照组**：三个样例各去掉“换回 A”那一步，最后登录是 B，必须停会话、不能串号。两个版本都通过。
- **证据摘要**：本地 5e531de 样例重放（3 个样例 × 原始和最短顺序 × 主账户和独立环境两类）12/12 失败，对照 6/6 通过；8c552b1 重放 4 失败（20261217 全部）、8 通过，对照 6/6 通过。重复 20 轮不变，竞态检测 3 轮无数据竞争，访客启动器测试两个版本 3/3 通过。云端运行 49858717042（测试 1f845064be98139bb24ad9bb96d41daff797abb0，只测 5e531de）：ubuntu-24.04 和 windows-2025 都是 12/12 失败、对照 6/6 通过，与本地一致；Windows 上竞态和启动器测试跳过。完整表格（界面状态、账户绑定、任务归属分开记录）和脱敏日志在共享成果目录 haven-r3/pr7/seeds-handoff.md 和 login-checks/seeds/logs/。
- **测试分支和提交号**：test/r3-pr7-stale-login-check。样例来源 7561b0cd7c75750028234a667b7902f9cfb32e99；固定顺序重放 9c6c97a0944e65f611083a9f68904058ecc897cd；只改工作流 1f845064be98139bb24ad9bb96d41daff797abb0。测试文件 SHA-256：internal/workbench/r3_stale_login_seeds_test.go 4198556bdfffd2453b81a04321ec6e99e1ee2bfeef0d2aadf079f6c23dac83b8，internal/workbench/r3_stale_login_property_test.go 9ad92f9f1681eaf5a771a08d6e1118dafe9e3c09f761ee34b84395bde43b75b2，internal/cage/r3-stale-login-launch.test.py 347b7beb074b5b9fc431e1cecab36376a52cab6beff07766fdec54dafed145c6。在 8c552b1 或修复版上重放时，把这三个文件复制到对应位置即可。
- **怎么跑**：

  ```
  go test ./internal/workbench/ -run '^TestR3SeedReplay$' -count=1 -v
  go test ./internal/workbench/ -run '^TestR3SeedReplay$/^20261217$/^shortest$/^environment$' -count=1 -v
  go test ./internal/workbench/ -run '^TestR3SeedReplayControl$' -count=1 -v
  python3 internal/cage/r3-stale-login-launch.test.py -v
  ```

  失败时设 `HAVEN_R3_PR7_FAILURE_DIR=<目录>` 会写出完整 JSON 样本。仓库需要 internal/workbench/web/index.html 占位文件才能编译。
- **修复建议（未验证）**：R3-7b：会话因真实冲突停止时，同时把 A 标成不可选、不可分配，直到新检查重新确认 A。R3-7c：先确认是否有意。
- **未测项**：真机全部；macOS 这次没跑三个样例；8c552b1 只在本地跑过；真实冲突时其他对话的终端会不会也被停（测试只给当前对话跑检查）。

#### R3-7d 未核实身份的账户重连或换终端后，读到 A 的检查仍会停掉会话（v2 新交，待确认）

- **版本**：5e531de 和 8c552b1 都出现。
- **环境**：云端模拟（同 R3-7-SEEDS）。
- **现象**：未验证绑定下，只要发生过重连或换终端，之后一次检查即使读到 A，也会以“登录已在其他终端更改”停止会话，虽然登录没变。不重连就不停；重连后再登录 A 也不停。20261662 的 c2 就是这种情况。
- **取决于**：模拟里“重连后登录提示仍记旧连接为所有者”这个假设（检查因此走“非原连接”路径）。
- **请 Code**：对照真实实现确认这个假设是否成立。成立的话，未验证的账户断网重连后会被误停。
- **测试分支和提交号**：同 R3-7-SEEDS。
- **未测项**：真机。

#### F-N1 7bbe10b：浏览器环境改出口被拒或保存失败时，已打开环境的出口其实已断

- **版本**：claude/r3-account-network 7bbe10bc571fef2539b32fc22a303a8ae3adae64。旧版 c10beda 失败的 11 个模拟用例在这个版本上本地和云端 Linux 都已通过，重复 50 次和竞态 10 轮无失败。
- **环境**：云端模拟（本地 Linux 容器，云端 Linux 和 Windows 托管机器结果一致）。
- **最短复现**：1. 环境运行中，浏览器环境 P 出口设为 X，打开 P（中继在 X 上运行）。2a. 让访客的 `ip netns del` 失败，然后把 P 的出口清空；或者 2b. 让配置目录写入失败，然后把 P 的出口改成 Y 或清空。
- **预期与实际**：预期请求失败，配置仍是 X，已打开的 P 继续走 X。实际 2a 返回 409“无法移除该浏览器环境的专属网络，暂未更改出口”，配置仍是 X、命名空间还在，但 P 的中继已停；2b 返回 400，配置仍是 X，但 P 的中继已停，清空时命名空间也被删。P 要重新打开才能恢复。模拟中流量没有改走其他出口，是断开而不是串到共享出口。账号和待登录账号遇到同样故障时都正常，另一账户不受影响。
- **证据摘要**：属性测试本地 60 个随机序列中 45 个、云端 Linux 200 个中 150 个违反“改出口失败时已打开的浏览器环境不断网”，首个种子 20261217 第 12 步。其余 6 条性质（只走配置的出口、不串账户、失败时设置文件不变、能恢复等）全部 0 违反。
- **测试分支和提交号**：test/r3-pr7-net-faults 1532d40804c8326c292dd0487c91a5bc25b5b3c5。复现：`go test ./internal/workbench/ -run '^TestR3Net(CleanupRefusedBrowserProfileExit|SaveFailureBrowserProfile)$' -count=1 -v`；重放种子：`HAVEN_R3_NET_SEED=20261217 HAVEN_R3_NET_RUNS=1 go test ./internal/workbench/ -run '^TestR3NetProperty' -count=1 -v`。
- **修复建议（未验证）**：读代码的推测：dropAccountNetwork 先删除并取消中继，再请求访客删除命名空间；updateBrowserProfile 在保存前先停中继和清理，而且不要求浏览器已关闭。账号和待登录账号同样的顺序不出问题，是因为它们要求没有进程、桌面已关。可考虑先确认清理和保存都成功再停中继，或失败时把中继恢复到原出口。
- **未测项**：macOS 云端作业当时还在跑或排队。

#### R3-LF-3 旧虚拟机里账户终端的链接全部失败，没有升级提示（已交；c40aae8 仍未修）

此前已转给 Code（实为修复线程负责，见“分工更正”）。

- **复测（v2）**：版本、环境和测试提交同 R3-LF-1。c40aae8 上旧虚拟机所有终端链接仍是 0 次打开，只显示英文 sudo 报错，没有升级提示；升级过渡期（5e531de 的浏览器服务加新版终端）一样；8b503ff 相同。判为未修。
- **证据摘要**：links-c40aae8-old-Aa.jsonl、links-c40aae8-old-Ab.jsonl，links-mixed-5e531de-service-c40aae8-terminal-Ab.jsonl a8effa270036a8ab1c4128a337679545a407b2d20acfc0e468983a627e21d46a。
- **修复建议（未验证）**：guest-open.sh 在没有 /run/workbench-browser 时不再走 sudo，直接打印一句中文提示，例如“这台虚拟机需要升级后才能从终端打开链接”，并以非零退出码结束。
- **未测项**：真虚拟机。

#### R3-LF-5 5e531de：别的账户的出口终端仍能连上桌面 A 的会话总线

- **版本**：5e531deb10578b24c197db1633a593fdfacdf45e（含 #11 claude/m6-account-namespace-mask 8f409362d667d81756d7e8c34440e681ff675e9a）。修复前 8c552b1a10fd3d20bd894a5322255b8cd3133def 同样可连。
- **环境**：云端模拟（一次性 Linux 容器，真实网络命名空间，版本自己的终端外壳，专用测试用户 uid 30033；没有起 Haven 虚拟机）。
- **最短复现**：用版本自己的出口终端外壳在账户 B 的命名空间里起一个进程，对 `/run/desktop-<A>/bus`、`/run/desktop-<A>/files.sock`、`/run/desktop-session/bus` 依次做 AF_UNIX connect。
- **预期与实际**：预期别的账户的终端连不上桌面 A 的会话总线（和 M6 屏蔽用户总线、docker、podman 一样）。实际三个套接字都能连上。M6 自己要屏蔽的项都屏蔽了：NoNewPrivileges=1、sudo 被挡、nsenter 被挡、docker 和 podman 套接字、用户总线、用户服务管理器都换成了 /dev/null，/run/account-routes 是空的 tmpfs。
- **证据摘要**：探测结果 `/run/desktop-aaaa…/bus=socket,connect=ok`、`/run/desktop-session/bus=socket,connect=ok`（evidence/m6-probe-20261216.jsonl，sha256 33a275205d4bd6eee0841e817cb9bab9823afaded0abc43c79457add04945bca，在共享成果目录 haven-r3/links-files 下）。说明：测试里的总线是监听替身（权限 0666），不是真 dbus-daemon。真实来宾里 desktop-session 的 RuntimeDirectoryMode 是 0700，但所有账户都以同一个系统用户运行，0700 和 dbus 按 uid 的认证都分不开账户，这是读代码的推测，没有实测。
- **测试分支和提交号**：test/r3-links-files-duet 6dc901a56f59796457eb6ef0e48372a5f9e3df5c，`tests/r3-links-files/run-m6.sh` 和 `m6-probe.sh`。
- **修复建议（未验证）**：在出口终端的屏蔽清单里加上 /run/desktop-* 和 /run/desktop-session（只给本账户自己的桌面留口），或者和 R3-LF-2 一起用同一套归属判断。若证实能借总线让桌面 A 替终端打开链接或执行操作，建议升为 P0。
- **c40aae8 复测（v2）**：桌面先启动、终端后启动时，别的账户终端已经看不到 /run/desktop-<A>，总线连不上，这部分判为已修好（云端模拟）。桌面晚于终端启动时仍能连上，同一文件夹里的密码文件也能读，单列为 R3-LF-9（P0）。
- **未测项**：会话总线上实际能做什么（例如让桌面替终端打开链接），需要真实桌面和门户服务；真实来宾里的套接字权限。

#### R3-LF-6 旧虚拟机里共用终端的元数据地址 http 仍能经 18500 控制口打开

- **版本**：5e531deb10578b24c197db1633a593fdfacdf45e（含 #6 claude/m1-open-socket-url 4fc81bdcf3e21d3e0da97eea158a14e9df4a165e）。
- **环境**：云端模拟（真实网络命名空间，浏览器窗口由记录替身代替，open.sock 处理函数是被测版本原样代码）。旧虚拟机指来宾里没有 open.sock，例如升级后浏览器服务没重启。
- **最短复现**：来宾没有 /run/workbench-browser/open.sock；在共用终端里对元数据地址（http）调用 xdg-open。
- **预期与实际**：预期和新虚拟机一样被拦下。实际在共用窗口里打开了 1 次。新虚拟机经 open.sock 的路径已拦截；18500 控制口上没有 openerRequestRoute 检查，所以 #6 的拦截只覆盖 open.sock。
- **证据摘要**：链接矩阵 116 行，两轮逐行一致（evidence/links-matrix-20261216.jsonl 和 -run2.jsonl，后者 sha256 f4da92c181f63c76697888ecf9b8556dbd685930b4401ffe4cf8169a804c6b22），对应场景“共用终端打开元数据地址 http”：5e531de 旧虚拟机 0/1 共用窗口。
- **测试分支和提交号**：test/r3-links-files-duet 6dc901a56f59796457eb6ef0e48372a5f9e3df5c，`sudo ./run-all.sh before <修复前工作树> after <修复后工作树> links.jsonl`，用法见该目录 README.md。
- **修复建议（未验证）**：18500 控制口的打开请求也走同一套地址检查；或者旧来宾没有 open.sock 时一律按 R3-LF-1 的建议拒绝并提示升级。
- **c40aae8 复测（v2）**：旧虚拟机共用终端打开元数据地址 http 为 0 次，但这是因为旧虚拟机的终端链接全部卡在 sudo 失败（R3-LF-3）。18500 控制口有没有补上地址检查，这次没有单独测，修 R3-LF-3 时请一并确认。
- **未测项**：真实 Chromium 窗口、真实 systemd 单元。

#### R3-913-7 已确认保存失败和断线未知用同一句提示，也不提醒重启后重新核实

- **版本**：#13 claude/ui-lock-cover 7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f；组合版 test/r3-pr9-pr13-combo 02351cd041d45d651cf92bb5e7f43bd988d1edc3（5e531de 加 4f0b308 和 7ed593c，同时含 #3、#4，未放宽属主校验）。
- **环境**：云端模拟（Node 测试，jsdom 页面模拟）。
- **最短复现**：`node --test src/r3-lock-failure-kinds.test.mjs`，看 K1、K3、K5、K9、K10。“已确认”指后台回 400 和保存失败原文（5e531de 真实回复）；“未知”指请求没有回复（断线）。
- **预期与实际**：预期两种失败分开说，已确认时提醒重启后需重新锁定或重新退出。实际两种情况都显示“锁定没有得到确认：账户可能没有锁定，或锁定状态没有保存。请检查连接和存储，必要时解锁后重新锁定。”，退出只显示“退出未完成，请核对账户和后台任务状态。”。
- **证据摘要**：12 项新用例，5e531de 2/12，7ed593c 5/12，组合版 5/12。复核方的 16/21（A1、A2、A3、A5、C2 失败，C2 首个失败种子 5，C1 400 个种子全过）在 5e531de、7ed593c、组合版上都一致。前端只看到异常，不看后台回复原文，也没有状态字段可以分辨。
- **测试分支和提交号**：test/r3-pr9-pr13-repro 1492548fc368620a34b8be4496a7a841ef4c635b（9d3856a 的测试原样保留）。
- **修复建议（未验证）**：后台回复里带一个能区分“已确认保存失败”和“结果未知”的状态字段，前端按字段选提示；已确认保存失败时提醒重启后重新核实。
- **未测项**：真机。

#### R3-913-8 A 的锁定或退出失败提示会留在 B 的锁屏上

- **版本**：5e531de 起就有，7ed593c、组合版 02351cd 仍在。
- **环境**：云端模拟（Node 测试，jsdom 页面模拟）。复核方也复现了。
- **最短复现**：同上测试文件的 K7、K12：A 锁定或退出失败后，把状态换成 B。
- **预期与实际**：预期提示只给对应账户，换账户后 B 的锁屏不显示 A 的提示。实际换成 B 后仍显示。
- **证据摘要**：读代码原因：`logoutNotice` 只在账户变成已解锁时清空，换成另一账户的锁屏时不清。
- **测试分支和提交号**：test/r3-pr9-pr13-repro 1492548fc368620a34b8be4496a7a841ef4c635b。
- **修复建议（未验证）**：按账户和会话保存提示，账户标识变化时清掉；正常轮询时保留本账户仍有效的警告（K2、K8 已覆盖这两点）。
- **未测项**：真机。

#### R3-913-9 换成另一账户后，锁屏密码框和恢复表单保留上一账户的输入（涉及账户隔离）

- **版本**：8c552b1、5e531de、7ed593c 都有，不是锁屏改动带进来的。
- **环境**：云端模拟（jsdom，用真实的 AccountProvider、AccountGate 和 DiagnosticBoundary，同 desktop-entry.jsx）。
- **最短复现**：`tests/r3-pr9-pr13/render-forms.mjs <ui> switch-login` 和 `switch-recovery`：A 在锁屏密码框或恢复表单里填入虚构内容，然后状态换成 B。
- **预期与实际**：预期换账户即清空输入并关闭恢复表单。实际输入保留，恢复表单也没关；此时提交会把 A 填的密码或恢复密钥发给 B 的解锁或重置请求。
- **证据摘要**：读代码原因：AccountGate 的 `password`、`username`、`confirmation`、`recovering` 和 AccountRecovery 的 `code`、`password`、`confirmation` 都不随 `device_binding` 重置，只有“记住我”勾选会重置。
- **测试分支和提交号**：test/r3-pr9-pr13-repro 1492548fc368620a34b8be4496a7a841ef4c635b。
- **修复建议（未验证）**：以账户标识作为表单组件的 key，或在 `device_binding` 变化时统一清空这些状态并关闭恢复表单。复核反馈第三节说 Gemini 和反重力已准备表单与终端的复现材料，请先确认这一项由谁改，避免重复改动。
- **v8 复测（云端模拟）**：Gemini #19 gemini/r3-account-forms 0a9f2a3d609cd27f724a75d500eb4ce5c84e4707（基于 #13 的 7ed593c）上 switch-login、switch-recovery 都通过。新加的场景“A 输入后换成 B 再换回 A，A 的旧输入不回来”和“恢复表单填好后来一次 423 再换成 B，A 的输入清空”也通过，同一账户持续刷新时正在输入的内容不丢。页面场景合计：7ed593c、02351cd 都是 5/11；#19、#19 拣到 02351cd、组合版 30fefd5 都是 11/11。#19 和 #13 改同一组文件，见 R3-1920-1。
- **未测项**：真机；没有证据表明用户真机发生串号。

#### R3-913-10 恢复页上状态读取遇到 401 时，整个工作台崩溃

- **版本**：8c552b1、5e531de、7ed593c 都有。
- **环境**：云端模拟（jsdom，同上）。
- **最短复现**：`render-forms.mjs <ui> renew-401`（续期成功后重试仍是 401）和 `plain-401`（没有原生桥的远程浏览器直接 401）。对照：恢复页上单次 423 后再读同一账户不会崩，表单保留；普通锁屏上 401 也不会崩。
- **预期与实际**：预期回到“正在连接”或提示重新登录。实际报 `Cannot read properties of null (reading 'username')`，被诊断边界接住，整页变成“工作台显示遇到异常”，需要重新加载。
- **证据摘要**：读代码原因：`refresh()` 遇 401 把 account 设为空，AccountRecovery 直接读 `account.username`。
- **测试分支和提交号**：test/r3-pr9-pr13-repro 1492548fc368620a34b8be4496a7a841ef4c635b。
- **修复建议（未验证）**：AccountRecovery 在 account 为空时退回连接或重新登录界面，不直接读字段。
- **v8 复测（云端模拟）**：#19 上 renew-401、plain-401 都通过，页面显示“工作台会话已失效”，不再崩成“工作台显示遇到异常”；锁屏上 401 和单次 423 的对照仍通过。
- **未测项**：真机。

### P2

#### R3-514-S6 #5、#14 Windows 双用户升级 S6：更新助手读到 READY 后应用不回话，390 秒后仍不退出（v2 正式内容，原“待补”）

- **版本**：5e531deb10578b24c197db1633a593fdfacdf45e 和 8c552b1a10fd3d20bd894a5322255b8cd3133def 都有。Code 的 claude/r3-windows-update-users 595e117cf389df57f87b0f703e900adb85d24edd 只改了 scripts/test-windows-update-flow.ps1 并新增 scripts/windows-update-helper-io.ps1（给测试读助手输出加时限，见 R3-514-H1），没有改 desktop/windows/UpdateInstaller.cs 里 S6 相关的代码（第 98 行的 5 分钟时限、第 99 行和第 163 行的 ReadLineAsync 都没变），而且这个分支不含 5e531de（分叉点 66076e4dba966fe51f4b9baab1aad1dc094bc352）。所以 S6 目前没有修复。
- **环境**：云端 GitHub 托管 windows-2022、windows-2025；每次新建两个专用标准测试用户 A、B（随机名，跑完删除），虚构数据。
- **最短复现**：在隔离目录用标准用户装好旧版测试安装包 → 启动更新助手并写入有效计划 → 读到 READY → 不写 COMMIT，也不关闭标准输入 → 等 6.5 分钟。
- **预期与实际**：预期助手按 UpdateInstaller.cs 第 98 行的 5 分钟输入时限自行放弃，返回 1，删掉本次的 previous-<确认号> 备份。实际两个版本、两种系统都一样：390 秒时还在运行，测试只能强行结束它，本次的备份目录被留下。A 的旧备份和已装程序没变，B 不受影响。
- **证据摘要（两条日志）**：5e531de windows-2022 https://github.com/rumpelpalmour757-lgtm/claude-haven/actions/runs/49853024558/job/153617253462 （17:09:22 UTC 读到 READY，17:15:50 仍在运行，测试结束它）；windows-2025 https://github.com/rumpelpalmour757-lgtm/claude-haven/actions/runs/49853024558/job/153617253995 。8c552b1 的两个作业同样失败。第 3 轮（运行 49848311413、49848317543）和第 5 轮（运行 49857321496、49857321900）结果相同。
- **位置和原因（推测，未证实）**：UpdateInstaller.cs 第 162 到 163 行，READY 之后的 `ReadLineAsync(inputTimeout.Token)`。Windows 上 Console.In 读一行时只在开始前看一次取消标记，阻塞后不再理会，所以 5 分钟时限不起作用。
- **影响（推测，未单独测）**：助手挂着期间一直占着这份安装的更新锁 `Global\NativeCage.Update-<目录键>`，同一安装的下一次更新会得到 BUSY。
- **请 Code 确认三点**：1. 等待上限是多少；2. 到时退出返回什么；3. 到时是否删除本次备份。
- **测试分支和提交号**：test/r3-pr5-pr14-base-5e531de（测试提交 4da267da446447d8b8b5ec929af6ae76fda65d47）和 test/r3-pr5-pr14-base-8c552b1，只加测试文件。在 Actions 里手动运行“R3 independent tests (#5/#14)”（.github/workflows/r3-pr5-pr14-tests.yml），选对应测试分支。
- **修复建议（未验证）**：不靠 Console.In.ReadLineAsync 的取消标记，改成在单独的线程读标准输入，主流程用带时限的等待；到时结束、清理本次备份并返回 1。
- **未测项**：Windows 11 真机；助手挂着时下一次更新是否真的得到 BUSY。

#### R3-514-H1 自带更新测试两处读输出没有时限（v2 新交，测试问题）

- **版本**：5e531de 的 scripts/test-windows-update-flow.ps1（R3 任务单原有第 2 条）。8c552b1 的自带测试里没有直接调用助手的部分，记为不适用，不算通过。
- **环境**：静态检查，加云端 windows-2022、windows-2025 实测（场景 S5b）。
- **最短复现**：照第 347 行的写法，对一个不回话的助手先 `StandardOutput.ReadToEnd()`，再 `WaitForExit(120000)`。
- **预期与实际**：预期读输出也在时限内返回。实际读取一直卡住，直到测试在 150 秒时结束助手才返回，WaitForExit 的 120 秒时限根本走不到。加上 R3-514-S6，真实助手不回话时这个测试会一直卡到整个作业超时。
- **位置**：第 347 行 `$helper.StandardOutput.ReadToEnd()`，第 363 行 `$helper.StandardOutput.ReadLine()`。
- **测试分支和提交号**：同 R3-514-S6。
- **说明**：Code 的 595e117 正是改这一项（“bound the update flow test's reads of helper output”），Duet 还没复测。这是测试脚本的问题，不算产品问题。
- **未测项**：595e117 的效果。

#### R3-514-X3 A 的安装程序占着全局安装锁时，B 装到自己的新目录直接返回 2（v2 新交，观察项）

- **环境**：云端 windows-2022、windows-2025，两个专用标准测试用户，#5、#14 测试里观察到。
- **现象**：A 的安装程序正在运行、占着 `Global\NativeCage.Installation` 时，B 往自己的新目录安装会直接退出（返回 2），什么都没装。按代码注释是有意设计。
- **后果**：一个账户的安装卡住时，另一个账户也装不了。
- **请 Code 或 GPT 判断**：是否接受。如果接受，建议给 B 一句中文提示，说明要等另一个账户的安装结束（未验证）。
- **测试分支和提交号**：同 R3-514-S6。

#### R3-514-F5 回滚后 Windows 卸载项的版本号还是新版（v3 新交）

- **版本**：5e531deb10578b24c197db1633a593fdfacdf45e 和对照 8c552b1a10fd3d20bd894a5322255b8cd3133def 都有。
- **环境**：云端 GitHub 托管 windows-2022、windows-2025；每次新建两个专用标准测试用户 A、B（随机名，跑完删除），隔离测试目录，虚构数据。安装包是测试脚本现场打包、临时证书签名的测试安装包 0.1.7 和 0.1.8，不是产品安装包。
- **最短复现**：标准用户把测试安装包 0.1.7 装到隔离目录 → App 自己更新到 0.1.8，0.1.8 启动确认失败（测试 App 的 startup-failure 模式）→ 自动回滚到 0.1.7 → 读 `HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\NativeCage` 的 DisplayVersion。
- **预期与实际**：预期 0.1.7，和实际装的程序一致。实际是 0.1.8。回滚本身是对的：程序文件已回到 0.1.7，0.1.7 能用 A 自己的资料正常冷启动、正常关闭、不留进程；安装位置、卸载命令、快捷方式、PATH、资料、旧备份都对，只有版本号错。场景 C8（A 的 App 运行时手动装 0.1.8）安装程序正确拒绝，返回 2（application_file_in_use），A 的安装和资料没变，失败的仍是“登记版本号应为 0.1.7”这一条，是沿袭 C7 留下的错值，C8 本身没有新问题。之后 C9 手动装 0.1.8 会重新写对。
- **证据摘要**：兼容测试 14 个场景（安装、升级、卸载、回滚四条路径），两个版本乘两种系统共四个任务，结果完全相同：每个任务通过 12、失败 2（C7、C8）、跳过 0。B 每一步后都核对过，窗口、App、后台任务、个人文件、安装登记、快捷方式、PATH 和旧备份都没变，心跳全程连续。没有资料丢失，不涉及其他账户。四个任务的临时用户都已删除。日志：5e531de windows-2022 https://github.com/rumpelpalmour757-lgtm/claude-haven/actions/runs/49872033321/job/153684528583 ；windows-2025 https://github.com/rumpelpalmour757-lgtm/claude-haven/actions/runs/49872033321/job/153684528767 ；8c552b1 运行 49872038880（作业 153684551357、153684551742，同样失败）。证据在测试报告 C7 的“settings after the rollback”。
- **位置（代码核对，推断）**：DisplayVersion 只由 packaging/windows/Cage.nsi 第 739 行在安装时写入；更新安装程序装 0.1.8 时写成 0.1.8，回滚只恢复文件，desktop/windows 下没有恢复这项登记的代码。
- **影响**：Windows“已安装的应用”里显示的版本和实际不符；按这项登记判断版本的外部工具（企业软件清单、winget 等）会读错。产品代码里没有读这项的地方。
- **请 Code 确认**：回滚是否应把这项登记恢复成回滚前的值。
- **测试分支和提交号**：5e531de 用 test/r3-pr5-pr14-compat-5e531de，测试提交 42ef2cc77d7f6d7d6c2fbd08c4e76998c22e5d45；8c552b1 用 test/r3-pr5-pr14-compat-8c552b1，测试提交 8a85c0f13212e5b45d2036fc1a3793b8e9a83560。两条分支的测试文件完全相同，只加测试文件。上面两次运行用的就是这两个测试提交；两条分支后来又有新提交，结论只对这两个提交成立。第 1 轮（运行 49870274094、49870281002）被测试脚本自身挡住（读设置的命令行超长、误判 B 有变化），已只改测试代码修好，判定标准不变。
- **修复建议（未验证）**：回滚时把 DisplayVersion 一并恢复成回滚前的值，或者回滚完成后按恢复后的程序版本重写这项登记。
- **未测项**：Windows 11 真机；真实产品安装包；回滚后直接卸载、回滚后再更新（#5、#14 测试会话正在补测）；从 0.1.7 之前的版本升级、跨多个版本升级（测试安装包只有 0.1.7、0.1.8 两个版本）。

#### R3-514-F6 App 运行时静默卸载被拒，诊断文件不写原因（v3 新交，观察项 P3）

- **版本**：同 R3-514-F5，两个版本都有。
- **环境**：同 R3-514-F5，兼容测试场景 C3。
- **最短复现**：A 的 App 运行中 → `Uninstall.exe /S /DIAGNOSTICS=<文件>` → 等卸载进程全部退出 → 读诊断文件。
- **预期与实际**：拒绝本身是对的：安装和资料都没变，App 继续运行，卸载进程已退出，所以 C3 判为通过。但诊断文件停在 status=running、phase=checking_stopped_processes，helperExit 为空。对照：安装程序遇到同样情况会写 status=failed、helperExit=application_file_in_use。四个任务都一样。
- **位置（代码核对，推断）**：Cage.nsi 的 un.onInit 里，CheckStopped 设好 HelperExit 后直接 Abort，没有先调用 un.WriteInstallDiagnostic（身份不符那一支有调用）。
- **影响**：自动化或支持人员拿到的诊断看起来像卸载卡在半路，分不清是被拒还是崩溃。卸载程序会从临时目录重新启动自己，启动器的返回码一直是 0，诊断文件是唯一能看出结果的地方。
- **测试分支和提交号**：同 R3-514-F5。
- **修复建议（未验证）**：Abort 之前先调用 un.WriteInstallDiagnostic，写 status=failed 和 helperExit=application_file_in_use，和安装程序一致。
- **未测项**：Windows 11 真机；真实产品安装包。

#### R3-LOG-4 8bf07d9：日志被锁时 macOS 和 Ubuntu 导出诊断包整体失败（v2 新交）

- **版本**：claude/r3-startup-stability 8bf07d91ae7cff825bdfbc40a717944bf9bdb7af。
- **环境**：云端模拟锁定：macos-15（Apple 芯片）和 macos-15-intel 用 `chflags uchg`，ubuntu-24.04 用 `chattr +i`。不是真机，也不是“被另一个进程占用”。Windows Server 2022 和 2025 真实占用时导出正常。
- **最短复现**：锁定当前的 events.jsonl，再导出诊断包。
- **预期与实际**：预期跳过打不开的日志，其余内容照常导出，并注明哪个文件没包含。实际整包导出失败，错误 `chmod <logs>/events.jsonl: operation not permitted`。
- **证据摘要**：原因（读代码）在 export.go 的 Export 循环里，用 privateFile 打开每个日志并改权限，一个文件失败就整包返回错误。来源：共享成果目录 haven-r3/perf-stability/re-verification-2026-12-16.md 的 macOS 补充一节。
- **测试分支和提交号**：test/r3-startup-logs 1340e0809041f7e1ac5a3c155feab984c54acae5，运行 49847422565。
- **修复建议（未验证）**：单个日志打不开时跳过，在 manifest 里记一条“未包含”，不让整包导出失败。
- **未测项**：真机；macOS 上真实的“被占用”。

#### R3-LOG-2 cleanup_test.go 第 108 行在 Info() 出错时直接判通过

- **版本**：claude/r3-startup-stability 8bf07d91ae7cff825bdfbc40a717944bf9bdb7af。
- **环境**：读测试代码。Duet 已核对该行是 `if info, err := s.Info(); err == nil && info.Bytes > s.maxBytes {`，复核反馈第一节也提出了同一点。
- **预期与实际**：预期 Info() 出错时测试失败。实际直接判通过，容量检查可能被跳过。
- **测试分支和提交号**：同 R3-LOG-1。
- **修复建议（未验证）**：Info() 出错时 `t.Fatal`。
- **未测项**：无。

#### R3-LOG-3 被占用的过期日志超过上限时，先删掉最新的活动日志

- **版本**：8bf07d91ae7cff825bdfbc40a717944bf9bdb7af。
- **环境**：云端真实占用（Windows Server 2022 和 2025）。
- **最短复现**：两个过期日志被另一个进程占用，总量又超过上限，再写日志。
- **预期与实际**：预期不删最新的活动日志，给出“超过上限且无法清理”的提示。实际提示有了（Info 报“诊断日志超过上限且无法清理”，设置页显示存储错误），但程序先删掉了最新的活动日志（3197 B 降到 3100 B），删了也降不到上限，白白丢掉最新的诊断记录。占用的过期日志在上限内时正常（峰值 2935/3000）。
- **测试分支和提交号**：test/r3-startup-logs 1340e0809041f7e1ac5a3c155feab984c54acae5，运行 49847422565。
- **修复建议（未验证）**：先算清能删的文件够不够降到上限，不够时不删活动日志，直接拒绝写入并提示。
- **未测项**：macOS；真机。

#### F-N2 浏览器环境保存失败时显示英文底层错误和本机配置目录路径

- **版本**：7bbe10bc571fef2539b32fc22a303a8ae3adae64。
- **环境**：云端模拟。
- **最短复现**：同 F-N1 的 2b。
- **预期与实际**：预期和 Claude 账号一样给出中文提示，例如“设置未保存，请检查配置目录权限和磁盘空间”，不在界面上显示本机路径。实际 HTTP 400，提示为 `write <配置目录>/.cage-write-数字: file too large`。
- **测试分支和提交号**：test/r3-pr7-net-faults 1532d40804c8326c292dd0487c91a5bc25b5b3c5。
- **修复建议（未验证）**：浏览器环境保存失败沿用账号保存失败的提示文字。
- **未测项**：真机。

#### F-N3 删除浏览器环境时清理被拒，访客里的环境数据可能已经先删了（待验证）

- **版本**：7bbe10bc571fef2539b32fc22a303a8ae3adae64，只读了代码，没有测（访客的 /profile-delete 接口没有模拟）。
- **读到的顺序**：deleteBrowserProfile 在环境就绪时先调用访客删除接口，再清理专属网络；清理被拒时返回 409，环境仍留在列表里。
- **风险**：列表里还有这个环境，但访客里的数据可能已经没了。
- **请 Code**：确认顺序是否有意，或在测试里模拟访客接口后再定。

#### R3-913-11 终端等待重连期间会话已结束，到点后仍多连一次

- **版本**：claude/r3-resume-recovery bb1f9eb5ab66bb0e4459e4d8fb412f31350d804d 和 56265a5eb2bb2a2a8f7a3b982418b8720a178abe。5e531de 没有自动重连，不适用。
- **环境**：云端模拟（假 WebSocket 和模拟计时器）。
- **最短复现**：`node --test src/r3-terminal-reconnect-end.test.mjs`。T2：等待重连的 1 秒内会话结束；T3：第二次等待（2 秒）中途会话结束。对照 T1：直播流断开 1 秒后自动重连，正常。
- **预期与实际**：预期会话结束后不再连。实际 T2、T3 各多连 1 次；多出的连接关闭时会话已结束，不会继续循环，所以只多一次。仓库原有终端测试 8/8 通过。
- **证据摘要**：读代码原因：`scheduleRetry()` 只在排定时检查 `ended()`，计时器到点时直接 `connect()`，没有再查。
- **测试分支和提交号**：test/r3-pr9-pr13-repro 1492548fc368620a34b8be4496a7a841ef4c635b。
- **修复建议（未验证）**：计时器回调里再检查一次 `ended()`。复核反馈第三节提到 Gemini 和反重力的分工，请先确认由谁改。
- **v8 复测（云端模拟）**：反重力 #20 antigravity/r3-terminal-reconnect 68b1e3eddab9f609652a4194727e7076ca79adc9（基于 56265a5）上 T2、T3 都通过，T1 对照仍通过。新加的 T4（等待时隐藏窗格再显示，立刻只连 1 次）、T5（会话结束后再显示窗格，只取一次历史，不反复重连）、T6（会话还在但服务一直连不上，按 1、2、4、5、5 秒重试）在 56265a5、#20、组合版上都通过。仓库自带界面测试 #20 是 492/492（56265a5 是 490，多出的 2 个是 #20 自带的新测试，已确认跑过）。
- **未测项**：真实终端和真实断线。

#### R3-LF-4 CI 没有工作流运行 guest-opener.test.mjs 和 desktop-files.test.py（已交；修复线程的分支已接入）

此前已转给 Code。按“分工更正”，Code 负责它自己分支的 CI 接入。

- **c40aae8 复测（v2）**：修复线程的分支上，linux-build.yml 第 112 行运行 guest-opener.test.mjs，第 140 行运行 desktop-files.test.py，这部分判为已接入。CI 运行 49857905016 里 linux/debian 失败，原因见 R3-LF-10，与这两个文件无关。Duet 在隔离副本里跑 c40aae8 自带测试：guest-opener 15/15，browser-opener 3/3，browser-login 11/11，desktop-files.test.py 20 通过 2 跳过（需要独立 D-Bus 会话），desktop-auth-browser 2/2，account_confine_test.py 21/21。
- **未核**：Code 自己分支（例如 claude/r3-ubuntu2404-launch）的 CI。

#### R3-LF-7 新虚拟机里被拦下的链接只返回 node 原始堆栈

- **版本**：5e531deb10578b24c197db1633a593fdfacdf45e。
- **环境**：云端模拟（同 R3-LF-6）。
- **最短复现**：新虚拟机（有 open.sock），在账户 A 的出口终端打开元数据地址 https，或在共用终端打开元数据地址 http。
- **预期与实际**：预期被拦下，并给出面向用户的中文提示。实际拦下了（退出码 1，零次打开），但只输出 node 原始堆栈和 `{"error":"invalid opener request"}`。
- **测试分支和提交号**：test/r3-links-files-duet 6dc901a56f59796457eb6ef0e48372a5f9e3df5c。
- **修复建议（未验证）**：opener 收到这个错误时打印一句中文说明，例如“这个地址不允许从终端打开”。
- **c40aae8 复测（v2）**：被拦下的链接仍只返回 node 报错栈。另外，升级前就开着、绑定独立出口账户的桌面，在 8b503ff 和 c40aae8 上链接全部打开 0 次并报 node 栈，要等桌面重启后才正常；按 c40aae8 新设置启动的桌面正常。建议升级后提示用户重启桌面，或在这种情况下给出中文说明（未验证）。
- **未测项**：真实 Chromium 窗口。

#### R3-LF-8 #8 修复后零宽字符等不可见字符仍能做文件名（仅记录）

- **版本**：5e531deb10578b24c197db1633a593fdfacdf45e（#8 claude/m3-bidi-names cf809afbe705216989c1828b13ca58c2799562d0）。
- **环境**：云端模拟（Linux，Go 测试；Windows 只看了云端 CI 镜像）。
- **结果**：双向文字控制符修复有效：修复前 8c552b1 有 60 处放行，修复后全部拒绝；种子 20261216 的 20000 个随机文件名属性测试通过。但 U+200B、U+200C、U+200D、U+FEFF、U+2028、U+2029、U+0085、U+00AD、U+180E、U+3164、U+2800、U+FE0F 仍被接受。它们不在这次修复范围内，不判为失败。
- **测试分支和提交号**：test/r3-links-files-duet 6dc901a56f59796457eb6ef0e48372a5f9e3df5c，`internal/clipboardfiles/zz_r3_names_repro_test.go`、`zz_r3_names_property_test.go`。
- **请 Code**：决定是否也拒绝这些字符。
- **未测项**：Windows 11 真机；新增测试没有在 Windows 上跑过。

#### R3-LF-10 c40aae8 的 TestSharedNetworkAccountCommandIsConfined 误判（v2 新交，测试问题）

- **版本**：claude/r3-account-isolation c40aae8d8fb7de461456d509beae8965da8d301f。
- **环境**：在隔离副本里跑被测版本自带的 Go 测试，加上 CI 运行 49857905016。
- **现象**：account_confine_test.go 第 94 行报“an account without its own Desktop kept a Desktop folder”。测试在整条命令文本里找 `--desktop`，而命令里内嵌了 account-confine.py 全文，其中第 41 行用法说明写着 `[--desktop ID]`。实际传给帮助程序的参数只有 `--account <id> --profile default`，没有 `--desktop`。程序行为正确，是测试判错。
- **证据摘要**：CI 运行 49857905016 的 linux/debian 作业 153635720426 失败在“Linux executable tests as an ordinary user”这一步，失败的正是这一项。Duet 按名称筛选跑的其余 Go 测试都通过。
- **修复建议（未验证）**：只检查传给帮助程序的参数列表，不在整条命令文本里搜字符串。
- **d3e6f7f 复测（v3）**：d3e6f7f5f0eb4d7831a836f415ed587068993f33 改成只检查 `exec python3 -I -c "$account_confine" ` 和 ` -- ` 之间的帮助程序参数。隔离副本里这项通过；CI 运行 49860462078 的 linux/debian 通过，写这段时 macos-intel/checks 还在跑。这一项判为已改好，只改了测试。
- **未测项**：无。

#### R3-PERF-W2 Windows 关掉第二个窗口后剩一个 ncage.exe（撤回）

- 性能测试会话之前报过：Windows 上开两个窗口、关掉第二个后，还剩一个 ncage.exe。
- 核实后是测试误判：剩下的是仍开着的那个窗口的后台日志转发进程，不是关掉的窗口留下的。测试已在 test/r3-perf-stability 66f4812d17dd5edd4ba2921fffe69ebe2b44d159 和 4a7e2f2623163ff4c8a7aa9927024484df549858 改正，windows-2022 和 windows-2025 都通过。
- 不需要任何一方处理。

### 历史问题第二轮（v6 新交）

来源：Duet 历史问题测试会话第二轮报告（写于 2026-12-16 19:00 UTC）第六节“需要转交的内容”给 Code 的 10 项，细节以它的 D 组、E 组和休眠结果为准。第 6 项按 F3、F4、F6 拆开写，共 12 条。原报告没有定级，下面的优先级是 Duet 按影响初定的，请 Code 或 GPT 调整。原报告没有发现新的跨账户问题或资料丢失，F3、F4、18500 和 L6 都是旧报告里已有的问题，所以没有另按重大问题上报。

这一批共用的信息：
- **版本**：每项都在两个版本上各跑一次，结论相同，两个版本都未修：基线 5e531deb10578b24c197db1633a593fdfacdf45e，和 claude/r3-resume-recovery 56265a5eb2bb2a2a8f7a3b982418b8720a178abe（修复线程的分支，只改了账户网络恢复和终端流，没碰到这些代码路径）。
- **环境**：云端 Linux 容器里的模拟测试（Go 1.27、Node 22、Python 3.13），用替身、钩子和合成数据，账户、节点、密码、Cookie 和文件都是虚构的。不是真机。休眠另在云端一次性 QEMU 客机上做过暂停再继续（运行 49876485963），那是虚拟机暂停，不算整机睡眠。
- **测试分支**（都以 5e531de 为底，只新增测试文件，没开 PR）：test/r3-hist-d b0c936df0955ed680ac28691d0f5ef5db436859c（审计 2、7，L5、L6、L-18），test/r3-hist-e 14418426e5411cf47846c832f85cc61506569449（F3、F4、F6、18500、`.restore-<id>`、审计 1 界面），test/r3-hist-idle d5bb7d03db7e2af464989acef838a32b9de037da（休眠 I10，测试文件 ui/src/r3-hist-idle.test.mjs）。测试都按“修好后应有的行为”写，失败表示问题仍在。
- **证据**：历史问题测试会话的 evidence/hist-d、hist-e、hist-idle 目录，各有 SHA256SUMS，日志已去掉个人路径，没有令牌和密码。

#### R3-HIST-F3 中继上游没有认证（v6 新交，修复线程）

- **最短复现**：让真实的 `ensureAccountNetwork` 启动中继，看 ssh 参数：转发是 `-R /tmp/socket-<随机>:<网关目录>/n-<节点>`，目标就是节点的原始套接字，中继没带 `--stdin-auth`。再用同一个虚拟机用户、在只有 lo 的独立网络空间里起一个进程，到共享的 /tmp 里找 `socket-<随机>`，不带凭据去连。
- **预期与实际**：预期没有凭据的连接被拒绝。实际拿到 `HEAD /ready` 204、`CONNECT 1.1.1.1:443` 200，替身出口收到了 `1.1.1.1:443`。对照：换成另一个用户得到 EACCES。账户终端都用同一个 SUDO_UID 运行，/tmp 也共享。
- **位置（代码核对）**：account_network.go 第 278 行；只有 Windows 加 `--stdin-auth`（第 292 行）。
- **证据摘要**：`TestR3HistE_F3_RelayForwardTargetRequiresCredential`、`TestR3HistE_F3_UpstreamSocketServesAnyLocalClient` 两版都失败。
- **修复建议（未验证）**：Linux 和 macOS 的中继上游也要求凭据，或者把转发套接字放到只有对应账户能进的目录。
- **未测项**：真实 sshd 建立的反向转发套接字、真实账户终端进程、macOS 主机。
- **说明**：5e531de 上每个环境只允许一个账户，独立账户环境里不能用浏览器环境，所以主环境里的跨身份场景是“账户终端用到浏览器环境的出口”。

#### R3-HIST-F4 账户桌面共用一个 Linux 用户（v6 新交，修复线程）

- **最短复现**：用普通用户把真实的 linux-account-desktop.sh 为 A、B 两个账户各跑一次（sudo、systemctl、systemd-run 是记录参数的替身），再以 A 单元的用户身份（no-new-privs、没有能力、独立网络空间）去读 B 的运行目录。
- **预期与实际**：预期读不到。实际两个单元都是 `User=nobody`（脚本第 403、410 行），运行目录 0700、属主相同，A 能读 B 的 vnc-password、Xauthority、password，也能列出 B 的配置目录。对照用户三个文件都被拒绝。
- **背景**：控制器目前拒绝在同一环境里保存或启动第二个账户桌面（`errEnvironmentShared`，`TestR3HistE_F4_Context_OneAccountDesktopPerEnvironment` 通过），所以实际影响取决于这个限制是否在所有路径上都成立，未测。和 R3-LF-9、R3-LF-5 是同一个根：所有账户桌面同一个系统用户。
- **证据摘要**：test_r3_hist_e_desktop_user.py 两版都失败。
- **修复建议（未验证）**：每个账户桌面用自己的系统用户，或者把运行目录放到只有本账户能进的上层目录（见 R3-LF-9 的建议）。
- **未测项**：真实 systemd-run 建立的 `/run/desktop-<id>`、真实桌面进程、同一虚拟机里是否有别的路径同时出现两个账户桌面。

#### R3-HIST-A7 审计 7：V1 旧格式工作区不迁移、不换主密钥（v6 新交，Code）

- **最短复现**：用合成的 V1 记录加 V1 保险箱解锁工作区。
- **预期与实际**：预期解锁前提示迁移，解锁后升级并轮换主密钥，旧主密钥打不开。实际解锁前没有迁移提示；解锁后记录仍是 version=1、没有 KeySalt；`keyringKey` 仍拒绝（account_store.go 第 517 行）；主密钥没有轮换，旧的暴露主密钥仍能打开保险箱。
- **证据摘要**：`TestR3HistD_P7_LegacyV1WorkspaceMigratesAndRotatesExposedRootKey` 两版都失败。
- **修复建议（未验证）**：加 V1 到新格式的迁移，迁移时轮换主密钥并让旧密钥失效。
- **未测项**：虚拟机内钥匙环口令迁移、真实 V1 工作区样本（目前没有迁移代码，真机上也只会是未修）。

#### R3-HIST-A2 审计 2：Linux 上“记住我”的明文文件能离线恢复主密钥（v6 新交，Code）

- **最短复现**：在 Linux 上新建账户并开启“记住我”，读 `trusted-local/<id>.json`，再加上 account.json 离线解主密钥。
- **预期与实际**：默认开启的部分已修：新建账户时不勾选，旁边有明文风险说明（account.jsx 第 227、42 行）。明文部分未修：文件里是明文十六进制秘密，加上 account.json 就能离线解出主密钥。macOS 走同一段代码（trusted_login_protect_other.go 第 1 行构建条件是 `!windows`，第 11 行调用 `writePrivate`）。
- **证据摘要**：`TestR3HistD_P2_RememberMeSecretIsNotUsablePlaintextOnLinux` 两版都失败；界面部分的测试通过。
- **修复建议（未验证）**：Linux 和 macOS 用系统钥匙串或类似的平台保护存放，不写明文。
- **未测项**：Mac 真机上文件的实际位置、权限和 Time Machine 备份暴露。

#### R3-HIST-F6 命名空间不清理，改登录草稿出口时旧中继不停（v6 新交，修复线程）

- **最短复现**：删除账户、撤销未绑定的账号浏览器、删除浏览器环境，看客机是否收到 `ip netns del net-<id>`；再把登录草稿的出口清空或换成另一节点。
- **预期与实际**：预期删除对应的 `net-<id>`，改草稿出口时停掉旧中继。实际三种删除都只停中继，不删命名空间（claude_accounts_http.go 第 239、375 行，browser_profiles_http.go 第 601 行只调用 `stopAccountNetworkLink`）。改草稿出口时 `setLoginDraftNode`（account_network.go 第 583 到 607 行）只改保存的节点，旧中继也不停，命名空间也不删；草稿出口清空后，打开链接仍会经旧中继走旧出口，而不是失败。只影响同一个草稿，不跨账户。对照：清除出口时会删命名空间（第 666 到 668 行）。浏览器环境的关闭、轮换（browser_profiles_http.go 第 525、546 行）也只停中继，只读了代码。
- **证据摘要**：`TestR3HistE_F6_RemovedAccountNamespaceIsDeleted` 三个子测试、`TestR3HistE_F6_LoginDraftExitChangeClearsNamespace` 两种情况，两版都失败。56265a5 的恢复不会复活已删除账户的中继，也不会把出口交给别的账户（`TestR3HistE_F6_RemovedOwnerRelayNotRestored` 通过）。
- **修复建议（未验证）**：这几条删除路径和改草稿出口都走清除出口那段逻辑：停中继并删命名空间。
- **未测项**：真实 `ip netns` 删除和残留进程；恢复读到节点后、拿到锁前删除恰好完成的并发窗口（只在报告里注明，没写测试）。

#### R3-HIST-18500 端口 18500 的令牌路径不检查账户和出口是否匹配（v6 新交，修复线程）

- **最短复现**：从 browser-agent.mjs 原样取出两个处理器，在 VM 上下文里用真实的 `LoginBrowser` 和 `openerRequestRoute` 运行（CDP 和 Cookie 存储是替身）。经 18500 发两种请求：带 account、不带 route；route=A、account=B。
- **预期与实际**：预期和 open.sock 一样，前一种改到账户自己的出口，后一种拒绝（400）。实际前一种把该账户的 Cookie 装进走共享出口的上下文，后一种让 B 的 Cookie 走 A 的出口。
- **位置（代码核对）**：browser-agent.mjs 第 1006 到 1017 行直接把 route 和 account 交给 `loginBrowser.open`；只有 open.sock 在第 1294 行调用了 `openerRequestRoute`。
- **谁能用到**：只有令牌持有者：令牌文件是 0640 root:cage-browser，能读到的是主机控制器、能 sudo 的虚拟机主用户和 cage-browser 进程；账户终端和桌面带 no-new-privs，读不到。旧客机没有 open.sock 时，guest-open.sh 会 `sudo -u cage-browser` 改走 18500（第 77 到 110 行）。和 R3-LF-6 有关。
- **证据摘要**：r3-hist-e-token-route.test.mjs 两版都失败。
- **修复建议（未验证）**：18500 这条路径也调用 `openerRequestRoute`，和 open.sock 一致。
- **未测项**：真实 Chromium 和 CDP、客机里令牌文件的实际权限和组成员。

#### R3-HIST-L6 交换 Downloads 目录仍能让保存下载读到主机文件（v6 新交，Code）

- **最短复现**：把 `Downloads` 目录和指向主机目录的符号链接来回交换，同时让 `openDownloadedFile` 反复打开。
- **预期与实际**：预期始终读不到主机文件。实际 5e531de 打开 56934 次，读到主机文件 16435 次；56265a5 打开 59233 次，读到 10638 次。静态文件、目录符号链接和文件交换的子测试都通过，只有目录交换失败。92f9589 评审称“已缓解”，缓解不完整。需要用户点保存，内容写到用户选的主机位置，不回传客机，也不跨账户。
- **位置（代码核对）**：browser_files.go 第 285 到 307 行的 Lstat、EvalSymlinks、Open 仍是分开的几步，路径是 `环境目录/Downloads/<名>`（第 178 行），客机能改这个目录。
- **证据摘要**：`TestR3HistD_L6_SavedDownloadNeverReadsHostFileThroughSymlinks/race-directory-swap` 两版都失败。
- **修复建议（未验证）**：打开时用基于目录句柄的方式一次完成检查，例如 openat 加 O_NOFOLLOW。
- **未测项**：经 SFTP 或 virtiofs 共享时，客机能否以足够速度交换目录并赢得竞争。

#### R3-HIST-L5 通用写文件改名后不同步目录（v6 新交，Code）

- **预期与实际**：预期 Rename 之后同步所在目录。实际 settings.go 第 189 到 216 行的 `writePrivate` 在 Rename 后没有调用任何 SyncDir。保护流程那条路径已修：目录同步失败时保留免密秘密，同步成功后才删除（trusted_login.go 第 376 行）。
- **证据摘要**：`TestR3HistD_L5_WritePrivateFlushesDirectoryAfterRename` 两版都失败；`TestR3HistD_L5_ProtectKeepsLocalSecretUntilPasswordRecordIsDurable` 通过。只用 `durable.SyncDir` 钩子判断调用顺序。
- **修复建议（未验证）**：`writePrivate` 改名后调用 SyncDir，失败时报错。
- **未测项**：真实断电后目录项是否丢失。

#### R3-HIST-RESTORE Windows 回滚中途失败留下 `.restore-<id>` 目录（v6 新交，Code）

- **环境**：只读源码确认，没有在 Windows 上实际运行。
- **预期与实际**：回滚成功时 `attach` 会删掉这个目录（对照通过）。从建目录、复制到 attach 完成之间任何一步失败，目录都会留下：UpdateInstaller.cs 第 256 到 277 行的失败路径既不删它，也不在提示里提到它，仓库里也没有别的代码以后去清理 `.restore-*`。最清楚的情况是 move 失败：内层 catch 依次执行 restore、attach、complete，complete 会删掉回执，然后再抛出异常，这时目录里还留着旧程序副本，没有任何记录。如果失败发生在 prepare 之后、回执还在，回执里把它记为 stagePath（installation-files.ps1 第 564 行），下次 `recover-rollback` 会拒绝并要求先核对。目录里只有程序副本，没有个人数据。
- **证据摘要**：test_r3_hist_e_restore_leftover.py（只读源码）。
- **修复建议（未验证）**：失败路径里删掉或登记这个目录，并在提示里说明。
- **未测项**：Windows 上实际运行回滚失败。

#### R3-HIST-L18 两种主桌面冲突点击后没有提示（v6 新交，Code）

- **预期与实际**：预期点左栏主桌面时说明原因。实际被阻止时按钮被禁用但没有原因说明（account-desktops.jsx 第 407 行），点击处理函数在 main.jsx 第 2241 行直接返回；默认已删除且无实例时按钮可点，但 main.jsx 第 2247 行直接返回，没有任何提示。旧冲突那种情况已修（左栏常显“已停用 · …”）。
- **证据摘要**：界面测试 `L-18 blocked …`、`L-18 default removed and no instance` 两版都失败；对照 `L-18 harness control` 通过。用 Vite SSR 渲染真实组件，并从 main.jsx 抽出真实的点击处理函数执行。
- **修复建议（未验证）**：这两种情况给出提示，说明为什么不能打开。
- **未测项**：真实桌面应用里点击的视觉反馈。

#### R3-HIST-A1UI 审计 1 界面：退出后仍解锁时没有提示（v6 新交，Code，低风险）

- **预期与实际**：后端已修：退出先上锁再停止（account.go 第 128 到 145 行）。界面在回复带错误和请求失败时都会遮住工作区并提示。审计建议的用例失败：退出后 `/account` 仍返回 `unlocked:true` 时，界面回到工作区，也没有提示。现在后端先上锁，这种情况不应出现，缺的只是界面这一层防御。另外，退出回复如果是正在运行的停止任务，之后停止失败，界面不会提示“环境未停止”。
- **证据摘要**：r3-hist-e-logout.test.mjs 的这条用例两版都失败，其余通过。
- **修复建议（未验证）**：退出后核对 `/account`，仍是解锁时留在锁屏并提示；正在运行的停止任务失败时补上提示。
- **未测项**：真实界面渲染。

#### R3-HIST-I10 休眠：未交出的暂停提议到 10 秒上限时进入“未知”（v6 新交，Code，低风险）

- **预期与实际**：提议停留 3 到 10 秒时会放弃并回到活动；正好到 10 秒反而进入“未知”，需要人工确认。预期和 3 到 10 秒一样回到活动。当前两个调用方都是同步接手，碰不到这条路径，属于设计一致性问题。
- **位置**：ui/src/idle/controller.mjs（策略常量在 ui/src/idle/policy.mjs）。
- **证据摘要**：test/r3-hist-idle 的 17 个新用例里 16 个通过，只有 R3-I10 失败；仓库自带的 60 个休眠测试全过。云端虚拟机暂停再继续（运行 49876485963）通过。
- **修复建议（未验证）**：到 10 秒上限的未交出提议按放弃处理，回到活动。
- **未测项**：主机整机睡眠、长时间暂停、真机唤醒。

### Gemini #19、反重力 #20 复测后给 Code 的两点说明（v8 新交）

两条共同的信息：

- **版本**：#19 gemini/r3-account-forms 0a9f2a3d609cd27f724a75d500eb4ce5c84e4707（草稿，目标分支 claude/ui-lock-cover，基于 #13 的 7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f）；#20 antigravity/r3-terminal-reconnect 68b1e3eddab9f609652a4194727e7076ca79adc9（草稿，目标分支 claude/r3-resume-recovery，基于 56265a5eb2bb2a2a8f7a3b982418b8720a178abe）；组合版 test/r3-combo-1920 30fefd51c3499404b7c17cc668615f73932a3e38 = 5e531de + #13 + #19 + 断线恢复四个提交 + #20，全部原样拣入，没有冲突。对照 7ed593c、02351cd（5e531de 加 #13）、56265a5。
- **环境**：云端模拟，Linux 容器，Node 22，jsdom 渲染真实的账户组件，模拟时钟和假连接，Go 1.27。组合版的三平台检查（ci.yml，运行 49880925078）写报告时还在跑；#19、#20 两个 PR 本身没有跑过任何云端检查。真机（Windows、macOS 桌面应用）未测。
- **结论**：#19 和 #20 独立复测都通过，R3-913-9、913-10、913-11 对应的问题在云端模拟里已修。组合版：表单场景 11/11，终端 6/6，仓库自带界面测试 507/507，代码检查和构建通过；Go 账户网络和账户相关测试 75 个通过、1 个跳过（跳过的 TestHostCLIFirstLoginWaitsForVerifiedManagedAccount 在 5e531de 基线上同样失败，原因是容器里建不了终端连接，与这些补丁无关）。#13 的锁屏保存失败警告仍未修（16/21、5/12，与 02351cd 相同），#19 不处理这部分，符合分工，也没有让已通过的用例退步。
- **测试分支和提交号**：test/r3-pr9-pr13-repro cfb84211d0d1905827c1ec99953af36a2691194c（在 1492548 上新增 5 个表单场景、判定脚本 forms-verdicts.mjs 和终端 T4 到 T6，旧用例没改）。判定脚本缺文件或中途出错算未跑，在旧版上判失败、新版上判通过。
- **证据**：历史问题测试会话的报告 outputs/haven-r3/pr9-pr13/报告-PR19-PR20复测.md 和 evidence/pr19-pr20/（各版本页面场景结果和判定、锁屏和终端日志、仓库测试和代码检查日志、组合版 Go 日志、commits.txt、SHA256SUMS；Duet 链接测试会话按 SHA256SUMS 核对，全部一致）。

#### R3-1920-1 #19 和 Code 的 #13 修复改同一组文件，#13 更新后 #19 要重新整合再测（v8 新交，说明）

- **涉及文件**：#19 相对 7ed593c 改了 ui/src/account-lock.mjs、ui/src/account.jsx，新增测试 ui/src/account-lock.test.mjs。Code 接下来要更新的 #13（锁屏保存失败警告）也改 account-lock.mjs 和 account.jsx。
- **需要 Code 知道的**：#19 现在基于 #13 的 7ed593c。Code 更新 #13 后，#19 需要在新的 #13 上重新整合；整合后的版本要用 cfb8421 的同一套用例再测，现在“#19 通过”的结论不能沿用到整合后的版本。
- **建议（未验证）**：Code 推出 #13 新提交后回传完整提交号，由用户转给 Gemini 重新整合 #19；Duet 拿到整合后的完整提交号再复测表单场景、锁屏保存失败测试和仓库自带界面测试。
- **未测项**：整合后的版本；#19、#20 PR 本身的云端检查；组合版三平台检查结果（运行中）；真机。

#### R3-1920-2 #19 改了 423 的处理：从清空账户视图改为显示上一账户的锁定视图（v8 新交，请 Code 和复核一并看）

- **改动（代码核对）**：7ed593c 的状态读取遇到 401 或 423 都把账户视图设为空，同时清空恢复页和设备检查。#19 把两者分开：401 照旧清空；423 改为 `setAccount(lockedView)`。lockedView（#19 的 ui/src/account-lock.mjs 第 22 行）沿用上一账户视图的 exists、recovery_ready、trusted_local、trusted_login、device_binding、devices、background_running，只把 username 设为空字符串，并设 unlocked=false、require_authentication=true。
- **测试结果**：现有用例里没看到问题：单次 423 后表单和输入保留（对照）通过；恢复表单填好后来一次 423 再换成 B，A 的输入清空，通过；锁屏保存失败测试里“重启时 423，旧工作台和旧恢复密钥不露出”没有退步。
- **为什么要一并看**：这一处和 Code 将要改的 #13 锁定逻辑是同一处，两边改动合到一起后要再确认 423 的行为。
- **请确认的一点（测试方读代码的疑问，未验证）**：423 之后如果状态其实已经换成另一账户，锁定视图在下一次读到新状态前沿用的是上一账户的 device_binding、devices 等字段。请确认这些字段不会在这段时间里显示出来，也不会被用于提交。现有用例没有专门覆盖这个情形。
- **未测项**：上面这个情形的专门用例；真机。

---

## 待补

v2 起没有待补项。v1 的两项已换成正式内容：#7 三个种子见 R3-7-SEEDS 和 R3-7d，S6 见 R3-514-S6（H1、X3 另列）。
