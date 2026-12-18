# A2 (#18) 档案提示输入与显示对照表

- 基线提交: `4a97141a3abaf4bc02fc527aca965766313ee589`
- 候选补丁 SHA-256: `400f5598418a281a22351727000c54c33422fd361574fab77ec3c837789dd4d9`
- 实跑结果: `32/32 PASS`

| 用例编号 | 输入条件 | 界面实际输出（脱敏） | 判定 |
|---|---|---|---|
| C01_confirmed_closed_saved | POST close {ok:true,id:A} + wasRunning=true + fresh refresh {ready:true, running:false} | 已关闭环境并加密保存 Cookie | PASS |
| C02_running_omitted_not_false | POST close {ok:true,id:A} + refresh profile omits `running` | 关闭请求已受理，但最新状态缺少有效的运行标志，暂无法确认环境是否已关闭及 Cookie 是否已加密保存。请点击刷新核对状态。 | PASS |
| C03_running_null_not_false | POST close {ok:true,id:A} + refresh profile has `running: null` | 关闭请求已受理，但最新状态缺少有效的运行标志，暂无法确认环境是否已关闭及 Cookie 是否已加密保存。请点击刷新核对状态。 | PASS |
| C04_still_running_after_close | POST close {ok:true,id:A} + refresh confirms `running: true` | 关闭请求已受理，但最新状态显示该环境仍在运行，暂未确认关闭或保存 Cookie；请稍后刷新或重试关闭。 | PASS |
| C05_wrong_target_id_receipt | POST close returns mismatched id=B while closing A | 关闭响应返回了不匹配的环境标识，当前环境已停止，但无法确认 Cookie 是否已加密保存；请重新打开核对登录状态。 | PASS |
| C06_malformed_receipt_null | POST close returns null / non-object receipt | 关闭响应未包含有效确认，当前环境已停止，但无法确认 Cookie 是否已加密保存；请重新打开核对登录状态。 | PASS |
| C07_receipt_ok_false_running | POST close returns {ok:false,id:A} and profile still running | 后台拒绝了关闭请求，最新状态显示环境仍在运行。请稍后重试关闭。 | PASS |
| C08_vm_not_ready | Refresh returns ready=false | 关闭请求已受理，但隔离环境当前未就绪，暂无法确认环境是否已关闭及 Cookie 是否已加密保存。请点击刷新核对状态。 | PASS |
| C09_runtime_unavailable | Refresh returns runtime_unavailable=true | 关闭请求已受理，但客机浏览器运行态暂不可用，暂无法确认环境是否已关闭及 Cookie 是否已加密保存。请点击刷新核对状态。 \| banner=隔离环境已启动，但暂时无法读取客机浏览器运行状态。当前显示的“运行中”数量与各环境状态尚未确认，请点击重试刷新；若持续出现，请检查客机浏览器服务或导出诊断包。 | PASS |
| C10_target_missing_in_profiles | Refresh profiles array contains only profile B (target A missing) | 关闭请求已受理，但最新列表中未找到该环境记录，暂无法确认环境是否已关闭及 Cookie 是否已加密保存。请点击刷新核对状态。 | PASS |
| C11_refresh_failed | Follow-up GET /browser-profiles fails with network error | 关闭请求已受理，但刷新环境状态失败，暂无法确认环境是否已关闭及 Cookie 是否已加密保存。请点击刷新核对状态。 | PASS |
| C12_stale_refresh_late | Out-of-order stale refresh arrives late (refreshStale=true) | 关闭请求已受理，但状态刷新结果已过期，暂无法确认环境是否已关闭及 Cookie 是否已加密保存。请点击刷新核对状态。 | PASS |
| C13_noop_close_was_not_running | Close called when profile was already stopped (wasRunning=false) | 该环境未在运行，无需保存 Cookie。 | PASS |
| C14_closed_cookie_save_error_enospc | Profile closed (running=false) but cookie_save_error_code=ENOSPC | 环境窗口已关闭，但客机磁盘空间不足，Cookie 保存失败，登录状态可能未保留。请在设置中查看客机磁盘用量并清理缓存后再重新登录。 | PASS |
| C15_other_profile_error_isolated | Profile B has cookie_save_error while Profile A closes cleanly | A=已关闭环境并加密保存 Cookie \| B=Cookie 保存失败（客机磁盘空间不足），登录状态可能未保留。请在设置中查看客机磁盘用量并清理缓存后重试。 | PASS |
| C16_allowed_omitted_optional_fields | Go omitempty omits optional error/runtime fields on clean close | 已关闭环境并加密保存 Cookie | PASS |
| E01_enospc_close_error | Close throws ENOSPC with Windows path containing spaces | 环境窗口已关闭，但客机磁盘空间不足，Cookie 保存失败，登录状态可能未保留。请在设置中查看客机磁盘用量并清理缓存后再重新登录。 | PASS |
| E02_edquot_close_error | Close throws EDQUOT with POSIX path containing spaces | 关闭环境失败（客机磁盘空间不足），环境仍在运行且 Cookie 可能无法保存。请先在设置中清理客机磁盘空间后重试关闭。 | PASS |
| E03_http_507_insufficient_storage | Close throws HTTP 507 status | 环境窗口已关闭，但客机磁盘空间不足，Cookie 保存失败，登录状态可能未保留。请在设置中查看客机磁盘用量并清理缓存后再重新登录。 | PASS |
| E04_http_409_profile_busy | Close throws HTTP 409 / profile_busy while running | 该环境当前有其他操作正在进行，关闭请求未执行，环境仍在运行。请等待当前操作结束后重试关闭。 | PASS |
| E05_partial_close_cookie_fail | Close error indicates window closed but Cookie failed with raw UNC path | 环境窗口已关闭，但 Cookie 保存失败，登录状态可能未保留。请检查客机磁盘空间与运行状态后再重新登录。 | PASS |
| E06_session_override_error_sanitized | Profile has session_override_error with URL + query token | 区域或出口设置未完全生效，页面可能与档案配置不一致。请关闭并重新打开该环境，并核对代理设置。 | PASS |
| E07_navigation_error_sanitized | Profile has navigation_error with Basic auth credentials in URL | 启动页面未能打开，请检查网络、代理节点或出口配置后重试。 | PASS |
| E08_runtime_locale_config_vs_effective | Manual config Asia/Tokyo+ja-JP vs running runtime UTC+en-US+en_US | 配置时区:Asia/Tokyo · 配置语言:ja-JP \|\| 已生效: 时区 UTC · 语言 en-US · 区域 en_US（与配置不一致） | PASS |
| E09_windows_path_with_spaces_full_strip | Error string containing `C:\Program Files\My App\secret file.db` | 操作未能完成，详细技术信息已隐藏。请先刷新环境状态，检查客机运行状态、可用磁盘空间与代理设置后再重试；若仍失败，请在设置中导出诊断包。 | PASS |
| E10_unix_path_with_spaces_full_strip | Error string containing `/Users/synth user/Application Support/My App/vault.db` | 操作未能完成，详细技术信息已隐藏。请先刷新环境状态，检查客机运行状态、可用磁盘空间与代理设置后再重试；若仍失败，请在设置中导出诊断包。 | PASS |
| E11_drive_letter_and_bare_filename | Error string containing standalone `D:\` and `cookies.sqlite` | 操作未能完成，详细技术信息已隐藏。请先刷新环境状态，检查客机运行状态、可用磁盘空间与代理设置后再重试；若仍失败，请在设置中导出诊断包。 | PASS |
| E12_url_query_and_jwt_creds | Error string containing Bearer JWT + URL + query params | 操作未能完成，详细技术信息已隐藏。请先刷新环境状态，检查客机运行状态、可用磁盘空间与代理设置后再重试；若仍失败，请在设置中导出诊断包。 | PASS |
| E13_empty_error_actionable_zh_fallback | Empty / whitespace / bare-stub error detail | 操作未能完成，详细技术信息已隐藏。请先刷新环境状态，检查客机运行状态、可用磁盘空间与代理设置后再重试；若仍失败，请在设置中导出诊断包。 | PASS |
| E14_downloads_denied_and_chips | Profile has downloads_denied=true (with path reason) + dropped_partitioned_cookies=4 | 当前环境的独立下载目录隔离未能启用，已安全禁止下载以防止文件落入共享目录。请检查客机磁盘空间与目录权限后重新打开环境。 \| 有 4 条分区 Cookie（CHIPS）无法跨重启恢复，部分站点可能需要重新验证登录。 | PASS |
| E15_toast_list_card_consistency | Multiple notices deduplicated and identically formatted for list, card, and toast | 环境 #1：Cookie 保存失败（客机磁盘空间不足），登录状态可能未保留。请在设置中查看客机磁盘用量并清理缓存后重试。；区域或出口设置未完全生效，页面可能与档案配置不一致。请关闭并重新打开该环境，并核对代理设置。 | PASS |
| E16_stopped_profile_never_fakes_effective | Stopped profile configured with manual timezone must not display config as effective | 配置时区:Europe/Berlin · 配置语言:自动 \|\| 已生效: 未运行（仅显示配置） | PASS |
