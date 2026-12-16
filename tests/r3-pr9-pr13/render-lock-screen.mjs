// R3 #9/#13 independent check (test branch only, not for merging).
//
// Renders the real AccountProvider, AccountGate and AccountMenu from
// ui/src/account.jsx in a headless DOM (jsdom), answers the UI's requests
// with replies captured from the real Go handlers (see
// internal/workbench/r3_lock_*_test.go and fixtures/), clicks the account
// menu like a user, and records what the screen shows.
//
// This is a simulation: jsdom has no layout or paint, and the page is not the
// desktop app. It shows which text React puts on the page, not what a real
// screen looks like. Real-device results are reported separately ("未测"
// until run on an authorised test machine).
//
// Usage: node render-lock-screen.mjs <ui dir> <fixture.json> <result.json>
// Needs: npm ci in <ui dir>; jsdom resolvable from R3_JSDOM (a directory
// with node_modules/jsdom) or from this directory.
import { createRequire } from "node:module";
import { writeFileSync, readFileSync } from "node:fs";
import { resolve, join } from "node:path";
import { pathToFileURL } from "node:url";

const [uiDir, fixturePath, outPath] = process.argv.slice(2).map((p) => p && resolve(p));
if (!uiDir || !fixturePath || !outPath) {
  console.error("usage: node render-lock-screen.mjs <ui dir> <fixture.json> <result.json>");
  process.exit(2);
}
const POLLS = Number(process.env.R3_POLLS || 2); // AccountProvider polls every 2.5 s
const fixture = JSON.parse(readFileSync(fixturePath, "utf8"));

// --- headless DOM, set up before React loads -------------------------------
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
for (const key of ["window", "document", "navigator", "localStorage", "sessionStorage", "HTMLElement", "Node", "Event", "KeyboardEvent", "MouseEvent", "CustomEvent", "getComputedStyle", "requestAnimationFrame", "cancelAnimationFrame", "matchMedia"]) {
  try { Object.defineProperty(globalThis, key, { value: key === "window" ? window : window[key], configurable: true, writable: true }); } catch {}
}
window.matchMedia ||= () => ({ matches: false, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} });
globalThis.matchMedia = window.matchMedia;
globalThis.IS_REACT_ACT_ENVIRONMENT = false;

// --- the controller, from captured replies ---------------------------------
const exchanges = fixture.Exchanges || fixture.exchanges;
const field = (e, k) => e[k] ?? e[k.toLowerCase()];
const actionExchange = exchanges.find((e) => field(e, "Method") === "POST");
const statusBefore = exchanges.find((e) => field(e, "Method") === "GET");
const statusAfter = [...exchanges].reverse().find((e) => field(e, "Method") === "GET");
let actionDone = false;
const requests = [];
const reply = (exchange) => new Response(field(exchange, "Body"), {
  status: field(exchange, "Status"),
  headers: { "content-type": field(exchange, "ContentType") || "application/json" },
});
const fakeFetch = async (input, init = {}) => {
  const url = new URL(String(input), "http://127.0.0.1:47123/");
  const method = (init.method || "GET").toUpperCase();
  const path = url.pathname.replace(/^\/api/, "");
  requests.push(`${method} ${path}`);
  await new Promise((r) => setTimeout(r, 5));
  if (path === "/account" && method === "GET") return reply(actionDone ? statusAfter : statusBefore);
  if (method === "POST" && path === field(actionExchange, "Path")) {
    actionDone = true;
    return reply(actionExchange);
  }
  // Anything else is outside the captured run: answer like an unknown route.
  return new Response("not in fixture", { status: 404, headers: { "content-type": "text/plain" } });
};
globalThis.fetch = fakeFetch;
window.fetch = fakeFetch;

// --- load the real components through Vite ---------------------------------
const uiRequire = createRequire(join(uiDir, "package.json"));
const vite = await import(pathToFileURL(uiRequire.resolve("vite")).href);
const server = await vite.createServer({
  root: uiDir,
  logLevel: "error",
  appType: "custom",
  server: { middlewareMode: true, hmr: false, watch: null },
  optimizeDeps: { noDiscovery: true, include: [] },
});
const React = await import(pathToFileURL(uiRequire.resolve("react")).href);
const { createRoot } = await import(pathToFileURL(uiRequire.resolve("react-dom/client")).href);
const account = await server.ssrLoadModule("/src/account.jsx");
// R3_DESKTOP=1: the page acts as the local desktop gateway, where
// AccountGate may try a Remember me resume on its own (acceptance report L1).
if (process.env.R3_DESKTOP === "1") {
  const context = await server.ssrLoadModule("/src/client-context.mjs");
  context.setClientContext({ mode: "local", desktop_gateway: true, connection_id: "r3-test", client_platform: "linux" });
}
const h = React.createElement;

// The workspace stand-in: like main.jsx, the account menu's onStatus goes to
// a toast that lives inside AccountGate (App's notify), so it is unmounted
// when the gate shows the lock screen.
function Workspace() {
  const [toast, setToast] = React.useState("");
  return h("div", { "data-r3": "workspace" },
    h("span", { "data-r3": "workspace-marker" }, "R3 工作台"),
    h(account.AccountMenu, { onSettings() {}, onConfirm: async () => true, onStatus: setToast, busy: false }),
    toast ? h("div", { "data-r3": "toast", role: "status" }, toast) : null);
}

const tree = () => h(account.AccountProvider, null, h(account.AccountGate, null, h(Workspace)));
let root = createRoot(document.getElementById("root"));
root.render(tree());

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const waitFor = async (predicate, ms = 4000) => {
  const end = Date.now() + ms;
  while (Date.now() < end) { if (predicate()) return true; await sleep(20); }
  return false;
};
const text = () => document.body.textContent.replace(/\s+/g, " ").trim();
const snapshot = (label) => ({
  label,
  workspace: Boolean(document.querySelector('[data-r3="workspace"]')),
  toast: document.querySelector('[data-r3="toast"]')?.textContent || "",
  text: text(),
  unsavedWarning: /未能?保存|未保存/.test(text()) && /重启/.test(text()),
});

const result = { fixture: fixture.Scenario || fixture.scenario, desktop: process.env.R3_DESKTOP === "1", polls: POLLS, steps: [], requests, problems: [] };
try {
  if (!(await waitFor(() => document.querySelector(".account-trigger")))) throw new Error(`workspace never opened; page: ${text().slice(0, 200)}`);
  result.steps.push(snapshot("open"));
  const action = field(actionExchange, "Path").split("/").pop();
  // tr() swaps the product name ("锁定 Cage" reads "锁定 Haven").
  const label = action === "lock" ? /^锁定\s/ : /^退出账户/;
  document.querySelector(".account-trigger").dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
  await waitFor(() => document.querySelector('[role="menuitem"]'));
  const items = [...document.querySelectorAll('[role="menuitem"]')];
  const item = items.find((b) => label.test(b.textContent.trim()));
  if (!item) throw new Error(`menu item ${label} not found in ${JSON.stringify(items.map((b) => b.textContent))}`);
  result.menu = items.map((b) => b.textContent.trim());
  item.dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
  await waitFor(() => actionDone);
  await sleep(400);
  result.steps.push(snapshot("after action"));
  for (let i = 1; i <= POLLS; i++) {
    await sleep(2700);
    result.steps.push(snapshot(`after poll ${i}`));
  }
  // A page reload: React state is gone; only what the controller reports
  // can bring a still valid warning back.
  root.unmount();
  root = createRoot(document.getElementById("root"));
  root.render(tree());
  await sleep(600);
  result.steps.push(snapshot("after reload"));
} catch (error) {
  result.problems.push(String(error.message || error));
} finally {
  root.unmount();
  await server.close();
}
writeFileSync(outPath, JSON.stringify(result, null, 2) + "\n");
const last = result.steps.at(-1);
console.log(JSON.stringify({ fixture: result.fixture, workspace: last?.workspace, toast: last?.toast, unsavedWarning: last?.unsavedWarning, problems: result.problems }));
process.exit(0);
