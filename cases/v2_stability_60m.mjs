#!/usr/bin/env node
/**
 * Round 8: 60-Minute Continuous Real-Chromium Stability & Resource Recovery Runner.
 *
 * Drives the ACTUALLY BUILT React UI (AccountProvider + AccountGate + api.js +
 * BrowserProfilesPanel/notices + modal open/cancel/destroy/reopen) inside real
 * Chromium (CDP) continuously for `--duration-sec` (default 3600s = 60 min),
 * EXCLUDING separate warmup (30s) and post-run idle GC cooldown (30s).
 *
 * Samples every 30s (>= 120 samples for 60 min), aggregates into 5-minute
 * windows reporting: JS heap MB, active event listeners, active JS timers,
 * in-flight requests, DOM nodes & detached-node proxy, request count, P50 & P95
 * latency, and explicitly documents observation proxies & blind spots.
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
const DURATION_SEC = Number(CLI["duration-sec"] || 3600);
const WARMUP_SEC = Number(CLI["warmup-sec"] || 30);
const COOLDOWN_SEC = Number(CLI["cooldown-sec"] || 30);
const SAMPLE_SEC = Number(CLI["sample-sec"] || 30);
const WORKTREE = path.resolve(CLI.worktree || path.join(ROOT, "worktrees/pr19-a1"));
const UI_ROOT = path.join(WORKTREE, "ui");
const BATCH_ID = CLI.batch || "batch-r8-stability-60m";
const COMMIT = CLI.commit || "0a9f2a3d609cd27f724a75d500eb4ce5c84e4707";
const PATCH_HASH = CLI["patch-hash"] || "none";
const SEED = Number(CLI.seed || 2026121801);
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const hashStr = (s) => crypto.createHash("sha256").update(String(s)).digest("hex").slice(0, 16);

function percentile(arr, p) {
  if (!arr.length) return 0;
  const s = [...arr].sort((a, b) => a - b);
  const idx = Math.min(s.length - 1, Math.floor((p / 100) * s.length));
  return Number(s[idx].toFixed(2));
}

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
      rollupOptions: { input: path.join(__dirname, "a1_browser_harness.html") },
    },
  });
}

function createServer(distDir) {
  let inflight = 0;
  let totalRequests = 0;
  let windowRequests = 0;
  const latencies = [];
  let accountState = { exists: true, unlocked: true, device_binding: "synth-A", username: "synth-A", recovery_ready: true };
  let nextActionStatus = 200;

  const mime = { ".html": "text/html; charset=utf-8", ".js": "application/javascript; charset=utf-8", ".css": "text/css; charset=utf-8", ".png": "image/png" };
  const server = http.createServer((req, res) => {
    const t0 = performance.now();
    const url = new URL(req.url, "http://127.0.0.1");
    if (!url.pathname.startsWith("/api/")) {
      const rel = url.pathname === "/" ? "a1_browser_harness.html" : url.pathname.replace(/^\/+/, "");
      const fp = path.join(distDir, rel);
      if (fs.existsSync(fp) && fs.statSync(fp).isFile()) {
        res.writeHead(200, { "Content-Type": mime[path.extname(fp)] || "application/octet-stream" });
        fs.createReadStream(fp).pipe(res);
      } else { res.writeHead(404); res.end("not found"); }
      return;
    }
    inflight++;
    totalRequests++;
    windowRequests++;
    const finish = (status, body, ct = "application/json") => {
      inflight = Math.max(0, inflight - 1);
      latencies.push(performance.now() - t0);
      if (latencies.length > 5000) latencies.splice(0, latencies.length - 5000);
      res.writeHead(status, { "Content-Type": ct, "Cache-Control": "no-store" });
      res.end(typeof body === "string" ? body : JSON.stringify(body));
    };
    req.on("data", () => {});
    req.on("end", () => {
      if (url.pathname === "/api/account") {
        finish(200, accountState);
      } else if (url.pathname === "/api/account/lock" || url.pathname === "/api/account/logout") {
        accountState = { ...accountState, unlocked: false, username: "" };
        finish(200, accountState);
      } else if (url.pathname === "/api/account/unlock") {
        accountState = { ...accountState, unlocked: true, username: accountState.device_binding };
        finish(nextActionStatus, nextActionStatus === 200 ? accountState : "locked", nextActionStatus === 200 ? "application/json" : "text/plain");
      } else {
        finish(nextActionStatus, nextActionStatus === 200 ? { ok: true } : "locked", nextActionStatus === 200 ? "application/json" : "text/plain");
      }
    });
  });

  return {
    server,
    setState(s) { accountState = s; },
    setActionStatus(code) { nextActionStatus = code; },
    getStats() { return { inflight, totalRequests, windowRequests, p50: percentile(latencies, 50), p95: percentile(latencies, 95) }; },
    resetWindow() { windowRequests = 0; latencies.length = 0; },
  };
}

async function launchCdp(chromePath) {
  const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), "haven-stab60-chrome-"));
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
  const exceptions = [];
  ws.addEventListener("message", (ev) => {
    const msg = JSON.parse(ev.data);
    if (msg.id && inflight.has(msg.id)) {
      const { resolve, reject } = inflight.get(msg.id);
      inflight.delete(msg.id);
      if (msg.error) reject(new Error(msg.error.message));
      else resolve(msg.result);
    } else if (msg.method === "Runtime.exceptionThrown") {
      exceptions.push(msg.params?.exceptionDetails?.text || "exception");
    }
  });
  const send = (method, params = {}) => new Promise((resolve, reject) => {
    const id = nextId++; inflight.set(id, { resolve, reject });
    ws.send(JSON.stringify({ id, method, params }));
  });
  await send("Page.enable"); await send("Runtime.enable"); await send("Performance.enable"); await send("HeapProfiler.enable");
  const evalJs = async (expression) => {
    const r = await send("Runtime.evaluate", { expression, awaitPromise: true, returnByValue: true });
    if (r.exceptionDetails) throw new Error(`JS: ${r.exceptionDetails.text}`);
    return r.result?.value;
  };
  const close = async () => {
    try { ws.close(); } catch {}
    proc.kill();
    await sleep(300);
    try { fs.rmSync(userDataDir, { recursive: true, force: true, maxRetries: 6, retryDelay: 200 }); } catch {}
  };
  return { send, evalJs, exceptions, close };
}

async function main() {
  const distDir = fs.mkdtempSync(path.join(os.tmpdir(), "haven-stab60-dist-"));
  await buildBundle(distDir);
  const srv = createServer(distDir);
  await new Promise((r) => srv.server.listen(0, "127.0.0.1", r));
  const baseUrl = `http://127.0.0.1:${srv.server.address().port}`;
  const cdp = await launchCdp(findChrome());

  const samplesPath = path.join(ROOT, "evidence/stability-60m-samples.jsonl");
  const summaryPath = path.join(ROOT, "evidence/stability-60m-windows.json");
  const logPath = path.join(ROOT, `evidence/${BATCH_ID}.log`);
  fs.mkdirSync(path.dirname(samplesPath), { recursive: true });
  fs.writeFileSync(samplesPath, "", "utf8");

  const acctA = { exists: true, unlocked: true, device_binding: "synth-A", username: "synth-A", recovery_ready: true };
  const acctB = { exists: true, unlocked: true, device_binding: "synth-B", username: "synth-B", recovery_ready: true };
  const acctALocked = { exists: true, unlocked: false, device_binding: "synth-A", username: "", recovery_ready: true };

  try {
    // Inject active timer tracker BEFORE navigation so every setTimeout/setInterval is counted
    await cdp.send("Page.addScriptToEvaluateOnNewDocument", {
      source: `(() => {
        const activeTimers = new Set();
        const activeIntervals = new Set();
        const oST = window.setTimeout.bind(window);
        const oCT = window.clearTimeout.bind(window);
        const oSI = window.setInterval.bind(window);
        const oCI = window.clearInterval.bind(window);
        window.setTimeout = (fn, ms, ...rest) => {
          const id = oST((...a) => { activeTimers.delete(id); if (typeof fn === 'function') fn(...a); }, ms, ...rest);
          activeTimers.add(id); return id;
        };
        window.clearTimeout = (id) => { activeTimers.delete(id); return oCT(id); };
        window.setInterval = (fn, ms, ...rest) => {
          const id = oSI(fn, ms, ...rest); activeIntervals.add(id); return id;
        };
        window.clearInterval = (id) => { activeIntervals.delete(id); return oCI(id); };
        window.__timerStats = () => ({ timeouts: activeTimers.size, intervals: activeIntervals.size, liveDomElements: document.getElementsByTagName('*').length });
      })();`,
    });

    await cdp.send("Emulation.setDeviceMetricsOverride", { width: 1280, height: 800, deviceScaleFactor: 1, mobile: false });
    await cdp.send("Page.navigate", { url: `${baseUrl}/a1_browser_harness.html` });
    for (let w = 0; w < 100; w++) {
      if (await cdp.evalJs("Boolean(window.__v2?.ready)")) break;
      await sleep(50);
    }

    const collectSample = async (phaseLabel, elapsedSec, forceGc = false) => {
      if (forceGc) {
        await cdp.send("HeapProfiler.collectGarbage");
        await sleep(50);
      }
      const { metrics: list } = await cdp.send("Performance.getMetrics");
      const m = Object.fromEntries(list.map((x) => [x.name, x.value]));
      const ts = await cdp.evalJs("window.__timerStats()");
      const st = srv.getStats();
      const totalNodes = m.Nodes || 0;
      const liveEls = ts?.liveDomElements || 0;
      return {
        ts: new Date().toISOString(),
        phase: phaseLabel,
        elapsed_sec: elapsedSec,
        js_heap_mb: Number(((m.JSHeapUsedSize || 0) / 1048576).toFixed(2)),
        js_event_listeners: m.JSEventListeners || 0,
        active_timeouts: ts?.timeouts || 0,
        active_intervals: ts?.intervals || 0,
        inflight_requests: st.inflight,
        dom_nodes_total: totalNodes,
        live_dom_elements: liveEls,
        detached_node_proxy: Math.max(0, totalNodes - liveEls),
        total_requests: st.totalRequests,
        window_requests: st.windowRequests,
        p50_ms: st.p50,
        p95_ms: st.p95,
        console_exceptions: cdp.exceptions.length,
        forced_gc: forceGc,
      };
    };

    const driveMixedOp = async (step) => {
      const mode = step % 9;
      if (mode === 0) {
        srv.setActionStatus(200);
        srv.setState(acctA);
        await cdp.evalJs("window.__v2.getAccountCtx()?.refresh().catch(() => {})");
      } else if (mode === 1) {
        srv.setActionStatus(200);
        srv.setState(acctB);
        await cdp.evalJs("window.__v2.getAccountCtx()?.refresh().catch(() => {})");
      } else if (mode === 2) {
        srv.setActionStatus(200);
        await cdp.evalJs("window.__v2.getAccountCtx()?.act('logout').catch(() => {})");
      } else if (mode === 3) {
        srv.setActionStatus(200);
        srv.setState(acctA);
        await cdp.evalJs("window.__v2.getAccountCtx()?.act('unlock', { password: 'SYNTH' }).catch(() => {})");
      } else if (mode === 4) {
        // Stale 423 + refresh recovery
        srv.setActionStatus(423);
        srv.setState(acctALocked);
        await cdp.evalJs("window.__v2.callApi('/projects', {}).catch(() => {})");
        srv.setActionStatus(200);
        srv.setState(acctB);
        await cdp.evalJs("window.__v2.getAccountCtx()?.refresh().catch(() => {})");
      } else if (mode === 5) {
        // Profile notice update + clear cycle
        const notices = [
          "窗口已关闭，但 Cookie 保存失败，请重新打开档案核对",
          "已发出关闭请求，结果待刷新确认",
          "窗口已关闭并确认 Cookie 已加密保存",
          "",
        ];
        const msg = notices[step % notices.length];
        await cdp.evalJs(`window.__v2.setProfileNotice?.(${JSON.stringify(msg)})`);
      } else if (mode === 6) {
        // Modal open -> cancel -> destroy -> reopen -> cancel cycle
        await cdp.evalJs("window.__v2.setDialogOpen?.(true)");
        await sleep(15);
        await cdp.evalJs("document.getElementById('ws-modal-cancel')?.click()");
        await sleep(15);
        await cdp.evalJs("window.__v2.setDialogOpen?.(true)");
        await sleep(15);
        await cdp.evalJs("window.__v2.setDialogOpen?.(false)");
      } else if (mode === 7) {
        // Mount/unmount provider cycle
        await cdp.evalJs("window.__v2.remount()");
        await sleep(40);
      } else {
        // Workspace action + route toggle
        await cdp.evalJs("window.__v2.setWorkspaceRoute?.('settings'); document.getElementById('ws-action-btn')?.click();");
      }
    };

    // 1. Separate Warmup phase (not counted in 60-min window)
    const warmupEnd = Date.now() + WARMUP_SEC * 1000;
    let step = 0;
    while (Date.now() < warmupEnd) {
      await driveMixedOp(step++);
      await sleep(250);
    }
    const warmupEndSample = await collectSample("warmup_end", 0, true);
    fs.appendFileSync(samplesPath, JSON.stringify(warmupEndSample) + "\n", "utf8");
    console.log(`[STABILITY] warmup_done heap=${warmupEndSample.js_heap_mb}MB listeners=${warmupEndSample.js_event_listeners} ops=${step}`);
    srv.resetWindow();

    // 2. Main 60-Minute Continuous Window (sampled every SAMPLE_SEC)
    const runStart = Date.now();
    const totalSamples = Math.max(1, Math.round(DURATION_SEC / SAMPLE_SEC));
    const samples = [];
    const windows = [];
    let currentWinSamples = [];

    for (let sIdx = 1; sIdx <= totalSamples; sIdx++) {
      const targetTime = runStart + sIdx * SAMPLE_SEC * 1000;
      while (Date.now() < targetTime) {
        await driveMixedOp(step++);
        await sleep(300);
      }
      const elapsedSec = Math.round((Date.now() - runStart) / 1000);
      const is5MinBoundary = (sIdx * SAMPLE_SEC) % 300 === 0 || sIdx === totalSamples;
      const sample = await collectSample("sustained", elapsedSec, is5MinBoundary);
      samples.push(sample);
      currentWinSamples.push(sample);
      fs.appendFileSync(samplesPath, JSON.stringify(sample) + "\n", "utf8");

      if (is5MinBoundary) {
        const winIdx = windows.length + 1;
        const winSummary = {
          window_index: winIdx,
          elapsed_sec_end: elapsedSec,
          sample_count: currentWinSamples.length,
          heap_mb_end: sample.js_heap_mb,
          heap_mb_max: Math.max(...currentWinSamples.map((x) => x.js_heap_mb)),
          listeners_end: sample.js_event_listeners,
          active_timeouts_max: Math.max(...currentWinSamples.map((x) => x.active_timeouts)),
          active_intervals_max: Math.max(...currentWinSamples.map((x) => x.active_intervals)),
          inflight_end: sample.inflight_requests,
          detached_proxy_end: sample.detached_node_proxy,
          window_requests: sample.window_requests,
          p50_ms: sample.p50_ms,
          p95_ms: sample.p95_ms,
          exceptions: sample.console_exceptions,
        };
        windows.push(winSummary);
        currentWinSamples = [];
        srv.resetWindow();
        fs.writeFileSync(summaryPath, JSON.stringify({ status: "running", warmupEndSample, windows }, null, 2) + "\n", "utf8");
        console.log(`[STABILITY] WIN-${String(winIdx).padStart(2, "0")} t=${elapsedSec}s heap=${sample.js_heap_mb}MB listeners=${sample.js_event_listeners} reqs=${winSummary.window_requests} p95=${winSummary.p95_ms}ms ex=${sample.console_exceptions}`);
      }
    }

    // 3. Separate Cooldown & GC Recovery phase
    await sleep(COOLDOWN_SEC * 1000);
    const cooldownSample = await collectSample("cooldown_gc", DURATION_SEC + COOLDOWN_SEC, true);
    fs.appendFileSync(samplesPath, JSON.stringify(cooldownSample) + "\n", "utf8");

    const heapGrowthMB = Number((cooldownSample.js_heap_mb - warmupEndSample.js_heap_mb).toFixed(2));
    const listenerDelta = cooldownSample.js_event_listeners - warmupEndSample.js_event_listeners;
    const ok = cdp.exceptions.length === 0 && heapGrowthMB < 40 && Math.abs(listenerDelta) <= 30 && cooldownSample.inflight_requests === 0;

    const finalDoc = {
      status: ok ? "PASS" : "FAIL",
      duration_sec_target: DURATION_SEC,
      warmup_sec: WARMUP_SEC,
      cooldown_sec: COOLDOWN_SEC,
      sample_interval_sec: SAMPLE_SEC,
      sustained_samples: samples.length,
      total_mixed_ops: step,
      warmupEndSample,
      cooldownSample,
      heapGrowthMB,
      listenerDelta,
      windows,
      observation_proxies_and_blind_spots: [
        "detached_node_proxy = CDP Performance.Nodes - live document.getElementsByTagName('*').length (text/comment nodes are part of Performance.Nodes; full V8 HeapSnapshot detached-subtree walk is omitted during live 30s ticks to avoid multi-second GC pauses).",
        "Native desktop shell (WebView2/WKWebView) OS memory is not directly observable in headless Chromium CDP; this measures the built React+Vite renderer engine.",
      ],
    };
    fs.writeFileSync(summaryPath, JSON.stringify(finalDoc, null, 2) + "\n", "utf8");

    const logLines = [
      `STABILITY_60M status=${finalDoc.status} sustained_samples=${samples.length} ops=${step} heapGrowthMB=${heapGrowthMB} listenerDelta=${listenerDelta} exceptions=${cdp.exceptions.length}`,
      ...windows.map((w) => `WIN-${String(w.window_index).padStart(2, "0")} t=${w.elapsed_sec_end}s heap=${w.heap_mb_end}MB(max ${w.heap_mb_max}) listeners=${w.listeners_end} timers=${w.active_timeouts_max}/${w.active_intervals_max} inflight=${w.inflight_end} detachedProxy=${w.detached_proxy_end} reqs=${w.window_requests} p50=${w.p50_ms}ms p95=${w.p95_ms}ms`),
    ];
    fs.writeFileSync(logPath, logLines.join("\n") + "\n", "utf8");
    const logSha = crypto.createHash("sha256").update(fs.readFileSync(logPath)).digest("hex");

    // Emit one run row per 30s sustained sample into dedicated shard runs-r8-stability.jsonl
    const shardPath = path.join(ROOT, "evidence/shards/runs-r8-stability.jsonl");
    fs.mkdirSync(path.dirname(shardPath), { recursive: true });
    const runRows = samples.map((s, idx) => ({
      run_id: `${BATCH_ID}-S${String(idx + 1).padStart(3, "0")}`,
      case_id: "R8-STABILITY-60MIN",
      sub_id: `sample_${idx + 1}_t${s.elapsed_sec}s`,
      round: 8,
      domain: "stability_60m",
      commit: COMMIT,
      patch_hash: PATCH_HASH,
      seed: SEED,
      input_hash: hashStr(`stab60-${idx + 1}-${s.elapsed_sec}`),
      semantic_key: `stab60-sample-${idx + 1}`,
      event_order: `sustained_30s_sample_${idx + 1}`,
      entrypoint: "cases/v2_stability_60m.mjs",
      assertion_id: "A-R8-60M",
      expected: "bounded_heap_listeners_timers_inflight_0_exceptions",
      observed: JSON.stringify({ heapMB: s.js_heap_mb, listeners: s.js_event_listeners, timers: s.active_timeouts, inflight: s.inflight_requests, p95: s.p95_ms, ex: s.console_exceptions }),
      status: ok && s.console_exceptions === 0 ? "pass" : "fail",
      duration_ms: SAMPLE_SEC * 1000,
      batch_id: BATCH_ID,
      evidence_ref: `evidence/${BATCH_ID}.log`,
      evidence_sha256: logSha,
      phase: "candidate",
      execution_layer: "real_browser_cdp",
    }));
    fs.writeFileSync(shardPath, runRows.map((r) => JSON.stringify(r)).join("\n") + "\n", "utf8");
    const passCnt = runRows.filter((r) => r.status === "pass").length;
    const failCnt = runRows.length - passCnt;
    fs.writeFileSync(path.join(ROOT, `evidence/${BATCH_ID}.meta.json`), JSON.stringify({
      batch_id: BATCH_ID,
      round: 8,
      phase: "candidate",
      log_path: `evidence/${BATCH_ID}.log`,
      log_sha256: logSha,
      counts: { pass: passCnt, fail: failCnt, error: 0, skip: 0, blocked: 0, not_run: 0 },
    }, null, 2) + "\n", "utf8");

    console.log(JSON.stringify({ batch: BATCH_ID, status: finalDoc.status, sustained_samples: samples.length, heapGrowthMB, listenerDelta }, null, 2));
    if (!ok) process.exitCode = 1;
  } finally {
    await cdp.close();
    srv.server.close();
    srv.server.closeAllConnections?.();
    fs.rmSync(distDir, { recursive: true, force: true });
  }
  process.exit(process.exitCode || 0);
}

main().catch((e) => { console.error(e); process.exit(1); });
