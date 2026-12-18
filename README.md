# Claude Haven

**在同一台 Windows 电脑上，给每个 Claude 账号留一张自己的桌面。**

Windows x64 标准模式测试版 0.2.7-standard.1 支持在同一台虚拟机里打开多个 Claude Desktop。每个编号桌面可分别保存语言、时区和显示缩放。账号可以共用网络出口。

[安装与首次启动](packaging/windows/README.txt) · [版本说明与验收步骤](docs/releases/haven-standard.md) · [MIT 许可证](LICENSE)

## 第一次使用

在还没有绑定过账号的 Windows 主窗口打开「Claude 账号管理」，点击「启用标准模式」。确认共享范围后，选择「新建 Desktop」，在对应的窗口里登录。每次完成一个账号的登录，再创建下一个。也可以从已有账号卡片打开 Desktop。侧栏可在多个桌面之间切换或并排显示。

点击编号桌面的「桌面设置」可分别保存偏好。保存工作，关闭并重开该桌面后生效。默认 Desktop 继续使用全局设置。Claude 客户端可能有自己的语言偏好。

标准模式适合同一个人的多个账号。各桌面共用 Linux 用户、系统、已授权项目和音频，不保证文件权限相互隔离。需要严格分开时，请为每个账号选择「独立账号环境」。独立环境一次只能打开一个。已有绑定的环境不会自动转换，请保留原目录和账号资料。

## 文件怎么放

把工作资料和个人笔记放在两个不同的文件夹里，分别授权给对应的环境。两个环境如果都能访问同一个文件夹，改动的就是同一份原件。想分别保留修改，先复制一份再打开。

## 试用前请留意

- **版本**　当前分支提供 Windows x64 测试版源码。为兼容旧安装，程序文件名仍是 `NativeCage.exe`。
- **旧资料**　请先备份。遇到旧版密钥时，相关桌面和应用会暂停，Haven 不会自动迁移密钥。请保留原目录，另建独立环境试用。
- **自检**　安装后可运行 `双击自检.exe`。它用两个临时账号检查交叉登录、锁定和重启，不需要登录真实 Claude 账号。未签名的测试包不用于自动更新。

## 后台任务和休眠

工作台隐藏并持续空闲后，Haven 会降低检查状态的频率。当前版本不会因为你最小化窗口就自动暂停工作虚拟机。后台下载、写入或对话还在继续时，请保持环境运行。

Windows 构建会安装候选程序，再用安装目录里的 QEMU 启动一台临时 Linux 虚拟机。测试先让后台进程连续写入超过两分钟，再等待两分钟空闲，暂停虚拟机并发出唤醒请求。只有原进程继续写入、记录没有缺号，安装包才会进入下载步骤。测试不连接真实账号，也不覆盖 Windows 整机睡眠、断网或在线会话超时。

## 来源与许可

Claude Haven 基于 [Claude Cage](https://github.com/Lee-xeo/Claude-Cage) 改造，沿用了 [agent-vm](https://github.com/sylvinus/agent-vm) 的虚拟机工作环境。感谢原作者和贡献者。Haven 与 Anthropic 无隶属关系。

本项目采用 [MIT 许可](LICENSE)。各组件沿用各自的许可，详见 [版权声明](NOTICE) 和 [第三方许可](THIRD_PARTY_LICENSES)。

<details>
<summary>桌面界面支持的语言与参考文档</summary>

简体中文链接指向本页。其他语言的文档来自上游 Claude Cage，里面的安装包和版本信息只适用于上游项目。安装 Haven 请按本页说明操作。

[简体中文](README.md) · [繁體中文](README.zh-TW.md) · [Русский](README.ru.md) · [العربية](README.ar.md) · [فارسی](README.fa.md) · [한국어](README.ko.md) · [Español](README.es.md) · [မြန်မာဘာသာ](README.my.md) · [Беларуская](README.be.md) · [پښتو](README.ps.md) · [دری](README.prs.md) · [አማርኛ](README.am.md) · [Soomaali](README.so.md) · [ትግርኛ](README.ti.md) · [Français](README.fr.md)

</details>
