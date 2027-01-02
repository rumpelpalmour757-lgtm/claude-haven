# 后台自动恢复

只支持 Windows，默认关闭。开启后从登录一直运行，没有时长限制。

它解决的问题：线路是好的，但电脑这边出了状况，网页、终端和所有软件突然都连不上。

## 怎么判断断流

每 10 秒读一次本机状态：代理内核、虚拟网卡、路由、系统代理端口、收发流量。有程序在联网，或者网络刚变过，才会像普通程序那样解析并连接一次 `example.com`（不行再试 `www.iana.org`），最多每分钟一次。电脑闲着时不测。

连续三次异常，并且超过 20 秒，才算断流。一次超时、IPv6 时有时无、睡眠唤醒都不算。

## 会做什么

从影响最小的开始，做完重新检查：

1. 域名解析不出来，先清一次域名缓存。
2. 还不行，点 v2rayN 自己的「重启服务」。网络会断几秒。
3. 仍没恢复，5 分钟后再试一次，之后每次间隔加倍，最长 1 小时。

线路没有回应，或者还有流量在走时，先等 3 分钟，不急着重启，免得打断还能用的连接。

**不会做的事：** 不换节点，不改分流，不关断网保护，不让流量直连，不启动已经退出的 v2rayN。你关掉虚拟网卡后，它会停下来，等你重新打开。

如果是环境包的旧版断网规则把代理自己拦住了，重启没有用。它只写明原因，规则由你来改：节点换了地址，用断网开关的更新功能；节点写的是域名，在 v2rayN 里把解析节点的 DNS 改成公共 DoH。

## 给界面用的接口

状态文件在 `Program Files\Claude Haven Recovery`，管理员可写，所有人可读。只有时间和固定的分类词，没有 IP、节点、订阅、账号和路径。

```python
import network_recovery as nr
nr.status()   # {'mode', 'state', 'cause', 'protect', 'leak', 'checks'}，不需要管理员。后三项见 LEAK-PROTECTION.md
nr.history()  # 最新的在前，最多 200 条：start（Unix 秒）、cause、action、seconds、result
nr.STATES, nr.CAUSES, nr.ACTIONS, nr.RESULTS  # 每个词对应的中文
machine_network.launch('--recovery-on')     # 开启自动恢复，会请求管理员并再问一次
machine_network.launch('--recovery-watch')  # 只记录，不处理
machine_network.launch('--recovery-off')    # 关闭。防泄漏也没开时，连任务和记录一起删掉
```

`state` 为 `stopped` 表示已经开启，但后台 90 秒没有更新。安装包卸载时先调用 `network_recovery.remove(exe)`，它会先恢复上网，再删任务和记录。工作台的移除命令在自动恢复或防泄漏没关时会拒绝执行。
