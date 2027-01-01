# 第三阶段 · 虚拟网卡长期运行

本次的对照点为 `5923a69`，已经包含 #18。保留手动暂停规则的优先级、并发锁、外部调用超时、采样重建次数、客户端身份与归属校验、恢复前的独立复核和旧格式兼容。台北时区和保护入口的有效期未改。未合并到主分支。

## 断流相关改动

- 采样线程可能在等待读数时遇到休眠。原来只在开始等待前检查时间，醒来后会把旧数据标成新结果。现在等待读数不会超过剩余时限，返回后再检查截止时间和停止信号。快、慢通道仍使用 20 秒和 35 秒上限，超时沿用原有的缺口提示、退避和进程回收。
- 已确认冲突与暂时读不到信息分开处理。重复的网卡编号、超出范围的编号或不认识的路由标记会撤销自动恢复资格。重新得到三次一致的健康读数后，才可能按既有条件请求恢复。普通采样缺口会打断故障计时。
- Windows 的两种下层断开状态都能识别。读取收发计数出错时，仅把计数标为未知，保留可独立确认的网卡、路由及内核状态。
- 恢复判断、状态显示与复核复用同一份采样的解析结果。下一份采样重新校验，包含复用同一字典并原地修改的情况。双栈体检仍在连接前确认网卡，保留取消时已经取得的 IPv4 结果，输出状态和说明共用一份校验结果。

[回归用例](../test_tun_lifecycle.py)覆盖恰好到期、迟到 600 秒、等待时停止、两小时内多次重建和最后连续无响应等情况。读数与恢复请求均由测试构造，不会操作用户的代理或防火墙。

## 结构实测

用相同脚本统计七个固定模块，按单个函数中需要做决定的位置计数。每个条件、循环、异常处理、条件表达式、模式分支、推导式及其过滤条件各计一次，布尔短路按连接次数计。内部函数单列，不计入外层。统计只覆盖 Python 语法，无法反映嵌入的 PowerShell 脚本、系统调用耗时或网卡质量。

| 模块 | 单函数最高值，前 → 后 | 全模块合计，前 → 后 |
| --- | ---: | ---: |
| 自动恢复 | 55 → 26 | 198 → 201 |
| 网卡观察 | 45 → 20 | 114 → 92 |
| 持续体检 | 44 → 31 | 125 → 116 |
| Windows 采样 | 17 → 15 | 65 → 65 |
| 本机保护入口 | 17 → 17 | 85 → 85 |
| 固定时区 | 13 → 13 | 43 → 43 |
| 接口识别 | 19 → 19 | 83 → 85 |
| 七模块 | 55 → 31 | 713 → 688 |

单函数最高值下降 43.6%，七模块合计下降 3.5%。函数数目从 120 增至 133。按[第二阶段脚本](PHASE2-BASELINE.md)锁定的五个核心模块，有效行数从 1,632 增至 1,660。加上网卡观察和接口识别，七模块共从 2,116 行增至 2,146 行。整体结构尚未缩减三成。

另用 1,800 次正常采样回放两小时的恢复与显示流程。路由族判断从 8,995 次降至 1,800 次，内核类型与数量统计从 5,395 次降至 1,800 次，客户端身份读取从 5,400 次降至 1,800 次。两次回放都没有请求重启。调用次数不能直接换算成速度提升。

## 复跑

在完整 Git 工作区执行。统计脚本位于 `tools/ci/`，不随发行 ZIP 一起导出。

```sh
python3 -B tools/ci/haven_structure.py 5923a69
python3 -B tools/ci/haven_structure.py HEAD
python3 -B tools/ci/haven_benchmark.py lines
python3 -B -m unittest test_tun_lifecycle test_v2rayn_timing test_recovery_properties
python3 -B tools/ci/haven_replay.py --days 30 --seed 20270101
python3 -B tools/ci/haven_benchmark.py soak --seconds 600 --connections 32 --bytes 1024
```

以下代码可在两版各自的根目录中统计调用次数。分别查看旧版和新版用于判断路由族的 `routed_families` 与 `_families`。

```python
import collections
import sys
from test_recovery_properties import snapshot, supervise_replay

counts = collections.Counter()
def count(frame, event, arg):
    if event == "call" and frame.f_globals.get("__name__") == "v2rayn_recovery":
        counts[frame.f_code.co_name] += 1

data = snapshot()
sys.setprofile(count)
try:
    requests = supervise_replay([(4*i, [data]) for i in range(1800)], 1, data)
finally:
    sys.setprofile(None)
assert not requests
print(counts)
```

[Windows 只读观察](../Start-TUN-Check.cmd)默认离线运行两小时。真实线路的停流原因需要结合现场读数判断。回环测试使用本机 TCP 连接和模拟核验，虚拟时间回放仅验证策略。
