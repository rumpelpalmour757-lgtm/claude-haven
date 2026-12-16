// R3 independent test stub v2 (test branch only), for versions whose opener
// handler is handleOpener(req, res, socketAccount) (8b503ff and later).
// Serves the REAL handler excerpted from the version's browser-agent.mjs on
// the shared /run/workbench-browser/open.sock (socketAccount undefined) and,
// through the version's own serveAccountOpeners, on every
// /run/workbench-browser/accounts/<id>/open.sock (socketAccount <id>).
// The control server on 127.0.0.1:18500 is the same stand-in as browser-stub.mjs.
// Windows are recorded with the socket they came from, never opened.
// Usage: node browser-stub-v2.mjs <version-root> <new|old> <windows.jsonl>
import fs from "node:fs";
import http from "node:http";
import vm from "node:vm";
import { pathToFileURL } from "node:url";
import { timingSafeEqual } from "node:crypto";

const [root, mode, logPath] = process.argv.slice(2);
const login = await import(pathToFileURL(`${root}/internal/cage/browser-login.mjs`).href);
const record = entry => fs.appendFileSync(logPath, JSON.stringify({ at: Date.now(), ...entry }) + "\n");
let seq = 0, channel = "?";
const loginBrowser = {
  async open(id, url, _activate, options) {
    record({ channel: options.channel, window: options.external ? "account" : "login", url,
      login: id.startsWith("new-window-") ? undefined : id, route: options.route, account: options.account });
    return { ok: true };
  },
  async finish(id) { record({ channel, window: "finish-login", login: id }); },
};
const isClaudeSignIn = login.isClaudeSignIn;

const { token } = JSON.parse(fs.readFileSync("/etc/workbench/browser-control.json", "utf8"));
const control = http.createServer(async (req, res) => {
  const auth = Buffer.from(req.headers.authorization || ""), expected = Buffer.from("Bearer " + token);
  if (auth.length !== expected.length || !timingSafeEqual(auth, expected)) { res.writeHead(401); res.end("{}"); return; }
  let text = ""; for await (const c of req) text += c;
  const input = JSON.parse(text || "{}");
  const accountHome = input.account && (input.url === "https://claude.ai" || input.url === "https://claude.ai/");
  if (req.url === "/login-open" || (req.url === "/new" && (input.route || accountHome || isClaudeSignIn(input.url)))) {
    const external = req.url === "/new" && !isClaudeSignIn(input.url);
    await loginBrowser.open(input.login || `new-window-${++seq}`, input.url, null, { channel: "control-18500", route: input.route, account: input.account, external });
  } else if (req.url === "/login-finish") {
    channel = "control-18500"; await loginBrowser.finish(input.login);
  } else if (req.url === "/new") {
    record({ channel: "control-18500", window: "shared", url: input.url });
  } else { res.writeHead(404); res.end("{}"); return; }
  res.end('{"ok":true}');
});
control.listen(18500, "127.0.0.1");

if (mode === "new") {
  const agent = fs.readFileSync(`${root}/internal/cage/browser-agent.mjs`, "utf8");
  const start = agent.indexOf("async function handleOpener(");
  const end = agent.indexOf("const openServer = http.createServer(", start);
  if (start < 0 || end < 0) throw new Error("handleOpener not found: use browser-stub.mjs for this version");
  const state = {
    Buffer, URL, ready: true, shuttingDown: false, openingTargets: 0,
    isClaudeSignIn, existsSync: fs.existsSync, accountOpenerRequest: login.accountOpenerRequest,
    randomUUID: () => `new-window-${++seq}`,
    mutate: fn => fn(),
    loginBrowser: { open: (id, url, a, o) => loginBrowser.open(id, url, a, { ...o, channel }), finish: loginBrowser.finish },
    newTab: url => { record({ channel, window: "shared", url }); return { ok: true }; },
    broadcastState: () => record({ channel, window: "desktop-focus" }),
    events: new Set([{ write: () => record({ channel, window: "desktop-update" }) }]),
  };
  vm.runInNewContext(agent.slice(start, end) + "\nthis.handleOpener = handleOpener;", state);
  // Requests in this harness are sequential; the socket name tags the window.
  const handle = (req, res, account) => { channel = account ? `accounts/${account}/open.sock` : "open.sock"; return state.handleOpener(req, res, account); };
  const dir = "/run/workbench-browser", sock = `${dir}/open.sock`, accounts = `${dir}/accounts`;
  fs.rmSync(sock, { force: true });
  // As browser-agent.mjs: the service makes accounts/ when it is missing.
  if (!fs.existsSync(accounts)) { fs.mkdirSync(accounts, { mode: 0o750 }); fs.chmodSync(accounts, 0o2750); }
  login.serveAccountOpeners(accounts, handle, { configure: s => { s.requestTimeout = 15000; } });
  const server = http.createServer((req, res) => handle(req, res, undefined));
  server.listen(sock, () => { fs.chmodSync(sock, 0o660); fs.writeFileSync(logPath + ".ready", "new"); });
} else {
  control.on("listening", () => fs.writeFileSync(logPath + ".ready", "old"));
}
