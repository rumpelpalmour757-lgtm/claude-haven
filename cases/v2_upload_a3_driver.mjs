#!/usr/bin/env node
/**
 * Round 7 (A3) Read-Only Independent Verification Driver for BrowserUploads
 * (pr18-a3 @ 4a97141a3abaf4bc02fc527aca965766313ee589).
 *
 * Strictly read-only: NEVER modifies browser-uploads.jsx or upload logic.
 * Executes all 20 cases in upload-cases.json against the ACTUALLY BUILT React
 * BrowserUploads component inside real Chromium (CDP), recording guest_received,
 * finish_count, cancel_count, modal UI state, console errors, and screenshots.
 * Also explicitly records R7-A3-G2-CANDIDATE as status="blocked" (G2 patch not received).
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
const WORKTREE = path.resolve(CLI.worktree || path.join(ROOT, "worktrees/pr18-a3"));
const UI_ROOT = path.join(WORKTREE, "ui");
const COMMIT = "4a97141a3abaf4bc02fc527aca965766313ee589";
const BATCH_ID = CLI.batch || "batch-r7-a3";
const SEED = Number(CLI.seed || 2026121801);
const ONLY = CLI.only || null;
const OUT_LOG = CLI["out-log"] || null;
const OUT_RUNS = CLI["out-runs"] || null;
const SHOTS_DIR = CLI.shots || path.join(ROOT, "evidence/shots");
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const hashStr = (s) => crypto.createHash("sha256").update(String(s)).digest("hex").slice(0, 16);

function findChrome() {
  for (const c of [
    CLI.chrome,
    process.env.CHROME_PATH,
    path.join(os.homedir(), "AppData/Local/ms-playwright/chromium-1248/chrome-win64/chrome.exe"),
    "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe",
  ].filter(Boolean)) if (fs.existsSync(c)) return c;
  throw new Error("No Chromium binary found");
}

async function buildA3Harness(outDir) {
  const viteMod = await import(pathToFileURL(path.join(UI_ROOT, "node_modules/vite/dist/node/index.js")).href);
  const reactMod = await import(pathToFileURL(path.join(UI_ROOT, "node_modules/@vitejs/plugin-react/dist/index.js")).href);
  const reactPlugin = reactMod.default || reactMod;
  const modalPath = path.join(UI_ROOT, "src/modal.jsx");
  // browser-uploads.jsx only imports `{ Modal } from "./views"`, which views.jsx re-exports
  // verbatim from "./modal". Redirecting that single import avoids pulling xterm/novnc .generated
  // bundles so pr18-a3 remains 100% untouched read-only.
  const modalOnlyPlugin = {
    name: "a3-views-to-modal-readonly",
    enforce: "pre",
    resolveId(source, importer) {
      if ((source === "./views" || source === "./views.jsx") && importer && importer.replace(/\\/g, "/").includes("browser-uploads")) {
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
      rollupOptions: { input: path.join(__dirname, "a3_upload_harness.html") },
    },
  });
}

function createServer(distDir) {
  let handler = null;
  const serverEvents = [];
  const mime = { ".html": "text/html; charset=utf-8", ".js": "application/javascript; charset=utf-8", ".css": "text/css; charset=utf-8" };

  const server = http.createServer((req, res) => {
    const url = new URL(req.url, "http://127.0.0.1");
    if (!url.pathname.startsWith("/api/")) {
      const rel = url.pathname === "/" ? "a3_upload_harness.html" : url.pathname.replace(/^\/+/, "");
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
      const raw = Buffer.concat(chunks);
      const rec = { path: url.pathname, query: url.search, method: req.method, bytes: raw.length, bodyText: raw.toString("utf8") };
      serverEvents.push(rec);
      if (handler) handler(rec, req, res);
      else { res.writeHead(200, { "Content-Type": "application/json" }); res.end(JSON.stringify({ ok: true })); }
    });
  });
  return { server, serverEvents, setHandler: (h) => { handler = h; }, reset: () => { serverEvents.length = 0; handler = null; } };
}

async function launchCdp(chromePath) {
  const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), "haven-a3-chrome-"));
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
  await send("Page.enable"); await send("Runtime.enable");
  const evalJs = async (expression) => {
    const r = await send("Runtime.evaluate", { expression, awaitPromise: true, returnByValue: true });
    if (r.exceptionDetails) throw new Error(`JS: ${r.exceptionDetails.text} ${r.exceptionDetails.exception?.description || ""}`);
    return r.result?.value;
  };
  const waitFor = async (expr, ms = 6000) => {
    const end = Date.now() + ms;
    while (Date.now() < end) { const v = await evalJs(expr); if (v) return v; await sleep(15); }
    throw new Error(`waitFor timeout: ${expr}`);
  };
  const screenshot = async (p) => {
    const { data } = await send("Page.captureScreenshot", { format: "png" });
    fs.mkdirSync(path.dirname(p), { recursive: true });
    fs.writeFileSync(p, Buffer.from(data, "base64"));
  };
  const close = async () => {
    try { ws.close(); } catch {}
    proc.kill();
    await sleep(250);
    try { fs.rmSync(userDataDir, { recursive: true, force: true, maxRetries: 6, retryDelay: 200 }); } catch {}
  };
  return { send, evalJs, waitFor, screenshot, exceptions, close };
}

async function main() {
  const distDir = fs.mkdtempSync(path.join(os.tmpdir(), "haven-a3-dist-"));
  await buildA3Harness(distDir);
  const srv = createServer(distDir);
  await new Promise((r) => srv.server.listen(0, "127.0.0.1", r));
  const baseUrl = `http://127.0.0.1:${srv.server.address().port}`;
  const cdp = await launchCdp(findChrome());

  const spec = JSON.parse(fs.readFileSync(path.join(ROOT, "upload-cases.json"), "utf8"));
  const selectedCases = ONLY ? spec.cases.filter((x) => x.case_id === ONLY) : spec.cases;
  const observations = [];
  const runRows = [];
  const logLines = [];
  let pass = 0, fail = 0, blocked = 0;

  try {
    await cdp.send("Emulation.setDeviceMetricsOverride", { width: 1280, height: 800, deviceScaleFactor: 1, mobile: false });

    const resetPage = async (nativeMode = false) => {
      srv.reset();
      cdp.exceptions.length = 0;
      await cdp.send("Page.navigate", { url: `${baseUrl}/a3_upload_harness.html` });
      await cdp.waitFor("Boolean(window.__a3?.ready)");
      await cdp.evalJs(`window.__a3.setNativeMode(${nativeMode ? "true" : "false"})`);
    };

    for (const c of selectedCases) {
      const t0 = performance.now();
      let ok = false;
      let obs = {};

      if (c.case_id === "A3-STATIC-08-BATCH-UPLOAD-ACTION-TEXT") {
        const src = fs.readFileSync(path.join(UI_ROOT, "src/browser-uploads.jsx"), "utf8");
        const mentionsSymbol = src.includes("BATCH_UPLOAD_ACTION_TEXT");
        await resetPage(false);
        await cdp.evalJs(`window.__a3.setRequests([{ id: "req-sym-01", multiple: false, kind: "chooser" }])`);
        await cdp.waitFor("window.__a3.inspect().modalOpen");
        // Trigger error path and confirm 0 ReferenceError exceptions
        srv.setHandler((rec, req, res) => { res.writeHead(500, { "Content-Type": "text/plain" }); res.end("fail"); });
        await cdp.evalJs(`window.__a3.selectSyntheticFiles([{ name: "x.txt", content: "hi" }])`);
        await sleep(120);
        const st = await cdp.evalJs("window.__a3.inspect()");
        ok = !mentionsSymbol && cdp.exceptions.length === 0 && st.alertTexts.length > 0;
        obs = { mentionsSymbol, exceptions: cdp.exceptions.length, alerts: st.alertTexts };
      } else if (c.entrypoint === "web_file_picker") {
        await resetPage(false);
        let heldUploadRes = null;
        let finishCount = 0, cancelCount = 0, guestReceived = 0;
        srv.setHandler((rec, req, res) => {
          if (rec.path.startsWith("/api/input/files/")) {
            guestReceived++;
            const uSpec = c.receipt_sequence.find((r) => r.stage === "upload") || { status: 200, body: { ok: true } };
            if (uSpec.network_error_after_receive) {
              req.socket.destroy();
              return;
            }
            if (uSpec.delayed) {
              heldUploadRes = () => { res.writeHead(uSpec.status, { "Content-Type": "application/json" }); res.end(JSON.stringify(uSpec.body)); };
              return;
            }
            res.writeHead(uSpec.status, { "Content-Type": uSpec.status === 200 ? "application/json" : "text/plain" });
            res.end(typeof uSpec.body === "string" ? uSpec.body : JSON.stringify(uSpec.body));
          } else if (rec.path.includes("finish")) {
            finishCount++;
            const fSpec = c.receipt_sequence.find((r) => r.stage === "finish") || { status: 200, body: { ok: true } };
            res.writeHead(fSpec.status, { "Content-Type": "application/json" });
            res.end(JSON.stringify(fSpec.body));
          } else if (rec.path.includes("cancel")) {
            cancelCount++;
            res.writeHead(200, { "Content-Type": "application/json" });
            res.end(JSON.stringify({ ok: true }));
          }
        });

        await cdp.evalJs(`window.__a3.setRequests([{ id: "${c.request_id.split("->")[0]}", multiple: ${c.case_id.includes("SAMENAME") ? "true" : "false"}, kind: "chooser" }])`);
        await cdp.waitFor("window.__a3.inspect().modalOpen");

        if (c.case_id === "A3-WEB-01-EMPTY") {
          await cdp.evalJs(`window.__a3.selectSyntheticFiles([])`);
          await sleep(60);
          const st = await cdp.evalJs("window.__a3.inspect()");
          ok = st.modalOpen && !st.hasProgress && finishCount === 0 && guestReceived === 0;
          obs = { guestReceived, finishCount, cancelCount, modalOpen: st.modalOpen, alerts: st.alertTexts, onStatuses: st.onStatuses };
        } else if (c.case_id === "A3-WEB-12-SWITCH-A-TO-B-MID-UPLOAD") {
          await cdp.evalJs(`window.__a3.selectSyntheticFiles([{ name: "a.txt", content: "fromA" }])`);
          await sleep(60);
          // Switch active request from A to B while A's upload is in flight
          await cdp.evalJs(`window.__a3.setRequests([{ id: "req-web-B", multiple: false, kind: "chooser" }])`);
          await sleep(40);
          if (heldUploadRes) heldUploadRes();
          await sleep(100);
          const st = await cdp.evalJs("window.__a3.inspect()");
          ok = finishCount === 0 && !st.onStatuses.some((s) => s.includes("已交给应用")) && !st.hasProgress;
          obs = { guestReceived, finishCount, cancelCount, hasProgress: st.hasProgress, onStatuses: st.onStatuses };
        } else {
          const files = c.case_id.includes("SAMENAME")
            ? [{ name: "dup.txt", content: "111" }, { name: "dup.txt", content: "222" }]
            : [{ name: c.file_marker, content: "synth-content" }];
          await cdp.evalJs(`window.__a3.selectSyntheticFiles(${JSON.stringify(files)})`);
          await sleep(150);
          const st = await cdp.evalJs("window.__a3.inspect()");
          const claimedDelivered = st.onStatuses.some((s) => s.includes("已交给应用"));
          if (c.case_id === "A3-WEB-02-OK-NO-ID") {
            ok = finishCount === 1 && claimedDelivered && cdp.exceptions.length === 0;
          } else if (c.case_id === "A3-WEB-10-DISCONNECT-LATE-RECEIPT") {
            // Must NOT blindly retransmit (guestReceived === 1) and must NOT claim delivered
            ok = guestReceived === 1 && finishCount === 0 && !claimedDelivered && st.alertTexts.length > 0;
          } else if (c.case_id === "A3-WEB-11-HTTP-500") {
            // Check real bug: error catch cancels server request yet leaves modal open & input enabled!
            ok = finishCount === 0 && cancelCount === 1 && !claimedDelivered && (!st.modalOpen || st.fileInputDisabled);
          } else {
            // All receipt-failure cases ({ok:false}, finish false, error string, null, error code, missing received, same-name missing size):
            // Must NOT claim delivered, and for upload failures must NOT call finish!
            ok = !claimedDelivered && finishCount === c.expected_finish_count;
          }
          if (c.case_id === "A3-WEB-03-UPLOAD-OK-FALSE" || c.case_id === "A3-WEB-04-FINISH-FALSE") {
            await cdp.screenshot(path.join(SHOTS_DIR, `${c.case_id}.png`));
          }
          obs = { guestReceived, finishCount, cancelCount, claimedDelivered, modalOpen: st.modalOpen, fileInputDisabled: st.fileInputDisabled, alerts: st.alertTexts, onStatuses: st.onStatuses, exceptions: cdp.exceptions.length };
        }
      } else if (c.entrypoint === "native_choose_host_files") {
        await resetPage(true);
        let finishCount = 0, cancelCount = 0, nativeUploadCount = 0;
        srv.setHandler((rec, req, res) => {
          if (rec.path.includes("finish")) {
            finishCount++;
            const fSpec = c.receipt_sequence.find((r) => r.stage === "finish") || { status: 200, body: { ok: true } };
            res.writeHead(fSpec.status, { "Content-Type": "application/json" });
            res.end(JSON.stringify(fSpec.body));
          } else if (rec.path.includes("cancel")) {
            cancelCount++;
            res.writeHead(200, { "Content-Type": "application/json" });
            res.end(JSON.stringify({ ok: true }));
          }
        });

        await cdp.evalJs(`window.__a3.setRequests([{ id: "${c.request_id.split("->")[0]}", multiple: false, kind: "chooser" }])`);
        await cdp.waitFor("window.__a3.inspect().hasPrimaryBtn");

        if (c.case_id === "A3-NATIVE-06-DOUBLE-CLICK-REENTRANCY") {
          await cdp.evalJs(`(() => {
            let calls = 0;
            window.__a3.resolveFirst = null;
            window.__a3.nativeHandler = (msg) => {
              if (msg.action === "chooseUploadFiles") {
                calls++;
                if (calls === 1) return new Promise((r) => { window.__a3.resolveFirst = r; });
                return Promise.reject(new Error("请先完成当前文件窗口"));
              }
              return Promise.resolve({ ok: true, paths: ["/tmp/ok.pdf"] });
            };
          })()`);
          await cdp.evalJs(`document.querySelector('button.primary')?.click(); document.querySelector('button.primary')?.click();`);
          await sleep(100);
          const midCancel = cancelCount;
          await cdp.evalJs(`window.__a3.resolveFirst?.({ fileSelection: "sel-dbl", count: 1 })`);
          await sleep(100);
          const st = await cdp.evalJs("window.__a3.inspect()");
          ok = midCancel === 0 && finishCount === 1 && st.nativeCalls.filter((x) => x.action === "chooseUploadFiles").length === 1;
          await cdp.screenshot(path.join(SHOTS_DIR, `${c.case_id}.png`));
          obs = { midCancel, cancelCount, finishCount, chooseCalls: st.nativeCalls.filter((x) => x.action === "chooseUploadFiles").length, alerts: st.alertTexts, onStatuses: st.onStatuses };
        } else if (c.case_id === "A3-NATIVE-07-SWITCH-A-TO-B-WHILE-PICKER-OPEN") {
          await cdp.evalJs(`(() => {
            window.__a3.resolvePickA = null;
            window.__a3.nativeHandler = (msg) => {
              if (msg.action === "chooseUploadFiles") return new Promise((r) => { window.__a3.resolvePickA = r; });
              return Promise.resolve({ ok: true, paths: ["/tmp/fromA.pdf"] });
            };
          })()`);
          await cdp.evalJs(`document.querySelector('button.primary')?.click()`);
          await sleep(40);
          // Switch active request from A to B while A's native picker is open!
          await cdp.evalJs(`window.__a3.setRequests([{ id: "req-nat-B", multiple: false, kind: "chooser" }])`);
          await sleep(40);
          // Now A's picker resolves!
          await cdp.evalJs(`window.__a3.resolvePickA?.({ fileSelection: "sel-A", count: 1 })`);
          await sleep(120);
          const st = await cdp.evalJs("window.__a3.inspect()");
          nativeUploadCount = st.nativeCalls.filter((x) => x.action === "uploadHostFiles").length;
          ok = nativeUploadCount === 0 && finishCount === 0 && !st.onStatuses.some((s) => s.includes("已交给应用")) && !st.hasProgress;
          await cdp.screenshot(path.join(SHOTS_DIR, `${c.case_id}.png`));
          obs = { nativeUploadCount, finishCount, cancelCount, hasProgress: st.hasProgress, modalOpen: st.modalOpen, onStatuses: st.onStatuses };
        } else {
          const chooseBody = c.receipt_sequence.find((r) => r.stage === "chooseUploadFiles")?.body ?? { canceled: true };
          const uploadBody = c.receipt_sequence.find((r) => r.stage === "uploadHostFiles")?.body;
          await cdp.evalJs(`(() => {
            window.__a3.nativeHandler = (msg) => {
              if (msg.action === "chooseUploadFiles") return Promise.resolve(${JSON.stringify(chooseBody)});
              if (msg.action === "uploadHostFiles") return Promise.resolve(${JSON.stringify(uploadBody)});
              return Promise.resolve({ ok: true });
            };
          })()`);
          await cdp.evalJs(`document.querySelector('button.primary')?.click()`);
          await sleep(120);
          const st = await cdp.evalJs("window.__a3.inspect()");
          nativeUploadCount = st.nativeCalls.filter((x) => x.action === "uploadHostFiles").length;
          const claimedDelivered = st.onStatuses.some((s) => s.includes("已交给应用"));
          if (c.case_id === "A3-NATIVE-01-OK") {
            ok = nativeUploadCount === 1 && finishCount === 1 && claimedDelivered && !st.modalOpen;
          } else if (c.case_id === "A3-NATIVE-02-CANCELED") {
            ok = nativeUploadCount === 0 && finishCount === 0 && cancelCount === 1 && !st.modalOpen;
          } else {
            ok = !claimedDelivered && finishCount === c.expected_finish_count;
          }
          obs = { nativeUploadCount, finishCount, cancelCount, claimedDelivered, modalOpen: st.modalOpen, alerts: st.alertTexts, onStatuses: st.onStatuses };
        }
      }

      const dur = Number((performance.now() - t0).toFixed(1));
      if (ok) pass++; else fail++;
      observations.push({ case_id: c.case_id, status: ok ? "pass" : "fail", expected_status: c.expected_status, expected_finish_count: c.expected_finish_count, observed: obs, duration_ms: dur });
      logLines.push(`[${ok ? "PASS" : "FAIL"}] ${c.case_id} (${c.entrypoint}, ${dur}ms) ${JSON.stringify(obs)}`);
      runRows.push({
        run_id: `${BATCH_ID}-${c.case_id}`,
        case_id: "R7-A3-UPLOAD-WEB-AND-NATIVE",
        sub_id: c.case_id,
        round: 7,
        domain: "upload_window_receipts",
        commit: COMMIT,
        patch_hash: "none_readonly_baseline",
        seed: SEED,
        input_hash: hashStr(`${c.case_id}:${c.fault_point}`),
        semantic_key: `a3:${c.case_id}:${c.fault_point}`,
        event_order: `${c.entrypoint}:${c.user_action}:${c.fault_point}`,
        entrypoint: "cases/v2_upload_a3_driver.mjs",
        assertion_id: "A-R7-A3",
        expected: c.expected_status,
        observed: JSON.stringify(obs),
        status: ok ? "pass" : "fail",
        duration_ms: dur,
        batch_id: BATCH_ID,
        evidence_ref: `evidence/${BATCH_ID}.log`,
        phase: "baseline_a3",
        execution_layer: "real_upload_window_cdp",
      });
    }

    if (!ONLY || ONLY === "g2_not_provided" || ONLY === "R7-A3-G2-CANDIDATE") {
      // Explicitly record G2 candidate as blocked (not received — NEVER claim pass!)
      blocked = 1;
      logLines.push("[BLOCKED] R7-A3-G2-CANDIDATE Gemini G2 upload patch and Gemini upload-cases.json were not provided in workspace/messages; clean #18 (4a97141) baseline audited read-only instead.");
      runRows.push({
        run_id: `${BATCH_ID}-G2-BLOCKED`,
        case_id: "R7-A3-G2-CANDIDATE",
        sub_id: "g2_not_provided",
        round: 7,
        domain: "upload_window_receipts",
        commit: COMMIT,
        patch_hash: "missing_g2_patch",
        seed: SEED,
        input_hash: hashStr("g2-missing"),
        semantic_key: "a3:g2-candidate-missing",
        event_order: "check_local_and_remote_bundles->not_found",
        entrypoint: "cases/v2_upload_a3_driver.mjs",
        assertion_id: "A-R7-G2",
        expected: "verify_gemini_g2_upload_patch",
        observed: "blocked: Gemini G2 upload patch and upload-cases.json not received",
        status: "blocked",
        duration_ms: 0,
        batch_id: BATCH_ID,
        evidence_ref: OUT_LOG ? path.relative(ROOT, OUT_LOG).replace(/\\/g, "/") : `evidence/${BATCH_ID}.log`,
        phase: "baseline_a3",
        execution_layer: "real_upload_window_cdp",
      });
    }

    const logPath = OUT_LOG || path.join(ROOT, `evidence/${BATCH_ID}.log`);
    fs.mkdirSync(path.dirname(logPath), { recursive: true });
    fs.writeFileSync(logPath, logLines.join("\n") + "\n", "utf8");
    const logSha = crypto.createHash("sha256").update(fs.readFileSync(logPath)).digest("hex");
    for (const r of runRows) r.evidence_sha256 = logSha;

    if (OUT_RUNS) {
      fs.mkdirSync(path.dirname(OUT_RUNS), { recursive: true });
      fs.writeFileSync(OUT_RUNS, runRows.map((r) => JSON.stringify(r)).join("\n") + "\n", "utf8");
    } else {
      const obsPath = path.join(ROOT, "evidence/a3-upload-observations.json");
      fs.mkdirSync(path.dirname(obsPath), { recursive: true });
      fs.writeFileSync(obsPath, JSON.stringify({ baseline_commit: COMMIT, g2_candidate_received: false, total: observations.length, pass, fail, blocked, observations }, null, 2) + "\n", "utf8");
      fs.appendFileSync(path.join(ROOT, "runs.jsonl"), runRows.map((r) => JSON.stringify(r)).join("\n") + "\n", "utf8");
      fs.writeFileSync(path.join(ROOT, `evidence/${BATCH_ID}.meta.json`), JSON.stringify({
        batch_id: BATCH_ID,
        round: 7,
        phase: "baseline_a3",
        log_path: `evidence/${BATCH_ID}.log`,
        log_sha256: logSha,
        counts: { pass, fail, error: 0, skip: 0, blocked, not_run: 0 },
      }, null, 2) + "\n", "utf8");
    }

    console.log(JSON.stringify({ batch: BATCH_ID, total: runRows.length, pass, fail, blocked }, null, 2));
  } finally {
    await cdp.close();
    srv.server.close();
    srv.server.closeAllConnections?.();
    fs.rmSync(distDir, { recursive: true, force: true });
  }
  process.exit(0);
}

main().catch((e) => { console.error(e); process.exit(1); });
