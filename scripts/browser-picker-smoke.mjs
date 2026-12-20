// Run after npm --prefix ui run build, with CAGE_TEST_BROWSER_PATH pointing at Chrome.
// Exercise the actual React component and API client. No account or VM required.
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { once } from "node:events";
import { mkdtemp, rm } from "node:fs/promises";
import { createRequire } from "node:module";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

// Bundled into the renderer below. Keep the first picker open through the
// second click, then release it even if an erroneous cancellation arrived.
async function exercise(React, createRoot, flushSync, BrowserUploads) {
  // Keep the same mounted instance to catch a lock that never gets released.
  const container = document.body.appendChild(document.createElement("div"));
  const root = createRoot(container);
  const wait = ms => new Promise(resolve => setTimeout(resolve, ms));
  const results = {};
  const modes = ["choose", "dismiss", "cancel", "double", "next"];
  for (const [index, mode] of modes.entries()) {
    const request = { id: `a8df9310-0b2a-4429-9078-17a4e7d2733${index}`, target: "browser", multiple: false };
    const events = results[mode] = [];
    let release;
    const picker = new Promise(resolve => { release = resolve; });
    window.cageNativeBridge = { async postMessage(body) {
      if (body.action === "chooseUploadFiles") {
        events.push("choose");
        if (events.length > 1) throw new Error("已有文件选择窗口打开，请先完成或取消当前操作");
        return picker;
      }
      if (body.action !== "uploadHostFiles" || body.id !== request.id ||
          body.target !== request.target || body.selection !== "sample") {
        events.push("unexpected bridge call");
        throw new Error("Unexpected native request");
      }
      events.push("upload");
      return { ok: true, count: 1, paths: [] };
    }};
    window.fetch = async (path, options) => {
      if (path.startsWith("/api/browser/upload-")) {
        const valid = options.method === "POST" && JSON.parse(options.body).id === request.id;
        events.push(valid ? path.slice("/api/browser/upload-".length) : "wrong request");
      }
      return Response.json({ ok: true });
    };
    flushSync(() => root.render(React.createElement(BrowserUploads, {
      requests: [request], onStatus: () => events.push("status"),
    })));
    await wait(0);
    const button = container.querySelector(".browser-upload-body button.primary");
    button.click();
    await wait(70);
    if (mode === "double") button.click();
    if (mode === "cancel") container.querySelector(".modal-head button").click();
    await wait(0);
    release(mode === "dismiss" ? { canceled: true } : { count: 1, fileSelection: "sample" });
    // Flush promise continuations, then allow React to remove the dialog.
    await wait(0);
    await wait(0);
  }
  root.unmount();
  return results;
}

// A virtual entry keeps the test out of production builds and emits no files.
const ui = fileURLToPath(new URL("../ui/", import.meta.url));
const require = createRequire(join(ui, "package.json"));
const { build } = await import(pathToFileURL(require.resolve("vite")));
const entry = join(ui, "src", "picker-probe.js");
const bundle = await build({
  root: ui, configFile: false, logLevel: "error",
  define: { "import.meta.productSources": "[]", "process.env.NODE_ENV": '"production"' },
  plugins: [{
    name: "picker-probe",
    resolveId: id => id === entry ? id : null,
    load: id => id === entry ? `
      import React from "react";
      import { createRoot } from "react-dom/client";
      import { flushSync } from "react-dom";
      import { BrowserUploads } from "./browser-uploads.jsx";
      window.exercise = () => (${exercise})(React, createRoot, flushSync, BrowserUploads);
    ` : null,
  }],
  build: {
    write: false, lib: { entry, formats: ["es"], name: "PickerProbe" },
    rolldownOptions: { output: { codeSplitting: false } },
  },
});
const code = bundle[0].output.find(chunk => chunk.isEntry).code;

// Communicate over a private pipe, as in browser-audit-smoke.mjs.
const profile = await mkdtemp(join(tmpdir(), "picker-smoke-"));
const chrome = spawn(process.env.CAGE_TEST_BROWSER_PATH || "google-chrome", [
  "--headless=new", "--disable-gpu", "--remote-debugging-pipe", "--disable-background-networking",
  "--no-first-run", `--user-data-dir=${profile}`, "about:blank",
], { stdio: ["ignore", "ignore", "inherit", "pipe", "pipe"] });
let sequence = 0;
const messages = chrome.stdio[4].setEncoding("utf8")[Symbol.asyncIterator]();
let pending = "";
async function cdp(method, params, sessionId) {
  const id = ++sequence;
  chrome.stdio[3].write(JSON.stringify({ id, method, params, sessionId }) + "\0");
  while (true) {
    if (!pending.includes("\0")) {
      const chunk = await messages.next();
      assert.ok(!chunk.done, "Chrome closed before " + method);
      pending += chunk.value;
      continue;
    }
    const end = pending.indexOf("\0");
    const message = JSON.parse(pending.slice(0, end));
    pending = pending.slice(end + 1);
    if (message.id !== id) continue;
    assert.ifError(message.error);
    return message.result;
  }
}
const timeout = setTimeout(() => chrome.kill("SIGKILL"), 15000);
try {
  await once(chrome, "spawn");
  const { targetId } = await cdp("Target.createTarget", { url: "about:blank" });
  const { sessionId } = await cdp("Target.attachToTarget", { targetId, flatten: true });
  const result = await cdp("Runtime.evaluate", {
    expression: `import("data:text/javascript;base64,${Buffer.from(code).toString("base64")}").then(() => window.exercise())`,
    awaitPromise: true, returnByValue: true,
  }, sessionId);
  assert.ok(!result.exceptionDetails, result.exceptionDetails?.exception?.description?.slice(0, 500));
  const actual = result.result.value;
  console.log(actual);
  const success = ["choose", "upload", "finish", "status"];
  const canceled = ["choose", "cancel"];
  assert.deepEqual(actual, { choose: success, dismiss: canceled, cancel: canceled, double: success, next: success });
} finally {
  clearTimeout(timeout);
  if (chrome.pid && chrome.exitCode === null && chrome.signalCode === null) {
    chrome.kill();
    await once(chrome, "exit");
  }
  await rm(profile, { recursive: true, force: true, maxRetries: 3 });
}
