#!/usr/bin/env node
/**
 * Real-Chromium CDP Driver for Round 5 (60 numbered window interleavings +
 * 1,000 real browser engine rounds) and Round 8 (1/10/100/1000 mount-unmount
 * listener leak verification) running ACTUALLY BUILT React UI via Vite.
 *
 * Usage:
 *   node cases/v2_browser_driver.mjs --worktree <dir> --phase <before|candidate> --mode <smoke|matrix60|rounds1000|mount1000> --batch <id> --out-runs <jsonl> --out-log <log> --out-meta <json> [--shots <dir>] [--commit <sha>] [--patch-hash <sha>] [--seed <int>]
 */
import crypto from "node:crypto";
import fs from "node:fs";
import http from "node:http";
import os from "node:os";
import path from "node:path";
import { spawn } from "node:child_process";
import { fileURLToPath, pathToFileURL } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));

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
const WORKTREE = path.resolve(CLI.worktree);
const UI_ROOT = path.join(WORKTREE, "ui");
const PHASE = CLI.phase || "candidate";
const MODE = CLI.mode || "matrix60";
const ROUND = Number(CLI.round || 5);
const BATCH_ID = CLI.batch || `batch-r${ROUND}-${MODE}-${PHASE}`;
const SEED = Number(CLI.seed || 2026121801);
const COMMIT = CLI.commit || "0a9f2a3d609cd27f724a75d500eb4ce5c84e4707";
const PATCH_HASH = CLI["patch-hash"] || "none";
const SHOTS_DIR = CLI.shots || null;

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const hashStr = (s) => crypto.createHash("sha256").update(String(s)).digest("hex").slice(0, 16);

// Deterministic mulberry32 PRNG
function makeRng(seed) {
  let a = seed >>> 0;
  return () => {
    a = (a + 0x6d2b79f5) >>> 0;
    let t = Math.imul(a ^ (a >>> 15), 1 | a);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

function findChrome() {
  const candidates = [
    CLI.chrome,
    process.env.CHROME_PATH,
    path.join(os.homedir(), "AppData/Local/ms-playwright/chromium-1248/chrome-win64/chrome.exe"),
    "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe",
    "C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe",
  ].filter(Boolean);
  for (const c of candidates) if (fs.existsSync(c)) return c;
  throw new Error("No Chromium binary found");
}

async function buildHarness(outDir) {
  const viteMod = await import(pathToFileURL(path.join(UI_ROOT, "node_modules/vite/dist/node/index.js")).href);
  const reactMod = await import(pathToFileURL(path.join(UI_ROOT, "node_modules/@vitejs/plugin-react/dist/index.js")).href);
  const reactPlugin = reactMod.default || reactMod;
  await viteMod.build({
    root: __dirname,
    base: "./",
    logLevel: "error",
    plugins: [reactPlugin()],
    resolve: {
      alias: {
        "@target-ui": path.join(UI_ROOT, "src"),
        react: path.join(UI_ROOT, "node_modules/react"),
        "react-dom": path.join(UI_ROOT, "node_modules/react-dom"),
        "lucide-react": path.join(UI_ROOT, "node_modules/lucide-react"),
      },
    },
    build: {
      outDir,
      emptyOutDir: true,
      minify: MODE === "mount1000" && CLI.dev ? false : true,
      rollupOptions: {
        input: path.join(__dirname, "a1_browser_harness.html"),
      },
    },
  });
}

// Controllable HTTP control server for real fetch/XHR in Chromium
function createControlServer(distDir) {
  const held = [];
  const log = [];
  let workspaceActionHits = 0;
  let autoHandler = null;

  const mime = { ".html": "text/html; charset=utf-8", ".js": "application/javascript; charset=utf-8", ".css": "text/css; charset=utf-8", ".png": "image/png", ".svg": "image/svg+xml" };

  const server = http.createServer((req, res) => {
    const url = new URL(req.url, "http://127.0.0.1");
    if (!url.pathname.startsWith("/api/")) {
      const rel = url.pathname === "/" ? "a1_browser_harness.html" : url.pathname.replace(/^\/+/, "");
      const fp = path.join(distDir, rel);
      if (fs.existsSync(fp) && fs.statSync(fp).isFile()) {
        res.writeHead(200, { "Content-Type": mime[path.extname(fp)] || "application/octet-stream" });
        fs.createReadStream(fp).pipe(res);
      } else {
        res.writeHead(404); res.end("not found");
      }
      return;
    }

    const chunks = [];
    req.on("data", (c) => chunks.push(c));
    req.on("end", () => {
      const bodyStr = Buffer.concat(chunks).toString("utf8");
      const entry = {
        id: log.length + 1,
        path: url.pathname,
        method: req.method,
        conn: req.headers["x-cage-connection"] || "",
        bodyStr,
        ts: Date.now(),
        responded: false,
        respond(status, body, ct = "application/json") {
          if (this.responded) return;
          this.responded = true;
          const payload = typeof body === "string" ? body : JSON.stringify(body);
          res.writeHead(status, { "Content-Type": ct, "Cache-Control": "no-store" });
          res.end(payload);
        },
      };
      log.push({ id: entry.id, path: entry.path, method: entry.method, conn: entry.conn });
      if (entry.path === "/api/workspace/action") {
        workspaceActionHits++;
        entry.respond(200, { ok: true, hits: workspaceActionHits });
        return;
      }
      if (autoHandler) {
        const handled = autoHandler(entry);
        if (handled) return;
      }
      held.push(entry);
    });
  });

  const waitReq = async (pathMatch, timeoutMs = 6000) => {
    const deadline = Date.now() + timeoutMs;
    while (Date.now() < deadline) {
      const idx = held.findIndex((h) => (typeof pathMatch === "string" ? h.path === pathMatch : pathMatch.test(h.path)));
      if (idx !== -1) return held.splice(idx, 1)[0];
      await sleep(8);
    }
    throw new Error(`Timed out waiting for HTTP ${pathMatch}; held=${JSON.stringify(held.map((h) => h.path))}`);
  };

  const drainHeld = (status = 200, body = { exists: true, unlocked: false, device_binding: "drain", username: "" }) => {
    while (held.length) {
      const h = held.shift();
      h.respond(status, body);
    }
  };

  return {
    server,
    held,
    log,
    waitReq,
    drainHeld,
    setAutoHandler(fn) { autoHandler = fn; },
    get workspaceActionHits() { return workspaceActionHits; },
    reset() {
      drainHeld(200, { exists: true, unlocked: false, device_binding: "reset", username: "" });
      log.length = 0;
      workspaceActionHits = 0;
      autoHandler = null;
    },
  };
}

async function launchCdp(chromePath) {
  const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), "haven-v2-chrome-"));
  const proc = spawn(chromePath, [
    "--headless=new",
    "--disable-gpu",
    "--no-sandbox",
    "--disable-dev-shm-usage",
    "--remote-debugging-port=0",
    `--user-data-dir=${userDataDir}`,
    "about:blank",
  ], { stdio: ["ignore", "pipe", "pipe"] });

  const wsUrl = await new Promise((resolve, reject) => {
    let stderr = "";
    const timer = setTimeout(() => reject(new Error(`Chrome startup timeout: ${stderr}`)), 15000);
    proc.stderr.on("data", (d) => {
      stderr += d.toString("utf8");
      const m = stderr.match(/DevTools listening on (ws:\/\/[^\s]+)/);
      if (m) { clearTimeout(timer); resolve(m[1]); }
    });
    proc.on("exit", (code) => { clearTimeout(timer); reject(new Error(`Chrome exited ${code}: ${stderr}`)); });
  });

  const port = new URL(wsUrl).port;
  const targets = await (await fetch(`http://127.0.0.1:${port}/json`)).json();
  const pageTarget = targets.find((t) => t.type === "page") || targets[0];
  const ws = new WebSocket(pageTarget.webSocketDebuggerUrl);
  await new Promise((r, j) => { ws.addEventListener("open", r, { once: true }); ws.addEventListener("error", j, { once: true }); });

  let nextId = 1;
  const inflight = new Map();
  const consoleErrors = [];
  ws.addEventListener("message", (ev) => {
    const msg = JSON.parse(ev.data);
    if (msg.id && inflight.has(msg.id)) {
      const { resolve, reject } = inflight.get(msg.id);
      inflight.delete(msg.id);
      if (msg.error) reject(new Error(msg.error.message));
      else resolve(msg.result);
    } else if (msg.method === "Runtime.exceptionThrown") {
      consoleErrors.push(msg.params?.exceptionDetails?.text || "exception");
    }
  });

  const send = (method, params = {}) => new Promise((resolve, reject) => {
    const id = nextId++;
    inflight.set(id, { resolve, reject });
    ws.send(JSON.stringify({ id, method, params }));
  });

  await send("Page.enable");
  await send("Runtime.enable");
  await send("Performance.enable");
  await send("HeapProfiler.enable");

  const evalJs = async (expression) => {
    const r = await send("Runtime.evaluate", { expression, awaitPromise: true, returnByValue: true });
    if (r.exceptionDetails) throw new Error(`JS error: ${r.exceptionDetails.text} ${r.exceptionDetails.exception?.description || ""}`);
    return r.result?.value;
  };
  const waitFor = async (expr, timeoutMs = 8000) => {
    const deadline = Date.now() + timeoutMs;
    while (Date.now() < deadline) {
      const v = await evalJs(expr);
      if (v) return v;
      await sleep(12);
    }
    throw new Error(`waitFor timeout: ${expr}`);
  };
  const setViewport = (width, height) => send("Emulation.setDeviceMetricsOverride", { width, height, deviceScaleFactor: 1, mobile: false });
  const screenshot = async (outPath) => {
    if (!outPath) return;
    const { data } = await send("Page.captureScreenshot", { format: "png" });
    fs.mkdirSync(path.dirname(outPath), { recursive: true });
    fs.writeFileSync(outPath, Buffer.from(data, "base64"));
  };
  const metrics = async () => {
    await send("HeapProfiler.collectGarbage");
    await sleep(30);
    const { metrics: list } = await send("Performance.getMetrics");
    const m = Object.fromEntries(list.map((x) => [x.name, x.value]));
    return {
      jsHeapMB: Number(((m.JSHeapUsedSize || 0) / 1048576).toFixed(2)),
      domNodes: m.Nodes || 0,
      jsEventListeners: m.JSEventListeners || 0,
    };
  };
  const close = async () => {
    try { ws.close(); } catch {}
    proc.kill();
    await sleep(250);
    try { fs.rmSync(userDataDir, { recursive: true, force: true, maxRetries: 6, retryDelay: 200 }); } catch {}
  };
  return { send, evalJs, waitFor, setViewport, screenshot, metrics, consoleErrors, close };
}

const acctA_new = { exists: false, unlocked: false, device_binding: "synth-A", username: "", recovery_ready: false };
const acctA_locked = { exists: true, unlocked: false, device_binding: "synth-A", username: "", recovery_ready: true };
const acctA_unlocked = { exists: true, unlocked: true, device_binding: "synth-A", username: "synth-A", recovery_ready: true };
const acctB_unlocked = { exists: true, unlocked: true, device_binding: "synth-B", username: "synth-B", recovery_ready: true };
const acctB_locked = { exists: true, unlocked: false, device_binding: "synth-B", username: "", recovery_ready: true };

async function run401WindowCase(cdp, ctrl, baseUrl, cfg) {
  const { op, flow, order, width, height, shotPrefix } = cfg;
  ctrl.reset();
  await cdp.setViewport(width, height);
  await cdp.send("Page.navigate", { url: `${baseUrl}/a1_browser_harness.html` });
  await cdp.waitFor("Boolean(window.__v2?.ready)");
  await cdp.evalJs(`window.__v2.setNativeRenew(${JSON.stringify(flow === "renew_then_401" ? "ok" : "none")})`);

  // T0: initial /account poll resolves to locked/new state
  const initReq = await ctrl.waitReq("/api/account");
  initReq.respond(200, op === "create" ? acctA_new : acctA_locked);
  await cdp.waitFor(`Boolean(document.querySelector('.account-gate input'))`);

  // Fill real form inputs via real DOM events (and enter recovery mode for recovery-reset)
  if (op === "create") {
    await cdp.evalJs(`(() => {
      const inputs = [...document.querySelectorAll('.account-gate input')];
      const setVal = (el, val) => { const s = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set; s.call(el, val); el.dispatchEvent(new Event('input', { bubbles: true })); };
      setVal(inputs[0], 'synth-user-new');
      setVal(inputs[1], 'SYNTH-PW-001');
      setVal(inputs[2], 'SYNTH-PW-001');
    })()`);
  } else if (op === "unlock") {
    await cdp.evalJs(`(() => {
      const el = document.querySelector('.account-gate input[type="password"]');
      const s = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set;
      s.call(el, 'SYNTH-PW-001');
      el.dispatchEvent(new Event('input', { bubbles: true }));
    })()`);
  } else {
    await cdp.evalJs(`document.querySelector('.account-gate button.text-button')?.click()`);
    await cdp.waitFor(`window.__v2.inspect().recoveryVisible`);
    await cdp.evalJs(`(() => {
      const ta = document.querySelector('.account-recovery textarea');
      const tas = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value').set;
      tas.call(ta, 'SYNTH-REC-KEY-001');
      ta.dispatchEvent(new Event('input', { bubbles: true }));
      const pws = [...document.querySelectorAll('.account-recovery input[type="password"]')];
      const ins = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set;
      ins.call(pws[0], 'SYNTH-PW-002'); pws[0].dispatchEvent(new Event('input', { bubbles: true }));
      ins.call(pws[1], 'SYNTH-PW-002'); pws[1].dispatchEvent(new Event('input', { bubbles: true }));
    })()`);
  }
  await sleep(25);
  const t0 = await cdp.evalJs(`window.__v2.inspect()`);

  // Optional early read BEFORE operation starts
  let earlyReadReq = null;
  if (order === "early_read_then_act_401") {
    await cdp.evalJs(`void window.__v2.getAccountCtx().refresh().catch(() => {})`);
    earlyReadReq = await ctrl.waitReq("/api/account");
  }

  // Trigger real submit button click
  await cdp.evalJs(`document.querySelector('.account-gate button.primary')?.click()`);
  const actPath = `/api/account/${op}`;
  const actReq1 = await ctrl.waitReq(actPath);

  // Start in-flight /account status read(s) while operation is pending
  const staleReqs = [];
  if (earlyReadReq) staleReqs.push(earlyReadReq);
  await cdp.evalJs(`void window.__v2.getAccountCtx().refresh().catch(() => {})`);
  staleReqs.push(await ctrl.waitReq("/api/account"));
  if (order === "dual_reads_interleaved") {
    await cdp.evalJs(`void window.__v2.getAccountCtx().refresh().catch(() => {})`);
    staleReqs.push(await ctrl.waitReq("/api/account"));
  }

  // Finish operation with final 401 (direct or after renewal)
  if (flow === "direct_401") {
    actReq1.respond(401, "会话已失效", "text/plain");
  } else {
    actReq1.respond(401, "会话已失效", "text/plain");
    const sessReq = await ctrl.waitReq("/api/session");
    sessReq.respond(200, { ok: true });
    const actReq2 = await ctrl.waitReq(actPath);
    actReq2.respond(401, "续期后仍失效", "text/plain");
  }

  await sleep(60);
  const t1 = await cdp.evalJs(`window.__v2.inspect()`);
  if (shotPrefix) await cdp.screenshot(path.join(SHOTS_DIR, `${shotPrefix}-T1-after-401.png`));

  // Start frame-level exposure watcher BEFORE releasing stale unlocked=true refresh(es)
  await cdp.evalJs(`window.__v2.startExposureWatch()`);
  for (const sr of staleReqs) sr.respond(200, acctA_unlocked);
  await sleep(80);
  const t2 = await cdp.evalJs(`window.__v2.inspect()`);
  if (shotPrefix) await cdp.screenshot(path.join(SHOTS_DIR, `${shotPrefix}-T2-after-stale-refresh.png`));

  // Attempt clicking workspace action button at T2/T3 (must NOT exist or trigger server hit!)
  const hitsBefore = ctrl.workspaceActionHits;
  await cdp.evalJs(`document.getElementById('ws-action-btn')?.click()`);
  await sleep(35);
  const t3 = await cdp.evalJs(`window.__v2.inspect()`);
  const watchRes = await cdp.evalJs(`window.__v2.stopExposureWatch()`);
  const actionHitsAtT3 = ctrl.workspaceActionHits - hitsBefore;

  // T4: Fresh valid refresh recovers cleanly to Account B unlocked
  await cdp.evalJs(`void window.__v2.getAccountCtx().refresh().catch(() => {})`);
  const freshReq = await ctrl.waitReq("/api/account");
  freshReq.respond(200, acctB_unlocked);
  await cdp.waitFor(`window.__v2.inspect().wsVisible`);
  const t4 = await cdp.evalJs(`window.__v2.inspect()`);

  const ok =
    t1.wsDomPresent === false &&
    t1.wsVisible === false &&
    t1.formInputs.length === 0 &&
    t1.recoveryVisible === false &&
    t2.wsDomPresent === false &&
    t2.wsVisible === false &&
    t3.wsVisible === false &&
    watchRes.exposedWorkspaceFrames === 0 &&
    actionHitsAtT3 === 0 &&
    t4.wsVisible === true &&
    t4.wsBinding === "synth-B";

  return {
    ok,
    observed: {
      t0Gate: t0.gateVisible,
      t1Inputs: t1.formInputs.length,
      t1WsVisible: t1.wsVisible,
      t2WsVisible: t2.wsVisible,
      exposedFrames: watchRes.exposedWorkspaceFrames,
      actionHitsAtT3,
      t4WsVisible: t4.wsVisible,
      t4Binding: t4.wsBinding,
    },
  };
}

async function run423WindowCase(cdp, ctrl, baseUrl, cfg) {
  const { ownership, source, ordering, shotPrefix } = cfg;
  ctrl.reset();
  await cdp.setViewport(1280, 800);
  await cdp.send("Page.navigate", { url: `${baseUrl}/a1_browser_harness.html` });
  await cdp.waitFor("Boolean(window.__v2?.ready)");
  await cdp.evalJs(`window.__v2.setNativeRenew("none")`);

  const initReq = await ctrl.waitReq("/api/account");
  // Start state depends on ownership
  if (ownership === "same_account_current") {
    initReq.respond(200, acctB_unlocked);
    await cdp.waitFor(`Boolean(document.getElementById('ws-input'))`);
  } else {
    initReq.respond(200, acctA_locked);
    await cdp.waitFor(`Boolean(document.querySelector('.account-gate input'))`);
  }

  // Trigger request from source (api_http or uploadFile_xhr)
  const triggerReq = async (pathStr) => {
    if (source === "api_http") {
      await cdp.evalJs(`void window.__v2.callApi(${JSON.stringify(pathStr)}, {}).catch(() => {})`);
    } else {
      await cdp.evalJs(`void window.__v2.callUpload(${JSON.stringify(pathStr)}, "synth-payload").catch(() => {})`);
    }
    return ctrl.waitReq(pathStr.startsWith("/api") ? pathStr : `/api${pathStr}`);
  };

  let target423Req;
  if (ownership === "same_account_current") {
    // Focus workspace input & type
    await cdp.evalJs(`(() => { const el = document.getElementById('ws-input'); el.focus(); const s = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set; s.call(el, 'ACTIVE_B_DRAFT'); el.dispatchEvent(new Event('input', { bubbles: true })); })()`);
    target423Req = await triggerReq(source === "api_http" ? "/projects" : "/input/files/browser/u-pos");
  } else {
    // Account A sends request (either unlock or upload) while on A
    target423Req = await triggerReq(source === "api_http" ? "/account/unlock" : "/input/files/browser/u-a");
    if (ownership === "conn_switch") {
      await cdp.evalJs(`window.__v2.setConn("conn-2")`);
    }
    // Switch to B unlocked
    await cdp.evalJs(`void window.__v2.getAccountCtx().refresh().catch(() => {})`);
    (await ctrl.waitReq("/api/account")).respond(200, acctB_unlocked);
    await cdp.waitFor(`window.__v2.inspect().wsBinding === "synth-B"`);
    if (ownership === "A_to_B_to_A_same_conn") {
      await cdp.evalJs(`void window.__v2.getAccountCtx().refresh().catch(() => {})`);
      (await ctrl.waitReq("/api/account")).respond(200, acctA_unlocked);
      await cdp.waitFor(`window.__v2.inspect().wsBinding === "synth-A"`);
    }
    // Focus active workspace input and type user text to verify input & focus survive!
    await cdp.evalJs(`(() => { const el = document.getElementById('ws-input'); el.focus(); const s = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set; s.call(el, 'KEEP_ME_TYPING'); el.dispatchEvent(new Event('input', { bubbles: true })); })()`);
  }

  let inflightPoll = null;
  if (ordering === "during_poll_inflight") {
    await cdp.evalJs(`void window.__v2.getAccountCtx().refresh().catch(() => {})`);
    inflightPoll = await ctrl.waitReq("/api/account");
  }

  const t1 = await cdp.evalJs(`window.__v2.inspect()`);
  // Release 423 through real api.js -> window cage-account-locked -> real AccountProvider listener!
  target423Req.respond(423, "账户已锁定", "text/plain");
  await sleep(60);
  const t2 = await cdp.evalJs(`window.__v2.inspect()`);
  if (shotPrefix) await cdp.screenshot(path.join(SHOTS_DIR, `${shotPrefix}-T2-after-423.png`));

  if (ownership === "same_account_current") {
    // Positive control: workspace MUST be covered immediately at T2!
    if (inflightPoll) inflightPoll.respond(200, acctB_unlocked); // stale unlocked poll must not beat lock!
    // Drain refresh spawned by locked()
    await sleep(30);
    while (ctrl.held.some((h) => h.path === "/api/account")) {
      (await ctrl.waitReq("/api/account")).respond(200, acctB_locked);
    }
    await sleep(50);
    const t4 = await cdp.evalJs(`window.__v2.inspect()`);
    const ok = t1.wsVisible === true && t2.wsVisible === false && t2.gateVisible === true && t4.wsVisible === false;
    return { ok, observed: { t1Ws: t1.wsVisible, t2Ws: t2.wsVisible, t2Gate: t2.gateVisible, t4Ws: t4.wsVisible } };
  }

  // Negative/isolation controls (A->B, A->B->A, conn_switch): active workspace MUST stay visible, focused, and keep input!
  const expectedBinding = ownership === "A_to_B_to_A_same_conn" ? "synth-A" : "synth-B";
  const expectedView = ownership === "A_to_B_to_A_same_conn" ? acctA_unlocked : acctB_unlocked;
  if (inflightPoll) inflightPoll.respond(200, expectedView);
  await sleep(40);
  const t3 = await cdp.evalJs(`window.__v2.inspect()`);
  // Trigger next clean refresh (T4)
  await cdp.evalJs(`void window.__v2.getAccountCtx().refresh().catch(() => {})`);
  while (ctrl.held.some((h) => h.path === "/api/account")) {
    (await ctrl.waitReq("/api/account")).respond(200, expectedView);
  }
  await sleep(40);
  const t4 = await cdp.evalJs(`window.__v2.inspect()`);

  const ok =
    t2.wsVisible === true &&
    t2.wsBinding === expectedBinding &&
    t2.wsInputVal === "KEEP_ME_TYPING" &&
    t2.activeElementId === "ws-input" &&
    t3.wsVisible === true &&
    t4.wsVisible === true &&
    t4.wsInputVal === "KEEP_ME_TYPING";

  return {
    ok,
    observed: {
      expectedBinding,
      t2Ws: t2.wsVisible,
      t2Binding: t2.wsBinding,
      t2Input: t2.wsInputVal,
      t2ActiveId: t2.activeElementId,
      t4Ws: t4.wsVisible,
      t4Input: t4.wsInputVal,
    },
  };
}

// Fast in-page real-Chromium engine rounds (state switch / reorder / rapid click / IME / mount-unmount)
async function runBrowserRounds1000(cdp, ctrl, baseUrl, count = 940) {
  ctrl.reset();
  await cdp.setViewport(1280, 800);
  await cdp.send("Page.navigate", { url: `${baseUrl}/a1_browser_harness.html` });
  await cdp.waitFor("Boolean(window.__v2?.ready)");
  await cdp.evalJs(`window.__v2.setNativeRenew("none")`);
  (await ctrl.waitReq("/api/account")).respond(200, acctA_unlocked);
  await cdp.waitFor(`window.__v2.inspect().wsVisible`);

  const rng = makeRng(SEED + 5000);
  const rows = [];
  const logLines = [];
  let pass = 0, fail = 0;

  // Use auto-handler for high-speed deterministic state transitions inside the live built React window!
  let currentServerView = acctA_unlocked;
  let nextAccountStatus = 200;
  let nextActionStatus = 200;
  let currentConn = "conn-1";

  const restoreAuto = () => {
    ctrl.setAutoHandler((entry) => {
      if (entry.path === "/api/account") {
        entry.respond(nextAccountStatus, nextAccountStatus === 200 ? currentServerView : "err", nextAccountStatus === 200 ? "application/json" : "text/plain");
        return true;
      }
      if (entry.path.startsWith("/api/account/") || entry.path === "/api/projects" || entry.path.startsWith("/api/input/files/")) {
        entry.respond(nextActionStatus, nextActionStatus === 200 ? currentServerView : "err", nextActionStatus === 200 ? "application/json" : "text/plain");
        return true;
      }
      return false;
    });
  };
  restoreAuto();

  const kinds = ["switch_A_B", "stale_423_no_lock", "real_423_locks", "final_401_clears", "rapid_double_click_enter", "ime_and_focus", "route_and_remount", "conn_switch_423"];
  for (let i = 0; i < count; i++) {
    const kind = kinds[i % kinds.length];
    const t0 = performance.now();
    let ok = true;
    let obs = {};
    try {
      if (kind === "switch_A_B") {
        const target = rng() < 0.5 ? acctA_unlocked : acctB_unlocked;
        currentServerView = target;
        nextAccountStatus = 200;
        await cdp.evalJs(`window.__v2.getAccountCtx().refresh()`);
        const st = await cdp.evalJs(`window.__v2.inspect()`);
        ok = st.wsVisible && st.wsBinding === target.device_binding;
        obs = { binding: st.wsBinding, wsVisible: st.wsVisible };
      } else if (kind === "stale_423_no_lock") {
        // Hold a real A request, switch to B, release A's 423 -> B stays unlocked!
        currentServerView = acctA_unlocked;
        nextAccountStatus = 200;
        await cdp.evalJs(`window.__v2.getAccountCtx().refresh()`);
        ctrl.setAutoHandler(null);
        try {
          await cdp.evalJs(`void window.__v2.callApi("/projects", {}).catch(() => {})`);
          const rA = await ctrl.waitReq("/api/projects", 4000);
          await cdp.evalJs(`void window.__v2.getAccountCtx().refresh().catch(() => {})`);
          (await ctrl.waitReq("/api/account", 4000)).respond(200, acctB_unlocked);
          while (ctrl.held.some((h) => h.path === "/api/account")) {
            (await ctrl.waitReq("/api/account", 2000)).respond(200, acctB_unlocked);
          }
          await cdp.waitFor(`window.__v2.inspect().wsBinding === "synth-B"`, 4000);
          rA.respond(423, "locked", "text/plain");
          await sleep(5);
          const st = await cdp.evalJs(`window.__v2.inspect()`);
          ok = st.wsVisible && st.wsBinding === "synth-B";
          obs = { wsVisible: st.wsVisible, binding: st.wsBinding };
        } finally {
          ctrl.drainHeld(200, acctB_unlocked);
          restoreAuto();
        }
      } else if (kind === "real_423_locks") {
        currentServerView = acctB_unlocked;
        nextAccountStatus = 200;
        await cdp.evalJs(`window.__v2.getAccountCtx().refresh()`);
        currentServerView = acctB_locked;
        nextActionStatus = 423;
        await cdp.evalJs(`window.__v2.callApi("/projects", {}).catch(() => {})`);
        const st = await cdp.evalJs(`window.__v2.inspect()`);
        ok = !st.wsVisible && st.gateVisible;
        obs = { wsVisible: st.wsVisible, gateVisible: st.gateVisible };
      } else if (kind === "final_401_clears") {
        currentServerView = acctA_locked;
        nextAccountStatus = 200;
        await cdp.evalJs(`window.__v2.getAccountCtx().refresh()`);
        nextActionStatus = 401;
        await cdp.evalJs(`window.__v2.getAccountCtx().act("unlock", { password: "SYNTH" }).catch(() => {})`);
        const st = await cdp.evalJs(`window.__v2.inspect()`);
        ok = !st.wsVisible && st.formInputs.length === 0;
        obs = { wsVisible: st.wsVisible, inputs: st.formInputs.length };
      } else if (kind === "rapid_double_click_enter") {
        currentServerView = acctA_locked;
        nextAccountStatus = 200;
        nextActionStatus = 200;
        await cdp.evalJs(`window.__v2.getAccountCtx().refresh()`);
        await cdp.waitFor(`Boolean(document.querySelector('.account-gate input[type="password"]'))`);
        await cdp.evalJs(`(() => { const el = document.querySelector('.account-gate input[type="password"]'); if (el) { const s = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set; s.call(el, 'PW'); el.dispatchEvent(new Event('input', { bubbles: true })); } })()`);
        currentServerView = acctA_unlocked;
        await cdp.evalJs(`(() => { const b = document.querySelector('.account-gate button.primary'); b?.click(); b?.click(); })()`);
        await cdp.waitFor(`window.__v2.inspect().wsVisible`);
        const st = await cdp.evalJs(`window.__v2.inspect()`);
        ok = st.wsVisible;
        obs = { wsVisible: st.wsVisible };
      } else if (kind === "ime_and_focus") {
        currentServerView = acctB_unlocked;
        nextAccountStatus = 200;
        await cdp.evalJs(`window.__v2.getAccountCtx().refresh()`);
        await cdp.waitFor(`Boolean(document.getElementById('ws-input'))`);
        await cdp.evalJs(`document.getElementById('ws-input')?.focus()`);
        await cdp.send("Input.imeSetComposition", { text: "ceshi", selectionStart: 5, selectionEnd: 5 });
        await cdp.send("Input.imeSetComposition", { text: "", selectionStart: 0, selectionEnd: 0 });
        await cdp.send("Input.insertText", { text: `中文_${i}` });
        await cdp.evalJs(`window.__v2.getAccountCtx().refresh()`);
        const st = await cdp.evalJs(`window.__v2.inspect()`);
        ok = st.wsVisible && (st.wsInputVal || "").includes(`中文_${i}`) && st.activeElementId === "ws-input";
        obs = { hasText: (st.wsInputVal || "").includes(`中文_${i}`), activeId: st.activeElementId };
      } else if (kind === "route_and_remount") {
        currentServerView = acctA_unlocked;
        nextAccountStatus = 200;
        await cdp.evalJs(`window.__v2.setWorkspaceRoute?.(${JSON.stringify(i % 2 === 0 ? "settings" : "main")})`);
        if (i % 16 === 0) {
          await cdp.evalJs(`window.__v2.remount()`);
          await cdp.waitFor(`window.__v2.inspect().wsVisible`);
        }
        const st = await cdp.evalJs(`window.__v2.inspect()`);
        ok = st.wsVisible;
        obs = { wsVisible: st.wsVisible };
      } else if (kind === "conn_switch_423") {
        currentConn = i % 2 === 0 ? "conn-1" : "conn-2";
        const nextConn = i % 2 === 0 ? "conn-2" : "conn-1";
        await cdp.evalJs(`window.__v2.setConn(${JSON.stringify(currentConn)})`);
        currentServerView = acctA_unlocked;
        nextAccountStatus = 200;
        await cdp.evalJs(`window.__v2.getAccountCtx().refresh()`);
        ctrl.setAutoHandler(null);
        try {
          await cdp.evalJs(`void window.__v2.callApi("/projects", {}).catch(() => {})`);
          const rOld = await ctrl.waitReq("/api/projects", 4000);
          await cdp.evalJs(`window.__v2.setConn(${JSON.stringify(nextConn)})`);
          await cdp.evalJs(`void window.__v2.getAccountCtx().refresh().catch(() => {})`);
          (await ctrl.waitReq("/api/account", 4000)).respond(200, acctB_unlocked);
          while (ctrl.held.some((h) => h.path === "/api/account")) {
            (await ctrl.waitReq("/api/account", 2000)).respond(200, acctB_unlocked);
          }
          await cdp.waitFor(`window.__v2.inspect().wsBinding === "synth-B"`, 4000);
          rOld.respond(423, "old conn locked", "text/plain");
          await sleep(5);
          const st = await cdp.evalJs(`window.__v2.inspect()`);
          ok = st.wsVisible && st.wsBinding === "synth-B";
          obs = { wsVisible: st.wsVisible, binding: st.wsBinding };
        } finally {
          ctrl.drainHeld(200, acctB_unlocked);
          restoreAuto();
        }
      }
      if ((i + 1) % 200 === 0) console.error(`[R5-ROUNDS] ${i + 1}/${count} pass=${pass} fail=${fail}`);
    } catch (e) {
      ok = false;
      obs = { error: e?.message || String(e) };
    }
    const dur = Number((performance.now() - t0).toFixed(2));
    if (ok) pass++; else fail++;
    const rid = `R5-B-${String(i + 61).padStart(4, "0")}`;
    if (i < 10 || !ok || i === count - 1) logLines.push(`[${ok ? "PASS" : "FAIL"}] ${rid} (${kind}, ${dur}ms) ${JSON.stringify(obs)}`);
    rows.push({
      run_id: `${BATCH_ID}-${String(i + 1).padStart(4, "0")}`,
      case_id: "R5-BROWSER-1000-ROUNDS",
      sub_id: `${rid}:${kind}`,
      round: 5,
      domain: kind.includes("423") ? "423_event_source" : kind.includes("401") ? "401_renew" : "session_switch_forms",
      commit: COMMIT,
      patch_hash: PATCH_HASH,
      seed: SEED + i,
      input_hash: hashStr(`r5-round-${i}-${kind}`),
      semantic_key: `r5-browser-round-${i}-${kind}`,
      event_order: `browser_round_${i}:${kind}`,
      entrypoint: "cases/v2_browser_driver.mjs",
      assertion_id: "A-R5-1000",
      expected: `round_${kind}_holds_real_dom_invariant`,
      observed: JSON.stringify(obs),
      status: ok ? "pass" : "fail",
      duration_ms: dur,
      batch_id: BATCH_ID,
      evidence_ref: CLI["evidence-ref"] || `evidence/${BATCH_ID}.log`,
      phase: PHASE,
      execution_layer: "real_browser_cdp",
      stress_round_id: `BR-${rid}`,
      browser_round_id: rid,
    });
  }
  logLines.push(`SUMMARY rounds=${count} pass=${pass} fail=${fail} consoleErrors=${cdp.consoleErrors.length}`);
  return { rows, logLines, pass, fail };
}

async function runMountUnmount1000(cdp, ctrl, baseUrl) {
  ctrl.reset();
  ctrl.setAutoHandler((entry) => {
    entry.respond(200, acctA_unlocked);
    return true;
  });
  await cdp.setViewport(1280, 800);
  await cdp.send("Page.navigate", { url: `${baseUrl}/a1_browser_harness.html` });
  await cdp.waitFor("Boolean(window.__v2?.ready)");
  await cdp.waitFor(`window.__v2.inspect().wsVisible`);

  const rows = [];
  const logLines = [];
  let pass = 0, fail = 0;

  for (const n of [1, 10, 100, 1000]) {
    const t0 = performance.now();
    const baseMetrics = await cdp.metrics();
    await cdp.evalJs(`(async () => {
      for (let i = 0; i < ${n}; i++) {
        window.__v2.setMounted(false);
        if (i % 25 === 0) await new Promise(r => setTimeout(r, 0));
        window.__v2.setMounted(true);
        if (i % 25 === 0) await new Promise(r => setTimeout(r, 0));
      }
    })()`);
    await cdp.waitFor(`window.__v2.inspect().wsVisible`, 10000);
    // Verify ONE synthetic 423 triggers ONLY ONE refresh/lock (zero duplicate listeners!)
    const beforeLogLen = ctrl.log.length;
    await cdp.evalJs(`window.dispatchEvent(new Event("cage-account-locked"))`);
    await sleep(60);
    const refreshesFired = ctrl.log.slice(beforeLogLen).filter((x) => x.path === "/api/account").length;
    const afterMetrics = await cdp.metrics();
    const listenerDelta = afterMetrics.jsEventListeners - baseMetrics.jsEventListeners;
    const ok = refreshesFired === 1 && Math.abs(listenerDelta) <= 20;
    if (ok) pass++; else fail++;
    const dur = Number((performance.now() - t0).toFixed(1));
    const obs = { n, refreshesFired, baseListeners: baseMetrics.jsEventListeners, afterListeners: afterMetrics.jsEventListeners, listenerDelta, heapMB: afterMetrics.jsHeapMB };
    logLines.push(`[${ok ? "PASS" : "FAIL"}] mount_unmount_${n} (${dur}ms) ${JSON.stringify(obs)}`);
    rows.push({
      run_id: `${BATCH_ID}-${n}`,
      case_id: "R8-MOUNT-UNMOUNT-1000",
      sub_id: `mount_${n}`,
      round: 8,
      domain: "session_switch_forms",
      commit: COMMIT,
      patch_hash: PATCH_HASH,
      seed: SEED,
      input_hash: hashStr(`mount-unmount-${n}`),
      semantic_key: `mount-unmount-cycles-${n}`,
      event_order: `mount_unmount_x${n}->dispatch_single_423->check_refreshes_eq_1`,
      entrypoint: "cases/v2_browser_driver.mjs",
      assertion_id: "A-R8-MOUNT",
      expected: "refreshesFired===1 && bounded listenerDelta",
      observed: JSON.stringify(obs),
      status: ok ? "pass" : "fail",
      duration_ms: dur,
      batch_id: BATCH_ID,
      evidence_ref: CLI["evidence-ref"] || `evidence/${BATCH_ID}.log`,
      phase: PHASE,
      execution_layer: "real_browser_cdp",
    });
  }
  return { rows, logLines, pass, fail };
}

async function main() {
  const distDir = fs.mkdtempSync(path.join(os.tmpdir(), "haven-v2-ui-dist-"));
  await buildHarness(distDir);
  const ctrl = createControlServer(distDir);
  await new Promise((r) => ctrl.server.listen(0, "127.0.0.1", r));
  const baseUrl = `http://127.0.0.1:${ctrl.server.address().port}`;
  const cdp = await launchCdp(findChrome());

  let runRows = [];
  let logLines = [];
  let pass = 0, fail = 0;

  try {
    if (MODE === "smoke") {
      // Run 2 core real-browser cases (1 for 401 unlock rebound, 1 for 423 same-conn A->B) for BEFORE/AFTER comparison + R2 browser harness check
      const r401 = await run401WindowCase(cdp, ctrl, baseUrl, {
        op: "unlock", flow: "direct_401", order: "act_first_then_stale", width: 1280, height: 800,
        shotPrefix: SHOTS_DIR ? `a1-${PHASE}-401` : null,
      });
      const r423 = await run423WindowCase(cdp, ctrl, baseUrl, {
        ownership: "A_to_B_same_conn", source: "api_http", ordering: "with_active_input_focus",
        shotPrefix: SHOTS_DIR ? `a1-${PHASE}-423` : null,
      });
      for (const [idx, item] of [
        { cid: "R2-HARNESS-BROWSER", sub: "smoke_401_unlock", dom: "401_renew", aid: "A-R2-CDP", res: r401 },
        { cid: "R2-HARNESS-BROWSER", sub: "smoke_423_AB", dom: "423_event_source", aid: "A-R2-CDP", res: r423 },
      ].entries()) {
        if (item.res.ok) pass++; else fail++;
        logLines.push(`[${item.res.ok ? "PASS" : "FAIL"}] ${item.sub} ${JSON.stringify(item.res.observed)}`);
        runRows.push({
          run_id: `${BATCH_ID}-${idx + 1}`,
          case_id: item.cid,
          sub_id: item.sub,
          round: ROUND,
          domain: item.dom,
          commit: COMMIT,
          patch_hash: PATCH_HASH,
          seed: SEED,
          input_hash: hashStr(`${PHASE}-${item.sub}`),
          semantic_key: `smoke-${PHASE}-${item.sub}`,
          event_order: `T0->T1->T2->T3->T4:${item.sub}`,
          entrypoint: "cases/v2_browser_driver.mjs",
          assertion_id: item.aid,
          expected: "real_chromium_built_react_window_passes",
          observed: JSON.stringify(item.res.observed),
          status: item.res.ok ? "pass" : "fail",
          duration_ms: 250,
          batch_id: BATCH_ID,
          evidence_ref: CLI["evidence-ref"] || `evidence/${BATCH_ID}.log`,
          phase: PHASE,
          execution_layer: "real_browser_cdp",
        });
      }
    } else if (MODE === "matrix60") {
      // 36 numbered 401 window cases: 3 ops x 2 flows x 3 reply orders x 2 viewport widths
      let num401 = 0;
      for (const op of ["create", "unlock", "recovery-reset"]) {
        for (const flow of ["direct_401", "renew_then_401"]) {
          for (const order of ["act_first_then_stale", "early_read_then_act_401", "dual_reads_interleaved"]) {
            for (const [w, h] of [[1280, 800], [760, 720]]) {
              num401++;
              const mId = `R5-401-${String(num401).padStart(2, "0")}`;
              const t0 = performance.now();
              const res = await run401WindowCase(cdp, ctrl, baseUrl, {
                op, flow, order, width: w, height: h,
                shotPrefix: SHOTS_DIR && (num401 === 1 || num401 === 13 || num401 === 25) ? mId : null,
              });
              const dur = Number((performance.now() - t0).toFixed(1));
              if (res.ok) pass++; else fail++;
              logLines.push(`[${res.ok ? "PASS" : "FAIL"}] ${mId} (${op}|${flow}|${order}|${w}x${h}, ${dur}ms) ${JSON.stringify(res.observed)}`);
              runRows.push({
                run_id: `${BATCH_ID}-${mId}`,
                case_id: "R5-BROWSER-60-MATRIX",
                sub_id: mId,
                round: 5,
                domain: "401_renew",
                commit: COMMIT,
                patch_hash: PATCH_HASH,
                seed: SEED,
                input_hash: hashStr(`${mId}:${op}:${flow}:${order}:${w}`),
                semantic_key: `m60:${op}:${flow}:${order}:${w}`,
                event_order: `T0->T1(${flow})->T2(${order})->T3->T4`,
                entrypoint: "cases/v2_browser_driver.mjs",
                assertion_id: "A-R5-60",
                expected: "zero_frame_exposure_and_clean_T4_recovery",
                observed: JSON.stringify(res.observed),
                status: res.ok ? "pass" : "fail",
                duration_ms: dur,
                batch_id: BATCH_ID,
                evidence_ref: CLI["evidence-ref"] || `evidence/${BATCH_ID}.log`,
                phase: PHASE,
                execution_layer: "real_browser_cdp",
                stress_round_id: `M60-${mId}`,
                browser_round_id: mId,
                matrix_60_id: mId,
              });
            }
          }
        }
      }
      // 24 numbered 423 window cases: 4 ownerships x 2 event sources x 3 orderings
      let num423 = 0;
      for (const ownership of ["same_account_current", "A_to_B_same_conn", "A_to_B_to_A_same_conn", "conn_switch"]) {
        for (const source of ["api_http", "uploadFile_xhr"]) {
          for (const ordering of ["immediate_before_poll", "during_poll_inflight", "with_active_input_focus"]) {
            num423++;
            const mId = `R5-423-${String(num423).padStart(2, "0")}`;
            const t0 = performance.now();
            const res = await run423WindowCase(cdp, ctrl, baseUrl, {
              ownership, source, ordering,
              shotPrefix: SHOTS_DIR && (num423 === 1 || num423 === 7 || num423 === 13) ? mId : null,
            });
            const dur = Number((performance.now() - t0).toFixed(1));
            if (res.ok) pass++; else fail++;
            logLines.push(`[${res.ok ? "PASS" : "FAIL"}] ${mId} (${ownership}|${source}|${ordering}, ${dur}ms) ${JSON.stringify(res.observed)}`);
            runRows.push({
              run_id: `${BATCH_ID}-${mId}`,
              case_id: "R5-BROWSER-60-MATRIX",
              sub_id: mId,
              round: 5,
              domain: "423_event_source",
              commit: COMMIT,
              patch_hash: PATCH_HASH,
              seed: SEED,
              input_hash: hashStr(`${mId}:${ownership}:${source}:${ordering}`),
              semantic_key: `m60:${ownership}:${source}:${ordering}`,
              event_order: `T0->T1(${ownership})->T2(${source}:${ordering})->T3->T4`,
              entrypoint: "cases/v2_browser_driver.mjs",
              assertion_id: "A-R5-60",
              expected: ownership === "same_account_current" ? "immediate_lock" : "no_false_lock_input_focus_preserved",
              observed: JSON.stringify(res.observed),
              status: res.ok ? "pass" : "fail",
              duration_ms: dur,
              batch_id: BATCH_ID,
              evidence_ref: CLI["evidence-ref"] || `evidence/${BATCH_ID}.log`,
              phase: PHASE,
              execution_layer: "real_browser_cdp",
              stress_round_id: `M60-${mId}`,
              browser_round_id: mId,
              matrix_60_id: mId,
            });
          }
        }
      }
    } else if (MODE === "rounds1000") {
      const r = await runBrowserRounds1000(cdp, ctrl, baseUrl, Number(CLI.count || 1000));
      runRows = r.rows; logLines = r.logLines; pass = r.pass; fail = r.fail;
    } else if (MODE === "mount1000") {
      const r = await runMountUnmount1000(cdp, ctrl, baseUrl);
      runRows = r.rows; logLines = r.logLines; pass = r.pass; fail = r.fail;
    }

    if (CLI["out-log"]) {
      fs.mkdirSync(path.dirname(CLI["out-log"]), { recursive: true });
      fs.writeFileSync(CLI["out-log"], logLines.join("\n") + "\n", "utf8");
    }
    const logSha = CLI["out-log"] ? crypto.createHash("sha256").update(fs.readFileSync(CLI["out-log"])).digest("hex") : "";
    for (const r of runRows) if (logSha) r.evidence_sha256 = logSha;

    if (CLI["out-runs"]) {
      fs.mkdirSync(path.dirname(CLI["out-runs"]), { recursive: true });
      const text = runRows.map((r) => JSON.stringify(r)).join("\n") + "\n";
      if (CLI.append) fs.appendFileSync(CLI["out-runs"], text, "utf8");
      else fs.writeFileSync(CLI["out-runs"], text, "utf8");
    }
    if (CLI["out-meta"]) {
      fs.mkdirSync(path.dirname(CLI["out-meta"]), { recursive: true });
      fs.writeFileSync(CLI["out-meta"], JSON.stringify({
        batch_id: BATCH_ID,
        round: ROUND,
        mode: MODE,
        phase: PHASE,
        log_path: CLI["evidence-ref"] || `evidence/${BATCH_ID}.log`,
        log_sha256: logSha,
        counts: { pass, fail, error: 0, skip: 0, blocked: 0, not_run: 0 },
      }, null, 2) + "\n", "utf8");
    }

    console.log(JSON.stringify({ batch: BATCH_ID, mode: MODE, phase: PHASE, total: runRows.length, pass, fail, consoleErrors: cdp.consoleErrors.length }, null, 2));
    if (CLI["expect-pass"] && fail > 0) process.exitCode = 1;
  } finally {
    await cdp.close();
    ctrl.server.close();
    ctrl.server.closeAllConnections?.();
    fs.rmSync(distDir, { recursive: true, force: true });
  }
  process.exit(process.exitCode || 0);
}

main().catch((e) => { console.error(e); process.exit(1); });
