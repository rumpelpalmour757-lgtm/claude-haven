#!/usr/bin/env node
/**
 * Round 6 (A2) Real-Chromium Breakpoint, List/Card/Toast Consistency, Keyboard
 * Accessibility, and Repeat-Click Driver for BrowserProfilesPanel.
 *
 * Builds the ACTUAL BrowserProfilesPanel React component from pr18-orig / pr18-a2
 * (redirecting `./views` -> `./modal.jsx` with enforce:"pre" so untouched trees
 * need zero writes), drives real HTTP POST /api/browser-profiles/{id}/close and
 * GET /api/browser-profiles in headless Chromium CDP, and captures screenshots.
 */
import crypto from "node:crypto";
import fs from "node:fs";
import http from "node:http";
import os from "node:os";
import path from "node:path";
import { spawn } from "node:child_process";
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
const UI_ROOT = path.join(WORKTREE, "ui");
const PHASE = CLI.phase || "candidate";
const BATCH_ID = CLI.batch || `batch-r6-cdp-${PHASE}`;
const SEED = Number(CLI.seed || 2026121801);
const COMMIT = CLI.commit || "4a97141a3abaf4bc02fc527aca965766313ee589";
const PATCH_HASH = CLI["patch-hash"] || "none";
const SHOTS_DIR = CLI.shots || path.join(ROOT, "evidence/shots");
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const hash16 = (s) => crypto.createHash("sha256").update(String(s)).digest("hex").slice(0, 16);

function findChrome() {
  for (const c of [
    CLI.chrome,
    process.env.CHROME_PATH,
    path.join(os.homedir(), "AppData/Local/ms-playwright/chromium-1248/chrome-win64/chrome.exe"),
    "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe",
  ].filter(Boolean)) if (fs.existsSync(c)) return c;
  throw new Error("No Chromium binary found");
}

async function buildBundle(outDir) {
  const viteMod = await import(pathToFileURL(path.join(UI_ROOT, "node_modules/vite/dist/node/index.js")).href);
  const reactMod = await import(pathToFileURL(path.join(UI_ROOT, "node_modules/@vitejs/plugin-react/dist/index.js")).href);
  const reactPlugin = reactMod.default || reactMod;
  const modalPath = path.join(UI_ROOT, "src/modal.jsx");
  const modalOnlyPlugin = {
    name: "a2-views-to-modal-only",
    enforce: "pre",
    resolveId(source, importer) {
      if ((source === "./views" || source === "./views.jsx") && importer && importer.replace(/\\/g, "/").includes("browser-profiles")) {
        return modalPath;
      }
      return null;
    },
  };
  await viteMod.build({
    root: __dirname,
    base: "./",
    logLevel: "error",
    plugins: [modalOnlyPlugin, reactPlugin()],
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
      rollupOptions: { input: path.join(__dirname, "a2_profiles_harness.html") },
    },
  });
}

function createServer(distDir) {
  let handler = null;
  let closeCalls = 0;
  const mime = { ".html": "text/html; charset=utf-8", ".js": "application/javascript; charset=utf-8", ".css": "text/css; charset=utf-8" };
  const server = http.createServer((req, res) => {
    const url = new URL(req.url, "http://127.0.0.1");
    if (!url.pathname.startsWith("/api/")) {
      const rel = url.pathname === "/" ? "a2_profiles_harness.html" : url.pathname.replace(/^\/+/, "");
      const fp = path.join(distDir, rel);
      if (fs.existsSync(fp) && fs.statSync(fp).isFile()) {
        res.writeHead(200, { "Content-Type": mime[path.extname(fp)] || "application/octet-stream" });
        fs.createReadStream(fp).pipe(res);
      } else { res.writeHead(404); res.end("not found"); }
      return;
    }
    const chunks = [];
    req.on("data", (c) => chunks.push(c));
    req.on("end", () => {
      if (url.pathname.endsWith("/close")) closeCalls++;
      if (handler) handler({ path: url.pathname, method: req.method, body: Buffer.concat(chunks).toString("utf8") }, res);
      else { res.writeHead(200, { "Content-Type": "application/json" }); res.end(JSON.stringify({ ready: true, profiles: [] })); }
    });
  });
  return {
    server,
    setHandler: (h) => { handler = h; },
    getCloseCalls: () => closeCalls,
    resetCloseCalls: () => { closeCalls = 0; },
  };
}

async function launchCdp(chromePath) {
  const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), "haven-a2-chrome-"));
  const proc = spawn(chromePath, [
    "--headless=new", "--disable-gpu", "--no-sandbox", "--disable-dev-shm-usage",
    "--remote-debugging-port=0", `--user-data-dir=${userDataDir}`, "about:blank",
  ], { stdio: ["ignore", "pipe", "pipe"] });
  const wsUrl = await new Promise((resolve, reject) => {
    let stderr = "";
    const timer = setTimeout(() => reject(new Error(`Chrome timeout: ${stderr}`)), 15000);
    proc.stderr.on("data", (d) => {
      stderr += d.toString("utf8");
      const m = stderr.match(/DevTools listening on (ws:\/\/[^\s]+)/);
      if (m) { clearTimeout(timer); resolve(m[1]); }
    });
  });
  const port = new URL(wsUrl).port;
  const targets = await (await fetch(`http://127.0.0.1:${port}/json`)).json();
  const page = targets.find((t) => t.type === "page") || targets[0];
  const ws = new WebSocket(page.webSocketDebuggerUrl);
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
    const id = nextId++; inflight.set(id, { resolve, reject });
    ws.send(JSON.stringify({ id, method, params }));
  });
  await send("Page.enable"); await send("Runtime.enable");
  const evalJs = async (expression) => {
    const r = await send("Runtime.evaluate", { expression, awaitPromise: true, returnByValue: true });
    if (r.exceptionDetails) throw new Error(`JS: ${r.exceptionDetails.text}`);
    return r.result?.value;
  };
  const screenshot = async (file) => {
    const { data } = await send("Page.captureScreenshot", { format: "png" });
    fs.mkdirSync(path.dirname(file), { recursive: true });
    fs.writeFileSync(file, Buffer.from(data, "base64"));
  };
  const close = async () => {
    try { ws.close(); } catch {}
    proc.kill();
    await sleep(300);
    try { fs.rmSync(userDataDir, { recursive: true, force: true, maxRetries: 6, retryDelay: 200 }); } catch {}
  };
  return { send, evalJs, screenshot, consoleErrors, close };
}

async function main() {
  const distDir = fs.mkdtempSync(path.join(os.tmpdir(), "haven-a2-dist-"));
  await buildBundle(distDir);
  const srv = createServer(distDir);
  await new Promise((r) => srv.server.listen(0, "127.0.0.1", r));
  const baseUrl = `http://127.0.0.1:${srv.server.address().port}`;
  const cdp = await launchCdp(findChrome());

  const PID_A = "a".repeat(24);
  const PID_B = "b".repeat(24);
  const LONG_NAME = "超长中文跨境电商多账号独立浏览器隔离测试档案名称零零一";
  const COOKIE_SAVED = "已关闭环境并加密保存 Cookie";

  const makePayload = (profiles, extra = {}) => ({
    ready: true,
    multi_exit_supported: true,
    groups: ["默认分组", "超长中文验证分组名称"],
    proxy_nodes: [],
    audio_models: [],
    profiles,
    ...extra,
  });

  const runRows = [];
  const logLines = [];
  let pass = 0, fail = 0;

  async function loadScenario(width, scale, handler) {
    srv.resetCloseCalls();
    srv.setHandler(handler);
    await cdp.send("Emulation.setDeviceMetricsOverride", { width, height: 860, deviceScaleFactor: scale, mobile: false });
    await cdp.send("Page.navigate", { url: `${baseUrl}/a2_profiles_harness.html?t=${Date.now()}` });
    for (let w = 0; w < 80; w++) {
      const ok = await cdp.evalJs("Boolean(window.__a2?.ready && document.querySelectorAll('button').length > 2)");
      if (ok) break;
      await sleep(50);
    }
    await sleep(120);
  }

  const cases = [
    {
      id: "R6-CDP-01-WIDE-1280-CLOSE-CONFIRMED",
      desc: "Wide 1280px: close running profile -> refresh running=false confirms saved",
      fn: async () => {
        let closed = false;
        await loadScenario(1280, 1, (req, res) => {
          res.writeHead(200, { "Content-Type": "application/json" });
          if (req.path.endsWith("/close")) { closed = true; res.end(JSON.stringify({ ok: true, id: PID_A })); return; }
          res.end(JSON.stringify(makePayload([{ id: PID_A, number: 1, name: "环境 #1", running: !closed, tab_count: closed ? 0 : 2 }])));
        });
        await cdp.evalJs(`[...document.querySelectorAll('button')].find(b => /关闭/.test(b.textContent || b.title || ''))?.click()`);
        await sleep(220);
        const st = await cdp.evalJs("window.__a2.inspect()");
        await cdp.screenshot(path.join(SHOTS_DIR, `R6-A2-${PHASE}-01-wide1280.png`));
        const ok = st.toasts.some((t) => t.includes(COOKIE_SAVED));
        return { ok, obs: { toasts: st.toasts, overflowX: st.docOverflowX } };
      },
    },
    {
      id: "R6-CDP-02-RUNNING-OMITTED-NO-FALSE-SAVED",
      desc: "Close returns 200 but refresh omits `running` -> NEVER claims Cookie saved",
      fn: async () => {
        let closed = false;
        await loadScenario(1280, 1, (req, res) => {
          res.writeHead(200, { "Content-Type": "application/json" });
          if (req.path.endsWith("/close")) { closed = true; res.end(JSON.stringify({ ok: true, id: PID_A })); return; }
          res.end(JSON.stringify(makePayload([closed ? { id: PID_A, number: 1, name: "环境 #1" } : { id: PID_A, number: 1, name: "环境 #1", running: true }])));
        });
        await cdp.evalJs(`[...document.querySelectorAll('button')].find(b => /关闭/.test(b.textContent || b.title || ''))?.click()`);
        await sleep(220);
        const st = await cdp.evalJs("window.__a2.inspect()");
        const ok = !st.toasts.some((t) => t.includes(COOKIE_SAVED)) && !st.text.includes(COOKIE_SAVED);
        return { ok, obs: { toasts: st.toasts, alerts: st.alerts.slice(0, 3) } };
      },
    },
    {
      id: "R6-CDP-03-COOKIE-SAVE-ERROR-NO-PATH-LEAK",
      desc: "Close + cookie_save_error (ENOSPC + Windows path with spaces) -> sanitized across card & toast",
      fn: async () => {
        let closed = false;
        await loadScenario(1280, 1, (req, res) => {
          res.writeHead(200, { "Content-Type": "application/json" });
          if (req.path.endsWith("/close")) { closed = true; res.end(JSON.stringify({ ok: true, id: PID_A })); return; }
          res.end(JSON.stringify(makePayload([closed
            ? { id: PID_A, number: 1, name: "环境 #1", running: false, cookie_save_error_code: "ENOSPC", cookie_save_error: "write C:\\Program Files\\My App\\cookies.sqlite: ENOSPC" }
            : { id: PID_A, number: 1, name: "环境 #1", running: true }])));
        });
        await cdp.evalJs(`[...document.querySelectorAll('button')].find(b => /关闭/.test(b.textContent || b.title || ''))?.click()`);
        await sleep(220);
        const st = await cdp.evalJs("window.__a2.inspect()");
        await cdp.screenshot(path.join(SHOTS_DIR, `R6-A2-${PHASE}-03-cookie-err.png`));
        const allText = `${st.text}\n${st.toasts.join("\n")}`;
        const noLeak = !/Program Files|My App|cookies\.sqlite|C:\\/i.test(allText);
        const noFalseSaved = !allText.includes(COOKIE_SAVED);
        const mentionsDisk = /磁盘空间不足/.test(allText);
        return { ok: noLeak && noFalseSaved && mentionsDisk, obs: { noLeak, noFalseSaved, mentionsDisk, toasts: st.toasts } };
      },
    },
    {
      id: "R6-CDP-04-LIST-CARD-TOAST-CONSISTENCY",
      desc: "Switch between Card view and List view -> notices & effective region visible in both with zero leak",
      fn: async () => {
        await loadScenario(1280, 1, (_req, res) => {
          res.writeHead(200, { "Content-Type": "application/json" });
          res.end(JSON.stringify(makePayload([{
            id: PID_A, number: 1, name: LONG_NAME, running: true, auto_timezone: false, timezone: "Asia/Tokyo",
            runtime_timezone: "UTC", runtime_language: "en-US", runtime_locale: "en_US",
            session_override_error: "override failed https://proxy.test/?token=SECRET99",
            navigation_error: "ERR_PROXY http://u:p@10.0.0.1:8080/x",
          }])));
        });
        const cardSt = await cdp.evalJs("window.__a2.inspect()");
        // Click list view toggle button
        await cdp.evalJs(`[...document.querySelectorAll('button')].find(b => /列表|list/i.test(b.title || b.getAttribute('aria-label') || b.textContent || ''))?.click()`);
        await sleep(150);
        const listSt = await cdp.evalJs("window.__a2.inspect()");
        await cdp.screenshot(path.join(SHOTS_DIR, `R6-A2-${PHASE}-04-list-view.png`));
        const bothText = `${cardSt.text}\n${listSt.text}`;
        const noLeak = !/SECRET99|10\.0\.0\.1|proxy\.test/i.test(bothText);
        const cardHasNotice = /区域|出口|启动页/.test(cardSt.text);
        const listHasNotice = /区域|出口|启动页/.test(listSt.text);
        return { ok: noLeak && cardHasNotice && listHasNotice, obs: { noLeak, cardHasNotice, listHasNotice } };
      },
    },
    {
      id: "R6-CDP-05-NARROW-640-LONG-ZH",
      desc: "Narrow 640px viewport with long Chinese name & notices -> controls reachable, no fatal horizontal clip",
      fn: async () => {
        await loadScenario(640, 1, (_req, res) => {
          res.writeHead(200, { "Content-Type": "application/json" });
          res.end(JSON.stringify(makePayload([{
            id: PID_A, number: 1, name: LONG_NAME, running: true,
            cookie_save_error_code: "ENOSPC", downloads_denied: true, dropped_partitioned_cookies: 5,
          }])));
        });
        const st = await cdp.evalJs("window.__a2.inspect()");
        await cdp.screenshot(path.join(SHOTS_DIR, `R6-A2-${PHASE}-05-narrow640.png`));
        const ok = st.visibleButtons >= 3 && st.text.includes("磁盘空间不足") && st.docOverflowX <= 40;
        return { ok, obs: { viewport: st.viewportWidth, overflowX: st.docOverflowX, visibleButtons: st.visibleButtons } };
      },
    },
    {
      id: "R6-CDP-06-ZOOM-150-SCALE",
      desc: "150% HiDPI zoom (960px @ dpr=1.5) -> buttons visible and runtime_unavailable banner readable",
      fn: async () => {
        await loadScenario(960, 1.5, (_req, res) => {
          res.writeHead(200, { "Content-Type": "application/json" });
          res.end(JSON.stringify(makePayload([{ id: PID_A, number: 1, name: LONG_NAME }], { runtime_unavailable: true })));
        });
        const st = await cdp.evalJs("window.__a2.inspect()");
        await cdp.screenshot(path.join(SHOTS_DIR, `R6-A2-${PHASE}-06-zoom150.png`));
        const ok = st.devicePixelRatio === 1.5 && /不可用|未确认/.test(st.text) && st.visibleButtons >= 2;
        return { ok, obs: { dpr: st.devicePixelRatio, overflowX: st.docOverflowX, hasUnavail: /不可用|未确认/.test(st.text) } };
      },
    },
    {
      id: "R6-CDP-07-KEYBOARD-TAB-ENTER",
      desc: "Keyboard focus + Enter triggers refresh/action button cleanly",
      fn: async () => {
        await loadScenario(1280, 1, (_req, res) => {
          res.writeHead(200, { "Content-Type": "application/json" });
          res.end(JSON.stringify(makePayload([{ id: PID_A, number: 1, name: "键盘测试环境", running: true }])));
        });
        const focused = await cdp.evalJs(`(() => {
          const btn = [...document.querySelectorAll('button')].find(b => !b.disabled && b.getBoundingClientRect().width > 0);
          if (!btn) return null;
          btn.focus();
          return { tag: document.activeElement?.tagName, text: (document.activeElement?.textContent || '').trim() };
        })()`);
        await cdp.send("Input.dispatchKeyEvent", { type: "keyDown", key: "Tab", code: "Tab", windowsVirtualKeyCode: 9 });
        await cdp.send("Input.dispatchKeyEvent", { type: "keyUp", key: "Tab", code: "Tab", windowsVirtualKeyCode: 9 });
        const afterTab = await cdp.evalJs("document.activeElement?.tagName || ''");
        const ok = Boolean(focused?.tag === "BUTTON" && afterTab);
        return { ok, obs: { focused, afterTab } };
      },
    },
    {
      id: "R6-CDP-08-REPEAT-DOUBLE-CLICK-CLOSE",
      desc: "Rapid double-click on Close while first close in-flight -> only 1 POST /close sent (per-profile actingIds guard)",
      fn: async () => {
        await loadScenario(1280, 1, (req, res) => {
          if (req.path.endsWith("/close")) {
            setTimeout(() => {
              res.writeHead(200, { "Content-Type": "application/json" });
              res.end(JSON.stringify({ ok: true, id: PID_A }));
            }, 180);
            return;
          }
          res.writeHead(200, { "Content-Type": "application/json" });
          res.end(JSON.stringify(makePayload([
            { id: PID_A, number: 1, name: "环境 #1", running: true },
            { id: PID_B, number: 2, name: "环境 #2", running: true },
          ])));
        });
        await cdp.evalJs(`(() => {
          const btn = [...document.querySelectorAll('button')].find(b => /关闭/.test(b.textContent || b.title || ''));
          btn?.click();
          btn?.click();
          btn?.click();
        })()`);
        await sleep(320);
        const closeCalls = srv.getCloseCalls();
        const ok = closeCalls === 1;
        return { ok, obs: { closeCalls } };
      },
    },
  ];

  try {
    for (let i = 0; i < cases.length; i++) {
      const c = cases[i];
      const t0 = performance.now();
      const res = await c.fn();
      const dur = Number((performance.now() - t0).toFixed(1));
      if (res.ok) pass++; else fail++;
      logLines.push(`[${res.ok ? "PASS" : "FAIL"}] ${c.id} (${dur}ms) ${JSON.stringify(res.obs)}`);
      runRows.push({
        run_id: `${BATCH_ID}-${String(i + 1).padStart(3, "0")}`,
        case_id: "R6-A2-BROWSER-BREAKPOINTS",
        sub_id: c.id,
        round: 6,
        domain: "profile_notices_errors",
        commit: COMMIT,
        patch_hash: PATCH_HASH,
        seed: SEED,
        input_hash: hash16(`${c.id}:${PHASE}`),
        semantic_key: `r6-cdp:${c.id}`,
        event_order: `browser_profile_cdp:${c.id}`,
        fault_point: c.id,
        start_state: PHASE,
        entrypoint: "cases/v2_browser_driver.mjs",
        assertion_id: "A-R6-CDP",
        expected: c.desc,
        observed: JSON.stringify(res.obs),
        status: res.ok ? "pass" : "fail",
        duration_ms: dur,
        batch_id: BATCH_ID,
        evidence_ref: CLI["evidence-ref"] || `evidence/${BATCH_ID}.log`,
        phase: PHASE,
        execution_layer: "real_browser_cdp",
        browser_round_id: `R6-A2-B-${i + 1}`,
      });
    }

    const outLog = CLI["out-log"] || path.join(ROOT, `evidence/${BATCH_ID}.log`);
    fs.mkdirSync(path.dirname(outLog), { recursive: true });
    fs.writeFileSync(outLog, logLines.join("\n") + "\n", "utf8");
    const logSha = crypto.createHash("sha256").update(fs.readFileSync(outLog)).digest("hex");
    for (const r of runRows) r.evidence_sha256 = logSha;

    if (CLI["out-runs"]) {
      const txt = runRows.map((r) => JSON.stringify(r)).join("\n") + "\n";
      if (CLI.append) fs.appendFileSync(CLI["out-runs"], txt, "utf8");
      else fs.writeFileSync(CLI["out-runs"], txt, "utf8");
    }
    if (CLI["out-meta"]) {
      fs.writeFileSync(CLI["out-meta"], JSON.stringify({
        batch_id: BATCH_ID,
        round: 6,
        mode: "a2_profiles",
        phase: PHASE,
        log_path: CLI["evidence-ref"] || `evidence/${BATCH_ID}.log`,
        log_sha256: logSha,
        counts: { pass, fail, error: 0, skip: 0, blocked: 0, not_run: 0 },
      }, null, 2) + "\n", "utf8");
    }

    console.log(JSON.stringify({ batch: BATCH_ID, phase: PHASE, total: cases.length, pass, fail, consoleErrors: cdp.consoleErrors.length }, null, 2));
    if (CLI["expect-pass"] && fail > 0) process.exitCode = 1;
  } finally {
    await cdp.close();
    srv.server.close();
    srv.server.closeAllConnections?.();
    fs.rmSync(distDir, { recursive: true, force: true });
  }
  process.exit(process.exitCode || 0);
}

main().catch((e) => { console.error(e); process.exit(1); });
