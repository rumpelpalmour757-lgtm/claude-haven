// Run from the parent of the two checkouts. See compare-cage-haven in Actions.
// No real user profile, desktop app, guest OS, account or external service.
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { createHash, randomUUID } from "node:crypto";
import { readFile, writeFile } from "node:fs/promises";
import http from "node:http";
import net from "node:net";
import { extname, resolve, sep } from "node:path";
import { pathToFileURL } from "node:url";
import { setTimeout as delay } from "node:timers/promises";
import { startDisplay } from "../../../haven/ui/scripts/rfb-wire-fixture.mjs";

const refs = {
  Cage: "66c87e32b43fdc23ab6f2b8fefd939406b681a0e", // Lee-xeo/Claude-Cage v0.2.7-rc
  Haven: "33fab5186d2b0ba52f760309a2622455cc9f21a3",
};
const report = {
  refs, complete: false, os: process.platform, node: process.version,
  runner: process.env.ImageVersion, cpuCount: process.env.NUMBER_OF_PROCESSORS,
  scope: [
    "Fresh browser profiles, production UI builds, same browser and local RFB display, mocked VM status and chooser.",
    "Startup measures page navigation to start control and browser click to first non-black canvas sample, not VM boot.",
    "Key timing covers automation dispatch to RFB keydown, and DOM keydown to the next animation sample with echoed pixel.",
    "File timing covers web input change to UI dismissal with a real loopback POST, byte check and synthetic receipt.",
    "Excludes guest login, native bridge, real file cleaning, persistence, WAN, and physical screen latency.",
  ],
  runs: [],
};
const host = "127.0.0.1";
const mime = { ".html": "text/html", ".js": "text/javascript", ".mjs": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".json": "application/json", ".png": "image/png", ".woff2": "font/woff2", ".wasm": "application/wasm" };
const hash = bytes => createHash("sha256").update(bytes).digest("hex");

async function siteFor(product) {
  const root = resolve(product.toLowerCase(), "internal", product === "Haven" ? "workbench" : "desktopclient", "web");
  await readFile(resolve(root, "index.html"));
  const uploads = [];
  const server = http.createServer(async (req, res) => {
    try {
      const url = new URL(req.url, "http://127.0.0.1");
      if (req.method === "POST" && url.pathname.startsWith("/api/input/files/browser/")) {
        const id = url.pathname.split("/").at(-1);
        const name = url.searchParams.get("name");
        const chunks = [];
        for await (const chunk of req) chunks.push(chunk);
        const bytes = Buffer.concat(chunks);
        uploads.push({ id, name, size: bytes.length, sha256: hash(bytes) });
        res.writeHead(200, { "Content-Type": "application/json" });
        res.end(JSON.stringify({ ok: true, id, name, target: "browser", size: bytes.length, count: 1 }));
        return;
      }
      const file = resolve(root, "." + (url.pathname === "/" ? "/index.html" : decodeURIComponent(url.pathname)));
      if (!file.startsWith(root + sep) || req.method !== "GET") throw new Error("Bad local path");
      const bytes = await readFile(file);
      res.writeHead(200, { "Content-Type": mime[extname(file)] || "application/octet-stream" });
      res.end(bytes);
    } catch { res.writeHead(404).end(); }
  });
  await new Promise(done => server.listen(0, host, done));
  const url = "http://" + host + ":" + server.address().port;
  const display = await startDisplay(url, { frameInterval: 35 });
  // Keep browser uploads and WebSocket traffic same-origin. Forward only
  // WebSocket upgrades to the common, pinned noVNC display fixture.
  server.on("upgrade", (req, socket, head) => {
    const peer = net.connect(Number(new URL(display.url).port), host, () => {
      const lines = ["GET " + req.url + " HTTP/1.1"];
      for (let i = 0; i < req.rawHeaders.length; i += 2)
        lines.push(req.rawHeaders[i] + ": " + req.rawHeaders[i + 1]);
      peer.write(lines.join("\r\n") + "\r\n\r\n");
      if (head.length) peer.write(head);
      socket.pipe(peer).pipe(socket);
    });
    for (const [a, b] of [[socket, peer], [peer, socket]]) {
      a.setNoDelay();
      a.on("error", () => b.destroy());
      a.on("close", () => b.destroy());
    }
  });
  return { url, uploads, display, async close() {
    await display.close();
    server.closeAllConnections();
    await new Promise(done => server.close(done));
  } };
}

async function exerciseKeys(page, display, sample) {
  display.pauseFrames(true);
  await delay(100);
  await page.locator(".remote-canvas textarea").focus();
  const events = display.stats.keys;
  const start = events.length;
  let began, marker;
  const wire = [], echo = [];
  events.push = function (event) {
    if (event.down && event.symbol === 0xff51) {
      wire.push(performance.now() - began);
      display.sendPixel(4, 4, [marker, 86, 211]);
    }
    return Array.prototype.push.call(this, event);
  };
  for (let i = 0; i <= 20; i++) {
    marker = 80 + i;
    await page.evaluate(m => {
      window.echoTime = null;
      const ctx = document.querySelector(".remote-canvas canvas").getContext("2d");
      window.addEventListener("keydown", () => {
        const t = performance.now();
        function check() {
          const [r, g, b] = ctx.getImageData(4, 4, 1, 1).data;
          if (r === m && g === 86 && b === 211) window.echoTime = performance.now() - t;
          else requestAnimationFrame(check);
        }
        requestAnimationFrame(check);
      }, { once: true, capture: true });
    }, marker);
    began = performance.now();
    await page.keyboard.press("ArrowLeft");
    await page.waitForFunction(() => window.echoTime !== null);
    echo.push(await page.evaluate(() => window.echoTime));
  }
  for (let n = 0; events.length - start < 42 && n < 50; n++) await delay(10);
  assert.deepEqual(events.slice(start), Array.from({ length: 42 }, (_, i) => ({ down: i % 2 === 0, symbol: 0xff51 })));
  sample.dispatchToRfb = wire.slice(1);
  sample.keydownToCanvas = echo.slice(1);
}

async function exerciseFiles({ page, state }, site, sample) {
  await page.evaluate(() => { delete window.webkit.messageHandlers.cage; });
  let choices = [];
  const finished = [];
  await page.route("**/api/browser/tabs", route => route.fulfill({
    json: { tabs: state.tabs, active: state.active, downloads: [], uploads: choices },
  }));
  await page.route("**/api/input/files/browser/**", route => route.continue());
  await page.route("**/api/browser/upload-finish", route => {
    const id = route.request().postDataJSON().id;
    finished.push(id);
    choices = [];
    return route.fulfill({ json: { ok: true, id, count: 1 } });
  });
  const input = page.locator(".browser-upload-body input[type=file]");
  for (const [metric, size, salt] of [["upload64KiB", 65536, 41], ["upload4MiB", 4194304, 93]]) {
    const id = randomUUID();
    choices = [{ id, tabId: state.active || "tab-1", multiple: false }];
    await input.waitFor({ state: "attached" });
    sample[metric] = await input.evaluate((node, { size, salt }) => new Promise((done, fail) => {
      const files = new DataTransfer();
      files.items.add(new File([new Uint8Array(size).fill(salt)], "sample.bin"));
      node.files = files.files;
      const timer = setTimeout(() => fail(new Error("Upload stalled")), 12000);
      const observer = new MutationObserver(() => {
        if (!node.isConnected) {
          observer.disconnect();
          clearTimeout(timer);
          done(performance.now() - t);
        }
      });
      observer.observe(document.body, { childList: true, subtree: true });
      const t = performance.now();
      node.dispatchEvent(new Event("change", { bubbles: true }));
    }), { size, salt });
    assert.deepEqual(site.uploads.splice(0), [{ id, name: "sample.bin", size, sha256: hash(Buffer.alloc(size, salt)) }]);
    assert.deepEqual(finished.splice(0), [id]);
  }
}

async function run(product, warmup) {
  const { createWorkbench } = await import(pathToFileURL(resolve(product.toLowerCase(), "ui/scripts/workbench-fixture.mjs")));
  const site = await siteFor(product);
  const sample = { product, warmup };
  report.runs.push(sample);
  let browser;
  try {
    const fixture = await createWorkbench({
      mockWebSockets: false, url: site.url,
      clientContext: { mode: "local", connection_id: "local", client_platform: "windows", server_platform: "windows", connection: { state: "disconnected" } },
      beforeNavigate: async (page, state) => {
        browser = page.context().browser();
        page.setDefaultTimeout(12000);
        state.status.keyboard = state.settings.keyboard = "native";
        await page.route(/^https?:\/\/(?!127\.0\.0\.1:)/, route => route.abort());
        await page.addInitScript(() => localStorage.setItem("cage-browser-tab-layout", JSON.stringify("vertical")));
      },
    });
    report.browser ??= browser.version();
    assert.equal(browser.version(), report.browser);
    const { page, errors } = fixture;
    const start = page.getByRole("button", { name: "启动 " + product + " 环境", exact: true });
    await start.waitFor();
    sample.navigationToStart = await page.evaluate(() => performance.now());
    await start.click();
    await page.getByRole("heading", { name: product + " 环境已就绪", exact: true }).waitFor();
    await page.evaluate(() => window.addEventListener("click", () => {
      const t = performance.now();
      function inspect() {
        const canvas = document.querySelector(".remote-canvas canvas");
        if (canvas?.width > 5 && canvas.getContext("2d").getImageData(4, 4, 1, 1).data[0] > 0)
          window.firstFrameMs = performance.now() - t;
        else requestAnimationFrame(inspect);
      }
      requestAnimationFrame(inspect);
    }, { once: true, capture: true }));
    await page.getByRole("button", { name: /^打开浏览器/ }).first().click();
    await page.waitForFunction(() => window.firstFrameMs > 0);
    sample.openToFrame = await page.evaluate(() => window.firstFrameMs);
    await page.getByText("正在连接画面", { exact: true }).waitFor({ state: "hidden" });
    assert.ok(site.display.stats.frames >= 2);
    await exerciseKeys(page, site.display, sample);
    await exerciseFiles(fixture, site, sample);
    assert.deepEqual(errors, []);
    console.log(product, warmup ? "warmup" : "measured", "OK", report.runs.length);
  } finally {
    await browser?.close();
    await site.close();
  }
}

function stats(values) {
  values.sort((a, b) => a - b);
  const n = values.length;
  assert.ok(n > 0 && values.every(x => Number.isFinite(x) && x >= 0));
  return { n, min: values[0], median: (values[(n-1)>>1] + values[n>>1]) / 2,
    ...(n >= 20 ? { p95: values[Math.ceil(n * 0.95) - 1] } : {}), max: values[n-1] };
}

try {
  for (const [product, expected] of Object.entries(refs)) {
    const head = execFileSync("git", ["-C", product.toLowerCase(), "rev-parse", "HEAD"], { encoding: "utf8" }).trim();
    assert.equal(head, expected);
    await run(product, true);
  }
  for (let i = 0; i < 4; i++)
    for (const product of ["Cage", "Haven", "Haven", "Cage"]) await run(product, false);
  report.summaryMs = {};
  for (const name of ["navigationToStart", "openToFrame", "dispatchToRfb", "keydownToCanvas", "upload64KiB", "upload4MiB"]) {
    const summary = report.summaryMs[name] = {};
    for (const product of Object.keys(refs)) {
      const runs = report.runs.filter(r => !r.warmup && r.product === product);
      summary[product] = stats(runs.flatMap(r => r[name]));
    }
    const baseline = summary.Cage.median;
    summary.medianDifferencePercent = baseline > 0 ? +(100 * (summary.Haven.median / baseline - 1)).toFixed(1) : null;
  }
  report.complete = true;
  console.log("COMPARISON " + JSON.stringify(report.summaryMs));
} finally {
  await writeFile("ui-comparison.json", JSON.stringify(report, null, 2) + "\n");
}
