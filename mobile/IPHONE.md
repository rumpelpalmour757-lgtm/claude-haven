# iPhone 和 iPad：导入规则

软件本身装不进 iPhone。手机上用小火箭（Shadowrocket），加上仓库原有的 [shadowrocket-local-proxy.conf](shadowrocket-local-proxy.conf)。它只让局域网直连，其余全部走你自己的代理，国内网站也走代理。

**开始前要有：** 从 App Store 装好的小火箭，和你自己的线路或订阅。规则文件里不含线路。

1. 打开小火箭，先把自己的订阅或节点加进去，并选中一个能用的节点。记下现在用的配置，方便改回来。
2. 点底部的 **配置**，再点右上角的 **+**，粘贴下面的网址，点 **下载**。

   ```text
   https://raw.githubusercontent.com/rumpelpalmour757-lgtm/claude-haven/main/mobile/shadowrocket-local-proxy.conf
   ```

   打不开这个网址时，先连上节点再下载。也可以在电脑上下载这个文件，用隔空投送或「文件」传到手机，再用小火箭打开。
3. 点刚下载的配置，选 **使用配置**。
4. 回到 **首页**，把 **全局路由** 设成 **配置**，打开最上面的开关。第一次会问能不能添加 VPN，点 **允许**。
5. 打开几个网站，都能打开就完成了。

**不想用了：** 在「配置」里改回原来那份，再左滑删掉这一份。

关掉小火箭或系统断开 VPN 后，手机会恢复直连，不会自动断网。菜单名称可能随小火箭的版本略有不同，还没有在真的 iPhone 上试过。更细的核对步骤见[手机端网络隐私验收](README.md#iphone-和-ipad)。
