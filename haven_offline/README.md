# Claude Haven 离线检查扩展

这个目录可以单独移走。它不会把功能装进桌面工作台，也不接管开机服务、手机配置或代理。用来验证的主项目版本为 `70a6be6`。本包仅含新增目录，没有其他开发分支的文件。

## 快速使用

浏览器自查只需解压后打开 [privacy.html](privacy.html)，再点「开始检查」。结果只留在当前页面。清除结果和离开页面都会清空显示。可选的 Firefox 模板需要手动下载、安装。它不生成设备身份，也不代替手机 App 的检查。

地区核对可独立使用。账号审计需要主项目的读取和评分组件。请将 `haven_offline` 整个文件夹放在 [Claude Haven 源码](https://github.com/rumpelpalmour757-lgtm/claude-haven/archive/70a6be6138944ab01123990c73745e43401c6ac5.zip) 里，和 `risk_model.py`、`audit_account_export.py` 同级。无需覆盖已有文件。如果已有同名目录，请在一份全新解压的源码中验证。

在包含 `haven_offline` 的上一级目录打开终端。使用 Python 3.10 或以上，Windows 可将下方命令中的 `python3` 换成 `py -3`。项目离线运行，不安装第三方 Python 依赖。

```sh
python3 -B -m haven_offline regions
python3 -B -m haven_offline region --city 澳门
python3 -B -m haven_offline region --country SG
python3 -B -m haven_offline region --country US --city "New York" --json
python3 -B -m haven_offline audit "A.zip" "B.zip"
```

审计示例中的 A.zip 和 B.zip 代表两份独立的本人导出。命令可能被终端记入历史。若希望避免直接输入文件名，执行 `python3 -B -m haven_offline audit --stdin` 后每行填一个本地路径，不加引号。输入完后在新行按 Ctrl+D，Windows 控制台可按 Ctrl+Z 后回车。不要把节点、密码或订阅粘贴进来。

## 读懂结果

- 选择的是参考地区，工具不查 IP，不判断实际位置。美国有多个城市，须选一个。时区名称和当时的偏移都相符才显示相符。夏令时地区缺少时区数据库时会显示待核实。操作系统可能让多个城市共用一个时区。
- 自动时区开关单列。即使当前时间符合预期，也不代表时区固定或出口保护已开启。区域语言只作参考，不同语言不会影响网络和分数。macOS 和 Linux 优先读取当前进程的区域语言，可能与桌面、浏览器不同。
- 每个 ZIP 或 JSON 单独检查，按输入顺序编号，不保存报告。不要把不同账号塞进同一包。同一账号的导出分卷请沿用主项目的「账号导出复盘」。单个 JSON 往往只能核实部分信息。
- 只在所需证据足够时调用原模型的规则分作为总分，最高 100。它只说明导出记录触发了哪些本地规则，不代表平台风控结论或封号概率。出现多个用户记录、资料不足或读取失败时不报总分。部分结果仍可展示已核实的原因。
- 不输出源文件名、邮箱、IP、会话内容、精确时间或下载链接。请勿分享原始导出。建议在本机非同步目录中处理。

## 给接入方

不需要改动任何主线入口。可选的调用方式如下。

```python
from pathlib import Path
from haven_offline import regions, accounts

choices = regions.catalog()
comparison = regions.review(country="SG")
result = accounts.review([Path("A.zip"), Path("B.zip")])
report = accounts.format_report(result)
```

三个命令均可在子命令后加 `--json`。审计结果中 `items` 按顺序返回 `index`、`status`、`score`、`reasons`、`pending`、`warnings`。只有 `ok` 才有整数分数。其余状态分别为 `partial`、`insufficient`、`multiple`、`error`，分数为空，不要显示成 0。

退出码 0 表示地区清单读取成功、时区匹配或全部导出包可评分。1 表示时区不同或待核实，或至少一包未评分。2 表示参数或主项目依赖缺失。时区匹配不表示自动时区关闭。分数高低不改变退出码。

在主项目根目录运行扩展测试。没有 Node.js 时会跳过浏览器脚本测试。测试均使用虚构数据。

```sh
python3 -B -m unittest discover -s haven_offline -t . -v
```

Firefox 模板字段根据 [Mozilla 的策略说明](https://firefox-admin-docs.mozilla.org/reference/policies/enabletrackingprotection/) 编写。
