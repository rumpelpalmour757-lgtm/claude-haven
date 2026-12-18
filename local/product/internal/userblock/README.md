# Windows 账户离线策略

调用端必须在管理员工具中验证授权工作账户为普通本机用户，排除主账户和特权账户。此模块另外拒绝安装到当前管理身份、域用户、组、内置低 RID 或无法解析的用户。普通用户的状态查询若无引擎读取权限，会返回错误。

安装会在本机 Windows Filtering Platform 创建一个独立持久子层，按目标账户 SID 稳定派生键。四个阻断过滤器分别作用于 IPv4 / IPv6 的 ALE_AUTH_CONNECT 与 ALE_AUTH_RECV_ACCEPT，匹配条件都是 ALE_USER_ID。匹配描述符仅允许这个 SID 具有 FWP_ACTRL_MATCH_FILTER。没有针对主账户的规则、设备级默认阻断、网卡开关、放行例外、代理、驱动或 DNS 变更。规则覆盖符合条件的整个用户，可能影响本机回环和局域网。

同一批 WFP 对象的写入在一个事务中完成，按键核对标记、层、动作、匹配描述符等，提交后再读回。状态未知、规则残缺、同键记录不匹配均不能当作生效。撤回只移除通过核对的本用户对象。不要在撤回之前删除管理工具或用户。退出界面不会自动撤回。规则在 BFE 启动后加载，不保证开机早期、系统服务代办、来自其他身份的请求或其他网络产品的并发策略。现有连接是否停止需要单独测试，不能保证即时断开。管理员可修改系统策略。状态检查不证明数据包已经被拒绝。

policy_test.go 在内存中测试事务、部分失败、撤回和账户键分离。schema_windows_test.go 仅在 Windows 本机调用 SID 与描述符转换，不读写防火墙。还需要在双账户 Windows 测试机验证真实策略和主账户连通性。

## 微软参考资料

- https://learn.microsoft.com/en-us/windows/win32/fwp/object-management
- https://learn.microsoft.com/en-us/windows/win32/fwp/filtering-conditions-available-at-each-filtering-layer
- https://learn.microsoft.com/en-us/windows/win32/fwp/filtering-condition-identifiers-
- https://learn.microsoft.com/en-us/windows/win32/fwp/ale-re-authorization
- https://learn.microsoft.com/en-us/windows/win32/fwp/filter-arbitration
- https://learn.microsoft.com/en-us/windows/win32/api/fwpmtypes/ns-fwpmtypes-fwpm_filter0

## 0.5.0 的恢复与权限检查

管理端选 2 查看登记和规则。只在本机核对 SID（账户编号）和对象键，勿将这些编号复制到共享报告。撤回前先与启用时保留的原始记录独立核对。

| 登记和规则的状态 | 建议处理 |
| --- | --- |
| 有登记，规则完整 | 选 3 撤回，复查两个账户的网络。规则存在不能证明已经阻断。 |
| 有登记，无规则 | 核对原 SID 后选 3 清理登记。只清理登记的授权不允许删除新出现的规则。 |
| 无登记，有规则 | 选 4 查找候选，核对原 SID。即使之前的账户已删除，也可以按准确标识复查。 |
| 仅余子层，或仅有部分规则 | 记录缺项。若已知原 SID，可走原登记或紧急撤回流程重新核对。仅余子层无法反推出原 SID。 |
| 字段不符、权限不足或读取失败 | 停止自动操作，保留现场。请管理员按本机提示核对精确键和差异字段。不可按名称、前缀或单个键强行删除。 |
| 清理后规则再次出现 | 不覆盖登记，也不重复删除。保留原 SID，选 2 复查。若有规则无登记，选 4 核对。 |

两次检查之间仍可能有其他管理员或安全产品改变策略。先由管理员按原始记录、规则键、筛选层、动作、条件、权重和产品标记逐项查证来源。遇到冲突，由造成改动的管理方处理并复查，无法确认就保留原状。不要清空全机防火墙。

管理端选 4 会在同一只读事务内查询可见的过滤器和子层。最多查询每类 512 页，每页 128 项，最多核对 32 个不同的账户候选。达到上限、发现可疑标记或无法核对全部候选时，不给出部分 SID 清单。候选只帮助核对，无法授权撤回。账户编号只从完整匹配的过滤器中提取。未标记或不可读的对象可能无法发现。实际撤回时仍会单独核验所有已存在的目标对象。

首次登记时核对 64 位注册表视图的旧值，拒绝已有、格式异常或无法读取的登记。新登记写入后调用 RegFlushKey 并回读，未完成时停止新增规则。清理登记前再次确认原 SID 一致、规则已经移除。删除登记后交叉回读原 SID 对应的规则与登记，发现变动或无法确认写盘结果时会报错。RegFlushKey 会短暂影响同一注册表区的其他写入，仅在登记改变时调用。注册表与 WFP 不共享事务。

### 菜单 2 的权限初筛

规则完整时，另行检查八个安全描述符。引擎上关注开启写事务和修改引擎选项，两个容器上关注新增对象，专用子层上关注关联权限。四条规则各自独立核查。对各类对象均查看所有者、删除、修改访问权限、接管所有权和通用写权限。某个写权限位出现在不适用的对象上时只列为待核实。缺失或无法解读的安全信息会单独提示。检查只读，不改变权限，不据此决定是否删除对象。

管理员应在测试机上对照实际工作账户的登录令牌、组成员关系、继承、拒绝条目及其他子层策略，分别验证相关操作的最终权限。获取不到真实资料时写“未核实”。普通用户查询失败不能推断无权写入。不要在生产对象上做破坏性测试。

### 断电恢复还需实测

内部 lockplan 的 power_test.go 在登记创建与删除的写盘前后、规则启用及撤回事务提交后模拟进程中断，重建内存中的持久状态。测试会复查原账户已删除、清理途中规则重现和登记变化。没有调用真实的注册表或筛选引擎。实机验证要在可复原的自管测试设备上记录每个阶段的状态，重启后先选 2 核对再决定是否恢复，最后复核主账户浏览器与原 VPN、工作账户实际连接。不得把模拟测试写成真实断电测试。

- https://learn.microsoft.com/en-us/windows/win32/api/winreg/nf-winreg-regflushkey
- https://learn.microsoft.com/en-us/windows/win32/fwp/access-control
- https://learn.microsoft.com/en-us/windows/win32/fwp/access-right-identifiers
- https://learn.microsoft.com/en-us/windows/win32/api/fwpmu/nf-fwpmu-fwpmenginegetsecurityinfo0
- https://learn.microsoft.com/en-us/windows/win32/api/fwpmu/nf-fwpmu-fwpmfilterenum0
- https://learn.microsoft.com/en-us/windows/win32/api/fwpmu/nf-fwpmu-fwpmsublayerenum0
