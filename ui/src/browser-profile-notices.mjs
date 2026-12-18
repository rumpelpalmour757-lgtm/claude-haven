import { formatMessage } from "./message-catalog.mjs";

export const CLOSE_OUTCOME_KINDS = Object.freeze({
  CLOSED_AND_COOKIE_SAVED: "closed_and_cookie_saved",
  CLOSED_COOKIE_SAVE_FAILED: "closed_cookie_save_failed",
  CLOSED_UNCONFIRMED_COOKIE: "closed_unconfirmed_cookie",
  REQUEST_ACCEPTED_STILL_RUNNING: "request_accepted_still_running",
  CLOSE_FAILED: "close_failed",
  UNCONFIRMED: "unconfirmed",
});

export const DEFAULT_PROFILE_ERROR_FALLBACK =
  "操作未能完成，详细技术信息已隐藏。请先刷新环境状态，检查客机运行状态、可用磁盘空间与代理设置后再重试；若仍失败，请在设置中导出诊断包。";

const DISK_FULL_FALLBACK =
  "客机磁盘空间不足，操作未能完成。请在设置中查看客机磁盘用量并清理缓存后重试。";

const PERMISSION_FALLBACK =
  "客机存储权限受限，操作未能完成。请检查客机目录权限，或导出诊断包后重试。";

const BUSY_CONFLICT_FALLBACK =
  "当前环境有其他操作正在进行，请等待当前操作完成后刷新状态再重试。";

const COOKIE_SAVE_GENERIC_FALLBACK =
  "Cookie 保存失败，登录状态可能未保留。请检查客机运行状态与可用磁盘空间后重试；若仍失败，请在设置中导出诊断包。";

const COOKIE_SAVE_DISK_FULL_MESSAGE =
  "Cookie 保存失败（客机磁盘空间不足），登录状态可能未保留。请在设置中查看客机磁盘用量并清理缓存后重试。";

const COOKIE_SAVE_PERMISSION_MESSAGE =
  "Cookie 保存失败（客机存储权限受限），登录状态可能未保留。请检查客机目录权限或导出诊断包。";

const SESSION_OVERRIDE_FALLBACK =
  "区域或出口设置未完全生效，页面可能与档案配置不一致。请关闭并重新打开该环境，并核对代理设置。";

const NAVIGATION_ERROR_FALLBACK =
  "启动页面未能打开，请检查网络、代理节点或出口配置后重试。";

const DOWNLOADS_DENIED_FALLBACK =
  "当前环境的独立下载目录隔离未能启用，已安全禁止下载以防止文件落入共享目录。请检查客机磁盘空间与目录权限后重新打开环境。";

const KNOWN_ERRNO_CODES = new Set([
  "ENOSPC",
  "EDQUOT",
  "EACCES",
  "EPERM",
  "ENOENT",
  "EBUSY",
  "EROFS",
  "EIO",
  "ELOOP",
  "ENOTDIR",
  "EISDIR",
  "EINVAL",
  "ECONNREFUSED",
  "ETIMEDOUT",
  "EAGAIN",
  "SQLITE_FULL",
  "SQLITE_CANTOPEN",
  "SQLITE_READONLY",
  "SQLITE_IOERR",
  "SQLITE_PERM",
  "SQLITE_BUSY",
]);

const BARE_ERROR_STUBS = new Set([
  "操作失败",
  "保存失败",
  "写入失败",
  "读取失败",
  "打开失败",
  "关闭失败",
  "加载失败",
  "请求失败",
  "执行失败",
  "克隆失败",
  "删除失败",
  "换机失败",
  "无法写入",
  "无法读取",
  "无法打开",
  "无法关闭",
  "无法保存",
  "无法加载",
  "无法访问",
  "发生错误",
  "出现异常",
  "未知错误",
  "操作异常",
  "请求异常",
  "权限不足",
]);

// Non-backtracking path & secret patterns.
// Directory segments explicitly exclude path separators (/ and \) to keep matching linear-time.
const QUOTED_PATH_RE =
  /(?:"\s*(?:[A-Za-z]:[\\/]|(?:\\\\|\/\/)[^\\/\r\n"]+[\\/]|\/|~\/|\.\.?\/|file:\/\/)[^"\r\n]*"|'\s*(?:[A-Za-z]:[\\/]|(?:\\\\|\/\/)[^\\/\r\n']+[\\/]|\/|~\/|\.\.?\/|file:\/\/)[^'\r\n]*'|`\s*(?:[A-Za-z]:[\\/]|(?:\\\\|\/\/)[^\\/\r\n`]+[\\/]|\/|~\/|\.\.?\/|file:\/\/)[^`\r\n]*`)/gi;

const QUOTED_FILENAME_RE =
  /(["'`])\s*[^\\/\r\n"'`]*?\.(?:sqlite(?:3|-wal|-shm|-journal)?|db(?:-wal|-shm|-journal)?|enc|json|jsonl|txt|log|key|pem|crt|cer|p12|pfx|env|ini|cfg|conf|yaml|yml|toml|xml|csv|tsv|dat|bin|tmp|temp|bak|old|orig|lock|pid|sock|socket|js|mjs|cjs|ts|jsx|tsx|py|sh|bat|cmd|ps1|exe|dll|so|dylib|go|zip|tar|gz|tgz|7z|rar|pdf|png|jpg|jpeg|webp|html|htm|css|corrupt-\d+)\s*\1/gi;

const FILE_URL_RE =
  /\bfile:\/\/(?:[^\\/\r\n"'<>|;,:[\]{}()，。；：！？（）【】]+(?:\([^\\/\r\n()]*\)[^\\/\r\n"'<>|;,:[\]{}()，。；：！？（）【】]*)?[\\/])*(?:[^\\/\s"'<>|;,:[\]{}()，。；：！？（）【】]+\.[A-Za-z0-9]{1,10}\b|[^\\/\r\n"'<>|;,:[\]{}()\p{Script=Han}，。；：！？（）【】]*(?:\([^\\/\r\n()]{1,24}\)\.[A-Za-z0-9_-]{1,12})?)/giu;

const FULL_URL_RE =
  /\b[a-z][a-z0-9+.-]*:\/\/[^\s"'<>()[\]{}，。；：！？（）【】]+/giu;

const QUERY_STRING_RE =
  /\?[A-Za-z0-9_.~%-]+=[^\s"'<>()[\]{}，。；：！？（）【】]*/gu;

const QUERY_PARAM_AMP_RE =
  /&(?:access_token|refresh_token|id_token|session_token|auth_token|oauth_token|csrf_token|token|secret|password|passwd|pwd|api[_-]?key|apikey|auth|key|code|session|sid)=[^\s"'<>()[\]{}，。；：！？（）【】]*/giu;

const AUTH_SCHEME_RE =
  /\b(?:authorization\s*[:=]\s*)?(?:bearer|basic|digest|token)(?:\s+|\s*[:=]\s*)[^\s,;&|"'()[\]{}，。；：！？（）【】]+/giu;

const JWT_RE =
  /\beyJ[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]{4,}(?:\.[A-Za-z0-9_-]*)?\b/g;

const CREDENTIAL_KV_RE =
  /(?<![A-Za-z0-9_-])(?:x-api-key|access[_-]?token|refresh[_-]?token|id[_-]?token|session[_-]?token|auth[_-]?token|oauth[_-]?token|csrf[_-]?token|client[_-]?secret|secret[_-]?key|private[_-]?key|api[_-]?key|apikey|token|secret|password|passwd|pwd|passphrase|authorization|credential|session[_-]?id)\s*[:=]\s*(?:"[^"\r\n]*"|'[^'\r\n]*'|`[^`\r\n]*`|[^\s,;&|"'()[\]{}，。；：！？（）【】]+)/giu;

const COOKIE_CREDENTIAL_RE =
  /(?<![A-Za-z0-9_-])(?:set-cookie\s*[:=]\s*[^\r\n"'()[\]{}，。；：！？（）【】]+|cookie\s*(?:=\s*(?:"[^"\r\n]*"|'[^'\r\n]*'|`[^`\r\n]*`|[^\s,;&|"'()[\]{}，。；：！？（）【】]+)|:\s*[A-Za-z0-9._~%-]+=[^\r\n"'()[\]{}，。；：！？（）【】]+))/giu;

const USERINFO_RE =
  /\b[A-Za-z0-9._%+-]+:[^\s@/:]{1,128}@[A-Za-z0-9.-]+(?::\d+)?\b/g;

const UNC_PATH_RE =
  /(?:\\\\|(?<![A-Za-z0-9_:])\/\/)[^\\/\s"'<>|;,:[\]{}()\p{Script=Han}，。；：！？（）【】]+[\\/](?:(?:[^\\/\r\n"'<>|;,:[\]{}()，。；：！？（）【】]+(?:\([^\\/\r\n()]*\)[^\\/\r\n"'<>|;,:[\]{}()，。；：！？（）【】]*)?)[\\/])*(?:[^\\/\s"'<>|;,:[\]{}()，。；：！？（）【】]+\.[A-Za-z0-9]{1,10}\b|[^\\/\r\n"'<>|;,:[\]{}()\p{Script=Han}，。；：！？（）【】]*(?:\([^\\/\r\n()]{1,24}\)\.[A-Za-z0-9_-]{1,12})?)/gu;

const WINDOWS_DRIVE_PATH_RE =
  /(?<![A-Za-z0-9_])[A-Za-z]:[\\/](?:(?:[^\\/\r\n"'<>|;,:[\]{}()，。；：！？（）【】]+(?:\([^\\/\r\n()]*\)[^\\/\r\n"'<>|;,:[\]{}()，。；：！？（）【】]*)?)[\\/])*(?:[^\\/\s"'<>|;,:[\]{}()，。；：！？（）【】]+\.[A-Za-z0-9]{1,10}\b|[^\\/\r\n"'<>|;,:[\]{}()\p{Script=Han}，。；：！？（）【】]*(?:\([^\\/\r\n()]{1,24}\)\.[A-Za-z0-9_-]{1,12})?)/gu;

const WINDOWS_RELATIVE_BACKSLASH_PATH_RE =
  /(?<![A-Za-z0-9_\\])[^\\/\s"'<>|;,:[\]{}()\p{Script=Han}，。；：！？（）【】]+\\(?:(?:[^\\/\r\n"'<>|;,:[\]{}()，。；：！？（）【】]+(?:\([^\\/\r\n()]*\)[^\\/\r\n"'<>|;,:[\]{}()，。；：！？（）【】]*)?)\\)*(?:[^\\/\s"'<>|;,:[\]{}()，。；：！？（）【】]+\.[A-Za-z0-9]{1,10}\b|[^\\/\r\n"'<>|;,:[\]{}()\p{Script=Han}，。；：！？（）【】]*(?:\([^\\/\r\n()]{1,24}\)\.[A-Za-z0-9_-]{1,12})?)/gu;

// Multi-segment POSIX / home / relative path with at least two slashes (or leading ~/ or ./ or ../).
// Preserves Chinese slash phrases like "节点/全局", "时区/语言" and ASCII pairs like "http/https".
const POSIX_MULTI_PATH_RE =
  /(?:(?<![A-Za-z0-9_])(?:(?:~|\.\.?)\/(?:(?:[^\\/\r\n"'<>|;,:[\]{}()，。；：！？（）【】]+(?:\([^\\/\r\n()]*\)[^\\/\r\n"'<>|;,:[\]{}()，。；：！？（）【】]*)?)[\\/])*|\/[A-Za-z0-9._-][^\\/\r\n"'<>|;,:[\]{}()，。；：！？（）【】]*(?:\([^\\/\r\n()]*\)[^\\/\r\n"'<>|;,:[\]{}()，。；：！？（）【】]*)?[\\/](?:(?:[^\\/\r\n"'<>|;,:[\]{}()，。；：！？（）【】]+(?:\([^\\/\r\n()]*\)[^\\/\r\n"'<>|;,:[\]{}()，。；：！？（）【】]*)?)[\\/])*)|(?<=^|[\s"'=(:：，；\-（【])\/[^\\/\r\n"'<>|;,:[\]{}()，。；：！？（）【】]+(?:\([^\\/\r\n()]*\)[^\\/\r\n"'<>|;,:[\]{}()，。；：！？（）【】]*)?[\\/](?:(?:[^\\/\r\n"'<>|;,:[\]{}()，。；：！？（）【】]+(?:\([^\\/\r\n()]*\)[^\\/\r\n"'<>|;,:[\]{}()，。；：！？（）【】]*)?)[\\/])*)(?:[^\\/\s"'<>|;,:[\]{}()，。；：！？（）【】]+\.[A-Za-z0-9]{1,10}\b|[^\\/\r\n"'<>|;,:[\]{}()\p{Script=Han}，。；：！？（）【】]*(?:\([^\\/\r\n()]{1,24}\)\.[A-Za-z0-9_-]{1,12})?)/gu;

// Single-segment root POSIX directory or root file, only at non-word boundaries.
const POSIX_ROOT_SINGLE_RE =
  /(?<=^|[\s"'=(:：，；\-（【])\/(?:(?:Users|home|var|tmp|etc|root|dev|proc|run|opt|usr|bin|sbin|lib|private|Volumes|Applications|Library|System|mnt|media|data|srv)\b|[^\\/\s"'<>|;,:[\]{}()\p{Script=Han}，。；：！？（）【】]+\.[A-Za-z0-9]{1,10}\b)/gu;

const STANDALONE_DRIVE_RE =
  /(?<![A-Za-z0-9_])[A-Za-z]:(?=[\\/\s),;'"，。；：！？）】]|$)/gu;

const BARE_FILENAME_RE =
  /(?<![A-Za-z0-9_-])[\w.-]+\.(?:sqlite(?:3|-wal|-shm|-journal)?|db(?:-wal|-shm|-journal)?|enc|json|jsonl|txt|log|key|pem|crt|cer|p12|pfx|env|ini|cfg|conf|yaml|yml|toml|xml|csv|tsv|dat|bin|tmp|temp|bak|old|orig|lock|pid|sock|socket|js|mjs|cjs|ts|jsx|tsx|py|sh|bat|cmd|ps1|exe|dll|so|dylib|go|zip|tar|gz|tgz|7z|rar|pdf|png|jpg|jpeg|webp|html|htm|css|corrupt-\d+)\b/gi;

const RAW_SYSCALL_BOILERPLATE_RE =
  /\b(?:E(?:NOSPC|DQUOT|ACCES|PERM|NOENT|BUSY|EXIST|IO|ROFS|ISDIR|NOTDIR|LOOP|INVAL|CONNREFUSED|TIMEDOUT|AGAIN)|SQLITE_[A-Z_]+|no space left on device|disk quota exceeded|permission denied|no such file or directory|operation not permitted|read-only file system)\b/gi;

const DANGLING_SYSCALL_VERB_RE =
  /\b(?:open|write|read|stat|lstat|mkdir|unlink|rename|copyfile|scandir|chmod|chown|fsync|access|failed\s+to\s+(?:open|write|read|save|stat|mkdir|unlink|rename)|cannot\s+(?:open|write|read|access))\b(?=\s*(?:$|[.,;:：，。；！？()（）\p{Script=Han}]))/giu;

function rawTextFromInput(input) {
  if (typeof input === "string") return input;
  if (!input || typeof input !== "object") return "";
  const parts = [];
  if (typeof input.message === "string" && input.message.trim()) {
    parts.push(input.message.trim());
  }
  if (typeof input.detail === "string" && input.detail.trim() && !parts.includes(input.detail.trim())) {
    parts.push(input.detail.trim());
  }
  return parts.join(" ");
}

function normalizeErrorCode(rawCode, rawText = "", status = null) {
  const explicit = typeof rawCode === "string" ? rawCode.trim() : "";
  if (explicit) {
    const upper = explicit.toUpperCase();
    if (KNOWN_ERRNO_CODES.has(upper)) return upper;
    if (/^profile_busy$/i.test(explicit)) return "profile_busy";
    if (/^browser_stale$/i.test(explicit)) return "browser_stale";
    if (/^disk_full$/i.test(explicit)) return "disk_full";
    return explicit;
  }
  const text = String(rawText || "");
  if (/\bENOSPC\b/i.test(text)) return "ENOSPC";
  if (/\bEDQUOT\b/i.test(text)) return "EDQUOT";
  if (/\bSQLITE_FULL\b/i.test(text)) return "SQLITE_FULL";
  if (/\bdisk_full\b/i.test(text)) return "disk_full";
  if (/\bEACCES\b/i.test(text)) return "EACCES";
  if (/\bEPERM\b/i.test(text)) return "EPERM";
  if (/\bprofile_busy\b/i.test(text)) return "profile_busy";
  if (/\bbrowser_stale\b/i.test(text)) return "browser_stale";
  if (status === 507) return "HTTP_507";
  if (status === 409) return "HTTP_409";
  return "";
}

function extractHttpStatus(input, explicitStatus = null) {
  if (Number.isInteger(explicitStatus) && explicitStatus > 0) return explicitStatus;
  if (input && typeof input === "object" && Number.isInteger(input.status) && input.status > 0) {
    return input.status;
  }
  const text = rawTextFromInput(input);
  const match = text.match(/\bHTTP\s*(\d{3})\b/i);
  if (match) return Number(match[1]);
  return null;
}

function isDiskFullSignal(code, status, rawText) {
  const upper = String(code || "").toUpperCase();
  if (upper === "ENOSPC" || upper === "EDQUOT" || upper === "SQLITE_FULL" || upper === "DISK_FULL" || upper === "HTTP_507") {
    return true;
  }
  if (status === 507) return true;
  return /\b(?:ENOSPC|EDQUOT|SQLITE_FULL|disk_full)\b|no space left on device|disk quota exceeded|disk full|磁盘空间不足|磁盘已满|空间不足/i.test(
    String(rawText || ""),
  );
}

function isPermissionSignal(code, rawText) {
  const upper = String(code || "").toUpperCase();
  if (upper === "EACCES" || upper === "EPERM" || upper === "SQLITE_PERM" || upper === "SQLITE_READONLY") {
    return true;
  }
  return /\b(?:EACCES|EPERM|EROFS|SQLITE_PERM|SQLITE_READONLY)\b|permission denied|operation not permitted|read-only file system|权限不足|权限受限|无写入权限/i.test(
    String(rawText || ""),
  );
}

function isBusyConflictSignal(code, status, rawText) {
  const lower = String(code || "").toLowerCase();
  if (lower === "profile_busy" || lower === "http_409") return true;
  if (status === 409) return true;
  return /\bprofile_busy\b|操作进行中|另一个操作尚未结束|状态已变化|操作冲突/i.test(String(rawText || ""));
}

function hasResidualLeak(text) {
  if (!text) return false;
  if (/:\/\//.test(text)) return true;
  if (/(?<![A-Za-z0-9_])[A-Za-z]:/.test(text)) return true;
  if (/\\/.test(text)) return true;
  if (/\?[A-Za-z0-9_.~%-]+=/.test(text)) return true;
  if (/(?:^|[\s"'=(:：，；（])\/(?:Users|home|var|tmp|etc|private|Volumes|proc|usr|opt|mnt|root)\b/i.test(text)) {
    return true;
  }
  if (
    /(?<![A-Za-z0-9_-])(?:bearer|basic|authorization|password|passwd|secret|api[_-]?key|apikey|access[_-]?token|refresh[_-]?token|id[_-]?token|session[_-]?token|token)\s*(?:[:=]|\s+[A-Za-z0-9._~+/=-]{3,})/i.test(
      text,
    )
  ) {
    return true;
  }
  if (BARE_FILENAME_RE.test(text)) {
    BARE_FILENAME_RE.lastIndex = 0;
    return true;
  }
  BARE_FILENAME_RE.lastIndex = 0;
  return false;
}

function cleanupSanitizedPunctuation(text) {
  let out = String(text || "").replace(/\r?\n+/g, " ");
  // Iteratively remove empty brackets/quotes and collapse adjacent punctuation artifacts.
  let prev;
  do {
    prev = out;
    out = out
      .replace(/\(\s*\)/g, "")
      .replace(/（\s*）/g, "")
      .replace(/\[\s*\]/g, "")
      .replace(/【\s*】/g, "")
      .replace(/""|''|``/g, "")
      .replace(/[ \t]{2,}/g, " ")
      .replace(/\s+([，。；：！？,.;!?）\]】])/g, "$1")
      .replace(/([（\[【：；，])\s+/g, "$1")
      .replace(/([：,;，；])\s*([：:,;，；])/g, "$1")
      .replace(/:\s*([：,;，；])/g, ":")
      .replace(/:\s+:/g, ":")
      .replace(/(?<!net)::(?!ERR_)/g, ":")
      .replace(/([。！？])\s*[，,；;:：]+/g, "$1");
  } while (out !== prev);

  out = out
    .replace(/^[\s\-–—,:;，。；：！？/\\]+/, "")
    .replace(/[\s\-–—,:;，；：/\\]+$/, "")
    .trim();

  return out;
}

function isSafeActionableChinese(text, { wasModified = false } = {}) {
  if (!text) return false;
  if (hasResidualLeak(text)) return false;
  const hanMatches = text.match(/\p{Script=Han}/gu) || [];
  if (hanMatches.length < 4) return false;
  if (BARE_ERROR_STUBS.has(text)) return false;
  if (wasModified) {
    if (hanMatches.length < 6) return false;
    if (/\p{Script=Han}\s+(?:和|与|及|或|的|上|中|内)\s+\p{Script=Han}/u.test(text)) return false;
    if (/\p{Script=Han}(?:的|上|中|里|处)\s+\p{Script=Han}/u.test(text)) return false;
  }
  return true;
}

function pickDefaultFallback(code, status, rawText) {
  if (isDiskFullSignal(code, status, rawText)) return DISK_FULL_FALLBACK;
  if (isPermissionSignal(code, rawText)) return PERMISSION_FALLBACK;
  if (isBusyConflictSignal(code, status, rawText)) return BUSY_CONFLICT_FALLBACK;
  return DEFAULT_PROFILE_ERROR_FALLBACK;
}

export function sanitizeProfileErrorText(input, options = {}) {
  const { fallback, errorCode, status: explicitStatus } = options || {};
  const raw = rawTextFromInput(input).trim();
  const status = extractHttpStatus(input, explicitStatus);
  const code = normalizeErrorCode(errorCode ?? input?.code, raw, status);
  const resolvedFallback =
    typeof fallback === "string" && fallback.trim()
      ? fallback.trim()
      : pickDefaultFallback(code, status, raw);

  if (!raw) return resolvedFallback;

  let text = raw;
  text = text.replace(QUOTED_PATH_RE, " ");
  text = text.replace(QUOTED_FILENAME_RE, " ");
  text = text.replace(FILE_URL_RE, " ");
  text = text.replace(FULL_URL_RE, " ");
  text = text.replace(QUERY_STRING_RE, " ");
  text = text.replace(QUERY_PARAM_AMP_RE, " ");
  text = text.replace(AUTH_SCHEME_RE, " ");
  text = text.replace(JWT_RE, " ");
  text = text.replace(CREDENTIAL_KV_RE, " ");
  text = text.replace(COOKIE_CREDENTIAL_RE, " ");
  text = text.replace(USERINFO_RE, " ");
  text = text.replace(UNC_PATH_RE, " ");
  text = text.replace(WINDOWS_DRIVE_PATH_RE, " ");
  text = text.replace(WINDOWS_RELATIVE_BACKSLASH_PATH_RE, " ");
  text = text.replace(POSIX_MULTI_PATH_RE, " ");
  text = text.replace(POSIX_ROOT_SINGLE_RE, " ");
  text = text.replace(STANDALONE_DRIVE_RE, " ");
  text = text.replace(BARE_FILENAME_RE, " ");
  text = text.replace(RAW_SYSCALL_BOILERPLATE_RE, " ");
  text = text.replace(DANGLING_SYSCALL_VERB_RE, " ");

  const wasModified = text !== raw;
  const cleaned = cleanupSanitizedPunctuation(text);

  if (!isSafeActionableChinese(cleaned, { wasModified })) {
    return resolvedFallback;
  }
  return cleaned;
}

function formatCookieSaveErrorMessage(rawMessage, rawCode) {
  const raw = typeof rawMessage === "string" ? rawMessage.trim() : "";
  const code = normalizeErrorCode(rawCode, raw, null);
  if (isDiskFullSignal(code, null, raw)) {
    return COOKIE_SAVE_DISK_FULL_MESSAGE;
  }
  if (isPermissionSignal(code, raw)) {
    return COOKIE_SAVE_PERMISSION_MESSAGE;
  }
  return sanitizeProfileErrorText(raw, {
    errorCode: code,
    fallback: COOKIE_SAVE_GENERIC_FALLBACK,
  });
}

function describeUnconfirmedRefreshReason({
  refreshStale,
  refreshError,
  ready,
  runtimeUnavailable,
  hasProfilesArray,
  targetProfile,
  hasBooleanRunning,
}) {
  if (refreshStale) {
    return "状态刷新结果已过期";
  }
  if (refreshError) {
    return "刷新环境状态失败";
  }
  if (runtimeUnavailable) {
    return "客机浏览器运行态暂不可用";
  }
  if (!ready) {
    return "隔离环境当前未就绪";
  }
  if (!hasProfilesArray || !targetProfile) {
    return "最新列表中未找到该环境记录";
  }
  if (!hasBooleanRunning) {
    return "最新状态缺少有效的运行标志";
  }
  return "暂无法核实最新状态";
}

export function evaluateProfileCloseResult({
  profileId,
  wasRunning,
  closeReceipt = null,
  closeError = null,
  refreshData = null,
  refreshError = null,
  refreshStale = false,
  localize = formatMessage,
} = {}) {
  const targetId = typeof profileId === "string" ? profileId.trim() : "";
  const hasCloseError = Boolean(closeError);
  const receiptValid = Boolean(
    !hasCloseError &&
      targetId &&
      closeReceipt &&
      typeof closeReceipt === "object" &&
      closeReceipt.ok === true &&
      typeof closeReceipt.id === "string" &&
      closeReceipt.id === targetId,
  );
  const receiptExplicitFalse = Boolean(
    !hasCloseError &&
      closeReceipt &&
      typeof closeReceipt === "object" &&
      closeReceipt.ok === false,
  );
  const receiptWrongId = Boolean(
    !hasCloseError &&
      targetId &&
      closeReceipt &&
      typeof closeReceipt === "object" &&
      typeof closeReceipt.id === "string" &&
      closeReceipt.id.length > 0 &&
      closeReceipt.id !== targetId,
  );

  const refreshUsable = Boolean(
    !refreshError &&
      !refreshStale &&
      refreshData &&
      typeof refreshData === "object",
  );
  const ready = Boolean(refreshUsable && refreshData.ready === true);
  const runtimeUnavailable = Boolean(
    refreshUsable && refreshData.runtime_unavailable === true,
  );
  const hasProfilesArray = Boolean(
    refreshUsable && Array.isArray(refreshData.profiles),
  );
  const targetProfile =
    hasProfilesArray && targetId
      ? refreshData.profiles.find(
          (item) => item && typeof item === "object" && item.id === targetId,
        ) || null
      : null;
  const hasBooleanRunning = Boolean(
    targetProfile && typeof targetProfile.running === "boolean",
  );

  // CRITICAL: Never treat omitted/undefined/non-boolean `running` as `false`.
  const confirmedClosed = Boolean(
    ready && !runtimeUnavailable && hasBooleanRunning && targetProfile.running === false,
  );
  const confirmedRunning = Boolean(
    ready && !runtimeUnavailable && hasBooleanRunning && targetProfile.running === true,
  );

  // Allowed omitted optional fields are NEVER treated as errors.
  const profileCookieErrText =
    typeof targetProfile?.cookie_save_error === "string"
      ? targetProfile.cookie_save_error.trim()
      : "";
  const profileCookieErrCode =
    typeof targetProfile?.cookie_save_error_code === "string"
      ? targetProfile.cookie_save_error_code.trim()
      : "";
  const hasProfileCookieError = Boolean(profileCookieErrText || profileCookieErrCode);

  const rawCloseErr = hasCloseError ? rawTextFromInput(closeError) : "";
  const closeErrStatus = hasCloseError ? extractHttpStatus(closeError) : null;
  const closeErrCode = normalizeErrorCode(
    profileCookieErrCode || (hasCloseError ? closeError?.code : ""),
    rawCloseErr || profileCookieErrText,
    closeErrStatus,
  );

  const diskFull = isDiskFullSignal(
    closeErrCode,
    closeErrStatus,
    `${rawCloseErr} ${profileCookieErrText}`,
  );
  const permissionErr = isPermissionSignal(
    closeErrCode,
    `${rawCloseErr} ${profileCookieErrText}`,
  );
  const busyConflict = hasCloseError && isBusyConflictSignal(closeErrCode, closeErrStatus, rawCloseErr);
  const partialCloseCookieErr =
    hasCloseError &&
    (/已关闭.{0,12}Cookie.{0,12}失败|Cookie\s*保存失败/i.test(rawCloseErr) &&
      !/关闭失败/.test(rawCloseErr));
  const closeFailedWithCookieErr =
    hasCloseError && /关闭失败/.test(rawCloseErr) && /Cookie\s*保存失败/i.test(rawCloseErr);

  // --- Branch 1: Follow-up refresh could NOT confirm running/closed state ---
  if (!confirmedClosed && !confirmedRunning) {
    const reason = describeUnconfirmedRefreshReason({
      refreshStale,
      refreshError,
      ready,
      runtimeUnavailable,
      hasProfilesArray,
      targetProfile,
      hasBooleanRunning,
    });

    if (hasCloseError) {
      let message;
      if (diskFull) {
        message = `关闭请求因客机磁盘空间不足报错，且${reason}，暂无法确认窗口是否已关闭或 Cookie 是否已保存。请先检查客机磁盘空间并点击刷新核对状态。`;
      } else if (permissionErr) {
        message = `关闭请求因客机存储权限受限报错，且${reason}，暂无法确认窗口是否已关闭或 Cookie 是否已保存。请检查权限并点击刷新核对状态。`;
      } else if (busyConflict) {
        message = `关闭请求遇到操作冲突（其他操作正在进行），且${reason}，暂无法确认当前运行状态。请稍后点击刷新核对状态。`;
      } else if (partialCloseCookieErr) {
        message = `关闭请求提示 Cookie 保存失败，且${reason}，暂无法确认窗口是否已彻底关闭。请点击刷新核对状态并检查客机磁盘空间。`;
      } else {
        message = `关闭环境请求失败，且${reason}，暂无法确认窗口是否已关闭或 Cookie 是否已保存。请点击刷新核对状态后重试。`;
      }
      return {
        kind: CLOSE_OUTCOME_KINDS.UNCONFIRMED,
        severity: busyConflict ? "warning" : "error",
        title: "关闭结果未确认",
        message,
        confirmedClosed: false,
        confirmedCookieSaved: false,
        code: closeErrCode,
        stale: Boolean(refreshStale),
      };
    }

    if (!receiptValid) {
      const receiptDetail = receiptWrongId
        ? "关闭响应返回了不匹配的环境标识"
        : "关闭响应未包含有效确认";
      return {
        kind: CLOSE_OUTCOME_KINDS.UNCONFIRMED,
        severity: "warning",
        title: "关闭结果未确认",
        message: `${receiptDetail}，且${reason}，暂无法确认环境是否已关闭或 Cookie 是否已加密保存。请点击刷新核对状态。`,
        confirmedClosed: false,
        confirmedCookieSaved: false,
        code: closeErrCode,
        stale: Boolean(refreshStale),
      };
    }

    return {
      kind: CLOSE_OUTCOME_KINDS.UNCONFIRMED,
      severity: "warning",
      title: "关闭结果未确认",
      message: `关闭请求已受理，但${reason}，暂无法确认环境是否已关闭及 Cookie 是否已加密保存。请点击刷新核对状态。`,
      confirmedClosed: false,
      confirmedCookieSaved: false,
      code: closeErrCode,
      stale: Boolean(refreshStale),
    };
  }

  // --- Branch 2: Follow-up refresh CONFIRMS target profile is STILL RUNNING ---
  if (confirmedRunning) {
    if (hasCloseError) {
      let message;
      if (busyConflict) {
        message = "该环境当前有其他操作正在进行，关闭请求未执行，环境仍在运行。请等待当前操作结束后重试关闭。";
      } else if (diskFull) {
        message = "关闭环境失败（客机磁盘空间不足），环境仍在运行且 Cookie 可能无法保存。请先在设置中清理客机磁盘空间后重试关闭。";
      } else if (permissionErr) {
        message = "关闭环境失败（客机存储权限受限），环境仍在运行且 Cookie 可能无法保存。请检查客机目录权限后重试关闭。";
      } else if (hasProfileCookieError || closeFailedWithCookieErr) {
        message = "关闭环境失败，窗口仍在运行且 Cookie 保存异常。请先检查客机运行状态与可用磁盘空间后重试关闭。";
      } else {
        const safeErr = sanitizeProfileErrorText(closeError, {
          errorCode: closeErrCode,
          status: closeErrStatus,
          fallback: "请检查客机运行状态后重试关闭。",
        });
        message = /仍在运行/.test(safeErr)
          ? safeErr
          : `关闭环境失败，窗口仍在运行：${safeErr}`;
      }
      return {
        kind: CLOSE_OUTCOME_KINDS.CLOSE_FAILED,
        severity: "error",
        title: "关闭环境失败",
        message,
        confirmedClosed: false,
        confirmedCookieSaved: false,
        code: closeErrCode,
        stale: false,
      };
    }

    if (!receiptValid) {
      const prefix = receiptWrongId
        ? "关闭响应返回了不匹配的环境标识"
        : receiptExplicitFalse
          ? "后台拒绝了关闭请求"
          : "关闭响应格式异常";
      return {
        kind: CLOSE_OUTCOME_KINDS.CLOSE_FAILED,
        severity: "error",
        title: "关闭环境失败",
        message: `${prefix}，最新状态显示环境仍在运行。请稍后重试关闭。`,
        confirmedClosed: false,
        confirmedCookieSaved: false,
        code: closeErrCode,
        stale: false,
      };
    }

    const cookieHint = hasProfileCookieError
      ? `，且${formatCookieSaveErrorMessage(profileCookieErrText, profileCookieErrCode)}`
      : "，暂未确认关闭或保存 Cookie；请稍后刷新或重试关闭。";
    return {
      kind: CLOSE_OUTCOME_KINDS.REQUEST_ACCEPTED_STILL_RUNNING,
      severity: hasProfileCookieError ? "error" : "warning",
      title: "环境仍在运行",
      message: `关闭请求已受理，但最新状态显示该环境仍在运行${cookieHint}`,
      confirmedClosed: false,
      confirmedCookieSaved: false,
      code: closeErrCode,
      stale: false,
    };
  }

  // --- Branch 3: Follow-up refresh CONFIRMS target profile is CLOSED (`running === false`) ---
  if (hasProfileCookieError || (hasCloseError && (diskFull || permissionErr || partialCloseCookieErr))) {
    let message;
    if (diskFull) {
      message = "环境窗口已关闭，但客机磁盘空间不足，Cookie 保存失败，登录状态可能未保留。请在设置中查看客机磁盘用量并清理缓存后再重新登录。";
    } else if (permissionErr) {
      message = "环境窗口已关闭，但客机存储权限受限，Cookie 保存失败，登录状态可能未保留。请检查客机目录权限或导出诊断包。";
    } else if (hasProfileCookieError) {
      const cookieMsg = formatCookieSaveErrorMessage(profileCookieErrText, profileCookieErrCode);
      message = /已关闭/.test(cookieMsg) ? cookieMsg : `环境窗口已关闭，但${cookieMsg}`;
    } else {
      message = "环境窗口已关闭，但 Cookie 保存失败，登录状态可能未保留。请检查客机磁盘空间与运行状态后再重新登录。";
    }
    return {
      kind: CLOSE_OUTCOME_KINDS.CLOSED_COOKIE_SAVE_FAILED,
      severity: "error",
      title: "已关闭，但 Cookie 保存失败",
      message,
      confirmedClosed: true,
      confirmedCookieSaved: false,
      code: closeErrCode,
      stale: false,
    };
  }

  if (hasCloseError) {
    return {
      kind: CLOSE_OUTCOME_KINDS.CLOSED_UNCONFIRMED_COOKIE,
      severity: "warning",
      title: "已关闭，Cookie 未确认",
      message: "关闭请求返回异常，但最新状态显示环境已关闭；无法确认 Cookie 是否已加密保存，请重新打开核对登录状态。",
      confirmedClosed: true,
      confirmedCookieSaved: false,
      code: closeErrCode,
      stale: false,
    };
  }

  if (!receiptValid) {
    const receiptPrefix = receiptWrongId
      ? "关闭响应返回了不匹配的环境标识"
      : "关闭响应未包含有效确认";
    return {
      kind: CLOSE_OUTCOME_KINDS.CLOSED_UNCONFIRMED_COOKIE,
      severity: "warning",
      title: "已关闭，Cookie 未确认",
      message: `${receiptPrefix}，当前环境已停止，但无法确认 Cookie 是否已加密保存；请重新打开核对登录状态。`,
      confirmedClosed: true,
      confirmedCookieSaved: false,
      code: closeErrCode,
      stale: false,
    };
  }

  if (wasRunning === false) {
    return {
      kind: CLOSE_OUTCOME_KINDS.CLOSED_UNCONFIRMED_COOKIE,
      severity: "info",
      title: "环境未在运行",
      message: "该环境未在运行，无需保存 Cookie。",
      confirmedClosed: true,
      confirmedCookieSaved: false,
      code: "",
      stale: false,
    };
  }

  if (wasRunning !== true) {
    return {
      kind: CLOSE_OUTCOME_KINDS.CLOSED_UNCONFIRMED_COOKIE,
      severity: "warning",
      title: "已关闭，Cookie 未确认",
      message: "环境当前已处于关闭状态，但无法确认关闭前是否处于运行中及 Cookie 是否已完成加密保存。",
      confirmedClosed: true,
      confirmedCookieSaved: false,
      code: "",
      stale: false,
    };
  }

  // Strictly confirmed happy path:
  // receipt.ok === true && receipt.id === targetId && ready === true && !runtime_unavailable &&
  // targetProfile.running === false && !cookie_save_error && !cookie_save_error_code && wasRunning === true
  return {
    kind: CLOSE_OUTCOME_KINDS.CLOSED_AND_COOKIE_SAVED,
    severity: "success",
    title: "已关闭环境",
    message: localize("已关闭环境并加密保存 Cookie"),
    confirmedClosed: true,
    confirmedCookieSaved: true,
    code: "",
    stale: false,
  };
}

export function describePanelRuntimeState(data, status, localize = formatMessage) {
  const runtimeUnavailable = Boolean(data?.runtime_unavailable === true);
  const vmReady = Boolean(data?.ready ?? status?.ready);
  const profiles = Array.isArray(data?.profiles) ? data.profiles : [];
  const allRunningKnown =
    !runtimeUnavailable &&
    profiles.every((item) => item && typeof item.running === "boolean");

  if (runtimeUnavailable) {
    return {
      mode: "runtime_unavailable",
      vmReady,
      runtimeUnavailable: true,
      runningCountKnown: false,
      runningCountLabel: "—",
      badgeText: "客机浏览器运行态暂不可用（状态未确认）",
      banner:
        "隔离环境已启动，但暂时无法读取客机浏览器运行状态。当前显示的“运行中”数量与各环境状态尚未确认，请点击重试刷新；若持续出现，请检查客机浏览器服务或导出诊断包。",
    };
  }

  if (vmReady) {
    const runningCount = allRunningKnown
      ? profiles.filter((item) => item.running === true).length
      : null;
    return {
      mode: "online",
      vmReady: true,
      runtimeUnavailable: false,
      runningCountKnown: allRunningKnown,
      runningCountLabel: allRunningKnown ? String(runningCount) : "—",
      badgeText: localize("VM 隔离就绪 · EgressGate 门禁已开启"),
      banner: "",
    };
  }

  const runningCount = allRunningKnown
    ? profiles.filter((item) => item.running === true).length
    : null;
  return {
    mode: "offline",
    vmReady: false,
    runtimeUnavailable: false,
    runningCountKnown: allRunningKnown,
    runningCountLabel: allRunningKnown ? String(runningCount) : "—",
    badgeText: localize("隔离环境未启动（可提前编排档案）"),
    banner: "",
  };
}

export function mergeProfileRuntimeSnapshot(profile, runtime) {
  if (!profile || typeof profile !== "object") return profile;
  if (!runtime || typeof runtime !== "object") return profile;

  const merged = { ...profile };
  if (typeof runtime.running === "boolean") merged.running = runtime.running;
  if (typeof runtime.tab_count === "number") merged.tab_count = runtime.tab_count;
  if (typeof runtime.cookie_count === "number") merged.cookie_count = runtime.cookie_count;

  const rtTz = typeof runtime.runtime_timezone === "string"
    ? runtime.runtime_timezone
    : typeof runtime.timezone === "string"
      ? runtime.timezone
      : "";
  const rtLang = typeof runtime.runtime_language === "string"
    ? runtime.runtime_language
    : typeof runtime.language === "string"
      ? runtime.language
      : "";
  const rtLocale = typeof runtime.runtime_locale === "string"
    ? runtime.runtime_locale
    : typeof runtime.locale === "string"
      ? runtime.locale
      : "";

  if (rtTz && !merged.runtime_timezone) merged.runtime_timezone = rtTz;
  if (rtLang && !merged.runtime_language) merged.runtime_language = rtLang;
  if (rtLocale && !merged.runtime_locale) merged.runtime_locale = rtLocale;

  if (typeof runtime.cookie_save_error === "string" && runtime.cookie_save_error.trim() && !merged.cookie_save_error) {
    merged.cookie_save_error = runtime.cookie_save_error;
  }
  if (typeof runtime.cookie_save_error_code === "string" && runtime.cookie_save_error_code.trim() && !merged.cookie_save_error_code) {
    merged.cookie_save_error_code = runtime.cookie_save_error_code;
  }
  if (typeof runtime.session_override_error === "string" && runtime.session_override_error.trim() && !merged.session_override_error) {
    merged.session_override_error = runtime.session_override_error;
  }
  if (typeof runtime.navigation_error === "string" && runtime.navigation_error.trim() && !merged.navigation_error) {
    merged.navigation_error = runtime.navigation_error;
  }
  if (typeof runtime.dropped_partitioned_cookies === "number" && runtime.dropped_partitioned_cookies > 0 && !merged.dropped_partitioned_cookies) {
    merged.dropped_partitioned_cookies = runtime.dropped_partitioned_cookies;
  }
  if (runtime.downloads_denied === true && merged.downloads_denied !== true) {
    merged.downloads_denied = true;
  }
  if (typeof runtime.downloads_reason === "string" && runtime.downloads_reason.trim() && !merged.downloads_reason) {
    merged.downloads_reason = runtime.downloads_reason;
  }

  return merged;
}

export function describeProfileEffectiveRegion(profile, { runtimeUnavailable = false } = {}) {
  const autoTimezone = profile?.auto_timezone !== false;
  const autoLanguage = profile?.auto_language !== false;
  const configuredTimezoneRaw = typeof profile?.timezone === "string" ? profile.timezone.trim() : "";
  const configuredLanguageRaw = typeof profile?.browser_language === "string" ? profile.browser_language.trim() : "";
  const configuredLocaleRaw = typeof profile?.locale === "string" ? profile.locale.trim() : "";

  const configuredTimezone = autoTimezone ? "自动" : configuredTimezoneRaw || "默认";
  const configuredLanguage = autoLanguage
    ? "自动"
    : configuredLanguageRaw || configuredLocaleRaw || "默认";
  const configuredLocale =
    !autoLanguage && configuredLocaleRaw && configuredLocaleRaw !== configuredLanguageRaw
      ? configuredLocaleRaw
      : "";

  const hasBooleanRunning = Boolean(profile && typeof profile.running === "boolean");
  const runtimeState =
    runtimeUnavailable || !hasBooleanRunning
      ? "unknown"
      : profile.running === true
        ? "running"
        : "stopped";

  const isRunning = runtimeState === "running";
  const effectiveTimezone = isRunning && typeof profile?.runtime_timezone === "string"
    ? profile.runtime_timezone.trim()
    : "";
  const effectiveLanguage = isRunning && typeof profile?.runtime_language === "string"
    ? profile.runtime_language.trim()
    : "";
  const effectiveLocale = isRunning && typeof profile?.runtime_locale === "string"
    ? profile.runtime_locale.trim()
    : "";

  const effectiveLangOrLocale = effectiveLanguage || effectiveLocale;
  const distinctEffectiveLocale =
    effectiveLocale && effectiveLanguage && effectiveLocale.toLowerCase() !== effectiveLanguage.toLowerCase()
      ? effectiveLocale
      : "";

  const overrideWarning = Boolean(
    typeof profile?.session_override_error === "string" && profile.session_override_error.trim(),
  );

  const timezoneMismatch = Boolean(
    isRunning && !autoTimezone && configuredTimezoneRaw && effectiveTimezone !== configuredTimezoneRaw,
  );
  const manualWantLang = !autoLanguage ? configuredLanguageRaw || configuredLocaleRaw : "";
  const languageMismatch = Boolean(
    isRunning && !autoLanguage && manualWantLang && effectiveLangOrLocale !== manualWantLang,
  );
  const hasMismatch = timezoneMismatch || languageMismatch;

  const configuredParts = [
    `配置时区:${configuredTimezone}`,
    `配置语言:${configuredLanguage}`,
  ];
  if (configuredLocale) configuredParts.push(`配置区域:${configuredLocale}`);
  const configuredLabel = configuredParts.join(" · ");

  let effectiveLabel;
  let compactEffectiveLabel;
  if (runtimeState === "unknown") {
    effectiveLabel = "已生效: 运行态未确认";
    compactEffectiveLabel = "已生效: 未确认";
  } else if (runtimeState === "stopped") {
    effectiveLabel = "已生效: 未运行（仅显示配置）";
    compactEffectiveLabel = "已生效: 未运行";
  } else {
    const effParts = [
      `时区 ${effectiveTimezone || "跟随客机默认"}`,
      `语言 ${effectiveLangOrLocale || "跟随客机默认"}`,
    ];
    if (distinctEffectiveLocale) {
      effParts.push(`区域 ${distinctEffectiveLocale}`);
    }
    const suffix = overrideWarning
      ? "（覆盖告警）"
      : hasMismatch
        ? "（与配置不一致）"
        : "";
    effectiveLabel = `已生效: ${effParts.join(" · ")}${suffix}`;
    compactEffectiveLabel = `已生效: ${effectiveTimezone || "默认"} / ${effectiveLangOrLocale || "默认"}${suffix}`;
  }

  let mismatchNotice = "";
  if (hasMismatch) {
    const fields = [];
    if (timezoneMismatch) {
      fields.push(`时区（配置 ${configuredTimezoneRaw}，已生效 ${effectiveTimezone || "跟随客机默认"}）`);
    }
    if (languageMismatch) {
      fields.push(`语言（配置 ${manualWantLang}，已生效 ${effectiveLangOrLocale || "跟随客机默认"}）`);
    }
    mismatchNotice = `运行中环境的${fields.join("、")}与最新配置不一致；请关闭并重新打开该环境以应用新配置。`;
  }

  return {
    running: isRunning,
    runtimeState,
    configuredTimezone,
    configuredLanguage,
    configuredLocale,
    effectiveTimezone,
    effectiveLanguage,
    effectiveLocale,
    distinctEffectiveLocale,
    timezoneMismatch,
    languageMismatch,
    hasMismatch,
    overrideWarning,
    configuredLabel,
    effectiveLabel,
    compactEffectiveLabel,
    mismatchNotice,
  };
}

export function describeProfileRuntimeNotices(
  profile,
  { runtimeUnavailable = false, actionNotice = null } = {},
) {
  const notices = [];
  const seenKeys = new Set();
  const seenMessages = new Set();

  const pushNotice = (notice) => {
    if (!notice || !notice.message) return;
    const normalizedMessage = notice.message.trim();
    if (!normalizedMessage) return;
    if (notice.key && seenKeys.has(notice.key)) return;
    if (seenMessages.has(normalizedMessage)) return;
    if (notice.key) seenKeys.add(notice.key);
    seenMessages.add(normalizedMessage);
    notices.push({ ...notice, message: normalizedMessage });
  };

  // Optional transient per-profile action notice (e.g. from handleClose / handleOpen error).
  const actionCoversCookieFailure = Boolean(
    actionNotice &&
      actionNotice.kind === CLOSE_OUTCOME_KINDS.CLOSED_COOKIE_SAVE_FAILED,
  );
  if (actionNotice && typeof actionNotice.message === "string" && actionNotice.message.trim()) {
    pushNotice({
      key: actionNotice.key || "action_result",
      severity: actionNotice.severity || "warning",
      title: actionNotice.title || "操作提示",
      message: actionNotice.message,
      code: actionNotice.code || "",
      transient: true,
    });
  }

  if (!profile || typeof profile !== "object") {
    return notices;
  }

  // 1. Cookie save error (allowed omitted -> never treat absent as error).
  const cookieErrRaw =
    typeof profile.cookie_save_error === "string" ? profile.cookie_save_error.trim() : "";
  const cookieErrCodeRaw =
    typeof profile.cookie_save_error_code === "string" ? profile.cookie_save_error_code.trim() : "";
  if ((cookieErrRaw || cookieErrCodeRaw) && !actionCoversCookieFailure) {
    const code = normalizeErrorCode(cookieErrCodeRaw, cookieErrRaw, null);
    pushNotice({
      key: "cookie_save_error",
      severity: "error",
      title: "Cookie 保存失败",
      message: formatCookieSaveErrorMessage(cookieErrRaw, code),
      code,
    });
  }

  // 2. Session override error (CDP override failure or exit/region drift).
  const sessionOverrideRaw =
    typeof profile.session_override_error === "string"
      ? profile.session_override_error.trim()
      : "";
  if (sessionOverrideRaw) {
    pushNotice({
      key: "session_override_error",
      severity: "warning",
      title: "区域 / 出口告警",
      message: sanitizeProfileErrorText(sessionOverrideRaw, {
        fallback: SESSION_OVERRIDE_FALLBACK,
      }),
    });
  }

  // 3. Startup page navigation error.
  const navErrRaw =
    typeof profile.navigation_error === "string" ? profile.navigation_error.trim() : "";
  if (navErrRaw) {
    pushNotice({
      key: "navigation_error",
      severity: "warning",
      title: "启动页加载失败",
      message: sanitizeProfileErrorText(navErrRaw, {
        fallback: NAVIGATION_ERROR_FALLBACK,
      }),
    });
  }

  // 4. Downloads denied due to download isolation failure.
  if (profile.downloads_denied === true) {
    const reasonRaw =
      typeof profile.downloads_reason === "string" ? profile.downloads_reason.trim() : "";
    const message = reasonRaw
      ? sanitizeProfileErrorText(reasonRaw, { fallback: DOWNLOADS_DENIED_FALLBACK })
      : DOWNLOADS_DENIED_FALLBACK;
    pushNotice({
      key: "downloads_denied",
      severity: "warning",
      title: "下载已禁止",
      message,
    });
  }

  // 5. Dropped partitioned cookies (CHIPS).
  if (
    typeof profile.dropped_partitioned_cookies === "number" &&
    Number.isFinite(profile.dropped_partitioned_cookies) &&
    profile.dropped_partitioned_cookies > 0
  ) {
    const count = Math.floor(profile.dropped_partitioned_cookies);
    pushNotice({
      key: "dropped_partitioned_cookies",
      severity: "info",
      title: "分区 Cookie 未恢复",
      message: `有 ${count} 条分区 Cookie（CHIPS）无法跨重启恢复，部分站点可能需要重新验证登录。`,
      count,
    });
  }

  // 6. Config vs effective region drift (only when not overlapping with region-related session_override_error).
  const region = describeProfileEffectiveRegion(profile, { runtimeUnavailable });
  const overrideMentionsRegion = /时区|语言|区域/.test(sessionOverrideRaw);
  if (region.hasMismatch && !overrideMentionsRegion) {
    pushNotice({
      key: "region_mismatch",
      severity: "info",
      title: "配置尚未生效",
      message: region.mismatchNotice,
    });
  }

  return notices;
}

export function formatProfileNoticesToast(profileName, notices) {
  if (!Array.isArray(notices) || notices.length === 0) return "";
  const cleanName = typeof profileName === "string" ? profileName.trim() : "";
  const summary = notices
    .map((item) => (typeof item?.message === "string" ? item.message.trim() : ""))
    .filter(Boolean)
    .join("；");
  if (!summary) return "";
  return cleanName ? `${cleanName}：${summary}` : summary;
}
