// R3 independent test stub of the guest browser service (test branch only).
// Serves the REAL opener-socket handler excerpted from the given version's
// browser-agent.mjs on /run/workbench-browser/open.sock ("new guest"), and a
// stand-in for the token-protected control server on 127.0.0.1:18500 that
// mirrors browser-agent.mjs's /new, /login-open and /login-finish decision
// (identical in 8c552b1 and 5e531de). Windows are recorded, never opened.
// Usage: node browser-stub.mjs <version-root> <new|old> <windows.jsonl>
import fs from "node:fs";
import http from "node:http";
import vm from "node:vm";
import { pathToFileURL } from "node:url";
import { timingSafeEqual } from "node:crypto";

const [root, mode, logPath] = process.argv.slice(2);
const login = await import(pathToFileURL(`${root}/internal/cage/browser-login.mjs`).href);
const record = entry => fs.appendFileSync(logPath, JSON.stringify({ at: Date.now(), ...entry }) + "\n");
let seq = 0;
const loginBrowser = {
  async open(id, url, _activate, options) {
    record({ channel: options.channel, window: options.external ? "account" : "login", url,
      login: id.startsWith("new-window-") ? undefined : id, route: options.route, account: options.account });
    return { ok: true };
  },
  async finish(id) { record({ window: "finish-login", login: id }); },
};
const isClaudeSignIn = login.isClaudeSignIn;

// 1) Control server stand-in (old guests reach it through sudo -u cage-browser).
const { token } = JSON.parse(fs.readFileSync("/etc/workbench/browser-control.json", "utf8"));
const control = http.createServer(async (req, res) => {
  const auth = Buffer.from(req.headers.authorization || ""), expected = Buffer.from("Bearer " + token);
  if (auth.length !== expected.length || !timingSafeEqual(auth, expected)) { res.writeHead(401); res.end("{}"); return; }
  let text = ""; for await (const c of req) text += c;
  const input = JSON.parse(text || "{}");
  // Mirrors browser-agent.mjs: accountHome / login-open / route decision, then newTab.
  const accountHome = input.account && (input.url === "https://claude.ai" || input.url === "https://claude.ai/");
  if (req.url === "/login-open" || (req.url === "/new" && (input.route || accountHome || isClaudeSignIn(input.url)))) {
    const external = req.url === "/new" && !isClaudeSignIn(input.url);
    await loginBrowser.open(input.login || `new-window-${++seq}`, input.url, null, { channel: "control-18500", route: input.route, account: input.account, external });
  } else if (req.url === "/login-finish") {
    await loginBrowser.finish(input.login);
  } else if (req.url === "/new") {
    record({ channel: "control-18500", window: "shared", url: input.url });
  } else { res.writeHead(404); res.end("{}"); return; }
  res.end('{"ok":true}');
});
control.listen(18500, "127.0.0.1");

// 2) The real opener-socket handler of this version.
if (mode === "new") {
  const agent = fs.readFileSync(`${root}/internal/cage/browser-agent.mjs`, "utf8");
  const start = agent.indexOf("const openServer = http.createServer(");
  const end = agent.indexOf("if (existsSync(openSocketDir))", start);
  if (start < 0 || end < 0) throw new Error("open socket handler not found");
  let handle;
  const state = {
    Buffer, URL, ready: true, shuttingDown: false, openingTargets: 0,
    http: { createServer(fn) { handle = fn; return {}; } },
    isClaudeSignIn, existsSync: fs.existsSync,
    randomUUID: () => `new-window-${++seq}`,
    mutate: fn => fn(),
    loginBrowser: { open: (id, url, a, o) => loginBrowser.open(id, url, a, { ...o, channel: "open.sock" }), finish: loginBrowser.finish },
    newTab: url => { record({ channel: "open.sock", window: "shared", url }); return { ok: true }; },
    broadcastState: () => record({ channel: "open.sock", window: "desktop-focus" }),
    events: new Set([{ write: () => record({ channel: "open.sock", window: "desktop-update" }) }]),
  };
  if (typeof login.openerRequestRoute === "function") state.openerRequestRoute = login.openerRequestRoute;
  vm.runInNewContext(agent.slice(start, end), state);
  const sock = "/run/workbench-browser/open.sock";
  fs.rmSync(sock, { force: true });
  const server = http.createServer((req, res) => handle(req, res));
  server.listen(sock, () => { fs.chmodSync(sock, 0o660); fs.writeFileSync(logPath + ".ready", "new"); });
} else {
  control.on("listening", () => fs.writeFileSync(logPath + ".ready", "old"));
}
