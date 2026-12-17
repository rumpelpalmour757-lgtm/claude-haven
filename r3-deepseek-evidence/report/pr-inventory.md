# 未合并 PR 清单与依赖关系（2026-12-17 03:35 核对，gh pr list 实测）

仓库：rumpelpalmour757-lgtm/<wsl-user>-haven（22 个 open PR）。分支/提交号均为最新；派单快照中的旧号保留作对照。

| PR | head 分支 | head 完整提交号 | base | 备注 |
|---|---|---|---|---|
| #1 | <wsl-user>/h1-files-socket-peer-unit | 32dfcfa9ba4aa50f8062e2f117ac4635910078b4 | private/desktop-integration | 桌面文件通道拒绝跨桌面请求 |
| #2 | <wsl-user>/h2-routed-xdg-open | b18b6a49b568d045296c21628c3cb2626f1484b5 | private/desktop-integration | 专属出口链接不落共享出口 |
| #3 | <wsl-user>/windows-ci-go-tests | 09739122e45dcb4627e8aaadaea9d1713900e36c | private/desktop-integration | Windows Go 测试同步 |
| #4 | <wsl-user>/windows-installer-strict-owner | 570cb81fb78a592916637590a382af4b489fdd11 | private/desktop-integration | 安装器 SID 属主校验 |
| #5 | <wsl-user>/windows-rollback-scope | 16597fe03a23c36cdbfa175d69306f00bf5f0b7f | private/desktop-integration | 回滚只停当前账号程序 |
| #6 | <wsl-user>/m1-open-socket-url | 4fc81bdcf3e21d3e0da97eea158a14e9df4a165e | private/desktop-integration | Cookie 走账号出口、拒云元数据 |
| #7 | <wsl-user>/m2-identity-conflict | a7dbf0570dd61791bd310126d1391205267fb7d3 | private/desktop-integration | 身份冲突退出并标记 |
| #8 | <wsl-user>/m3-bidi-names | cf809afbe705216989c1828b13ca58c2799562d0 | private/desktop-integration | Windows 文件名双向伪装防护 |
| #9 | <wsl-user>/m4-lock-before-write | d792c16927e652369d02fb6b70e8032d2746a61f | private/desktop-integration | 手动锁定保存失败仍保持 |
| #10 | <wsl-user>/m5-trusted-secret | d1bb2426b4b5a49efe51dab6f68d38b7de21ffd6 | private/desktop-integration | 旧版免密会话不静默转 DPAPI |
| #11 | <wsl-user>/m6-account-namespace-mask | 8f409362d667d81756d7e8c34440e681ff675e9a | private/desktop-integration | 命名空间屏蔽容器/总线/套接字 |
| #12 | <wsl-user>/m7-host-tools-network | 78ba21935d6cd7917dbecf4fe6944022dbf5503d | private/desktop-integration | 主机工具不走专属出口 |
| #13 | <wsl-user>/ui-lock-cover | 7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f | private/desktop-integration | 锁定失败界面显示与状态重读 |
| #14 | <wsl-user>/windows-compiler-temp-private | 66076e4dba966fe51f4b9baab1aad1dc094bc352 | private/desktop-integration | 非 ANSI 临时目录私有权限 |
| #15 | <wsl-user>/ci-macos-account-home | 5263e8d2c23fd2129c54ad1a032e60791b1a74f7 | private/desktop-integration | macOS 桌面共享测试修法 |
| #16 | <wsl-user>/ci-linux-security-pocket | aa19e0805b85f62a03d91c65dcc69e8e5596f85c | private/desktop-integration | Linux 构建源统一 |
| #17 | <wsl-user>/ci-macos-intel-brew-python | f78fda62549717c3647dbcc5eac4aed5abccb045 | private/desktop-integration | Intel Mac Homebrew Python |
| #18 | fix/browser-profiles-audit | **a421fcdaa614ea175b962c5482bed61ef794e7c1**（开工快照 81f053b 已过时） | main | Muse 浏览器档案；需在最新提交复核 Q1 与下载冲突 |
| #19 | gemini/r3-account-forms | 0a9f2a3d609cd27f724a75d500eb4ce5c84e4707 | **<wsl-user>/ui-lock-cover**（#13 head） | 与 #13 直接依赖：清空表单、401/423 分离 |
| #20 | antigravity/r3-terminal-reconnect | 68b1e3eddab9f609652a4194727e7076ca79adc9 | **<wsl-user>/r3-resume-recovery**（R） | 终端重连二次校验 visible/ended() |
| #21 | antigravity/r3-account-scope-regression | 725d8febb345224f141dc175485d8d67dc81438e | **<wsl-user>/r3-account-isolation**（I） | 账户身份归属回归测试（仅测试） |
| #22 | gemini/haven-0.2.6-optimizations | ba24d15f17d77fcd9d37ad05a3c1b3786666753d | private/desktop-integration | 全栈加固/稳定性；下载提交 253eb23 |

R3 独立分支（非 PR）：N=7bbe10b…、R=56265a5…、I=d3e6f7f…；候选修复 <wsl-user>/r3-relay-restore-cont=df98a2d…（R 的后续修复）；测试分支 test/r3-pr7-net-faults=1532d40…、test/r3-relay-restore=dd174c1…。新出现分支：test/r3-combo-1920、test/r3-p0-legit-launch(+d3e6f7f)、test/r3-handoff(cfb8421)、test/r3-pr9-pr13-repro(cfb8421)、test/r3-pr7-xmod-on-isolation — 他人已完成的工作不重复执行，仅复核差异。

依赖关系图（base→head）：private/desktop-integration → 1–17、13→19、22；main → 18；R → 20；I → 21；5e531de(CI侧) → N/R/I。
