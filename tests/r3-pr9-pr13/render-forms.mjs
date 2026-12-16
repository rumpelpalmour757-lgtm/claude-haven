// R3 #13 independent check (test branch only, not for merging).
//
// Renders the real AccountProvider and AccountGate from ui/src/account.jsx
// inside the real DiagnosticBoundary (as desktop-entry.jsx does) in jsdom,
// answers GET /api/account from a script, types into the lock-screen forms
// like a user, and records what the page shows. Simulation only: jsdom has no
// layout or paint and this is not the desktop app. All accounts, passwords
// and keys are fictitious.
//
// Usage: node render-forms.mjs <ui dir> <scenario> <result.json>
// Scenarios:
//   switch-login     A's lock screen, type a password, the status switches to B
//   switch-recovery  A's recovery form, fill it, the status switches to B
//   renew-401        recovery form; status reads answer 401, a native session
//                    renewal succeeds and the retry is still 401
//   plain-401        recovery form; status reads answer 401, no native bridge
//   single-423       recovery form; one status read answers 423, then A again
//   lock-401         control: the plain lock screen with renew-401 replies
// Added for the PR #19 retest (the scenarios above are unchanged):
//   same-login       A's lock screen, type a password, A's status keeps coming
//   same-recovery    A's recovery form, fill it, A's status keeps coming
//   switch-back-login  A typed, the status names B, then A again
//   offline-login    A typed, status reads fail (no reply) for a while, then A
//   423-then-switch  A's recovery form filled, one 423, then the status names B
import { createRequire } from "node:module";
import { writeFileSync } from "node:fs";
import { resolve, join } from "node:path";
import { pathToFileURL } from "node:url";

const [uiArg, scenario, outArg] = process.argv.slice(2);
if (!uiArg || !scenario || !outArg) {
  console.error("usage: node render-forms.mjs <ui dir> <scenario> <result.json>");
  process.exit(2);
}
const uiDir = resolve(uiArg);
const outPath = resolve(outArg);

const jsdomRequire = createRequire(join(resolve(process.env.R3_JSDOM || import.meta.dirname), "package.json"));
const { JSDOM } = jsdomRequire("jsdom");
const dom = new JSDOM("<!doctype html><html><body><div id=root></div></body></html>", {
  url: "http://127.0.0.1:47123/",
  pretendToBeVisual: true,
});
const { window } = dom;
for (const key of Object.getOwnPropertyNames(window)) {
  if (key in globalThis) continue;
  try { globalThis[key] = window[key]; } catch {}
}
for (const key of ["window", "document", "navigator", "localStorage", "sessionStorage", "HTMLElement", "Node", "Event", "KeyboardEvent", "MouseEvent", "CustomEvent", "getComputedStyle", "requestAnimationFrame", "cancelAnimationFrame", "matchMedia", "location", "history"]) {
  try { Object.defineProperty(globalThis, key, { value: key === "window" ? window : window[key], configurable: true, writable: true }); } catch {}
}
window.matchMedia ||= () => ({ matches: false, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} });
globalThis.matchMedia = window.matchMedia;
globalThis.IS_REACT_ACT_ENVIRONMENT = false;

// --- scripted controller ---------------------------------------------------
const A = "a".repeat(64);
const B = "b".repeat(64);
const locked = (binding) => ({
  exists: true, unlocked: false, require_authentication: true, recovery_ready: true,
  trusted_local: false, trusted_login: false, device_binding: binding, devices: {}, username: "",
});
const json = (value, status = 200) => new Response(JSON.stringify(value), { status, headers: { "content-type": "application/json" } });
const text = (body, status) => new Response(body, { status, headers: { "content-type": "text/plain; charset=utf-8" } });
const plan = { status: locked(A), answer: null };
const requests = [];
const fakeFetch = async (input, init = {}) => {
  const url = new URL(String(input), "http://127.0.0.1:47123/");
  const method = (init.method || "GET").toUpperCase();
  const path = url.pathname.replace(/^\/api/, "");
  requests.push(`${method} ${path}`);
  await new Promise((r) => setTimeout(r, 5));
  if (path === "/account" && method === "GET") {
    if (plan.offline) throw new TypeError("Failed to fetch");
    if (plan.answer) {
      const next = plan.answer();
      if (next) return next;
    }
    return json(plan.status);
  }
  if (path === "/session" && method === "POST") return json({});
  return text("not in script", 404);
};
globalThis.fetch = fakeFetch;
window.fetch = fakeFetch;
const bridgeCalls = [];
if (scenario === "renew-401" || scenario === "lock-401") {
  // A native shell whose session renewal works but whose new session is
  // still refused by the controller.
  window.cageNativeBridge = {
    postMessage: async ({ action }) => {
      bridgeCalls.push(action);
      if (action === "refreshSession") return { url: "http://127.0.0.1:47123/#r3-fictitious-token" };
      return true;
    },
  };
}

// --- load the real components through Vite ---------------------------------
const errors = [];
const originalError = console.error;
console.error = (...args) => { errors.push(args.map((a) => String(a?.message || a)).join(" ").slice(0, 300)); };
window.addEventListener("error", (e) => errors.push(`window error: ${e.message}`));
const uiRequire = createRequire(join(uiDir, "package.json"));
const vite = await import(pathToFileURL(uiRequire.resolve("vite")).href);
const server = await vite.createServer({
  root: uiDir, logLevel: "error", appType: "custom",
  server: { middlewareMode: true, hmr: false, watch: null },
  optimizeDeps: { noDiscovery: true, include: [] },
});
const React = await import(pathToFileURL(uiRequire.resolve("react")).href);
const { createRoot } = await import(pathToFileURL(uiRequire.resolve("react-dom/client")).href);
const account = await server.ssrLoadModule("/src/account.jsx");
const diagnostics = await server.ssrLoadModule("/src/diagnostics.jsx");
const h = React.createElement;
const tree = () => h(diagnostics.DiagnosticBoundary, null,
  h(account.AccountProvider, null, h(account.AccountGate, null, h("div", { "data-r3": "workspace" }, "R3 工作台"))));
const root = createRoot(document.getElementById("root"), {
  onUncaughtError: (e) => errors.push(`uncaught: ${e?.message}`),
  onCaughtError: (e) => errors.push(`caught by boundary: ${e?.message}`),
});
root.render(tree());

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const waitFor = async (predicate, ms = 4000) => {
  const end = Date.now() + ms;
  while (Date.now() < end) { if (predicate()) return true; await sleep(20); }
  return false;
};
const pageText = () => document.body.textContent.replace(/\s+/g, " ").trim();
const setValue = (element, value) => {
  const proto = element.tagName === "TEXTAREA" ? window.HTMLTextAreaElement.prototype : window.HTMLInputElement.prototype;
  Object.getOwnPropertyDescriptor(proto, "value").set.call(element, value);
  element.dispatchEvent(new window.Event("input", { bubbles: true }));
};
const fields = () => [...document.querySelectorAll("input, textarea")]
  .filter((e) => e.type !== "checkbox")
  .map((e) => ({ kind: e.tagName === "TEXTAREA" ? "recovery-key" : e.getAttribute("autocomplete") || e.type, filled: e.value.length > 0, length: e.value.length }));
const snapshot = (label) => ({
  label,
  recoveryForm: Boolean(document.querySelector('[aria-label="恢复账户"]')),
  loginForm: Boolean(document.querySelector('input[autocomplete="current-password"]')),
  boundary: /工作台显示遇到异常/.test(pageText()),
  fields: fields(),
  text: pageText().slice(0, 400),
});
const click = (element) => element.dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
const openRecovery = async () => {
  const forgot = [...document.querySelectorAll("button")].find((b) => /忘记密码/.test(b.textContent));
  if (!forgot) throw new Error(`no 忘记密码 button; page: ${pageText().slice(0, 200)}`);
  click(forgot);
  if (!(await waitFor(() => document.querySelector("textarea")))) throw new Error("recovery form did not open");
  setValue(document.querySelector("textarea"), "R3-FICTITIOUS-RECOVERY-KEY-0000");
  for (const input of document.querySelectorAll('input[autocomplete="new-password"]')) setValue(input, "r3-新密码-虚构");
  await sleep(50);
};

const result = { scenario, steps: [], requests, bridgeCalls, errors, problems: [] };
try {
  if (!(await waitFor(() => document.querySelector('input[autocomplete="current-password"]')))) {
    throw new Error(`lock screen never showed; page: ${pageText().slice(0, 200)}`);
  }
  if (scenario === "switch-login") {
    setValue(document.querySelector('input[autocomplete="current-password"]'), "r3-甲的密码-虚构");
    await sleep(50);
    result.steps.push(snapshot("A typed"));
    plan.status = locked(B);
    await sleep(3000);
    result.steps.push(snapshot("after B's status"));
  } else if (scenario === "switch-recovery") {
    await openRecovery();
    result.steps.push(snapshot("A recovery filled"));
    plan.status = locked(B);
    await sleep(3000);
    result.steps.push(snapshot("after B's status"));
  } else if (scenario === "renew-401" || scenario === "plain-401") {
    await openRecovery();
    result.steps.push(snapshot("recovery filled"));
    plan.answer = () => text("工作台会话已失效", 401);
    await sleep(3000);
    result.steps.push(snapshot("after 401"));
  } else if (scenario === "single-423") {
    await openRecovery();
    result.steps.push(snapshot("recovery filled"));
    let once = true;
    plan.answer = () => { if (!once) return null; once = false; return text("账户已锁定", 423); };
    await sleep(5500);
    result.steps.push(snapshot("after one 423 and a normal read"));
  } else if (scenario === "lock-401") {
    result.steps.push(snapshot("lock screen"));
    plan.answer = () => text("工作台会话已失效", 401);
    await sleep(3000);
    result.steps.push(snapshot("after 401"));
  } else if (scenario === "same-login") {
    setValue(document.querySelector('input[autocomplete="current-password"]'), "r3-甲的密码-虚构");
    await sleep(50);
    result.steps.push(snapshot("A typed"));
    const before = requests.length;
    await sleep(6000);
    result.steps.push({ ...snapshot("after more of A's status"), reads: requests.slice(before).filter((r) => r === "GET /account").length });
  } else if (scenario === "same-recovery") {
    await openRecovery();
    result.steps.push(snapshot("A recovery filled"));
    const before = requests.length;
    await sleep(6000);
    result.steps.push({ ...snapshot("after more of A's status"), reads: requests.slice(before).filter((r) => r === "GET /account").length });
  } else if (scenario === "switch-back-login") {
    setValue(document.querySelector('input[autocomplete="current-password"]'), "r3-甲的密码-虚构");
    await sleep(50);
    result.steps.push(snapshot("A typed"));
    plan.status = locked(B);
    await sleep(3000);
    result.steps.push(snapshot("after B's status"));
    plan.status = locked(A);
    await sleep(3000);
    result.steps.push(snapshot("after A's status again"));
  } else if (scenario === "offline-login") {
    setValue(document.querySelector('input[autocomplete="current-password"]'), "r3-甲的密码-虚构");
    await sleep(50);
    result.steps.push(snapshot("A typed"));
    plan.offline = true;
    await sleep(4000);
    result.steps.push(snapshot("while status reads fail"));
    plan.offline = false;
    await sleep(4000);
    result.steps.push(snapshot("after A's status again"));
  } else if (scenario === "423-then-switch") {
    await openRecovery();
    result.steps.push(snapshot("A recovery filled"));
    let once = true;
    plan.answer = () => { if (!once) return null; once = false; return text("账户已锁定", 423); };
    plan.status = locked(B);
    await sleep(5500);
    result.steps.push(snapshot("after one 423 and B's status"));
  } else {
    throw new Error(`unknown scenario ${scenario}`);
  }
} catch (error) {
  result.problems.push(String(error.message || error));
} finally {
  root.unmount();
  await server.close();
  console.error = originalError;
}
writeFileSync(outPath, JSON.stringify(result, null, 2) + "\n");
const last = result.steps.at(-1) || {};
console.log(JSON.stringify({ scenario, recoveryForm: last.recoveryForm, loginForm: last.loginForm, boundary: last.boundary, fields: last.fields, errors: errors.slice(0, 3), problems: result.problems }));
process.exit(0);
