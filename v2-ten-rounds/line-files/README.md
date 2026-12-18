# V2 line-files 验收交付

- 第03轮：A 288次（18失败），B 192次（96失败）。A仅G失败；B全部8固定版本失败。
- 第06轮：C/D 120次（54失败）。上传回执异常在全部版本接受；D的Cookie保存失败/部分删除在W24–W32复现，虚构路径进入日志。
- 第09轮：51,000个去重场景、101,993次状态转换、1,000轮重型集成；压力场景未逐条作业务正确性通过断言。
- 复现：`cases/cases.json`；逐轮台账：`rounds/03/ledger.tsv`、`rounds/06/ledger.tsv`、`rounds/09/ledger.tsv`；缺陷：`findings/V2F-001.md`–`V2F-004.md`。
- 原始证据：`evidence/raw/A`、`B`、`CD`、`stress`；固定版本源码快照：`evidence/source-snapshots`。
- 全部测试仅使用合成文件、虚构账号与临时目录；没有真实下载目录、个人资料或账号访问，没有产品代码修改、push/PR/merge/release。
- 限制：未做真实VM/整机重启、真实Chromium/GUI/原生选择器、真实磁盘满/系统权限变更；Node为22.19.0而非24；引用任务提示词文件在指定路径不存在，14字段按交付要求重建。
