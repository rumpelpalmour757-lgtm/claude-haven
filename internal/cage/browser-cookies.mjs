import net from "node:net";
import { basename, dirname, join, resolve } from "node:path";
import { realpathSync } from "node:fs";
import { chmod, readdir } from "node:fs/promises";
import { link, mkdir, open, readFile, rename, unlink, writeFile } from "node:fs/promises";
import { randomUUID, randomBytes, createCipheriv, createDecipheriv, createHash } from "node:crypto";

const key = cookie => createHash("sha256").update(JSON.stringify([
  cookie.name, cookie.domain, cookie.path, cookie.partitionKey || null, Boolean(cookie.partitionKeyOpaque),
])).digest("hex");
const forHost = (cookie, hostname) => cookie.domain.startsWith(".")
  ? hostname === cookie.domain.slice(1) || hostname.endsWith(cookie.domain)
  : hostname === cookie.domain;
// The stored attributes of one cookie, used to restore what a write changed.
const state = cookie => JSON.stringify([cookie.value, Boolean(cookie.secure), Boolean(cookie.httpOnly),
  cookie.sameSite || "", Boolean(cookie.session), cookie.session ? 0 : cookie.expires, Boolean(cookie.sameParty),
  cookie.priority || ""]);
const cookieParam = cookie => ({
  name: cookie.name, value: cookie.value, domain: cookie.domain, path: cookie.path,
  secure: Boolean(cookie.secure), httpOnly: Boolean(cookie.httpOnly),
  ...(cookie.sameSite ? { sameSite: cookie.sameSite } : {}),
  ...(cookie.session ? {} : { expires: cookie.expires }),
  ...(cookie.priority ? { priority: cookie.priority } : {}),
  ...(cookie.sourceScheme ? { sourceScheme: cookie.sourceScheme } : {}),
  ...(Number.isInteger(cookie.sourcePort) && cookie.sourcePort > 0 ? { sourcePort: cookie.sourcePort } : {}),
  ...(cookie.partitionKey ? { partitionKey: cookie.partitionKey } : {}),
  ...(cookie.sameParty ? { sameParty: true } : {}),
});
const control = /[\u0000-\u001f\u007f;]/;
const ipAddress = hostname => hostname.startsWith("[") || /^\d+(\.\d+){3}$/.test(hostname);

// Validates one cookie for the tab's own site and returns the CDP parameter.
// A bare domain is host-only and a leading dot names the host or a parent
// domain, matching how the list reports both kinds.
function siteCookie(input, url) {
  if (!input || typeof input !== "object" || Array.isArray(input)) throw new Error("Cookie 内容无效");
  if (input.partitioned) throw new Error("暂不支持新增或编辑分区 Cookie");
  const { name, value, path } = input;
  const sameSite = input.sameSite || "", expires = input.expires || 0;
  // Lone surrogates cannot be UTF-8 encoded for Storage.setCookies
  // (wave71 closed save/load; manager input was still open, wave74).
  if (typeof name !== "string" || !name || !name.isWellFormed() || name.trim() !== name || control.test(name) || name.includes("="))
    throw new Error("Cookie 名称不能为空，且不能包含空格开头结尾、控制字符、分号或等号");
  if (typeof value !== "string" || !value.isWellFormed() || value.trim() !== value || control.test(value))
    throw new Error("Cookie 值不能以空格开头结尾，且不能包含控制字符或分号");
  if (Buffer.byteLength(name + value) > 4096) throw new Error("Cookie 名称与值合计不能超过 4096 字节");
  if (typeof path !== "string" || !path.isWellFormed() || !path.startsWith("/") || Buffer.byteLength(path) > 1024 || control.test(path))
    throw new Error("Cookie 路径必须以 / 开头，且不超过 1024 字节");
  if (!["", "Strict", "Lax", "None"].includes(sameSite)) throw new Error("SameSite 取值无效");
  if (typeof input.secure !== "boolean" && input.secure !== undefined || typeof input.httpOnly !== "boolean" && input.httpOnly !== undefined)
    throw new Error("Cookie 内容无效");
  const secure = Boolean(input.secure), httpOnly = Boolean(input.httpOnly);
  if (typeof expires !== "number" || !Number.isFinite(expires) || expires < 0 || expires && expires <= Date.now() / 1000)
    throw new Error("过期时间必须晚于当前时间；删除 Cookie 请使用删除");
  const hostname = url.hostname;
  const domain = typeof input.domain === "string" ? input.domain.trim().toLowerCase() : "";
  const parent = domain.startsWith(".") ? domain.slice(1) : "";
  if (domain !== hostname && !(parent && parent.includes(".") && !ipAddress(hostname) &&
      (hostname === parent || hostname.endsWith("." + parent))))
    throw new Error("只能为当前网站的主机名或其上级域名设置 Cookie");
  if (sameSite === "None" && !secure) throw new Error("SameSite=None 的 Cookie 必须勾选 Secure");
  const prefix = name.toLowerCase();
  if ((prefix.startsWith("__secure-") || prefix.startsWith("__http-")) && !secure)
    throw new Error("__Secure- 与 __Http- 前缀的 Cookie 必须勾选 Secure");
  if ((prefix.startsWith("__host-")) && (!secure || parent || path !== "/"))
    throw new Error("__Host- 前缀的 Cookie 必须勾选 Secure、路径为 /，且不能设置上级域名");
  if ((prefix.startsWith("__http-") || prefix.startsWith("__host-http-")) && !httpOnly)
    throw new Error("__Http- 与 __Host-Http- 前缀的 Cookie 必须勾选 HttpOnly");
  return {
    name, value, domain, path, secure, httpOnly, ...(sameSite ? { sameSite } : {}),
    ...(expires ? { expires } : {}), sourceScheme: secure || url.protocol === "https:" ? "Secure" : "NonSecure",
  };
}

// Partitioned (CHIPS) cookies whose partition key is opaque cannot be
// re-created through Storage.setCookies, so they are dropped on save and
// counted; embedded third-party login state therefore does not survive a
// profile restart. The count is surfaced in list()/open() results instead
// of being silently discarded.
// Underscore hostnames (intranet) are accepted by Chromium, so their
// host-only and Domain cookies carry "_" labels; IPv6 literal sites report
// host-only cookies with a bracketed domain ("[::1]"). Both are legitimate
// getCookies output and must not fail the whole jar save (wave27).
const cookieDomainPattern = /^\.?[A-Za-z0-9_](?:[A-Za-z0-9_-]*[A-Za-z0-9_])?(?:\.[A-Za-z0-9_](?:[A-Za-z0-9_-]*[A-Za-z0-9_])?)*$/;
function validCookieDomain(domain) {
  if (typeof domain !== "string" || domain.length > 1024) return false;
  // DNS limits: label <=63, total <=253. Overlong hosts passed the
  // URL round-trip, saved fine, then whole-batch setCookies was
  // rejected at next open (wave47).
  const bare = domain.startsWith(".") ? domain.slice(1) : domain;
  if (!domain.startsWith("[") && (bare.length > 253 || bare.split(".").some(label => label.length > 63))) return false;
  if (cookieDomainPattern.test(domain)) {
    // Regex alone accepted non-hosts (.999.999.999.999, .example.123,
    // single-label/public-suffix .com, dotted .127.0.0.1) and
    // non-canonical IP forms (.1.2.3, 0177.0.0.1) that Chromium cannot
    // rebuild: whole-batch setCookies rejected, profile bricked, or
    // save reported success then load silently dropped it (wave46).
    // Round-trip like the url form; lowercase compare keeps wave42
    // uppercase canonicalization, underscore intranet hosts parse
    // verbatim and stay legal (wave27).
    const host = domain.startsWith(".") ? domain.slice(1) : domain;
    if (domain.startsWith(".") && (!host.includes(".") || net.isIP(host))) return false;
    try { return new URL("https://" + host + "/").hostname === host.toLowerCase(); }
    catch { return false; }
  }
  // Zone ids ([fe80::1%25eth0]) pass net.isIP but cannot be recreated
  // through Storage.setCookies; reject instead of poisoning the jar.
  return domain.startsWith("[") && domain.endsWith("]") && !domain.includes("%") && net.isIP(domain.slice(1, -1)) === 6;
}
// Name/value rules mirror the cookie manager (browser-cookies.mjs):
// internal spaces and ":" in names are manager-legal and Chromium
// reports them back; rejecting them froze the whole jar (wave29).
const cookieControlPattern = /[\u0000-\u001f\u007f;]/;
// topLevelSite is a serialized site (scheme://host[:port]), never a
// full URL with credentials/path/query.
function validPartitionSite(raw) {
  if (typeof raw !== "string" || !raw || raw.length > 2048) return false;
  try {
    const parsed = new URL(raw);
    // Canonical serialized site only: raw must equal protocol//host
    // exactly. "https://@example.com", trailing "/#", default port,
    // uppercase/punycode-unencoded hosts all parse fine but are not
    // what Chromium emits, and storing them verbatim poisons the jar
    // for the next whole-batch setCookies (wave31).
    if (!((parsed.protocol === "https:" || parsed.protocol === "http:") && parsed.hostname &&
      raw === `${parsed.protocol}//${parsed.host}`)) return false;
    // Round-trip alone accepts "*.example.com", "..", "-" and port 0,
    // none of which Chromium emits as a site (wave32).
    if (parsed.port === "0") return false;
    return !parsed.hostname.startsWith(".") && validCookieDomain(parsed.hostname);
  } catch { return false; }
}
export function serializeCookies(cookies) {
  // Opaque partitioned cookies are dropped unvalidated: they are never
  // persisted, so a malformed one must not freeze the whole jar (wave32).
  const droppedPartitioned = cookies.filter((cookie) => cookie?.partitionKeyOpaque).length;
  cookies = cookies.filter((cookie) => !cookie?.partitionKeyOpaque);
  // Already-expired persistent cookies are dead in the live context too:
  // persisting them reported a successful save and load then dropped
  // them silently (wave48). Drop here so save/load agree. Session
  // cookies legitimately carry expires -1 and are kept.
  const nowSeconds = Date.now() / 1000;
  // Only session===false may be dropped as expired: a missing session
  // flag with expires -1 was silently discarded here before validation
  // could reject the malformed reply (wave57).
  cookies = cookies.filter((cookie) => cookie?.session !== false || typeof cookie?.expires !== "number" ||
    !Number.isFinite(cookie.expires) || cookie.expires > nowSeconds);
  for (const cookie of cookies) {
    if (!cookie || typeof cookie !== "object" || typeof cookie.name !== "string" || !cookie.name ||
        typeof cookie.value !== "string" || typeof cookie.domain !== "string" ||
        !validCookieDomain(cookie.domain)) {
      throw new Error("Storage.getCookies response malformed");
    }
    // Optional fields are validated too: a malformed expires/path/sameSite
    // written verbatim poisons the jar, and the next open's whole-batch
    // Storage.setCookies is rejected, bricking the profile until rotate
    // wipes the identity. Reject the save instead, keeping the last good
    // jar (same fail-closed rule as the domain check above).
    const bad =
      // Lone surrogates survive JSON verbatim but cannot be encoded
      // for Chromium's whole-batch setCookies (wave71).
      !cookie.name.isWellFormed() || !cookie.value.isWellFormed() ||
      cookie.name.trim() !== cookie.name || cookieControlPattern.test(cookie.name) || cookie.name.includes("=") ||
      cookie.value.trim() !== cookie.value || cookieControlPattern.test(cookie.value) ||
      (typeof cookie.path !== "string" || !cookie.path.isWellFormed() || !cookie.path.startsWith("/") || Buffer.byteLength(cookie.path) > 1024 || cookieControlPattern.test(cookie.path)) ||
      (cookie.session === false && typeof cookie.expires !== "number") ||
      (cookie.sameSite === "None" && cookie.secure !== true) ||
      // SameParty requires Secure and SameSite != Strict in Chromium;
      // oversize name+value is likewise rejected whole-batch (wave35).
      (cookie.sameParty === true && (cookie.secure !== true || cookie.sameSite === "Strict")) ||
      Buffer.byteLength(cookie.name + cookie.value) > 4096 ||
      // Prefix rules are case-insensitive in Chromium and cover
      // __Secure-/__Http- too; exact-case __Host- only let poisoned
      // jars through to brick the next open (wave29).
      ((/^__secure-/i.test(cookie.name) || /^__http-/i.test(cookie.name)) && cookie.secure !== true) ||
      (/^__host-/i.test(cookie.name) && (cookie.secure !== true || cookie.path !== "/" || cookie.domain.startsWith("."))) ||
      ((/^__http-/i.test(cookie.name) || /^__host-http-/i.test(cookie.name)) && cookie.httpOnly !== true) ||
      (cookie.expires !== undefined && (typeof cookie.expires !== "number" || !Number.isFinite(cookie.expires) ||
        // Beyond 9999-12-31 Chromium cannot rebuild the expiry; a huge
        // value poisoned the jar and rejected the whole restore batch.
        (!cookie.session && cookie.expires > 253402300799))) ||
      // getCookies always reports secure/httpOnly/session; a missing
      // one silently downgraded the restored cookie (http url,
      // script-readable, or session instead of persistent) (wave57).
      ["httpOnly", "secure", "session"].some((field) => typeof cookie[field] !== "boolean") ||
      ["sameParty", "partitionKeyOpaque"].some(
        (field) => cookie[field] !== undefined && typeof cookie[field] !== "boolean",
      ) ||
      (cookie.sameSite !== undefined && !["Strict", "Lax", "None"].includes(cookie.sameSite)) ||
      (cookie.priority !== undefined && !["Low", "Medium", "High"].includes(cookie.priority)) ||
      (cookie.sourceScheme !== undefined && !["Unset", "NonSecure", "Secure"].includes(cookie.sourceScheme)) ||
      (cookie.sourcePort !== undefined &&
        (!Number.isInteger(cookie.sourcePort) || cookie.sourcePort === 0 || cookie.sourcePort < -1 || cookie.sourcePort > 65535)) ||
      // Partitioned (CHIPS) cookies must be Secure, SameSite=None and
      // carry a real
      // site; an array/empty-site partitionKey passed the old check,
      // lost topLevelSite in JSON, and poisoned the jar so the next
      // open's whole-batch setCookies was rejected (wave30).
      (!cookie.partitionKeyOpaque && cookie.partitionKey !== undefined &&
        (!cookie.partitionKey || typeof cookie.partitionKey !== "object" || Array.isArray(cookie.partitionKey) ||
          cookie.secure !== true || cookie.sameSite !== "None" ||
          !validPartitionSite(cookie.partitionKey.topLevelSite) ||
          (cookie.partitionKey.hasCrossSiteAncestor !== undefined &&
            typeof cookie.partitionKey.hasCrossSiteAncestor !== "boolean")));
    if (bad) throw new Error("Storage.getCookies response malformed");
  }
  const serialized = cookies.map((cookie) => {
      // Whitelist CookieParam fields: unknown fields from a future or
      // malformed reply are stripped, never persisted verbatim.
      const params = { name: cookie.name, value: cookie.value };
      for (const field of ["path", "secure", "httpOnly", "sameSite", "priority", "sameParty", "sourceScheme", "sourcePort"]) {
        if (cookie[field] !== undefined) params[field] = cookie[field];
      }
      if (cookie.partitionKey !== undefined) {
        // Rebuild, never copy whole: nested unknown fields must not
        // reach disk verbatim (wave30).
        params.partitionKey = { topLevelSite: cookie.partitionKey.topLevelSite };
        if (cookie.partitionKey.hasCrossSiteAncestor !== undefined) {
          params.partitionKey.hasCrossSiteAncestor = cookie.partitionKey.hasCrossSiteAncestor;
        }
      }
      if (!cookie.session && cookie.expires !== undefined) params.expires = cookie.expires;
      // Canonicalize the host: load-side only accepts the canonical
      // form (wave41), so persisting EXAMPLE.test / [0:...:1] verbatim
      // reported a successful save and then silently dropped the
      // cookie on the next open (wave42).
      const host = cookie.domain.startsWith("[")
        ? new URL("http://" + cookie.domain + "/").hostname
        : cookie.domain.toLowerCase();
      if (cookie.domain.startsWith(".")) {
        params.domain = host;
      } else {
        params.url = (cookie.secure ? "https://" : "http://") + host + "/";
      }
      return params;
    });
  // Duplicate identity (wave54): Chromium keeps one cookie per
  // name/host/path/partition; keeping both made whole-batch restore
  // order-dependent and cookieCount lie. Last wins, like the browser.
  const byIdentity = new Map();
  for (const params of serialized) {
    const host = params.domain || new URL(params.url).hostname;
    byIdentity.set(`${params.name}\n${host.toLowerCase()}\n${params.path || "/"}\n${params.partitionKey?.topLevelSite || ""}\n${Boolean(params.partitionKey?.hasCrossSiteAncestor)}`, params);
  }
  return { cookies: [...byIdentity.values()], droppedPartitioned };
}

// Void CDP methods resolve {}; undefined/{success:false} is not proof
// a delete/clear landed (wave47, profiles/login enforced since wave40).
function requireVoid(result, what) {
  if (!result || typeof result !== "object" || Array.isArray(result) || result.success === false)
    throw new Error(`${what} response malformed`);
  return result;
}

export async function browserCookies(cdp, session, tab, input) {
  if (!tab || tab.login) throw new Error("当前标签不可管理 Cookie");
  // A profile/private/route tab reported without browserContextId must
  // not fall through to the default context: list/clear/set would read
  // or wipe the wrong jar while reporting success (wave47).
  if ((tab.profileId || tab.incognito || tab.routeScoped) && !tab.browserContextId)
    throw new Error("当前标签上下文未知，不可管理 Cookie");
  if (!input || typeof input !== "object" || Array.isArray(input)) throw new Error("Cookie 操作无效");
  // The host always forwards "url"; an empty value means the caller named no page.
  if (input.url !== undefined && input.url !== "" && input.url !== tab.url) throw new Error("网页已切换，请重新打开 Cookie 管理");
  const { mode = "list", scope = "site", query = "", page = 0 } = input;
  if (!["list", "details", "delete", "delete-selected", "clear", "set"].includes(mode) || !["site", "all"].includes(scope) ||
      typeof query !== "string" || query.length > 200 || !Number.isInteger(page) || page < 0)
    throw new Error("Cookie 操作无效");
  if (mode === "delete-selected" && (!Array.isArray(input.cookieKeys) || !input.cookieKeys.length ||
      !input.cookieKeys.every(value => typeof value === "string" && /^[a-f0-9]{64}$/.test(value))))
    throw new Error("请选择要删除的 Cookie");
  const matches = cookie => `${cookie.domain}\n${cookie.name}`.toLowerCase().includes(query.toLowerCase());
  let hostname = "";
  if (scope === "site") {
    const url = new URL(tab.url);
    if (!["http:", "https:"].includes(url.protocol)) throw new Error("当前页面没有网站 Cookie，请选择所有网站");
    hostname = url.hostname;
  }
  if (mode === "set" && input.cookieKey !== undefined && input.cookieKey !== "" &&
      (typeof input.cookieKey !== "string" || !/^[a-f0-9]{64}$/.test(input.cookieKey)))
    throw new Error("Cookie 已变化，请刷新列表");
  let site;
  if (mode === "set") {
    site = new URL(tab.url);
    if (!["http:", "https:"].includes(site.protocol)) throw new Error("只能在网站页面中新增或编辑该网站的 Cookie");
  }
  // Every read and write stays in the tab's own normal or private context.
  const context = tab.browserContextId ? { browserContextId: tab.browserContextId } : {};
  // Shared by read() and the set branch's all(): every getCookies
  // reply must carry well-formed elements before key()/state() touch
  // them, or a malformed element crashes with a bare TypeError
  // instead of the malformed-response error (wave68).
  const getCookies = async () => {
    const { cookies } = await cdp("Storage.getCookies", context);
    if (!Array.isArray(cookies) || cookies.some(cookie => !cookie || typeof cookie !== "object" ||
        typeof cookie.name !== "string" || typeof cookie.domain !== "string" || typeof cookie.path !== "string"))
      throw new Error("Storage.getCookies response malformed");
    return cookies;
  };
  const read = async () => (await getCookies()).filter(cookie => !hostname || forHost(cookie, hostname));
  let cookies = await read();
  const remove = async cookie => {
    // Opaque partition keys cannot be addressed exactly by Network.deleteCookies.
    if (cookie.partitionKeyOpaque) throw new Error("此 Cookie 的分区不可单独定位，请使用清空所有网站 Cookie");
    requireVoid(await cdp("Network.deleteCookies", {
      name: cookie.name, domain: cookie.domain, path: cookie.path,
      ...(cookie.partitionKey ? { partitionKey: cookie.partitionKey } : {}),
    }, await session(tab.targetId)), "Network.deleteCookies");
  };
  if (mode === "delete" || mode === "details") {
    const cookie = cookies.find(cookie => key(cookie) === input.cookieKey);
    if (!cookie) throw new Error("Cookie 已变化，请刷新列表");
    if (mode === "details") return { value: cookie.value };
    await remove(cookie);
    cookies = await read();
    if (cookies.some(item => key(item) === key(cookie))) throw new Error("Cookie 删除未生效，请刷新列表后重试");
  } else if (mode === "delete-selected") {
    const available = new Map(cookies.filter(matches).map(cookie => [key(cookie), cookie]));
    const selected = [...new Set(input.cookieKeys)].map(value => available.get(value));
    if (selected.some(cookie => !cookie)) throw new Error("所选 Cookie 已变化，请刷新列表后重新选择");
    if (selected.some(cookie => cookie.partitionKeyOpaque)) throw new Error("所选 Cookie 含不可单独定位的分区，请使用清空所有网站 Cookie");
    try {
      for (const cookie of selected) await remove(cookie);
    } catch (error) {
      throw new Error("批量删除未完成，部分 Cookie 可能已删除；请刷新列表后重新选择。", { cause: error });
    }
    cookies = await read();
    if (selected.some(cookie => cookies.some(item => key(item) === key(cookie))))
      throw new Error("批量删除未完成，部分 Cookie 可能已删除；请刷新列表后重新选择。");
  } else if (mode === "set") {
    const param = siteCookie(input.cookie, site);
    const all = getCookies;
    const before = await all();
    const original = input.cookieKey ? before.find(cookie => key(cookie) === input.cookieKey) : undefined;
    if (input.cookieKey && (!original || !forHost(original, site.hostname))) throw new Error("Cookie 已变化，请刷新列表");
    if (original && (original.partitionKey || original.partitionKeyOpaque)) throw new Error("暂不支持新增或编辑分区 Cookie");
    if (original?.priority) param.priority = original.priority;
    if (original?.sameParty) param.sameParty = true;
    const target = key(param);
    if (before.some(cookie => key(cookie) === target && cookie !== original))
      throw new Error("已存在名称、域名和路径相同的 Cookie，请编辑该条");
    try { await cdp("Storage.setCookies", { cookies: [param], ...context }); }
    catch (error) { throw new Error("浏览器拒绝了此 Cookie，请检查名称、域名、Secure 与 SameSite 设置", { cause: error }); }
    const after = await all();
    const saved = after.find(cookie => key(cookie) === target);
    // Chromium caps the expiry, so only the session flag is compared for it.
    const accepted = Boolean(saved) && saved.value === param.value && Boolean(saved.secure) === param.secure &&
      Boolean(saved.httpOnly) === param.httpOnly && (saved.sameSite || "") === (param.sameSite || "") &&
      Boolean(saved.session) === !param.expires && Boolean(saved.sameParty) === Boolean(param.sameParty) &&
      // Priority only compared when preserved from the original: a new
      // cookie gets Chromium's default, which is not a dropped attribute.
      (!param.priority || (saved.priority || "") === param.priority);
    // Undo only what this write provably changed: the target itself, or
    // a public-suffix move (param .example.test stored host-only on
    // example.test with the written value). Same-name cookies elsewhere
    // may be the page's own concurrent rotation; deleting/restoring
    // those logged the user out (wave48). Undo is verified by readback
    // like delete/clear: a void-malformed or no-op undo must not be
    // reported as a clean rejection/success.
    const previous = new Map(before.map(cookie => [key(cookie), cookie]));
    const undoChecks = [];
    let undoError = null;
    for (const cookie of after.filter(cookie => cookie.name === param.name && cookie.path === param.path)) {
      const id = key(cookie), earlier = previous.get(id);
      if (accepted && id === target) continue;
      const moved = param.domain.startsWith(".") && cookie.domain === param.domain.slice(1) &&
        cookie.value === param.value;
      if (id !== target && !moved) continue;
      // Target undo needs the same proof as the moved branch (wave55):
      // value differs from what we wrote means the page rotated/created
      // this identity during the write; restoring earlier or deleting
      // would clobber the fresh session. Value equal but attributes
      // degraded still undoes below.
      if (cookie.value !== param.value) continue;
      try {
        if (!earlier) { await remove(cookie); undoChecks.push({ id, gone: true }); }
        else if (state(earlier) !== state(cookie)) {
          requireVoid(await cdp("Storage.setCookies", { cookies: [cookieParam(earlier)], ...context }),
            "Storage.setCookies");
          undoChecks.push({ id, state: state(earlier) });
        }
      } catch (error) { undoError = undoError || error; }
    }
    if (undoChecks.length && !undoError) {
      try {
        const verify = new Map((await all()).map(cookie => [key(cookie), cookie]));
        for (const check of undoChecks) {
          const current = verify.get(check.id);
          if (check.gone ? current : (!current || state(current) !== check.state)) {
            undoError = new Error("undo readback mismatch");
            break;
          }
        }
      } catch (error) { undoError = error; }
    }
    if (undoError) {
      throw new Error("Cookie 写入的撤销恢复未完成，部分变更可能已留下；请刷新列表后核对。",
        { cause: undoError });
    }
    if (!accepted) throw new Error("浏览器未接受此 Cookie；公共后缀域名（如 co.uk）及不符合 Secure、SameSite 规则的设置会被拒绝");
    if (original && key(original) !== target) {
      // The page may have rotated the original during the write window
      // (wave55): deleting by identity would kill the fresh session.
      // Re-read and only delete the exact state we listed.
      const current = (await all()).find(cookie => key(cookie) === key(original));
      if (current && state(current) !== state(original))
        throw new Error("已保存新的 Cookie，但原来的 Cookie 已变化，未删除；请刷新列表后核对");
      try { await remove(original); }
      catch (error) { throw new Error("已保存新的 Cookie，但未能删除原来的 Cookie；请刷新列表后手动删除", { cause: error }); }
      // Verify by readback like delete/clear/undo: a void reply is not
      // proof, and a surviving original gets persisted to the jar and
      // resurrects on restart (wave52).
      if ((await all()).some(cookie => key(cookie) === key(original)))
        throw new Error("已保存新的 Cookie，但未能删除原来的 Cookie；请刷新列表后手动删除");
    }
    cookies = await read();
  } else if (mode === "clear") {
    if (scope === "all") requireVoid(await cdp("Storage.clearCookies", context), "Storage.clearCookies");
    else {
      if (cookies.some(cookie => cookie.partitionKeyOpaque)) throw new Error("此网站含不可单独定位的分区 Cookie，请使用清空所有网站 Cookie");
      try { for (const cookie of cookies) await remove(cookie); }
      catch (error) { throw new Error("清空未完成，部分 Cookie 可能已删除；请刷新列表。", { cause: error }); }
    }
    cookies = await read();
    if (cookies.length) throw new Error("清空未完成，部分 Cookie 可能仍存在；请刷新列表。");
  }
  cookies = cookies.filter(matches)
    .sort((a, b) => a.domain.localeCompare(b.domain) || a.name.localeCompare(b.name) || a.path.localeCompare(b.path));
  const current = Math.min(page, Math.max(0, Math.ceil(cookies.length / 50) - 1));
  return { total: cookies.length, page: current, hostname, incognito: Boolean(tab.incognito),
    selectableKeys: cookies.filter(cookie => !cookie.partitionKeyOpaque).map(key),
    cookies: cookies.slice(current * 50, (current + 1) * 50).map(({ value, ...cookie }) => ({
      key: key(cookie), name: cookie.name, domain: cookie.domain, path: cookie.path,
      expires: cookie.expires, session: cookie.session, secure: cookie.secure, httpOnly: cookie.httpOnly,
      sameSite: cookie.sameSite || "", partitionKey: cookie.partitionKey,
      partitionKeyOpaque: Boolean(cookie.partitionKeyOpaque), size: cookie.size,
    })),
  };
}

// Load-side per-cookie isolation (wave35): save-side validation cannot
// clean jars written by older versions or rules Chromium later tightened.
// One malformed stored entry must be dropped, not reject the whole-batch
// setCookies and brick the profile until rotate.
function validStoredCookie(cookie) {
  if (!cookie || typeof cookie !== "object" || Array.isArray(cookie)) return false;
  // Opaque partitioned cookies cannot be rebuilt via setCookies and
  // save-side drops them (wave32); load-side kept them and the
  // whitelist rebuild stripped the flag, resurrecting a third-party
  // embed cookie as first-party (wave45). Any present value drops.
  if (cookie.partitionKeyOpaque !== undefined) return false;
  if (typeof cookie.name !== "string" || !cookie.name || !cookie.name.isWellFormed() ||
      cookie.name.trim() !== cookie.name ||
      cookieControlPattern.test(cookie.name) || cookie.name.includes("=") ||
      typeof cookie.value !== "string" || !cookie.value.isWellFormed() ||
      cookie.value.trim() !== cookie.value ||
      cookieControlPattern.test(cookie.value) ||
      Buffer.byteLength(cookie.name + cookie.value) > 4096) return false;
  // A present-but-malformed opposite field (url:123 beside a valid
  // domain) used to pass and reach setCookies verbatim, rejecting the
  // whole batch (wave42).
  if (cookie.url !== undefined && (typeof cookie.url !== "string" || !cookie.url)) return false;
  if (cookie.domain !== undefined && (typeof cookie.domain !== "string" || !cookie.domain)) return false;
  const hasUrl = typeof cookie.url === "string" && cookie.url;
  const hasDomain = typeof cookie.domain === "string" && cookie.domain;
  if (Boolean(hasUrl) === Boolean(hasDomain)) return false;
  if (hasDomain && !validCookieDomain(cookie.domain)) return false;
  if (hasUrl) {
    try {
      const parsed = new URL(cookie.url);
      // Canonical serializeCookies form only (wave41): protocol//host/
      // with no credentials, port, path or query. Wildcard/credential/
      // port-0/non-root urls parse fine but are not what save emits, and
      // one such stored entry rejects the whole-batch setCookies.
      if (!["http:", "https:"].includes(parsed.protocol) || !parsed.hostname ||
          parsed.port || cookie.url !== `${parsed.protocol}//${parsed.host}/`) return false;
      if (!validCookieDomain(parsed.hostname) || parsed.hostname.startsWith(".")) return false;
      // Url form encodes secure in the scheme (wave57): https without
      // secure:true restored downgraded, http with secure:true is a
      // shape save never emits. Domain form may still omit secure.
      if (parsed.protocol === "https:" ? cookie.secure !== true : cookie.secure !== false) return false;
    } catch { return false; }
  }
  // Path is required, mirroring serializeCookies: a canonical jar
  // always carries a string path starting with "/". Missing/empty
  // was exempted here, so a non-canonical stored entry reached
  // whole-batch setCookies while dedupe masked it as "/" (wave67).
  if (typeof cookie.path !== "string" || !cookie.path.isWellFormed() || !cookie.path.startsWith("/") ||
      Buffer.byteLength(cookie.path) > 1024 || cookieControlPattern.test(cookie.path)) return false;
  if (cookie.sameSite !== undefined && !["Strict", "Lax", "None"].includes(cookie.sameSite)) return false;
  if (cookie.sameSite === "None" && cookie.secure !== true) return false;
  if (cookie.sameParty === true && (cookie.secure !== true || cookie.sameSite === "Strict")) return false;
  if (["secure", "httpOnly", "sameParty"].some((f) => cookie[f] !== undefined && typeof cookie[f] !== "boolean")) return false;
  // Mirror every save-side check (wave37): priority/sourceScheme enums,
  // sourcePort shape, and the __Secure-/__Http-/__Host- prefix rules
  // were only enforced in serializeCookies, so a jar written by an older
  // version still poisoned the whole-batch setCookies on open. __Host-
  // in url form is host-only and legal; the domain form must not carry
  // a leading dot.
  if (cookie.priority !== undefined && !["Low", "Medium", "High"].includes(cookie.priority)) return false;
  if (cookie.sourceScheme !== undefined && !["Unset", "NonSecure", "Secure"].includes(cookie.sourceScheme)) return false;
  if (cookie.sourcePort !== undefined &&
      (!Number.isInteger(cookie.sourcePort) || cookie.sourcePort === 0 || cookie.sourcePort < -1 || cookie.sourcePort > 65535)) return false;
  if ((/^__secure-/i.test(cookie.name) || /^__http-/i.test(cookie.name)) && cookie.secure !== true) return false;
  if (/^__host-/i.test(cookie.name) &&
      (cookie.secure !== true || cookie.path !== "/" || (hasDomain && cookie.domain.startsWith(".")))) return false;
  if ((/^__http-/i.test(cookie.name) || /^__host-http-/i.test(cookie.name)) && cookie.httpOnly !== true) return false;
  if (cookie.expires !== undefined &&
      (typeof cookie.expires !== "number" || !Number.isFinite(cookie.expires) ||
        cookie.expires <= Date.now() / 1000 || cookie.expires > 253402300799)) return false;
  if (cookie.partitionKey !== undefined &&
      (!cookie.partitionKey || typeof cookie.partitionKey !== "object" || Array.isArray(cookie.partitionKey) ||
        cookie.secure !== true || cookie.sameSite !== "None" ||
        !validPartitionSite(cookie.partitionKey.topLevelSite) ||
        (cookie.partitionKey.hasCrossSiteAncestor !== undefined &&
          typeof cookie.partitionKey.hasCrossSiteAncestor !== "boolean"))) return false;
  return true;
}

// Canonical queue identity for a cookie directory (wave62): lexical
// resolve() splits the shared jar/key queues when the same directory
// is reached through a symlink alias (migration link, mount point),
// reopening the wave61 delete-vs-queued-save resurrection. realpath
// the longest existing ancestor and re-append the not-yet-created
// tail, so first use (directory absent) keys the same as later use.
// Synchronous on purpose: enqueue order must be call order.
function canonicalDirectory(directory) {
  let current = resolve(directory);
  const tail = [];
  for (;;) {
    try { return join(realpathSync(current), ...tail.reverse()); }
    catch (error) {
      if (error?.code !== "ENOENT" && error?.code !== "ENOTDIR") return resolve(directory);
      const parent = dirname(current);
      if (parent === current) return resolve(directory);
      tail.push(basename(current));
      current = parent;
    }
  }
}

// The browser process keeps opted-in sign-in cookies in the guest user's
// private profile. The account ID authenticates each encrypted record, so a
// record moved to another account cannot be restored there.
export class AccountLoginCookies {
  constructor(directory) { this.directory = directory; }

  async file(account) {
    if (typeof account !== "string" || !/^[a-f0-9]{24}$/.test(account)) throw new Error("授权账号无效");
    await mkdir(this.directory, {recursive: true, mode: 0o700});
    // Pre-existing loose modes (backup restore) are tightened every use:
    // the key and encrypted jars must not stay world-readable (wave32).
    await chmod(this.directory, 0o700).catch(() => {});
    return join(this.directory, account);
  }

  async key() {
    // Serialize within the process: first-use creation clears stale key
    // temps, which would otherwise delete a concurrent creator's temp
    // before its link() and fail that save/load with ENOENT (wave33).
    // Shared across instances on the same directory (wave61): a second
    // instance's per-instance queue could not stop that clearing.
    const queues = AccountLoginCookies.keyQueues ||= new Map();
    const id = canonicalDirectory(this.directory);
    const run = (queues.get(id) || Promise.resolve()).then(() => this.keyLocked());
    const tail = run.catch(() => {});
    queues.set(id, tail);
    void tail.then(() => { if (queues.get(id) === tail) queues.delete(id); });
    return run;
  }

  async keyLocked() {
    const filename = join(this.directory, ".key");
    const check = (buf) => {
      if (buf.length !== 32) {
        const error = new Error("Cookie jar key is damaged; refusing to touch saved jars");
        error.code = "cookie_key_invalid";
        throw error;
      }
      return buf;
    };
    try {
      const existing = check(await readFile(filename));
      await chmod(filename, 0o600).catch(() => {});
      // Crash-residual plaintext key temps were only cleared on the
      // missing-key branch (wave54): with .key present they stayed
      // forever as extra key copies. key() is serialized in-process;
      // a cross-process creator's temp loss is retried by its link
      // loop (wave34).
      const names = await readdir(this.directory).catch(() => []);
      for (const name of names) {
        if (/^\.key\.[a-f0-9-]{36}$/.test(name)) await unlink(join(this.directory, name)).catch(() => {});
      }
      return existing;
    } catch (error) { if (error.code !== "ENOENT") throw error; }
    // A missing key with jars on disk is a key problem, not a fresh
    // install: silently minting a new key makes every healthy jar fail
    // GCM auth and get quarantined as corrupt (wave34). Refuse and keep
    // jars in place so restoring the original .key recovers identity.
    // A readdir failure is not proof of an empty directory: treating it
    // as such mints a new key over healthy jars (wave35). In-flight save
    // temps count as jars for the same reason.
    const names = await readdir(this.directory).catch((error) => {
      if (error.code === "ENOENT") return [];
      throw error;
    });
    // Quarantined jars count too (wave54): corrupt-only + missing key
    // minted a fresh key and made the quarantined jar unrecoverable.
    if (names.some((name) => /^[a-f0-9]{24}(\.[a-f0-9-]{36}|\.corrupt-(\d+|[a-f0-9-]{36}))?$/.test(name))) {
      const error = new Error("Cookie jar key is missing; refusing to touch saved jars");
      error.code = "cookie_key_missing";
      throw error;
    }
    // Clear plaintext key temps left by a crash between write and link.
    for (const name of names) {
      if (/^\.key\.[a-f0-9-]{36}$/.test(name)) await unlink(join(this.directory, name)).catch(() => {});
    }
    // Bounded retry: another instance/process may clear our temp before
    // link() (per-instance queue cannot stop that); recreate and retry
    // instead of failing the save/load with ENOENT (wave34).
    for (let attempt = 0; ; attempt++) {
      const key = randomBytes(32), temporary = filename + "." + randomUUID();
      const handle = await open(temporary, "wx", 0o600);
      try { await handle.writeFile(key); await handle.sync(); } finally { await handle.close(); }
      try {
        await link(temporary, filename);
        const dir = await open(this.directory, "r").catch(() => null);
        if (dir) { await dir.sync().catch(() => {}); await dir.close(); }
        return key;
      } catch (error) {
        if (error.code === "EEXIST") return check(await readFile(filename));
        if (error.code !== "ENOENT" || attempt >= 4) throw error;
      } finally { await unlink(temporary).catch(() => {}); }
    }
  }

  // One per-account queue for every jar operation (wave49 saves,
  // wave50 load/delete): load's quarantine rename could move a jar
  // a concurrent save had just landed, and a wipe bypassing the
  // queue let queued saves resurrect the deleted identity.
  enqueueJar(account, operation) {
    // Shared across instances on the same directory (wave61): with
    // per-instance queues, one instance's delete() bypassed another
    // instance's queued saves on the same jar and the wiped identity
    // was resurrected after delete reported success. resolve() so
    // different spellings/aliases of one directory share a queue
    // (wave62). Cross-process
    // writers still need a file lock (separate decision).
    const queues = AccountLoginCookies.jarQueues ||= new Map();
    const id = canonicalDirectory(this.directory) + "\0" + account;
    const run = (queues.get(id) || Promise.resolve()).then(operation);
    const tail = run.catch(() => {});
    queues.set(id, tail);
    void tail.then(() => { if (queues.get(id) === tail) queues.delete(id); });
    return run;
  }

  async load(account) {
    return this.enqueueJar(account, () => this.loadLocked(account));
  }

  async loadLocked(account) {
    const file = await this.file(account);
    let envelope;
    try { envelope = await readFile(file); }
    catch (error) {
      if (error.code !== "ENOENT") throw error;
      // New account, but a missing key with other jars on disk would let
      // this session open and then fail every save: fail fast (wave35).
      await this.key();
      return [];
    }
    // Fetch the key before the decrypt try: any key problem (unreadable,
    // uncreatable, damaged) is not jar corruption and must never
    // quarantine a healthy jar (wave33).
    const key = await this.key();
    try {
      const decipher = createDecipheriv("aes-256-gcm", key, envelope.subarray(0,12));
      decipher.setAAD(Buffer.from(account)); decipher.setAuthTag(envelope.subarray(12,28));
      const parsed = JSON.parse(Buffer.concat([decipher.update(envelope.subarray(28)),decipher.final()]).toString("utf8"));
      if (!Array.isArray(parsed)) throw new Error("cookie jar malformed");
      // Whitelist-rebuild like serializeCookies: unknown stored fields
      // (size/session/future or malformed extras, nested partitionKey
      // extras) must not reach whole-batch setCookies verbatim (wave42).
      const kept = parsed.filter(validStoredCookie).map((cookie) => {
        const params = {};
        for (const field of ["name", "value", "url", "domain", "path", "secure", "httpOnly",
          "sameSite", "priority", "sameParty", "sourceScheme", "sourcePort", "expires"]) {
          if (cookie[field] !== undefined) params[field] = cookie[field];
        }
        if (cookie.partitionKey !== undefined) {
          params.partitionKey = { topLevelSite: cookie.partitionKey.topLevelSite };
          if (cookie.partitionKey.hasCrossSiteAncestor !== undefined) {
            params.partitionKey.hasCrossSiteAncestor = cookie.partitionKey.hasCrossSiteAncestor;
          }
        }
        return params;
      });
      // Duplicate identity in a stored jar (wave54): EXAMPLE.test and
      // example.test normalize to one cookie in Chromium; restore
      // must not send both and let batch order decide the value.
      const byIdentity = new Map();
      for (const params of kept) {
        const host = params.domain || new URL(params.url).hostname;
        byIdentity.set(`${params.name}\n${host.toLowerCase()}\n${params.path || "/"}\n${params.partitionKey?.topLevelSite || ""}\n${Boolean(params.partitionKey?.hasCrossSiteAncestor)}`, params);
      }
      const deduped = [...byIdentity.values()];
      if (deduped.length !== parsed.length) {
        console.error(`Cookie jar: dropped ${parsed.length - deduped.length} malformed/expired stored cookies`);
      }
      return deduped;
    } catch (error) {
      // A damaged key is not a damaged jar: never quarantine every jar
      // for a key problem (wave32).
      if (error?.code === "cookie_key_invalid") throw error;
      // A crash-torn jar must not brick the profile forever: quarantine
      // the bad file and open with an empty jar.
      console.error(`Cookie jar corrupt, quarantining: ${error?.message || error}`);
      // Rename failure was swallowed (wave54): bad jar stayed in place
      // and every open silently returned an empty jar. Surface it;
      // uuid suffix stops same-ms quarantines overwriting each other.
      // delete() also matches corrupt-<uuid> below.
      try {
        await rename(file, file + ".corrupt-" + randomUUID());
      } catch (renameError) {
        if (renameError?.code !== "ENOENT") throw renameError;
      }
      return [];
    }
  }

  async save(account, cookies) {
    // Per-account serial (wave49): concurrent saves raced their
    // renames, so a slow older snapshot could overwrite a newer
    // rotation while both reported success. Call order wins.
    return this.enqueueJar(account, () => this.saveLocked(account, cookies));
  }

  // Queued wipe (wave50): jar + crash-temp + quarantined copies,
  // behind any in-flight save so nothing lands after the delete.
  async delete(account) {
    return this.enqueueJar(account, async () => {
      const file = await this.file(account);
      await unlink(file).catch((e) => { if (e?.code !== "ENOENT") throw e; });
      const names = await readdir(this.directory).catch((e) => { if (e?.code === "ENOENT") return []; throw e; });
      for (const name of names) {
        if (name.startsWith(account + ".") && (/^[a-f0-9-]{36}$/.test(name.slice(account.length + 1)) || /^corrupt-(\d+|[a-f0-9-]{36})$/.test(name.slice(account.length + 1)))) {
          await unlink(join(this.directory, name)).catch((e) => { if (e?.code !== "ENOENT") throw e; });
        }
      }
      // Durable wipe (wave75): save/key fsync the directory after
      // rename/link, but the unlinks above were not fsynced, so a
      // crash could resurrect the wiped jar after delete reported
      // success. Same best-effort pattern as saveLocked (some
      // platforms cannot open/sync a directory handle).
      const dir = await open(this.directory, "r").catch(() => null);
      if (dir) { await dir.sync().catch(() => {}); await dir.close(); }
    });
  }

  async saveLocked(account, cookies) {
    const file = await this.file(account);
    const iv = randomBytes(12), cipher = createCipheriv("aes-256-gcm", await this.key(), iv);
    cipher.setAAD(Buffer.from(account));
    const body = Buffer.concat([cipher.update(JSON.stringify(cookies)), cipher.final()]);
    const temporary = file + "." + randomUUID();
    try {
      const handle = await open(temporary, "wx", 0o600);
      try { await handle.writeFile(Buffer.concat([iv,cipher.getAuthTag(),body])); await handle.sync(); }
      finally { await handle.close(); }
      await rename(temporary, file);
      const dir = await open(this.directory, "r").catch(() => null);
      if (dir) { await dir.sync().catch(() => {}); await dir.close(); }
    } finally { await unlink(temporary).catch(() => {}); }
  }
}
