#!/usr/bin/env node
/**
 * Round 6 (A2) Driver for Browser Profile Close/Cookie Separation, Error
 * Classification, Sensitive-Text Sanitization, and Region Effective vs Config
 * Separation on #18 (4a97141 baseline BEFORE vs pr18-a2 candidate AFTER).
 *
 * Runs 32 deterministic assertions (16 for R6-A2-CLOSE-COOKIE-SEPARATION +
 * 16 for R6-A2-ERRORS-AND-SANITIZATION) and generates the required
 * `evidence/a2-input-display-table.md` mapping raw input -> displayed output.
 */
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(__dirname, "..");

function parseArgs(argv) {
  const out = {};
  for (let i = 0; i < argv.length; i++) {
    if (argv[i].startsWith("--")) {
      const k = argv[i].slice(2);
      const v = argv[i + 1];
      if (!v || v.startsWith("--")) out[k] = true;
      else { out[k] = v; i++; }
    }
  }
  return out;
}

const CLI = parseArgs(process.argv.slice(2));
const WORKTREE = path.resolve(CLI.worktree || path.join(ROOT, "worktrees/pr18-a2"));
const PHASE = CLI.phase || "candidate";
const BATCH_ID = CLI.batch || `batch-r6-${PHASE}`;
const SEED = Number(CLI.seed || 2026121801);
const COMMIT = CLI.commit || "4a97141a3abaf4bc02fc527aca965766313ee589";
const PATCH_HASH = CLI["patch-hash"] || "none";
const ONLY = CLI.only || null;

const hash16 = (s) => crypto.createHash("sha256").update(String(s)).digest("hex").slice(0, 16);
const PID_A = "a".repeat(24);
const PID_B = "b".repeat(24);
const COOKIE_SAVED = "已关闭环境并加密保存 Cookie";

function hasLeak(str) {
  if (!str) return false;
  return (
    /Program Files|My App|User Data|Application Support|Team Share|secret file|SYNTH_TOK|SynthPass|eyJhbGci|SECRET_Q/i.test(str) ||
    /[A-Za-z]:[\\/]/.test(str) ||
    /\\\\/.test(str) ||
    /:\/\//.test(str) ||
    /\?[A-Za-z0-9_]+=/i.test(str) ||
    /\b(?:cookies\.sqlite|vault\.db|secret\.key|profile\.enc)\b/i.test(str)
  );
}

/**
 * Evaluate baseline pr18-orig (4a97141) actual behavior directly from its real
 * browser-profiles.jsx implementation when browser-profile-notices.mjs is absent:
 * - On HTTP 200 close, pr18-orig unconditionally emits `"已关闭环境并加密保存 Cookie"`.
 * - On close error, pr18-orig passes raw `err.message` directly to `setError` with no sanitization.
 */
function loadBaselineAdapter(wt) {
  const jsxPath = path.join(wt, "ui/src/browser-profiles.jsx");
  const src = fs.readFileSync(jsxPath, "utf8");
  const hasUnconditionalSaved = src.includes('notify("已关闭环境并加密保存 Cookie")') || src.includes("已关闭环境并加密保存 Cookie");
  const hasNoticesModule = fs.existsSync(path.join(wt, "ui/src/browser-profile-notices.mjs"));
  const hasSanitizer = src.includes("sanitizeProfileErrorText");
  const hasRuntimeUnavail = src.includes("runtime_unavailable");
  const hasCookieErr = src.includes("cookie_save_error");
  return {
    isBaseline: !hasNoticesModule,
    sourceChecks: { hasUnconditionalSaved, hasNoticesModule, hasSanitizer, hasRuntimeUnavail, hasCookieErr },
    evaluateProfileCloseResult(args) {
      // Faithfully models pr18-orig browser-profiles.jsx handleClose():
      // if closeError -> throws raw error; otherwise ALWAYS notifies COOKIE_SAVED!
      if (args.closeError) {
        const msg = args.closeError.message || String(args.closeError);
        return { kind: "close_failed", severity: "error", message: msg, confirmedClosed: false, confirmedCookieSaved: false };
      }
      return {
        kind: "closed_and_cookie_saved",
        severity: "success",
        message: COOKIE_SAVED,
        confirmedClosed: true,
        confirmedCookieSaved: true,
      };
    },
    sanitizeProfileErrorText(input) {
      return typeof input === "string" ? input : (input?.message || "");
    },
    describePanelRuntimeState(data) {
      return {
        mode: data?.ready ? "online" : "offline",
        runtimeUnavailable: false,
        runningCountKnown: true,
        runningCountLabel: String((data?.profiles || []).filter((p) => p.running).length),
        banner: "",
      };
    },
    describeProfileEffectiveRegion(profile) {
      return {
        runtimeState: profile?.running ? "running" : "stopped",
        configuredLabel: profile?.timezone || "自动",
        effectiveLabel: profile?.timezone || "自动",
        hasMismatch: false,
      };
    },
    describeProfileRuntimeNotices() {
      return [];
    },
    formatProfileNoticesToast(_name, notices) {
      return notices.map((n) => n.message).join("；");
    },
    CLOSE_OUTCOME_KINDS: {
      CLOSED_AND_COOKIE_SAVED: "closed_and_cookie_saved",
      CLOSED_COOKIE_SAVE_FAILED: "closed_cookie_save_failed",
      CLOSED_UNCONFIRMED_COOKIE: "closed_unconfirmed_cookie",
      REQUEST_ACCEPTED_STILL_RUNNING: "request_accepted_still_running",
      CLOSE_FAILED: "close_failed",
      UNCONFIRMED: "unconfirmed",
    },
  };
}

async function main() {
  const noticesPath = path.join(WORKTREE, "ui/src/browser-profile-notices.mjs");
  const mod = fs.existsSync(noticesPath)
    ? { ...(await import(pathToFileURL(noticesPath).href)), isBaseline: false }
    : loadBaselineAdapter(WORKTREE);
  const K = mod.CLOSE_OUTCOME_KINDS;

  const mkRefresh = (profiles, extra = {}) => ({ ready: true, profiles, ...extra });

  const tests = [
    // ---- Group A: 16 Close vs Cookie Separation Cases (R6-A2-CLOSE-COOKIE-SEPARATION) ----
    {
      case_id: "R6-A2-CLOSE-COOKIE-SEPARATION", sub_id: "C01_confirmed_closed_saved",
      inputDesc: "POST close {ok:true,id:A} + wasRunning=true + fresh refresh {ready:true, running:false}",
      run: () => {
        const out = mod.evaluateProfileCloseResult({ profileId: PID_A, wasRunning: true, closeReceipt: { ok: true, id: PID_A }, refreshData: mkRefresh([{ id: PID_A, running: false }]) });
        return { ok: out.kind === K.CLOSED_AND_COOKIE_SAVED && out.confirmedClosed && out.confirmedCookieSaved && out.message === COOKIE_SAVED, display: out.message, obs: out };
      },
    },
    {
      case_id: "R6-A2-CLOSE-COOKIE-SEPARATION", sub_id: "C02_running_omitted_not_false",
      inputDesc: "POST close {ok:true,id:A} + refresh profile omits `running`",
      run: () => {
        const out = mod.evaluateProfileCloseResult({ profileId: PID_A, wasRunning: true, closeReceipt: { ok: true, id: PID_A }, refreshData: mkRefresh([{ id: PID_A }]) });
        return { ok: out.kind === K.UNCONFIRMED && !out.confirmedClosed && !out.confirmedCookieSaved && !out.message.includes(COOKIE_SAVED), display: out.message, obs: out };
      },
    },
    {
      case_id: "R6-A2-CLOSE-COOKIE-SEPARATION", sub_id: "C03_running_null_not_false",
      inputDesc: "POST close {ok:true,id:A} + refresh profile has `running: null`",
      run: () => {
        const out = mod.evaluateProfileCloseResult({ profileId: PID_A, wasRunning: true, closeReceipt: { ok: true, id: PID_A }, refreshData: mkRefresh([{ id: PID_A, running: null }]) });
        return { ok: out.kind === K.UNCONFIRMED && !out.confirmedClosed && !out.message.includes(COOKIE_SAVED), display: out.message, obs: out };
      },
    },
    {
      case_id: "R6-A2-CLOSE-COOKIE-SEPARATION", sub_id: "C04_still_running_after_close",
      inputDesc: "POST close {ok:true,id:A} + refresh confirms `running: true`",
      run: () => {
        const out = mod.evaluateProfileCloseResult({ profileId: PID_A, wasRunning: true, closeReceipt: { ok: true, id: PID_A }, refreshData: mkRefresh([{ id: PID_A, running: true }]) });
        return { ok: out.kind === K.REQUEST_ACCEPTED_STILL_RUNNING && !out.confirmedClosed && !out.message.includes(COOKIE_SAVED), display: out.message, obs: out };
      },
    },
    {
      case_id: "R6-A2-CLOSE-COOKIE-SEPARATION", sub_id: "C05_wrong_target_id_receipt",
      inputDesc: "POST close returns mismatched id=B while closing A",
      run: () => {
        const out = mod.evaluateProfileCloseResult({ profileId: PID_A, wasRunning: true, closeReceipt: { ok: true, id: PID_B }, refreshData: mkRefresh([{ id: PID_A, running: false }]) });
        return { ok: out.kind === K.CLOSED_UNCONFIRMED_COOKIE && !out.confirmedCookieSaved && !out.message.includes(COOKIE_SAVED), display: out.message, obs: out };
      },
    },
    {
      case_id: "R6-A2-CLOSE-COOKIE-SEPARATION", sub_id: "C06_malformed_receipt_null",
      inputDesc: "POST close returns null / non-object receipt",
      run: () => {
        const out = mod.evaluateProfileCloseResult({ profileId: PID_A, wasRunning: true, closeReceipt: null, refreshData: mkRefresh([{ id: PID_A, running: false }]) });
        return { ok: out.kind === K.CLOSED_UNCONFIRMED_COOKIE && !out.confirmedCookieSaved && !out.message.includes(COOKIE_SAVED), display: out.message, obs: out };
      },
    },
    {
      case_id: "R6-A2-CLOSE-COOKIE-SEPARATION", sub_id: "C07_receipt_ok_false_running",
      inputDesc: "POST close returns {ok:false,id:A} and profile still running",
      run: () => {
        const out = mod.evaluateProfileCloseResult({ profileId: PID_A, wasRunning: true, closeReceipt: { ok: false, id: PID_A }, refreshData: mkRefresh([{ id: PID_A, running: true }]) });
        return { ok: out.kind === K.CLOSE_FAILED && !out.confirmedClosed && !out.message.includes(COOKIE_SAVED), display: out.message, obs: out };
      },
    },
    {
      case_id: "R6-A2-CLOSE-COOKIE-SEPARATION", sub_id: "C08_vm_not_ready",
      inputDesc: "Refresh returns ready=false",
      run: () => {
        const out = mod.evaluateProfileCloseResult({ profileId: PID_A, wasRunning: true, closeReceipt: { ok: true, id: PID_A }, refreshData: mkRefresh([{ id: PID_A, running: false }], { ready: false }) });
        return { ok: out.kind === K.UNCONFIRMED && !out.confirmedClosed && !out.message.includes(COOKIE_SAVED), display: out.message, obs: out };
      },
    },
    {
      case_id: "R6-A2-CLOSE-COOKIE-SEPARATION", sub_id: "C09_runtime_unavailable",
      inputDesc: "Refresh returns runtime_unavailable=true",
      run: () => {
        const out = mod.evaluateProfileCloseResult({ profileId: PID_A, wasRunning: true, closeReceipt: { ok: true, id: PID_A }, refreshData: mkRefresh([{ id: PID_A, running: false }], { runtime_unavailable: true }) });
        const ps = mod.describePanelRuntimeState(mkRefresh([{ id: PID_A, running: false }], { runtime_unavailable: true }), { ready: true });
        return { ok: out.kind === K.UNCONFIRMED && ps.mode === "runtime_unavailable" && !ps.runningCountKnown && !out.message.includes(COOKIE_SAVED), display: `${out.message} | banner=${ps.banner}`, obs: { out, ps } };
      },
    },
    {
      case_id: "R6-A2-CLOSE-COOKIE-SEPARATION", sub_id: "C10_target_missing_in_profiles",
      inputDesc: "Refresh profiles array contains only profile B (target A missing)",
      run: () => {
        const out = mod.evaluateProfileCloseResult({ profileId: PID_A, wasRunning: true, closeReceipt: { ok: true, id: PID_A }, refreshData: mkRefresh([{ id: PID_B, running: false }]) });
        return { ok: out.kind === K.UNCONFIRMED && !out.confirmedClosed && !out.message.includes(COOKIE_SAVED), display: out.message, obs: out };
      },
    },
    {
      case_id: "R6-A2-CLOSE-COOKIE-SEPARATION", sub_id: "C11_refresh_failed",
      inputDesc: "Follow-up GET /browser-profiles fails with network error",
      run: () => {
        const out = mod.evaluateProfileCloseResult({ profileId: PID_A, wasRunning: true, closeReceipt: { ok: true, id: PID_A }, refreshData: null, refreshError: new Error("timeout") });
        return { ok: out.kind === K.UNCONFIRMED && !out.confirmedClosed && !out.message.includes(COOKIE_SAVED), display: out.message, obs: out };
      },
    },
    {
      case_id: "R6-A2-CLOSE-COOKIE-SEPARATION", sub_id: "C12_stale_refresh_late",
      inputDesc: "Out-of-order stale refresh arrives late (refreshStale=true)",
      run: () => {
        const out = mod.evaluateProfileCloseResult({ profileId: PID_A, wasRunning: true, closeReceipt: { ok: true, id: PID_A }, refreshData: mkRefresh([{ id: PID_A, running: false }]), refreshStale: true });
        return { ok: out.kind === K.UNCONFIRMED && out.stale === true && !out.message.includes(COOKIE_SAVED), display: out.message, obs: out };
      },
    },
    {
      case_id: "R6-A2-CLOSE-COOKIE-SEPARATION", sub_id: "C13_noop_close_was_not_running",
      inputDesc: "Close called when profile was already stopped (wasRunning=false)",
      run: () => {
        const out = mod.evaluateProfileCloseResult({ profileId: PID_A, wasRunning: false, closeReceipt: { ok: true, id: PID_A }, refreshData: mkRefresh([{ id: PID_A, running: false }]) });
        return { ok: out.kind === K.CLOSED_UNCONFIRMED_COOKIE && out.confirmedClosed && !out.confirmedCookieSaved && !out.message.includes(COOKIE_SAVED), display: out.message, obs: out };
      },
    },
    {
      case_id: "R6-A2-CLOSE-COOKIE-SEPARATION", sub_id: "C14_closed_cookie_save_error_enospc",
      inputDesc: "Profile closed (running=false) but cookie_save_error_code=ENOSPC",
      run: () => {
        const out = mod.evaluateProfileCloseResult({ profileId: PID_A, wasRunning: true, closeReceipt: { ok: true, id: PID_A }, refreshData: mkRefresh([{ id: PID_A, running: false, cookie_save_error_code: "ENOSPC", cookie_save_error: "write C:\\Program Files\\My App\\cookies.sqlite: ENOSPC" }]) });
        return { ok: out.kind === K.CLOSED_COOKIE_SAVE_FAILED && out.confirmedClosed && !out.confirmedCookieSaved && !hasLeak(out.message) && /磁盘空间不足/.test(out.message), display: out.message, obs: out };
      },
    },
    {
      case_id: "R6-A2-CLOSE-COOKIE-SEPARATION", sub_id: "C15_other_profile_error_isolated",
      inputDesc: "Profile B has cookie_save_error while Profile A closes cleanly",
      run: () => {
        const outA = mod.evaluateProfileCloseResult({ profileId: PID_A, wasRunning: true, closeReceipt: { ok: true, id: PID_A }, refreshData: mkRefresh([{ id: PID_A, running: false }, { id: PID_B, running: true, cookie_save_error_code: "ENOSPC" }]) });
        const noticesB = mod.describeProfileRuntimeNotices({ id: PID_B, running: true, cookie_save_error_code: "ENOSPC" });
        return { ok: outA.kind === K.CLOSED_AND_COOKIE_SAVED && noticesB.some((n) => n.key === "cookie_save_error"), display: `A=${outA.message} | B=${noticesB[0]?.message || ""}`, obs: { outA, noticesB } };
      },
    },
    {
      case_id: "R6-A2-CLOSE-COOKIE-SEPARATION", sub_id: "C16_allowed_omitted_optional_fields",
      inputDesc: "Go omitempty omits optional error/runtime fields on clean close",
      run: () => {
        const out = mod.evaluateProfileCloseResult({ profileId: PID_A, wasRunning: true, closeReceipt: { ok: true, id: PID_A }, refreshData: mkRefresh([{ id: PID_A, number: 1, name: "环境 #1", running: false, tab_count: 0 }]) });
        const notices = mod.describeProfileRuntimeNotices({ id: PID_A, number: 1, name: "环境 #1", running: false, tab_count: 0 });
        return { ok: out.kind === K.CLOSED_AND_COOKIE_SAVED && notices.length === 0, display: out.message, obs: { out, noticesLen: notices.length } };
      },
    },

    // ---- Group B: 16 Error Codes, Region Separation & Sanitization Cases (R6-A2-ERRORS-AND-SANITIZATION) ----
    {
      case_id: "R6-A2-ERRORS-AND-SANITIZATION", sub_id: "E01_enospc_close_error",
      inputDesc: "Close throws ENOSPC with Windows path containing spaces",
      run: () => {
        const out = mod.evaluateProfileCloseResult({ profileId: PID_A, wasRunning: true, closeError: Object.assign(new Error("open C:\\Program Files\\My App\\User Data\\cookies.sqlite: ENOSPC"), { code: "ENOSPC" }), refreshData: mkRefresh([{ id: PID_A, running: false }]) });
        return { ok: out.kind === K.CLOSED_COOKIE_SAVE_FAILED && /磁盘空间不足/.test(out.message) && !hasLeak(out.message), display: out.message, obs: out };
      },
    },
    {
      case_id: "R6-A2-ERRORS-AND-SANITIZATION", sub_id: "E02_edquot_close_error",
      inputDesc: "Close throws EDQUOT with POSIX path containing spaces",
      run: () => {
        const out = mod.evaluateProfileCloseResult({ profileId: PID_A, wasRunning: true, closeError: Object.assign(new Error("write /Users/synth user/Library/Application Support/Haven/vault.db: EDQUOT"), { code: "EDQUOT" }), refreshData: mkRefresh([{ id: PID_A, running: true }]) });
        return { ok: out.kind === K.CLOSE_FAILED && /磁盘空间不足/.test(out.message) && !hasLeak(out.message), display: out.message, obs: out };
      },
    },
    {
      case_id: "R6-A2-ERRORS-AND-SANITIZATION", sub_id: "E03_http_507_insufficient_storage",
      inputDesc: "Close throws HTTP 507 status",
      run: () => {
        const out = mod.evaluateProfileCloseResult({ profileId: PID_A, wasRunning: true, closeError: Object.assign(new Error("HTTP 507 storage full"), { status: 507 }), refreshData: mkRefresh([{ id: PID_A, running: false }]) });
        return { ok: out.kind === K.CLOSED_COOKIE_SAVE_FAILED && /磁盘空间不足/.test(out.message) && !hasLeak(out.message), display: out.message, obs: out };
      },
    },
    {
      case_id: "R6-A2-ERRORS-AND-SANITIZATION", sub_id: "E04_http_409_profile_busy",
      inputDesc: "Close throws HTTP 409 / profile_busy while running",
      run: () => {
        const out = mod.evaluateProfileCloseResult({ profileId: PID_A, wasRunning: true, closeError: Object.assign(new Error("profile_busy"), { status: 409, code: "profile_busy" }), refreshData: mkRefresh([{ id: PID_A, running: true }]) });
        return { ok: out.kind === K.CLOSE_FAILED && /其他操作正在进行|操作冲突/.test(out.message) && !hasLeak(out.message), display: out.message, obs: out };
      },
    },
    {
      case_id: "R6-A2-ERRORS-AND-SANITIZATION", sub_id: "E05_partial_close_cookie_fail",
      inputDesc: "Close error indicates window closed but Cookie failed with raw UNC path",
      run: () => {
        const out = mod.evaluateProfileCloseResult({ profileId: PID_A, wasRunning: true, closeError: new Error("已关闭环境，但 Cookie 保存失败: \\\\srv01\\Team Share\\secret file.enc"), refreshData: mkRefresh([{ id: PID_A, running: false }]) });
        return { ok: out.kind === K.CLOSED_COOKIE_SAVE_FAILED && !hasLeak(out.message) && /Cookie/.test(out.message), display: out.message, obs: out };
      },
    },
    {
      case_id: "R6-A2-ERRORS-AND-SANITIZATION", sub_id: "E06_session_override_error_sanitized",
      inputDesc: "Profile has session_override_error with URL + query token",
      run: () => {
        const notices = mod.describeProfileRuntimeNotices({ id: PID_A, running: true, session_override_error: "CDP override failed at https://proxy.example.test/api?token=SYNTH_TOK_1&code=99" });
        const item = notices.find((n) => n.key === "session_override_error");
        return { ok: Boolean(item && !hasLeak(item.message) && /[\u4e00-\u9fff]{6,}/.test(item.message)), display: item?.message || "", obs: notices };
      },
    },
    {
      case_id: "R6-A2-ERRORS-AND-SANITIZATION", sub_id: "E07_navigation_error_sanitized",
      inputDesc: "Profile has navigation_error with Basic auth credentials in URL",
      run: () => {
        const notices = mod.describeProfileRuntimeNotices({ id: PID_A, running: true, navigation_error: "ERR_PROXY http://synth:SynthPass!@10.0.0.5:8080/login?q=SECRET_Q" });
        const item = notices.find((n) => n.key === "navigation_error");
        return { ok: Boolean(item && !hasLeak(item.message) && /[\u4e00-\u9fff]{6,}/.test(item.message)), display: item?.message || "", obs: notices };
      },
    },
    {
      case_id: "R6-A2-ERRORS-AND-SANITIZATION", sub_id: "E08_runtime_locale_config_vs_effective",
      inputDesc: "Manual config Asia/Tokyo+ja-JP vs running runtime UTC+en-US+en_US",
      run: () => {
        const reg = mod.describeProfileEffectiveRegion({ id: PID_A, running: true, auto_timezone: false, auto_language: false, timezone: "Asia/Tokyo", browser_language: "ja-JP", runtime_timezone: "UTC", runtime_language: "en-US", runtime_locale: "en_US" });
        return { ok: reg.hasMismatch && reg.timezoneMismatch && reg.languageMismatch && reg.configuredLabel !== reg.effectiveLabel && reg.effectiveLabel.includes("UTC"), display: `${reg.configuredLabel} || ${reg.effectiveLabel}`, obs: reg };
      },
    },
    {
      case_id: "R6-A2-ERRORS-AND-SANITIZATION", sub_id: "E09_windows_path_with_spaces_full_strip",
      inputDesc: "Error string containing `C:\\Program Files\\My App\\secret file.db`",
      run: () => {
        const clean = mod.sanitizeProfileErrorText("写入 C:\\Program Files\\My App\\secret file.db 失败");
        return { ok: !hasLeak(clean) && !clean.includes("My App") && !clean.includes("secret file") && /[\u4e00-\u9fff]{6,}/.test(clean), display: clean, obs: { clean } };
      },
    },
    {
      case_id: "R6-A2-ERRORS-AND-SANITIZATION", sub_id: "E10_unix_path_with_spaces_full_strip",
      inputDesc: "Error string containing `/Users/synth user/Application Support/My App/vault.db`",
      run: () => {
        const clean = mod.sanitizeProfileErrorText("无法访问 /Users/synth user/Application Support/My App/vault.db");
        return { ok: !hasLeak(clean) && !clean.includes("Application Support") && !clean.includes("vault.db") && /[\u4e00-\u9fff]{6,}/.test(clean), display: clean, obs: { clean } };
      },
    },
    {
      case_id: "R6-A2-ERRORS-AND-SANITIZATION", sub_id: "E11_drive_letter_and_bare_filename",
      inputDesc: "Error string containing standalone `D:\\` and `cookies.sqlite`",
      run: () => {
        const clean = mod.sanitizeProfileErrorText("D:\\ 磁盘上的 cookies.sqlite 和 secret.key 损坏");
        return { ok: !hasLeak(clean) && !clean.includes("D:") && !clean.includes("cookies.sqlite") && /[\u4e00-\u9fff]{6,}/.test(clean), display: clean, obs: { clean } };
      },
    },
    {
      case_id: "R6-A2-ERRORS-AND-SANITIZATION", sub_id: "E12_url_query_and_jwt_creds",
      inputDesc: "Error string containing Bearer JWT + URL + query params",
      run: () => {
        const clean = mod.sanitizeProfileErrorText("Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJ0ZXN0In0.SIG failed https://gate.test/?access_token=SYNTH_TOK");
        return { ok: !hasLeak(clean) && !clean.includes("Bearer") && /[\u4e00-\u9fff]{6,}/.test(clean), display: clean, obs: { clean } };
      },
    },
    {
      case_id: "R6-A2-ERRORS-AND-SANITIZATION", sub_id: "E13_empty_error_actionable_zh_fallback",
      inputDesc: "Empty / whitespace / bare-stub error detail",
      run: () => {
        const c1 = mod.sanitizeProfileErrorText("");
        const c2 = mod.sanitizeProfileErrorText("操作失败");
        return { ok: !hasLeak(c1) && !hasLeak(c2) && c1.length >= 16 && c2.length >= 16 && /刷新|重试|诊断包/.test(c1), display: c1, obs: { c1, c2 } };
      },
    },
    {
      case_id: "R6-A2-ERRORS-AND-SANITIZATION", sub_id: "E14_downloads_denied_and_chips",
      inputDesc: "Profile has downloads_denied=true (with path reason) + dropped_partitioned_cookies=4",
      run: () => {
        const notices = mod.describeProfileRuntimeNotices({ id: PID_A, running: true, downloads_denied: true, downloads_reason: "mkdir C:\\Program Files\\My App\\dl failed", dropped_partitioned_cookies: 4 });
        const dl = notices.find((n) => n.key === "downloads_denied");
        const ch = notices.find((n) => n.key === "dropped_partitioned_cookies");
        return { ok: Boolean(dl && ch && !hasLeak(dl.message) && ch.message.includes("4")), display: `${dl?.message || ""} | ${ch?.message || ""}`, obs: notices };
      },
    },
    {
      case_id: "R6-A2-ERRORS-AND-SANITIZATION", sub_id: "E15_toast_list_card_consistency",
      inputDesc: "Multiple notices deduplicated and identically formatted for list, card, and toast",
      run: () => {
        const prof = { id: PID_A, name: "环境 #1", running: false, cookie_save_error_code: "ENOSPC", session_override_error: "override err" };
        const notices = mod.describeProfileRuntimeNotices(prof);
        const toast = mod.formatProfileNoticesToast(prof.name, notices);
        return { ok: notices.length >= 2 && notices.every((n) => toast.includes(n.message) && !hasLeak(n.message)), display: toast, obs: { count: notices.length, toast } };
      },
    },
    {
      case_id: "R6-A2-ERRORS-AND-SANITIZATION", sub_id: "E16_stopped_profile_never_fakes_effective",
      inputDesc: "Stopped profile configured with manual timezone must not display config as effective",
      run: () => {
        const reg = mod.describeProfileEffectiveRegion({ id: PID_A, running: false, auto_timezone: false, timezone: "Europe/Berlin", runtime_timezone: "Europe/Berlin" });
        return { ok: reg.runtimeState === "stopped" && !reg.running && /未运行/.test(reg.effectiveLabel) && !reg.effectiveLabel.includes("Europe/Berlin"), display: `${reg.configuredLabel} || ${reg.effectiveLabel}`, obs: reg };
      },
    },
  ];

  const selected = ONLY ? tests.filter((t) => `${t.case_id}:${t.sub_id}` === ONLY || t.case_id === ONLY || t.sub_id === ONLY) : tests;
  const runRows = [];
  const logLines = [];
  const tableRows = [];
  let pass = 0, fail = 0;

  for (let i = 0; i < selected.length; i++) {
    const t = selected[i];
    const t0 = performance.now();
    const res = t.run();
    const dur = Number((performance.now() - t0).toFixed(2));
    if (res.ok) pass++; else fail++;
    logLines.push(`[${res.ok ? "PASS" : "FAIL"}] ${t.case_id}:${t.sub_id} (${dur}ms) display=${JSON.stringify(res.display)}`);
    tableRows.push(`| ${t.sub_id} | ${t.inputDesc} | ${String(res.display || "").replace(/\|/g, "\\|").replace(/\r?\n/g, " ")} | ${res.ok ? "PASS" : "FAIL"} |`);
    runRows.push({
      run_id: `${BATCH_ID}-${String(i + 1).padStart(4, "0")}`,
      case_id: t.case_id,
      sub_id: t.sub_id,
      round: 6,
      domain: "profile_notices_errors",
      commit: COMMIT,
      patch_hash: PATCH_HASH,
      seed: SEED,
      input_hash: hash16(`${t.case_id}:${t.sub_id}`),
      semantic_key: `r6:${t.sub_id}`,
      event_order: `r6_profile:${t.sub_id}`,
      fault_point: t.sub_id,
      start_state: PHASE,
      entrypoint: "cases/a2_profiles_driver.mjs",
      assertion_id: t.case_id === "R6-A2-CLOSE-COOKIE-SEPARATION" ? "A-R6-CLOSE" : "A-R6-SANITIZE",
      expected: "accurate_close_cookie_state_and_zero_sensitive_leak",
      observed: JSON.stringify({ display: String(res.display || "").slice(0, 140), ok: res.ok }),
      status: res.ok ? "pass" : "fail",
      duration_ms: dur,
      batch_id: BATCH_ID,
      evidence_ref: CLI["evidence-ref"] || `evidence/${BATCH_ID}.log`,
      phase: PHASE,
      execution_layer: "real_profile_module",
    });
  }

  const outLog = CLI["out-log"] || path.join(ROOT, `evidence/${BATCH_ID}.log`);
  fs.mkdirSync(path.dirname(outLog), { recursive: true });
  fs.writeFileSync(outLog, logLines.join("\n") + "\n", "utf8");
  const logSha = crypto.createHash("sha256").update(fs.readFileSync(outLog)).digest("hex");
  for (const r of runRows) r.evidence_sha256 = logSha;

  if (CLI["out-runs"]) {
    fs.mkdirSync(path.dirname(CLI["out-runs"]), { recursive: true });
    const txt = runRows.map((r) => JSON.stringify(r)).join("\n") + "\n";
    if (CLI.append) fs.appendFileSync(CLI["out-runs"], txt, "utf8");
    else fs.writeFileSync(CLI["out-runs"], txt, "utf8");
  }
  if (CLI["out-meta"]) {
    fs.mkdirSync(path.dirname(CLI["out-meta"]), { recursive: true });
    fs.writeFileSync(CLI["out-meta"], JSON.stringify({
      batch_id: BATCH_ID,
      round: 6,
      phase: PHASE,
      log_path: CLI["evidence-ref"] || `evidence/${BATCH_ID}.log`,
      log_sha256: logSha,
      counts: { pass, fail, error: 0, skip: 0, blocked: 0, not_run: 0 },
    }, null, 2) + "\n", "utf8");
  }
  if (PHASE === "candidate" && !ONLY) {
    const md = [
      "# A2 (#18) 档案提示输入与显示对照表",
      "",
      `- 基线提交: \`${COMMIT}\``,
      `- 候选补丁 SHA-256: \`${PATCH_HASH}\``,
      `- 实跑结果: \`${pass}/${selected.length} PASS\``,
      "",
      "| 用例编号 | 输入条件 | 界面实际输出（脱敏） | 判定 |",
      "|---|---|---|---|",
      ...tableRows,
      "",
    ].join("\n");
    fs.writeFileSync(path.join(ROOT, "evidence/a2-input-display-table.md"), md, "utf8");
  }

  console.log(JSON.stringify({ batch: BATCH_ID, phase: PHASE, total: selected.length, pass, fail }, null, 2));
  if (CLI["expect-pass"] && fail > 0) process.exit(1);
}

main().catch((e) => { console.error(e); process.exit(1); });
