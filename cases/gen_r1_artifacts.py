import hashlib, json, os
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent

def sha256_file(p: Path) -> str:
    h = hashlib.sha256()
    with p.open("rb") as f:
        for chunk in iter(lambda: f.read(65536), b""):
            h.update(chunk)
    return h.hexdigest()

def line_count(p: Path) -> int:
    with p.open("rb") as f:
        return sum(1 for _ in f)

# 1. Generate scope.tsv from actual files in pr19-orig and pr18-orig
scope_targets = [
    ("0a9f2a3d609cd27f724a75d500eb4ce5c84e4707", "worktrees/pr19-orig", "ui/src/account-lock.mjs", "AccountProvider/createAccountController", "account-lock.test.mjs,account-operation.test.mjs", "act() misses 401 session invalidation & sequence bump; locked() has no event provenance"),
    ("0a9f2a3d609cd27f724a75d500eb4ce5c84e4707", "worktrees/pr19-orig", "ui/src/account.jsx", "Workbench->AccountProvider->AccountGate/AccountSignInForm/AccountRecovery", "indirect via account-lock.test.mjs only (no DOM/browser test)", "listens bare cage-account-locked; no cage-session-expired; AccountRecovery lacks operationCurrent guard; unmount does not block late act()"),
    ("0a9f2a3d609cd27f724a75d500eb4ce5c84e4707", "worktrees/pr19-orig", "ui/src/api.js", "all UI API and upload callers", "client-context.test.mjs", "dispatches bare Event('cage-account-locked') without connection/account/generation provenance in api() and uploadFile(); no 401 expiry provenance event; dispatches 423 before connection check"),
    ("0a9f2a3d609cd27f724a75d500eb4ce5c84e4707", "worktrees/pr19-orig", "ui/src/client-context.mjs", "api.js,account.jsx", "client-context.test.mjs", "connection_id check runs after 423 dispatch in api.js"),
    ("0a9f2a3d609cd27f724a75d500eb4ce5c84e4707", "worktrees/pr19-orig", "ui/src/account-lock.test.mjs", "node --test", "29 unit tests", "tests controller.locked() directly only; zero api.js->window->listener tests; zero act() final-401 + in-flight refresh rebound tests"),
    ("0a9f2a3d609cd27f724a75d500eb4ce5c84e4707", "worktrees/pr19-orig", "ui/src/account-operation.test.mjs", "node --test", "18 unit tests", "tests refresh 401 with late key only; does not test create/unlock/reset 401 with in-flight unlocked=true refresh"),
    ("4a97141a3abaf4bc02fc527aca965766313ee589", "worktrees/pr18-orig", "ui/src/browser-profiles.jsx", "main.jsx->BrowserProfilesPanel", "NONE (0 UI tests)", "handleClose always claims '已关闭环境并加密保存 Cookie'; ignores runtime_unavailable, cookie_save_error(_code), session_override_error, navigation_error, runtime_locale; no stale-refresh seq guard; rotate/delete confirm uses wrong prop names message/confirmLabel; proxy settings link uses 'proxy' instead of 'network'; no path/URL sanitization on error notices"),
    ("4a97141a3abaf4bc02fc527aca965766313ee589", "worktrees/pr18-orig", "internal/workbench/browser_profiles.go", "workbench server (read-only ref)", "browser_profiles_test.go", "backend contract reference: omitempty on running/runtime_locale/cookie_save_error(_code)/session_override_error/navigation_error"),
    ("4a97141a3abaf4bc02fc527aca965766313ee589", "worktrees/pr18-orig", "internal/workbench/browser_profiles_http.go", "workbench HTTP routes (read-only ref)", "browser_profiles*_test.go", "backend contract reference: POST /close returns {ok:true,id}; 409 lockLane; 400 flattened errors; 507 disk_full -> 400 text/plain; host path leak on ensureAccountNetworkKind"),
    ("4a97141a3abaf4bc02fc527aca965766313ee589", "worktrees/pr18-orig", "ui/src/browser-uploads.jsx", "main.jsx,account-desktops.jsx,claude-desktop.jsx,plugin-desktop-app.jsx (A3 read-only)", "NONE (0 UI tests)", "ignores uploadFile/uploadHostFiles/finish return values ({ok:false},false,null,error,code); no A->B request/target switch guard on choose(); select() does not hide modal on finish or reset file input; choose() button not disabled while native picker open"),
    ("4a97141a3abaf4bc02fc527aca965766313ee589", "worktrees/pr18-orig", "ui/src/file-transfer.js", "paste/drop upload callers (A3 read-only)", "file-transfer.test.mjs", "does not validate {ok:false}/null/error receipts from uploadFile/uploadHostFiles/finish"),
    ("4a97141a3abaf4bc02fc527aca965766313ee589", "worktrees/pr18-orig", "ui/src/image-transfer.js", "clipboard paste callers (A3 read-only)", "clipboard-paste.test.mjs", "paste transfer receipt checks"),
]

scope_lines = ["commit\trel_path\tsha256\tread_range\tcallers\texisting_tests\tblind_spots"]
for commit, wt, rel, callers, tests, blind in scope_targets:
    p = ROOT / wt / rel
    lc = line_count(p)
    h = sha256_file(p)
    scope_lines.append(f"{commit}\t{rel}\t{h}\t1-{lc}/{lc}\t{callers}\t{tests}\t{blind}")
(ROOT / "scope.tsv").write_text("\n".join(scope_lines) + "\n", encoding="utf-8")

# 2. Generate frozen mandatory plan.jsonl
plan_rows = [
    # Round 1
    {"case_id": "R1-ENV-01", "round": 1, "domain": "baseline", "input": "host_toolchains_and_7_commits", "expected": "all_7_commits_verified_and_isolated_worktrees_created", "entrypoint": "versions.json", "env": "windows11+wsl2", "assertion_id": "A-R1-ENV", "min_samples": 1, "seed": 2026121801},
    {"case_id": "R1-PR19-BASE", "round": 1, "domain": "401_renew", "input": "pr19_orig_0a9f2a3", "expected": "29_account_lock_and_501_ui_pass_lint_0", "entrypoint": "node --test ui/src/account-lock.test.mjs", "env": "node24-win", "assertion_id": "A-R1-PR19", "min_samples": 1, "seed": 2026121801},
    {"case_id": "R1-PR18-BASE", "round": 1, "domain": "profile_notices_errors", "input": "pr18_orig_4a97141", "expected": "431_ui_pass_lint_0", "entrypoint": "npm --prefix ui test", "env": "node24-win", "assertion_id": "A-R1-PR18", "min_samples": 1, "seed": 2026121801},
    {"case_id": "R1-VERIFIER-SELF", "round": 1, "domain": "baseline", "input": "5_tamper_mutations", "expected": "clean_pass_and_5_tampers_rejected", "entrypoint": "python verify_evidence.py --self-test", "env": "python312-win", "assertion_id": "A-R1-VERIFY", "min_samples": 1, "seed": 2026121801},
    # Round 2
    {"case_id": "R2-HARNESS-CTRL", "round": 2, "domain": "401_renew", "input": "controllable_clock_and_real_api_controller", "expected": "T0_to_T4_observable_without_mocking_controller", "entrypoint": "cases/a1_controller_driver.mjs", "env": "node24-win", "assertion_id": "A-R2-CTRL", "min_samples": 1, "seed": 2026121801},
    {"case_id": "R2-HARNESS-BROWSER", "round": 2, "domain": "session_switch_forms", "input": "built_react_account_ui_in_chromium_cdp", "expected": "T0_to_T4_dom_frame_focus_a11y_click_captured", "entrypoint": "cases/v2_browser_driver.mjs", "env": "chromium-cdp-win", "assertion_id": "A-R2-CDP", "min_samples": 1, "seed": 2026121801},
    # Round 3 (A1 401 rebound: before RED + after GREEN across 3 entrypoints & edge matrix)
    {"case_id": "R3-401-CREATE-REBOUND", "round": 3, "domain": "401_renew", "input": "create_final_401_with_inflight_unlocked_refresh", "expected": "before_rebounds_after_stays_expired_zero_exposure", "entrypoint": "cases/a1_controller_driver.mjs", "env": "node24-win", "assertion_id": "A-R3-401-CREATE", "min_samples": 2, "seed": 2026121801},
    {"case_id": "R3-401-UNLOCK-REBOUND", "round": 3, "domain": "401_renew", "input": "unlock_final_401_with_inflight_unlocked_refresh", "expected": "before_rebounds_after_stays_expired_zero_exposure", "entrypoint": "cases/a1_controller_driver.mjs", "env": "node24-win", "assertion_id": "A-R3-401-UNLOCK", "min_samples": 2, "seed": 2026121801},
    {"case_id": "R3-401-RESET-REBOUND", "round": 3, "domain": "401_renew", "input": "recovery_reset_final_401_with_inflight_unlocked_refresh", "expected": "before_rebounds_after_stays_expired_zero_exposure", "entrypoint": "cases/a1_controller_driver.mjs", "env": "node24-win", "assertion_id": "A-R3-401-RESET", "min_samples": 2, "seed": 2026121801},
    {"case_id": "R3-401-RENEW-MATRIX", "round": 3, "domain": "401_renew", "input": "renew_ok_vs_renew_401_vs_renew_fail_vs_no_native_vs_late_401_vs_abort_unmount", "expected": "valid_renew_keeps_session_late_401_never_wipes_new_login", "entrypoint": "cases/a1_controller_driver.mjs", "env": "node24-win", "assertion_id": "A-R3-RENEW", "min_samples": 8, "seed": 2026121801},
    # Round 4 (A1 real-event 423 attribution)
    {"case_id": "R4-423-SAMECONN-A-TO-B", "round": 4, "domain": "423_event_source", "input": "same_conn_A_unlock_then_B_unlocked_then_A_423_via_api_event", "expected": "before_falsely_locks_B_after_B_stays_unlocked_and_focused", "entrypoint": "cases/a1_controller_driver.mjs", "env": "node24-win", "assertion_id": "A-R4-423-AB", "min_samples": 2, "seed": 2026121801},
    {"case_id": "R4-423-REAL-CURRENT-POS", "round": 4, "domain": "423_event_source", "input": "current_valid_account_real_423_via_api_and_uploadFile", "expected": "immediately_covers_workspace_and_blocks_interaction", "entrypoint": "cases/a1_controller_driver.mjs", "env": "node24-win", "assertion_id": "A-R4-423-POS", "min_samples": 2, "seed": 2026121801},
    {"case_id": "R4-423-FULL-MATRIX", "round": 4, "domain": "423_event_source", "input": "ABA_relogin_conn_switch_repeat_423_upload_source_interleaved_403_401_200_423", "expected": "zero_false_lock_zero_input_wipe_real_lock_immediate", "entrypoint": "cases/a1_controller_driver.mjs", "env": "node24-win", "assertion_id": "A-R4-423-MAT", "min_samples": 12, "seed": 2026121801},
    # Round 5 (Real Chromium 60 numbered interleavings + 1,000 browser engine rounds)
    {"case_id": "R5-BROWSER-60-MATRIX", "round": 5, "domain": "session_switch_forms", "input": "36_401_plus_24_423_real_chromium_built_react_window", "expected": "zero_frame_exposure_zero_false_lock_T0_to_T4_verified", "entrypoint": "cases/v2_browser_driver.mjs", "env": "chromium-cdp-win", "assertion_id": "A-R5-60", "min_samples": 60, "seed": 2026121801},
    {"case_id": "R5-BROWSER-1000-ROUNDS", "round": 5, "domain": "session_switch_forms", "input": "1000_real_chromium_state_switch_reorder_repeat_ime_route_mount", "expected": "1000_real_browser_rounds_verified_no_transient_leak", "entrypoint": "cases/v2_browser_driver.mjs", "env": "chromium-cdp-win", "assertion_id": "A-R5-1000", "min_samples": 1000, "seed": 2026121801},
    # Round 6 (A2 #18 Browser Profile Notices)
    {"case_id": "R6-A2-CLOSE-COOKIE-SEPARATION", "round": 6, "domain": "profile_notices_errors", "input": "close_accepted_closed_saved_failed_unconfirmed_running_omitted_stale_refresh", "expected": "never_false_cookie_saved_distinguishes_all_5_states", "entrypoint": "cases/a2_profiles_driver.mjs", "env": "node24+chromium-win", "assertion_id": "A-R6-CLOSE", "min_samples": 16, "seed": 2026121801},
    {"case_id": "R6-A2-ERRORS-AND-SANITIZATION", "round": 6, "domain": "profile_notices_errors", "input": "ENOSPC_EDQUOT_507_409_profile_busy_override_nav_locale_space_paths_urls_creds", "expected": "zero_sensitive_leak_actionable_zh_fallback_list_card_toast_match", "entrypoint": "cases/a2_profiles_driver.mjs", "env": "node24+chromium-win", "assertion_id": "A-R6-SANITIZE", "min_samples": 16, "seed": 2026121801},
    {"case_id": "R6-A2-BROWSER-BREAKPOINTS", "round": 6, "domain": "profile_notices_errors", "input": "long_zh_narrow_wide_zoom_keyboard_repeat_click_real_chromium", "expected": "accessible_no_overlap_accurate_notices_across_views", "entrypoint": "cases/v2_browser_driver.mjs", "env": "chromium-cdp-win", "assertion_id": "A-R6-CDP", "min_samples": 8, "seed": 2026121801},
    # Round 7 (A3 #18 Upload Window — read-only!)
    {"case_id": "R7-A3-UPLOAD-WEB-AND-NATIVE", "round": 7, "domain": "upload_window_receipts", "input": "web_and_native_picker_ok_false_finish_false_null_code_missing_received_switch_AB", "expected": "real_baseline_defects_captured_as_fail_positive_cases_pass_readonly", "entrypoint": "cases/v2_upload_a3_driver.mjs", "env": "chromium-cdp-win", "assertion_id": "A-R7-A3", "min_samples": 20, "seed": 2026121801},
    {"case_id": "R7-A3-G2-CANDIDATE", "round": 7, "domain": "upload_window_receipts", "input": "gemini_g2_upload_patch_and_upload_cases_json", "expected": "blocked_until_g2_patch_received", "entrypoint": "cases/v2_upload_a3_driver.mjs", "env": "unavailable_patch_not_provided", "assertion_id": "A-R7-G2", "min_samples": 1, "seed": 2026121801},
    # Round 8 (100k stress + 5,000 rounds + 1/10/100/1000 mount/unmount + 60-min continuous browser stability)
    {"case_id": "R8-STRESS-100K-5DOMAINS", "round": 8, "domain": "401_renew", "input": "100000_semantically_deduped_5domains_3factor_cross_seeds_2026121801_02_03", "expected": "ge_100000_dedup_ge_10000_each_ge_10000_real_ctrl_ge_5000_rounds", "entrypoint": "cases/v2_stress_100k.mjs", "env": "node24-win", "assertion_id": "A-R8-100K", "min_samples": 100000, "seed": 2026121801},
    {"case_id": "R8-MOUNT-UNMOUNT-1000", "round": 8, "domain": "session_switch_forms", "input": "mount_unmount_1_10_100_1000_dev_vs_prod_listener_check", "expected": "zero_duplicate_event_dispatch_zero_listener_leak", "entrypoint": "cases/v2_browser_driver.mjs", "env": "chromium-cdp-win", "assertion_id": "A-R8-MOUNT", "min_samples": 4, "seed": 2026121801},
    {"case_id": "R8-STABILITY-60MIN", "round": 8, "domain": "stability_60m", "input": "60min_continuous_real_chromium_mixed_ops_30s_sampling", "expected": "ge_120_samples_bounded_heap_listeners_timers_inflight_detached_nodes", "entrypoint": "cases/v2_stability_60m.mjs", "env": "chromium-cdp-win", "assertion_id": "A-R8-60M", "min_samples": 120, "seed": 2026121801},
    # Round 9 (7 Negative Controls + Deterministic SHA-256 Spot-check)
    {"case_id": "R9-NEG-CONTROLS-7", "round": 9, "domain": "401_renew", "input": "7_mandatory_injected_faults_and_5_positive_counterexamples", "expected": "all_7_negative_controls_turn_red_and_all_5_positives_pass", "entrypoint": "cases/v2_neg_controls.mjs", "env": "node24+chromium-win", "assertion_id": "A-R9-NEG", "min_samples": 12, "seed": 2026121801},
    {"case_id": "R9-SPOTCHECK-20X5", "round": 9, "domain": "baseline", "input": "sha256_plan_plus_run_id_lowest_20_per_domain_plus_all_blockers", "expected": "zero_contradictions_all_replays_match", "entrypoint": "replay_case.py", "env": "python312+node24", "assertion_id": "A-R9-SPOT", "min_samples": 100, "seed": 2026121802},
    # Round 10 (Clean Apply, Full Regression, Archive Self-Verification)
    {"case_id": "R10-CLEAN-APPLY-AND-REGRESS", "round": 10, "domain": "baseline", "input": "apply_A1_on_pr19_apply_A2_on_pr18_run_full_suites_and_unpack_archive", "expected": "all_patches_clean_apply_build_lint_test_verify_evidence_exit_0", "entrypoint": "cases/r10_clean_verify.ps1", "env": "win11+chromium", "assertion_id": "A-R10-FINAL", "min_samples": 3, "seed": 2026121803},
]

plan_path = ROOT / "plan.jsonl"
plan_path.write_text("\n".join(json.dumps(r, ensure_ascii=False) for r in plan_rows) + "\n", encoding="utf-8")
plan_sha = sha256_file(plan_path)
(ROOT / "plan.sha256").write_text(f"{plan_sha}  plan.jsonl\n", encoding="utf-8")

# 3. Record Round 1 real execution rows into runs.jsonl + batch-r1.meta.json
r1_log_text = "\n".join([
    f"versions.json sha256={sha256_file(ROOT / 'versions.json')}",
    f"scope.tsv sha256={sha256_file(ROOT / 'scope.tsv')}",
    f"plan.jsonl sha256={plan_sha}",
    f"pr19-account-lock-test.log sha256={sha256_file(ROOT / 'rounds/01/pr19-account-lock-test.log')} exit=0 pass=29 fail=0",
    f"pr19-npm-test.log sha256={sha256_file(ROOT / 'rounds/01/pr19-npm-test.log')} exit=0 pass=501 fail=0",
    f"pr19-lint.log sha256={sha256_file(ROOT / 'rounds/01/pr19-lint.log')} exit=0",
    f"pr18-npm-test.log sha256={sha256_file(ROOT / 'rounds/01/pr18-npm-test.log')} exit=0 pass=431 fail=0",
    f"pr18-lint.log sha256={sha256_file(ROOT / 'rounds/01/pr18-lint.log')} exit=0",
    f"verify-selftest.json sha256={sha256_file(ROOT / 'rounds/01/verify-selftest.json')} exit=0 tampers_rejected=5/5",
]) + "\n"
r1_ev = ROOT / "evidence/batch-r1.log"
r1_ev.write_text(r1_log_text, encoding="utf-8")
r1_ev_sha = sha256_file(r1_ev)

r1_runs = [
    {"run_id": "R1-0001", "case_id": "R1-ENV-01", "round": 1, "domain": "baseline", "commit": "0a9f2a3d609cd27f724a75d500eb4ce5c84e4707", "patch_hash": "none", "seed": 2026121801, "input_hash": sha256_file(ROOT / "versions.json")[:16], "event_order": "fetch->verify7->clone5->probe", "entrypoint": "versions.json", "assertion_id": "A-R1-ENV", "expected": "all_7_commits_present", "observed": "all_7_commits_verified_5_worktrees_created", "status": "pass", "duration_ms": 29000, "batch_id": "batch-r1", "evidence_ref": "evidence/batch-r1.log", "evidence_sha256": r1_ev_sha, "phase": "baseline", "execution_layer": "real_unit_test"},
    {"run_id": "R1-0002", "case_id": "R1-PR19-BASE", "round": 1, "domain": "401_renew", "commit": "0a9f2a3d609cd27f724a75d500eb4ce5c84e4707", "patch_hash": "none", "seed": 2026121801, "input_hash": sha256_file(ROOT / "rounds/01/pr19-account-lock-test.log")[:16], "event_order": "account_lock_29->lint->npm_test_501", "entrypoint": "node --test ui/src/account-lock.test.mjs", "assertion_id": "A-R1-PR19", "expected": "exit_0", "observed": "account_lock=29/29,npm_test=501/501,lint=0", "status": "pass", "duration_ms": 8228, "batch_id": "batch-r1", "evidence_ref": "evidence/batch-r1.log", "evidence_sha256": r1_ev_sha, "phase": "baseline", "execution_layer": "real_unit_test"},
    {"run_id": "R1-0003", "case_id": "R1-PR18-BASE", "round": 1, "domain": "profile_notices_errors", "commit": "4a97141a3abaf4bc02fc527aca965766313ee589", "patch_hash": "none", "seed": 2026121801, "input_hash": sha256_file(ROOT / "rounds/01/pr18-npm-test.log")[:16], "event_order": "lint->npm_test_431", "entrypoint": "npm --prefix ui test", "assertion_id": "A-R1-PR18", "expected": "exit_0", "observed": "npm_test=431/431,lint=0", "status": "pass", "duration_ms": 7665, "batch_id": "batch-r1", "evidence_ref": "evidence/batch-r1.log", "evidence_sha256": r1_ev_sha, "phase": "baseline", "execution_layer": "real_unit_test"},
    {"run_id": "R1-0004", "case_id": "R1-VERIFIER-SELF", "round": 1, "domain": "baseline", "commit": "0a9f2a3d609cd27f724a75d500eb4ce5c84e4707", "patch_hash": "none", "seed": 2026121801, "input_hash": sha256_file(ROOT / "rounds/01/verify-selftest.json")[:16], "event_order": "clean_ok->del->dup->hash->fail2pass->skip2pass", "entrypoint": "python verify_evidence.py --self-test", "assertion_id": "A-R1-VERIFY", "expected": "5_of_5_tampers_rejected", "observed": "5_of_5_tampers_rejected_clean_ok", "status": "pass", "duration_ms": 180, "batch_id": "batch-r1", "evidence_ref": "evidence/batch-r1.log", "evidence_sha256": r1_ev_sha, "phase": "baseline", "execution_layer": "real_unit_test"},
]
(ROOT / "runs.jsonl").write_text("\n".join(json.dumps(r, ensure_ascii=False) for r in r1_runs) + "\n", encoding="utf-8")
(ROOT / "evidence/batch-r1.meta.json").write_text(json.dumps({
    "batch_id": "batch-r1",
    "round": 1,
    "log_path": "evidence/batch-r1.log",
    "log_sha256": r1_ev_sha,
    "counts": {"pass": 4, "fail": 0, "error": 0, "skip": 0, "blocked": 0, "not_run": 0},
}, indent=2), encoding="utf-8")

print(json.dumps({"plan_sha256": plan_sha, "scope_rows": len(scope_lines)-1, "plan_rows": len(plan_rows), "r1_runs": len(r1_runs)}, indent=2))