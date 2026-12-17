# R3 第三轮｜DeepSeek 跨分支测试 — 进度记录

## 环境（2026-12-17 02:00 起，Asia/Taipei）
- 主机：Windows；测试平台：WSL Ubuntu 24.04（Go 1.26.10 装于 /usr/local/go，node v22.19.0 装于 ~/node-v22.19.0-linux-x64）；Windows 侧 node v22.19.0。
- 仓库：https://github.com/rumpelpalmour757-lgtm/<wsl-user>-haven 克隆于 default-workspace/<wsl-user>-haven；WSL 副本 ~/r3/base。
- 分支快照全部与任务单一致（开工时无新提交）：
  - <wsl-user>/r3-account-network = 7bbe10bc571fef2539b32fc22a303a8ae3adae64
  - <wsl-user>/r3-resume-recovery = 56265a5eb2bb2a2a8f7a3b982418b8720a178abe
  - <wsl-user>/r3-account-isolation = d3e6f7f5f0eb4d7831a836f415ed587068993f33
  - fix/browser-profiles-audit (#18) = 81f053b5b395cad28b8f83c7320b469bb040cedb（基线 main=b516291）
  - 前三条 merge-base = 5e531deb10578b24c197db1633a593fdfacdf45e ✓
  - test/r3-pr7-net-faults = 1532d40804c8326c292dd0487c91a5bc25b5b3c5；test/r3-relay-restore = dd174c165dee34af245be81e442db322e260d4d5
- 临时副本（WSL，全部 detached，无分支写入）：main / pr18 / net / resume / iso / combo18(冲突) / nr(net+resume 合并 c715bfb) / nri(+iso 合并 3e36e9c)。
- 测试需要 internal/workbench/web/index.html 占位（与上游 CI r3-pr7-login-checks.yml 相同做法）。

## 第一轮（进行中）已完成
1. 任务单第一问（删除档案一致性）静态+动态取证：
   - main 基线动态复现：客机删除成功后宿主保存失败 → 客机数据已删、宿主记录保留（界面仍显示档案），报错为内部英文 "private storage must be a real directory"（未告知数据已删）。5 个 Q1 测试在 main 全过（行为符合上述断言）。
   - 顺序证据：baseline/net 的 /profile-delete 在加载记录之前；net 的 dropAccountNetwork 在客机删除之后、记录移除之前 → 清理被拒同样产生“界面留档案、客机已删”。
   - #18 顺序：先校验记录→客机删除→保存；保存失败时明确提示“客机数据已清除，但宿主档案保存失败，请重试删除”；客机 remove 对不存在档案幂等（closeLocked 直接 return）→ 重试安全。
2. 组合合并性：
   - net + #18：冲突（internal/workbench/browser_profiles_http.go 的 deleteBrowserProfile；README.md 文案）→ 无法无损组合，待报告写明两边行为。
   - net + resume：干净合并 c715bfb；+iso：干净合并 3e36e9c。
3. node 测试（internal/cage/browser-profiles + browser-cookies）：
   - main@b516291 Windows：13/13 过。
   - #18@81f053b Windows：17 个中 1 失败（test15 "ProfileBrowser surfaces cookie save and wipe failures..."，assert.rejects Missing expected rejection，browser-profiles.test.mjs:226）。
   - #18@81f053b Linux：17/17 过 → 定性为 Windows fs 错误码差异（rm force 把路径不可达当 ENOENT 吞掉 + access 返回 ENOENT 而非 ENOTDIR），removeAndVerify 守卫在 Windows 失效。
4. 既有测试套件（任务单第四部分）运行中：net 的 TestR3Net(Cleanup|Save)、resume 的 TestR3Relay、pr18 的 -run BrowserProfile、net 的 TestR3NetProperty(200 runs)、组合副本全套。

## 第二至五轮（进行中/已完成）补充
- 第一份结果已落盘：`r3-report/FIRST-RESULT.md`。核心答复：N+P 因 deleteBrowserProfile/README 冲突无法组合；baseline/N 删除失败会出现“显示记录仍在、客机文件已真实删除”，P 仅把提示改准。P/G 也冲突（browser-profiles.mjs + README），无整合候选分支，改交可执行验收测试。
- 版本快照补记：G `ba24d15f17d77fcd9d37ad05a3c1b3786666753d`，基线 private/desktop-integration `8c552b1a10fd3d20bd894a5322255b8cd3133def`，253eb23 在 G 历史中；候选修复 `<wsl-user>/r3-relay-restore-cont` = `df98a2d645c641e060a0c8bb431e02355e1de613`（开工后新分支，旧版 R 保留对照）。
- 第二批独立恢复场景（我的测试 `r3_restore_scenarios_test.go`）：首轮 2 处判定过严（把已在途的中继启动当成重启、断言必须+1 次），已修正测试工具并重跑；A/B 交换场景、先失败后成功+迟到请求通过；重复请求无重复启动；三个时点主动停止后最终状态正确。
- 候选修复复验：R 的确定性失败由 6/6 FAIL（约26s）变为 cont 5/5 PASS（约2.9s），同命令同种子；`evidence/cont-drop-x5.log` 与 `resume-drop-x5.log` 为修前修后对照。
- 测试工具自身修复记录：Q1 v2 漏种 B 链路断言（已修）；下载验收测试未容忍清理后目录不存在（已修）；压力脚本把依赖 N 辅助代码的 faults 测试放到 cont（编译失败，已改到 nr 并从 cont 清理）；race 缺 gcc（安装中）。
- 机器可读结果表：`r3-report/results.csv`（F01–F14，含分类、证据路径、建议负责人）。

## 最终状态（03:55）
- 三组并行核查全部回收：pr13-pr19（通过，47/47、49/49、1/1）、pr20-pr21（兼容无冲突，10/10、2/2×3、4/4）、regression-checks（五类逐项，含失败/环境受限分类）。
- 22 个未合并 PR 清单、依赖关系、文件重叠矩阵与逐对 merge-tree 已落盘；#18 更新到 a421fcd 后已复验；N+R 恢复属性失败已用命令行探针确证为测试工具误报，相关长跑主动中止。
- 交付文件：FIRST-RESULT.md（第一份结果）、FINAL-REPORT.md（第三轮总报告）、R3-ACCEPTANCE.md（新任务验收报告，等待 GPT 审核）、results.csv（机器可读）、pr-inventory.md、r3-scripts/（测试补丁与重放脚本）、evidence/（全部日志与冲突证据）。
- 所有后台任务已结束或按证据充分性中止；无运行中任务。未改产品代码、未推送/合并/发布。

## 下一步
- 等 GPT 独立审核；收到 Gemini 的 N+P / P+G 候选副本后，用同一脚本、种子与判定标准复测并附修前修后对照。

## 早期记录（保留）
## 下一步
- Q1 测试跑 net / pr18 / combo(nr)；组合副本跑第四部分全部套件。

## 早期记录（保留）
## 下一步
- Q1 测试跑 net / pr18 / combo(nr)；组合副本跑第四部分全部套件。
- 第三部分：A 恢复中 B 断开等场景（依赖既有 relay/restore 测试 + 最小补充测试）。
- 压力/随机种子扩充、反向验证、回归、最终报告。
