# 原生窗口实验（未接入 Haven）

验证 A 在自己的桌面上，能否直接操作 B 身份运行的官方 Claude Desktop 原生窗口。

- `judge/`：判定逻辑，缺证据一律保留 `UNVERIFIED`。
- `cmd/nwlab/`：Windows 只读观察器、B 侧启动请求和自建测试窗口。
- `mac/macwin.swift`：macOS 只读观察器和自建测试窗口。
- `ci-*`：只在一次性的 GitHub 机器上运行，使用虚构用户和样本，不登录 Claude。

云端机器不是真机，它的结果不能填进真机验收栏。macOS 脚本用 `sudo` 以 B 身份启动程序只是对照实验，不是受支持的做法，也不会用于产品。
