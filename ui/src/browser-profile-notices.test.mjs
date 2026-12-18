import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import {
  CLOSE_OUTCOME_KINDS,
  DEFAULT_PROFILE_ERROR_FALLBACK,
  describePanelRuntimeState,
  describeProfileEffectiveRegion,
  describeProfileRuntimeNotices,
  evaluateProfileCloseResult,
  formatProfileNoticesToast,
  mergeProfileRuntimeSnapshot,
  sanitizeProfileErrorText,
} from "./browser-profile-notices.mjs";

const PROFILE_A = "a".repeat(24);
const PROFILE_B = "b".repeat(24);
const COOKIE_SAVED_SUCCESS_COPY = "已关闭环境并加密保存 Cookie";

function makeRefresh(profiles, extra = {}) {
  return {
    ready: true,
    multi_exit_supported: true,
    groups: ["默认分组"],
    proxy_nodes: [],
    audio_models: [],
    profiles,
    ...extra,
  };
}

// ============================================================================
// 1. evaluateProfileCloseResult — Confirmed Success (Happy Path)
// ============================================================================

test("evaluateProfileCloseResult confirms closed_and_cookie_saved for valid receipt + fresh Go omitempty refresh", () => {
  const outcome = evaluateProfileCloseResult({
    profileId: PROFILE_A,
    wasRunning: true,
    closeReceipt: { ok: true, id: PROFILE_A },
    refreshData: makeRefresh([
      // Minimal Go omitempty profile: optional fields omitted.
      { id: PROFILE_A, number: 1, name: "环境 #1", running: false, tab_count: 0 },
    ]),
  });

  assert.equal(outcome.kind, CLOSE_OUTCOME_KINDS.CLOSED_AND_COOKIE_SAVED);
  assert.equal(outcome.severity, "success");
  assert.equal(outcome.message, COOKIE_SAVED_SUCCESS_COPY);
  assert.equal(outcome.confirmedClosed, true);
  assert.equal(outcome.confirmedCookieSaved, true);
  assert.equal(outcome.stale, false);
});

test("evaluateProfileCloseResult never downgrades valid confirmed success with explicit empty optional fields", () => {
  const outcome = evaluateProfileCloseResult({
    profileId: PROFILE_A,
    wasRunning: true,
    closeReceipt: { ok: true, id: PROFILE_A },
    refreshData: makeRefresh(
      [
        {
          id: PROFILE_A,
          running: false,
          cookie_save_error: "",
          cookie_save_error_code: "",
          session_override_error: "",
          navigation_error: "",
          runtime_timezone: "",
          runtime_language: "",
          runtime_locale: "",
          dropped_partitioned_cookies: 0,
          downloads_denied: false,
        },
      ],
      { runtime_unavailable: false },
    ),
    localize: (source) => `[L10N] ${source}`,
  });

  assert.equal(outcome.kind, CLOSE_OUTCOME_KINDS.CLOSED_AND_COOKIE_SAVED);
  assert.equal(outcome.message, `[L10N] ${COOKIE_SAVED_SUCCESS_COPY}`);
  assert.equal(outcome.confirmedClosed, true);
  assert.equal(outcome.confirmedCookieSaved, true);
});

// ============================================================================
// 2. evaluateProfileCloseResult — Strict Negative Guards (No False Success!)
// ============================================================================

test("evaluateProfileCloseResult rejects invalid or mismatched close receipts", () => {
  const badReceipts = [
    null,
    undefined,
    {},
    "ok",
    { ok: false, id: PROFILE_A },
    { ok: "true", id: PROFILE_A },
    { ok: 1, id: PROFILE_A },
    { ok: true },
    { ok: true, id: "" },
    { ok: true, id: PROFILE_B },
  ];

  for (const receipt of badReceipts) {
    const closedOutcome = evaluateProfileCloseResult({
      profileId: PROFILE_A,
      wasRunning: true,
      closeReceipt: receipt,
      refreshData: makeRefresh([{ id: PROFILE_A, running: false }]),
    });
    assert.notEqual(closedOutcome.kind, CLOSE_OUTCOME_KINDS.CLOSED_AND_COOKIE_SAVED);
    assert.equal(closedOutcome.kind, CLOSE_OUTCOME_KINDS.CLOSED_UNCONFIRMED_COOKIE);
    assert.equal(closedOutcome.confirmedCookieSaved, false);
    assert.ok(!closedOutcome.message.includes(COOKIE_SAVED_SUCCESS_COPY));

    const runningOutcome = evaluateProfileCloseResult({
      profileId: PROFILE_A,
      wasRunning: true,
      closeReceipt: receipt,
      refreshData: makeRefresh([{ id: PROFILE_A, running: true }]),
    });
    assert.equal(runningOutcome.kind, CLOSE_OUTCOME_KINDS.CLOSE_FAILED);
    assert.equal(runningOutcome.confirmedClosed, false);
    assert.ok(!runningOutcome.message.includes(COOKIE_SAVED_SUCCESS_COPY));
  }
});

test("evaluateProfileCloseResult NEVER treats omitted/non-boolean running as false", () => {
  const badRunningValues = [undefined, null, 0, "", "false", {}, []];

  for (const running of badRunningValues) {
    const profile = running === undefined ? { id: PROFILE_A } : { id: PROFILE_A, running };
    const outcome = evaluateProfileCloseResult({
      profileId: PROFILE_A,
      wasRunning: true,
      closeReceipt: { ok: true, id: PROFILE_A },
      refreshData: makeRefresh([profile]),
    });
    assert.equal(outcome.kind, CLOSE_OUTCOME_KINDS.UNCONFIRMED);
    assert.equal(outcome.confirmedClosed, false);
    assert.equal(outcome.confirmedCookieSaved, false);
    assert.ok(!outcome.message.includes(COOKIE_SAVED_SUCCESS_COPY));
  }
});

test("evaluateProfileCloseResult returns unconfirmed when !ready, runtime_unavailable, missing profile, refreshError, or stale refresh", () => {
  const cases = [
    {
      name: "ready is false",
      args: { refreshData: makeRefresh([{ id: PROFILE_A, running: false }], { ready: false }) },
    },
    {
      name: "ready omitted",
      args: { refreshData: { profiles: [{ id: PROFILE_A, running: false }] } },
    },
    {
      name: "ready non-boolean",
      args: { refreshData: makeRefresh([{ id: PROFILE_A, running: false }], { ready: "true" }) },
    },
    {
      name: "runtime_unavailable true",
      args: { refreshData: makeRefresh([{ id: PROFILE_A, running: false }], { runtime_unavailable: true }) },
    },
    {
      name: "target profile missing from profiles",
      args: { refreshData: makeRefresh([{ id: PROFILE_B, running: false }]) },
    },
    {
      name: "profiles array missing",
      args: { refreshData: { ready: true } },
    },
    {
      name: "refreshError present",
      args: { refreshData: null, refreshError: new Error("connection lost") },
    },
    {
      name: "stale refresh arrived late",
      args: {
        refreshData: makeRefresh([{ id: PROFILE_A, running: false }]),
        refreshStale: true,
      },
    },
  ];

  for (const { name, args } of cases) {
    const outcome = evaluateProfileCloseResult({
      profileId: PROFILE_A,
      wasRunning: true,
      closeReceipt: { ok: true, id: PROFILE_A },
      ...args,
    });
    assert.equal(outcome.kind, CLOSE_OUTCOME_KINDS.UNCONFIRMED, name);
    assert.equal(outcome.confirmedClosed, false, name);
    assert.equal(outcome.confirmedCookieSaved, false, name);
    assert.ok(!outcome.message.includes(COOKIE_SAVED_SUCCESS_COPY), name);
  }
});

test("evaluateProfileCloseResult distinguishes no-op close (wasRunning=false) and unknown wasRunning from saved cookies", () => {
  const noop = evaluateProfileCloseResult({
    profileId: PROFILE_A,
    wasRunning: false,
    closeReceipt: { ok: true, id: PROFILE_A },
    refreshData: makeRefresh([{ id: PROFILE_A, running: false }]),
  });
  assert.equal(noop.kind, CLOSE_OUTCOME_KINDS.CLOSED_UNCONFIRMED_COOKIE);
  assert.equal(noop.severity, "info");
  assert.equal(noop.confirmedClosed, true);
  assert.equal(noop.confirmedCookieSaved, false);
  assert.match(noop.message, /未在运行|关闭状态/);
  assert.ok(!noop.message.includes(COOKIE_SAVED_SUCCESS_COPY));

  const unknownPrior = evaluateProfileCloseResult({
    profileId: PROFILE_A,
    wasRunning: undefined,
    closeReceipt: { ok: true, id: PROFILE_A },
    refreshData: makeRefresh([{ id: PROFILE_A, running: false }]),
  });
  assert.equal(unknownPrior.kind, CLOSE_OUTCOME_KINDS.CLOSED_UNCONFIRMED_COOKIE);
  assert.equal(unknownPrior.severity, "warning");
  assert.equal(unknownPrior.confirmedCookieSaved, false);
  assert.ok(!unknownPrior.message.includes(COOKIE_SAVED_SUCCESS_COPY));
});

test("evaluateProfileCloseResult reports request_accepted_still_running when receipt is valid but refresh shows running=true", () => {
  const cleanStillRunning = evaluateProfileCloseResult({
    profileId: PROFILE_A,
    wasRunning: true,
    closeReceipt: { ok: true, id: PROFILE_A },
    refreshData: makeRefresh([{ id: PROFILE_A, running: true, tab_count: 2 }]),
  });
  assert.equal(cleanStillRunning.kind, CLOSE_OUTCOME_KINDS.REQUEST_ACCEPTED_STILL_RUNNING);
  assert.equal(cleanStillRunning.severity, "warning");
  assert.equal(cleanStillRunning.confirmedClosed, false);
  assert.equal(cleanStillRunning.confirmedCookieSaved, false);
  assert.ok(!cleanStillRunning.message.includes(COOKIE_SAVED_SUCCESS_COPY));

  const runningWithCookieError = evaluateProfileCloseResult({
    profileId: PROFILE_A,
    wasRunning: true,
    closeReceipt: { ok: true, id: PROFILE_A },
    refreshData: makeRefresh([
      { id: PROFILE_A, running: true, cookie_save_error_code: "ENOSPC" },
    ]),
  });
  assert.equal(runningWithCookieError.kind, CLOSE_OUTCOME_KINDS.REQUEST_ACCEPTED_STILL_RUNNING);
  assert.equal(runningWithCookieError.severity, "error");
  assert.match(runningWithCookieError.message, /磁盘空间不足/);
});

test("evaluateProfileCloseResult reports closed_cookie_save_failed when cookie_save_error or cookie_save_error_code is present after close", () => {
  const byCodeOnly = evaluateProfileCloseResult({
    profileId: PROFILE_A,
    wasRunning: true,
    closeReceipt: { ok: true, id: PROFILE_A },
    refreshData: makeRefresh([
      { id: PROFILE_A, running: false, cookie_save_error_code: "ENOSPC" },
    ]),
  });
  assert.equal(byCodeOnly.kind, CLOSE_OUTCOME_KINDS.CLOSED_COOKIE_SAVE_FAILED);
  assert.equal(byCodeOnly.severity, "error");
  assert.equal(byCodeOnly.confirmedClosed, true);
  assert.equal(byCodeOnly.confirmedCookieSaved, false);
  assert.equal(byCodeOnly.code, "ENOSPC");
  assert.match(byCodeOnly.message, /磁盘空间不足/);
  assert.ok(!byCodeOnly.message.includes(COOKIE_SAVED_SUCCESS_COPY));

  const byEdquot = evaluateProfileCloseResult({
    profileId: PROFILE_A,
    wasRunning: true,
    closeReceipt: { ok: true, id: PROFILE_A },
    refreshData: makeRefresh([
      { id: PROFILE_A, running: false, cookie_save_error_code: "EDQUOT" },
    ]),
  });
  assert.equal(byEdquot.kind, CLOSE_OUTCOME_KINDS.CLOSED_COOKIE_SAVE_FAILED);
  assert.match(byEdquot.message, /磁盘空间不足/);

  const byEacces = evaluateProfileCloseResult({
    profileId: PROFILE_A,
    wasRunning: true,
    closeReceipt: { ok: true, id: PROFILE_A },
    refreshData: makeRefresh([
      { id: PROFILE_A, running: false, cookie_save_error_code: "EACCES" },
    ]),
  });
  assert.equal(byEacces.kind, CLOSE_OUTCOME_KINDS.CLOSED_COOKIE_SAVE_FAILED);
  assert.match(byEacces.message, /权限/);

  const byTextOnlyWithPath = evaluateProfileCloseResult({
    profileId: PROFILE_A,
    wasRunning: true,
    closeReceipt: { ok: true, id: PROFILE_A },
    refreshData: makeRefresh([
      {
        id: PROFILE_A,
        running: false,
        cookie_save_error: "failed writing C:\\Program Files\\My User\\file name.db",
      },
    ]),
  });
  assert.equal(byTextOnlyWithPath.kind, CLOSE_OUTCOME_KINDS.CLOSED_COOKIE_SAVE_FAILED);
  assert.ok(!byTextOnlyWithPath.message.includes("Program Files"));
  assert.ok(!byTextOnlyWithPath.message.includes("file name.db"));
  assert.ok(!byTextOnlyWithPath.message.includes(COOKIE_SAVED_SUCCESS_COPY));
});

// ============================================================================
// 3. evaluateProfileCloseResult — Close Request Errors + Post-Error Refresh
// ============================================================================

test("evaluateProfileCloseResult classifies ENOSPC/EDQUOT/HTTP 507 close errors across closed, still-running, and unconfirmed refreshes", () => {
  const diskErr = Object.assign(
    new Error("ENOSPC: no space left on device, open '/Users/alice bob/Library/Application Support/profile.json'"),
    { status: 507, code: "ENOSPC" },
  );

  const closedAfterErr = evaluateProfileCloseResult({
    profileId: PROFILE_A,
    wasRunning: true,
    closeError: diskErr,
    refreshData: makeRefresh([
      { id: PROFILE_A, running: false, cookie_save_error_code: "ENOSPC" },
    ]),
  });
  assert.equal(closedAfterErr.kind, CLOSE_OUTCOME_KINDS.CLOSED_COOKIE_SAVE_FAILED);
  assert.equal(closedAfterErr.confirmedClosed, true);
  assert.match(closedAfterErr.message, /已关闭.*磁盘空间不足/);
  assert.ok(!closedAfterErr.message.includes("alice bob"));

  const stillRunningAfterErr = evaluateProfileCloseResult({
    profileId: PROFILE_A,
    wasRunning: true,
    closeError: diskErr,
    refreshData: makeRefresh([{ id: PROFILE_A, running: true }]),
  });
  assert.equal(stillRunningAfterErr.kind, CLOSE_OUTCOME_KINDS.CLOSE_FAILED);
  assert.equal(stillRunningAfterErr.confirmedClosed, false);
  assert.match(stillRunningAfterErr.message, /仍在运行/);
  assert.match(stillRunningAfterErr.message, /磁盘空间不足/);

  const unconfirmedAfterErr = evaluateProfileCloseResult({
    profileId: PROFILE_A,
    wasRunning: true,
    closeError: diskErr,
    refreshError: new Error("timeout"),
  });
  assert.equal(unconfirmedAfterErr.kind, CLOSE_OUTCOME_KINDS.UNCONFIRMED);
  assert.equal(unconfirmedAfterErr.confirmedClosed, false);
  assert.match(unconfirmedAfterErr.message, /磁盘空间不足/);
  assert.match(unconfirmedAfterErr.message, /无法确认/);
});

test("evaluateProfileCloseResult classifies HTTP 409 / profile_busy and partial-completion close errors", () => {
  const busyErr = Object.assign(new Error("profile_busy"), { status: 409, code: "profile_busy" });

  const busyStillRunning = evaluateProfileCloseResult({
    profileId: PROFILE_A,
    wasRunning: true,
    closeError: busyErr,
    refreshData: makeRefresh([{ id: PROFILE_A, running: true }]),
  });
  assert.equal(busyStillRunning.kind, CLOSE_OUTCOME_KINDS.CLOSE_FAILED);
  assert.equal(busyStillRunning.code, "profile_busy");
  assert.match(busyStillRunning.message, /其他操作正在进行.*仍在运行/);

  const busyNowClosed = evaluateProfileCloseResult({
    profileId: PROFILE_A,
    wasRunning: true,
    closeError: busyErr,
    refreshData: makeRefresh([{ id: PROFILE_A, running: false }]),
  });
  assert.equal(busyNowClosed.kind, CLOSE_OUTCOME_KINDS.CLOSED_UNCONFIRMED_COOKIE);
  assert.equal(busyNowClosed.confirmedClosed, true);
  assert.equal(busyNowClosed.confirmedCookieSaved, false);

  const partialErr = new Error("浏览器档案已关闭，但 Cookie 保存失败，登录状态可能未保留");
  const partialConfirmedClosed = evaluateProfileCloseResult({
    profileId: PROFILE_A,
    wasRunning: true,
    closeError: partialErr,
    refreshData: makeRefresh([{ id: PROFILE_A, running: false }]),
  });
  assert.equal(partialConfirmedClosed.kind, CLOSE_OUTCOME_KINDS.CLOSED_COOKIE_SAVE_FAILED);
  assert.equal(partialConfirmedClosed.confirmedClosed, true);

  const partialRefreshUnavailable = evaluateProfileCloseResult({
    profileId: PROFILE_A,
    wasRunning: true,
    closeError: partialErr,
    refreshData: makeRefresh([{ id: PROFILE_A, running: false }], { runtime_unavailable: true }),
  });
  assert.equal(partialRefreshUnavailable.kind, CLOSE_OUTCOME_KINDS.UNCONFIRMED);
  assert.equal(partialRefreshUnavailable.confirmedClosed, false);
});

test("evaluateProfileCloseResult classifies unknown close errors safely without leaking raw paths or credentials", () => {
  const unknownErr = new Error(
    "boom at https://secret.internal/api?token=abc123 while writing C:\\Program Files\\My User\\file name.db",
  );

  const stillRunning = evaluateProfileCloseResult({
    profileId: PROFILE_A,
    wasRunning: true,
    closeError: unknownErr,
    refreshData: makeRefresh([{ id: PROFILE_A, running: true }]),
  });
  assert.equal(stillRunning.kind, CLOSE_OUTCOME_KINDS.CLOSE_FAILED);
  assert.match(stillRunning.message, /仍在运行/);
  assert.ok(!stillRunning.message.includes("secret.internal"));
  assert.ok(!stillRunning.message.includes("abc123"));
  assert.ok(!stillRunning.message.includes("Program Files"));
  assert.ok(!stillRunning.message.includes("file name.db"));

  const nowClosed = evaluateProfileCloseResult({
    profileId: PROFILE_A,
    wasRunning: true,
    closeError: unknownErr,
    refreshData: makeRefresh([{ id: PROFILE_A, running: false }]),
  });
  assert.equal(nowClosed.kind, CLOSE_OUTCOME_KINDS.CLOSED_UNCONFIRMED_COOKIE);

  const unconfirmed = evaluateProfileCloseResult({
    profileId: PROFILE_A,
    wasRunning: true,
    closeError: unknownErr,
    refreshError: new Error("offline"),
  });
  assert.equal(unconfirmed.kind, CLOSE_OUTCOME_KINDS.UNCONFIRMED);
});

// ============================================================================
// 4. sanitizeProfileErrorText — Strict Path (with Spaces!), URL & Secret Stripping
// ============================================================================

test("sanitizeProfileErrorText strips Windows paths with spaces, UNC paths with spaces, and POSIX paths with spaces completely (Round 9 NEG-7)", () => {
  const leakCases = [
    {
      raw: "open C:\\Program Files\\My User\\file name.db failed",
      forbidden: ["C:", "Program", "Files", "My User", "file name", ".db"],
    },
    {
      raw: "Cookie 保存失败：无法写入 C:\\Program Files (x86)\\My App\\file name (1).sqlite，请清理客机磁盘空间后重试",
      forbidden: ["C:", "Program", "Files", "x86", "My App", "file name", ".sqlite"],
      mustPreserve: "请清理客机磁盘空间后重试",
    },
    {
      raw: "failed to write C:/Program Files/My User/file name.db: permission denied",
      forbidden: ["C:", "Program", "Files", "My User", "file name", ".db"],
    },
    {
      raw: "cannot access \\\\server\\share\\path with space\\a.txt",
      forbidden: ["server", "share", "path with space", "with space", "a.txt"],
    },
    {
      raw: "无法读取 //fileserver/team share/path with space/a.txt，请检查共享权限后重试",
      forbidden: ["fileserver", "team share", "path with space", "a.txt"],
      mustPreserve: "请检查共享权限后重试",
    },
    {
      raw: "ENOSPC: no space left on device, open '/Users/alice bob/Library/Application Support/profile.json'",
      forbidden: ["Users", "alice", "bob", "Library", "Application", "Support", "profile.json", "ENOSPC"],
    },
    {
      raw: "无法保存 /Users/alice bob/Library/Application Support/profile.json，请释放客机磁盘空间后重试",
      forbidden: ["Users", "alice", "bob", "Library", "Application", "Support", "profile.json"],
      mustPreserve: "请释放客机磁盘空间后重试",
    },
    {
      raw: "写入 /home/cage/my dir/file 失败，请检查客机磁盘空间后重试",
      forbidden: ["home", "cage", "my dir", "dir/file", "file"],
      mustPreserve: "请检查客机磁盘空间后重试",
    },
    {
      raw: "无法访问 file:///Users/alice bob/Library/Application Support/profile.json，请检查权限后重试",
      forbidden: ["file://", "Users", "alice", "bob", "Application", "Support", "profile.json"],
      mustPreserve: "请检查权限后重试",
    },
    {
      raw: "无法打开 ~/Library/Application Support/Google (Beta)/cookies.enc，请重新登录后重试",
      forbidden: ["Library", "Application", "Support", "Beta", "cookies.enc"],
      mustPreserve: "请重新登录后重试",
    },
    {
      raw: "无法读取 AppData\\Local\\My App\\file name.db，请检查客机目录权限后重试",
      forbidden: ["AppData", "Local", "My App", "file name", ".db", "\\"],
      mustPreserve: "请检查客机目录权限后重试",
    },
    {
      raw: "无法写入 \"C:\\Users\\O'Brien\\My Documents\\file name.db\"，请释放客机磁盘空间后重试",
      forbidden: ["C:", "Users", "O'Brien", "My Documents", "file name", ".db"],
      mustPreserve: "请释放客机磁盘空间后重试",
    },
    {
      raw: "Cookie 保存失败：open /Users/alice bob/Library/Application Support/profile.json: ENOSPC，请检查客机磁盘空间后重试",
      forbidden: ["Users", "alice", "bob", "Application", "Support", "profile.json", "ENOSPC", "open"],
      mustPreserve: "请检查客机磁盘空间后重试",
    },
  ];

  for (const { raw, forbidden, mustPreserve } of leakCases) {
    const sanitized = sanitizeProfileErrorText(raw);
    assert.ok(sanitized.length > 0, `empty output for: ${raw}`);
    assert.match(sanitized, /\p{Script=Han}/u, `must be Chinese for: ${raw}`);
    for (const token of forbidden) {
      assert.ok(
        !sanitized.toLowerCase().includes(token.toLowerCase()),
        `leaked "${token}" in "${sanitized}" from "${raw}"`,
      );
    }
    if (mustPreserve) {
      assert.ok(sanitized.includes(mustPreserve), `expected "${mustPreserve}" in "${sanitized}"`);
    }
  }
});

test("sanitizeProfileErrorText strips drive letters, bare filenames, URLs, query strings, and credential markers", () => {
  const inputs = [
    {
      raw: "无法读取磁盘 C: 或 D: 上的 foo.sqlite 与 cookies.enc，请检查存储空间后重试",
      forbidden: ["C:", "D:", "foo.sqlite", "cookies.enc"],
    },
    {
      raw: "请求 https://alice:hunter2@proxy.internal:8443/v1/sync?token=tok_secret_1&api_key=sk-999 失败，请检查代理配置后重试",
      forbidden: ["https://", "alice", "hunter2", "proxy.internal", "token=", "tok_secret_1", "api_key=", "sk-999"],
    },
    {
      raw: "鉴权异常 ?key=val&secret=topsecret&session_id=abc",
      forbidden: ["?key=", "val", "secret=", "topsecret", "session_id"],
    },
    {
      raw: "Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjMifQ.sig123 password=\"my secret\" secret=s3cr3t token=xyz api_key=sk-live-1",
      forbidden: ["Bearer", "eyJhbGci", "sig123", "password", "my secret", "secret=", "s3cr3t", "token=", "xyz", "api_key", "sk-live-1"],
    },
    {
      raw: "无法加载 profile.corrupt-1734567890，请重新打开环境后重试",
      forbidden: ["profile.corrupt-1734567890", "corrupt-"],
    },
    {
      raw: "响应头异常 set-cookie: sid=secret_cookie_val; Path=/; HttpOnly 与 x-api-key: sk-prod-777，请重新登录后重试",
      forbidden: ["set-cookie", "secret_cookie_val", "HttpOnly", "x-api-key", "sk-prod-777"],
    },
  ];

  for (const { raw, forbidden } of inputs) {
    const out = sanitizeProfileErrorText(raw);
    assert.match(out, /\p{Script=Han}/u);
    for (const bad of forbidden) {
      assert.ok(!out.includes(bad), `leaked "${bad}" in "${out}" from "${raw}"`);
    }
  }
});

test("sanitizeProfileErrorText falls back to fixed actionable Chinese checklist when empty or lacking actionable Chinese (never echoes raw error)", () => {
  const rawFallbacks = [
    "",
    "   ",
    null,
    undefined,
    "ECONNRESET",
    "Unexpected token < in JSON at position 0",
    "失败：C:\\Program Files\\My User\\file name.db",
    "写入失败：/home/cage/my dir/file",
    "D:\\ 磁盘上的 cookies.sqlite 和 secret.key 损坏",
  ];

  for (const raw of rawFallbacks) {
    const out = sanitizeProfileErrorText(raw);
    assert.equal(out, DEFAULT_PROFILE_ERROR_FALLBACK, `for raw=${String(raw)}`);
    if (typeof raw === "string" && raw.trim()) {
      assert.ok(!out.includes(raw.trim()));
    }
  }

  // Code-aware fixed fallback when no custom fallback is given
  const diskFallback = sanitizeProfileErrorText("ENOSPC: no space left on device, open '/tmp/my dir/a'");
  assert.match(diskFallback, /客机磁盘空间不足/);
  assert.ok(!diskFallback.includes("ENOSPC"));
  assert.ok(!diskFallback.includes("/tmp"));

  const permFallback = sanitizeProfileErrorText("EACCES: permission denied, open 'C:\\My Dir\\a.db'");
  assert.match(permFallback, /权限受限/);
  assert.ok(!permFallback.includes("EACCES"));
  assert.ok(!permFallback.includes("My Dir"));
});

test("sanitizeProfileErrorText preserves legitimate backend Chinese warnings including slash phrases and net::ERR codes", () => {
  const validBackendMessages = [
    "档案出口策略与当前节点/全局出口不一致，运行中的连接可能已走错出口；请关闭档案并核对代理设置",
    "档案时区/语言与当前出口不一致（切换节点后未自动更新）；请关闭并重新打开档案",
    "启动页面未能打开（net::ERR_PROXY_CONNECTION_FAILED），请检查网络或出口后重试",
    "Cookie 保存失败（客机磁盘空间不足），登录状态可能未保留",
  ];

  for (const msg of validBackendMessages) {
    assert.equal(sanitizeProfileErrorText(msg), msg);
  }
});

// ============================================================================
// 5. Panel Runtime State, Effective Region & Per-Profile Runtime Notices
// ============================================================================

test("describePanelRuntimeState surfaces runtime_unavailable banner and never claims green ready + 0 running", () => {
  const unavailable = describePanelRuntimeState(
    makeRefresh([{ id: PROFILE_A, running: false }], { ready: true, runtime_unavailable: true }),
    { ready: true },
  );
  assert.equal(unavailable.mode, "runtime_unavailable");
  assert.equal(unavailable.runtimeUnavailable, true);
  assert.equal(unavailable.runningCountKnown, false);
  assert.equal(unavailable.runningCountLabel, "—");
  assert.notEqual(unavailable.runningCountLabel, "0");
  assert.ok(unavailable.banner.length > 0);
  assert.match(unavailable.badgeText, /暂不可用|未确认/);

  const healthy = describePanelRuntimeState(
    makeRefresh([
      { id: PROFILE_A, running: true },
      { id: PROFILE_B, running: false },
    ]),
    { ready: true },
  );
  assert.equal(healthy.mode, "online");
  assert.equal(healthy.runtimeUnavailable, false);
  assert.equal(healthy.runningCountKnown, true);
  assert.equal(healthy.runningCountLabel, "1");
  assert.equal(healthy.banner, "");

  // Non-boolean running on any profile prevents claiming an exact running count.
  const missingRunning = describePanelRuntimeState(
    makeRefresh([{ id: PROFILE_A }]),
    { ready: true },
  );
  assert.equal(missingRunning.runningCountKnown, false);
  assert.equal(missingRunning.runningCountLabel, "—");
});

test("describeProfileEffectiveRegion separates configured vs effective runtime values and handles omitted optional fields", () => {
  // Stopped profile: never claims configured values are effective.
  const stopped = describeProfileEffectiveRegion({
    id: PROFILE_A,
    running: false,
    auto_timezone: false,
    auto_language: false,
    timezone: "America/New_York",
    browser_language: "en-US",
  });
  assert.equal(stopped.runtimeState, "stopped");
  assert.equal(stopped.configuredTimezone, "America/New_York");
  assert.equal(stopped.configuredLanguage, "en-US");
  assert.equal(stopped.effectiveTimezone, "");
  assert.equal(stopped.hasMismatch, false);
  assert.match(stopped.configuredLabel, /配置时区:America\/New_York/);
  assert.match(stopped.effectiveLabel, /未运行/);

  // Running profile with matching runtime values and omitted runtime_locale (allowed!).
  const matched = describeProfileEffectiveRegion({
    id: PROFILE_A,
    running: true,
    auto_timezone: false,
    auto_language: false,
    timezone: "Asia/Tokyo",
    browser_language: "ja-JP",
    runtime_timezone: "Asia/Tokyo",
    runtime_language: "ja-JP",
  });
  assert.equal(matched.runtimeState, "running");
  assert.equal(matched.hasMismatch, false);
  assert.equal(matched.mismatchNotice, "");
  assert.match(matched.effectiveLabel, /已生效:.*Asia\/Tokyo.*ja-JP/);

  // Running profile with distinct runtime_locale displays it cleanly.
  const distinctLocale = describeProfileEffectiveRegion({
    id: PROFILE_A,
    running: true,
    auto_timezone: true,
    auto_language: true,
    runtime_timezone: "Europe/Berlin",
    runtime_language: "de-DE",
    runtime_locale: "de_DE",
  });
  assert.equal(distinctLocale.distinctEffectiveLocale, "de_DE");
  assert.match(distinctLocale.effectiveLabel, /区域 de_DE/);

  // Running profile where manual config changed after open -> mismatch surfaced!
  const drifted = describeProfileEffectiveRegion({
    id: PROFILE_A,
    running: true,
    auto_timezone: false,
    auto_language: false,
    timezone: "Europe/London",
    browser_language: "en-GB",
    runtime_timezone: "America/New_York",
    runtime_language: "en-US",
  });
  assert.equal(drifted.timezoneMismatch, true);
  assert.equal(drifted.languageMismatch, true);
  assert.equal(drifted.hasMismatch, true);
  assert.match(drifted.effectiveLabel, /与配置不一致/);
  assert.match(drifted.mismatchNotice, /Europe\/London/);
  assert.match(drifted.mismatchNotice, /America\/New_York/);

  // Unknown running state (runtimeUnavailable or omitted running) never claims stopped or effective.
  const unknown = describeProfileEffectiveRegion(
    { id: PROFILE_A, auto_timezone: true, auto_language: true },
    { runtimeUnavailable: false },
  );
  assert.equal(unknown.runtimeState, "unknown");
  assert.match(unknown.effectiveLabel, /运行态未确认/);
});

test("describeProfileRuntimeNotices produces accurate, sanitized, non-overlapping notices and ignores allowed omitted fields", () => {
  // Healthy minimal profile with omitted optional fields -> zero notices!
  assert.deepEqual(
    describeProfileRuntimeNotices({ id: PROFILE_A, running: false, auto_timezone: true, auto_language: true }),
    [],
  );

  // Full set of distinct notices.
  const notices = describeProfileRuntimeNotices({
    id: PROFILE_A,
    running: true,
    auto_timezone: false,
    auto_language: true,
    timezone: "Asia/Tokyo",
    runtime_timezone: "America/New_York",
    runtime_language: "en-US",
    cookie_save_error_code: "ENOSPC",
    session_override_error: "档案出口策略与当前节点/全局出口不一致，运行中的连接可能已走错出口；请关闭档案并核对代理设置",
    navigation_error: "启动页面未能打开（net::ERR_PROXY_CONNECTION_FAILED），请检查网络或出口后重试",
    downloads_denied: true,
    downloads_reason: "EACCES: open '/Users/alice bob/Downloads/my dir/a.txt'",
    dropped_partitioned_cookies: 4,
  });

  const keys = notices.map((n) => n.key);
  assert.deepEqual(keys, [
    "cookie_save_error",
    "session_override_error",
    "navigation_error",
    "downloads_denied",
    "dropped_partitioned_cookies",
    "region_mismatch",
  ]);
  assert.match(notices[0].message, /磁盘空间不足/);
  assert.match(notices[1].message, /节点\/全局出口不一致/);
  assert.match(notices[2].message, /net::ERR_PROXY_CONNECTION_FAILED/);
  assert.ok(!notices[3].message.includes("alice bob"));
  assert.match(notices[4].message, /4 条分区 Cookie/);
  assert.match(notices[5].message, /Asia\/Tokyo/);

  // Deduplication: actionNotice for closed_cookie_save_failed suppresses duplicate server cookie_save_error.
  const dedupedCookie = describeProfileRuntimeNotices(
    {
      id: PROFILE_A,
      running: false,
      cookie_save_error: "Cookie 保存失败（客机磁盘空间不足），登录状态可能未保留",
      cookie_save_error_code: "ENOSPC",
    },
    {
      actionNotice: {
        key: "close:closed_cookie_save_failed",
        kind: CLOSE_OUTCOME_KINDS.CLOSED_COOKIE_SAVE_FAILED,
        severity: "error",
        title: "已关闭，但 Cookie 保存失败",
        message: "环境窗口已关闭，但客机磁盘空间不足，Cookie 保存失败，登录状态可能未保留。",
      },
    },
  );
  assert.equal(dedupedCookie.length, 1);
  assert.equal(dedupedCookie[0].key, "close:closed_cookie_save_failed");

  // Deduplication: region-related session_override_error suppresses overlapping region_mismatch notice.
  const dedupedRegion = describeProfileRuntimeNotices({
    id: PROFILE_A,
    running: true,
    auto_timezone: false,
    timezone: "Asia/Tokyo",
    runtime_timezone: "America/New_York",
    session_override_error: "区域设置未生效（时区），页面可能显示宿主机时区，请重试打开档案",
  });
  assert.deepEqual(dedupedRegion.map((n) => n.key), ["session_override_error"]);
});

test("mergeProfileRuntimeSnapshot + formatProfileNoticesToast prepare immediate open warnings", () => {
  const merged = mergeProfileRuntimeSnapshot(
    { id: PROFILE_A, name: "店铺主号", running: false, auto_timezone: true, auto_language: true },
    {
      running: true,
      timezone: "America/New_York",
      language: "en-US",
      navigation_error: "启动页面未能打开（net::ERR_TIMED_OUT），请检查网络或出口后重试",
      downloads_denied: true,
    },
  );
  assert.equal(merged.running, true);
  assert.equal(merged.runtime_timezone, "America/New_York");
  assert.equal(merged.runtime_language, "en-US");

  const notices = describeProfileRuntimeNotices(merged);
  assert.deepEqual(notices.map((n) => n.key), ["navigation_error", "downloads_denied"]);
  const toast = formatProfileNoticesToast(merged.name, notices);
  assert.match(toast, /^店铺主号：/);
  assert.match(toast, /net::ERR_TIMED_OUT/);
  assert.match(toast, /禁止下载/);
  assert.equal(formatProfileNoticesToast("店铺主号", []), "");
});

// ============================================================================
// 6. Structural Wiring & Regression Checks on ui/src/browser-profiles.jsx
// ============================================================================

test("browser-profiles.jsx fixes confirm props, network settings target, concurrency guards, aria-labels, and initial-load empty state", () => {
  const source = readFileSync(new URL("./browser-profiles.jsx", import.meta.url), "utf8");

  // onConfirm must use body + confirm (matching main.jsx:1974,1980), never message / confirmLabel.
  assert.doesNotMatch(source, /\bconfirmLabel\s*:/);
  const confirmCalls = [...source.matchAll(/onConfirm\?\.\(\{([\s\S]*?)\}\);/g)];
  assert.equal(confirmCalls.length, 2, "expected handleRotate and handleDelete onConfirm calls");
  for (const [, argsBody] of confirmCalls) {
    assert.doesNotMatch(argsBody, /\bmessage\s*:/);
    assert.match(argsBody, /\bbody\s*:/);
    assert.match(argsBody, /\bconfirm\s*:/);
  }

  // Proxy settings button must open "network", never broken "proxy".
  assert.doesNotMatch(source, /onOpenSettings\("proxy"\)/);
  assert.match(source, /onOpenSettings\("network"\)/);

  // Concurrency & isolation: refreshSeqRef, mountedRef, actingIds Set, per-profile profileNotices (no scalar actingId).
  assert.doesNotMatch(source, /\bactingId\b/);
  assert.doesNotMatch(source, /\bsetActingId\b/);
  assert.match(source, /\brefreshSeqRef\b/);
  assert.match(source, /\bmountedRef\b/);
  assert.match(source, /\bactingIds\b/);
  assert.match(source, /\bactingIdsRef\.current\.size === 0\b/);
  assert.match(source, /\bprofileNotices\b/);

  // Must wire evaluateProfileCloseResult instead of blindly notifying cookie-saved on /close.
  assert.match(source, /\bevaluateProfileCloseResult\(/);
  assert.doesNotMatch(source, /onNotify\?\.\(tr\("已关闭环境并加密保存 Cookie"\)\)/);

  // Must guard initial load failure so empty state "还没有浏览器环境档案" never renders when data === null.
  assert.match(source, /data === null && loadError/);
  assert.match(source, /data !== null && filteredProfiles\.length === 0/);

  // Every icon-button inside list view and card view has aria-label.
  const iconButtonMatches = [...source.matchAll(/<button[\s\S]*?className="icon-button[^"]*"[\s\S]*?>/g)];
  assert.ok(iconButtonMatches.length >= 9, `expected >= 9 icon buttons, found ${iconButtonMatches.length}`);
  for (const [btn] of iconButtonMatches) {
    assert.match(btn, /aria-label=/, `missing aria-label on icon-button: ${btn}`);
  }
});
