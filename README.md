# Claude Haven

**在同一台 Windows 电脑上，给每个 Claude 账号留一张自己的桌面。**

上午用工作账号改代码，晚上用个人账号整理笔记。在 Haven 里，你可以把两个环境分别叫作「客户项目」和「个人笔记」。下次打开电脑，从左栏点名字，就能回到对应的桌面。

[查看 Windows 私测版源码](https://github.com/rumpelpalmour757-lgtm/nativecage/tree/private/desktop-integration) · [账号隔离自检](https://github.com/rumpelpalmour757-lgtm/nativecage/tree/private/desktop-integration/cmd/accountcheck)

## 第一次使用

在本机主窗口打开 **Claude Desktop · 主桌面**。如果要用第二个账号，选择 **独立账号环境**，为它单独设置桌面。每个环境只绑定一个账号。即使移除了账号，这个环境也不能直接换绑到另一个账号。

一次只能打开一个独立环境。换到另一个环境前，先保存工作，停止并退出当前环境，再从左栏选下一个。

## 文件怎么放

把工作资料和个人笔记放在两个不同的文件夹里，分别授权给对应的环境。两个环境如果都能访问同一个文件夹，改动的就是同一份原件。想分别保留修改，先复制一份再打开。

## 试用前请留意

- **版本**　Haven 的 Windows x64 私测代码在 `private/desktop-integration` 分支，`main` 保留基础版本。为兼容旧安装，程序文件名仍是 `NativeCage.exe`。
- **旧资料**　请先备份。遇到旧版密钥时，相关桌面和应用会暂停，Haven 不会自动迁移密钥。请保留原目录，另建独立环境试用。
- **自检**　安装后可运行 `双击自检.exe`。它用两个临时账号检查交叉登录、锁定和重启，不需要登录真实 Claude 账号。当前私测包未签名，Windows 真机安装和升级仍待验证。

## 来源与许可

NativeCage 是 Claude Haven 的代码仓库。Haven 基于 [Claude Cage](https://github.com/Lee-xeo/Claude-Cage) 改造，沿用了 [agent-vm](https://github.com/sylvinus/agent-vm) 的虚拟机工作环境。感谢原作者和贡献者。Haven 与 Anthropic 无隶属关系。

本项目采用 [MIT 许可](LICENSE)。各组件沿用各自的许可，详见 [版权声明](NOTICE) 和 [第三方许可](THIRD_PARTY_LICENSES)。

<details>
<summary>桌面界面支持的语言与参考文档</summary>

简体中文链接指向本页。其他语言的文档来自上游 Claude Cage，里面的安装包和版本信息只适用于上游项目。安装 Haven 请按本页说明操作。

[简体中文](README.md) · [繁體中文](README.zh-TW.md) · [Русский](README.ru.md) · [العربية](README.ar.md) · [فارسی](README.fa.md) · [한국어](README.ko.md) · [Español](README.es.md) · [မြန်မာဘာသာ](README.my.md) · [Беларуская](README.be.md) · [پښتو](README.ps.md) · [دری](README.prs.md) · [አማርኛ](README.am.md) · [Soomaali](README.so.md) · [ትግርኛ](README.ti.md) · [Français](README.fr.md)

</details>
