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
async function exercise(React, createRoot, flushSync, BrowserUploads, setClientContext, registerActiveAccountSession) {
  // Keep the same mounted instance to catch a lock that never gets released.
  const container = document.body.appendChild(document.createElement("div"));
  const root = createRoot(container);
  const wait = ms => new Promise(resolve => setTimeout(resolve, ms));
  const waitFor = async (ready, reason) => {
    const deadline = performance.now() + 1500;
    while (!ready()) {
      if (performance.now() > deadline) throw new Error(reason);
      await wait(10);
    }
  };
  const results = {};
  const modes = [
    "choose", "dismiss", "cancel", "double", "sameTick", "doubleDismiss",
    "uploadCancel", "finishClose", "finishErrorClose", "finishRejectedClose", "bridgeError", "next",
    "finishCleared", "finishErrorCleared", "finishReplaced", "finishAccount", "finishConnection",
    "finishRejectedCleared", "finishRelogin", "finishDetachedAccount", "finishUnmount",
  ];
  let account;
  const unregister = registerActiveAccountSession(() => account);
  for (const [index, mode] of modes.entries()) {
    setClientContext({ mode: "local", connection_id: "original" });
    account = { connectionId: "original", binding: "account-A", generation: 1 };
    const request = { id: `a8df9310-0b2a-4429-9078-17a4e7d273${index.toString(16).padStart(2, "0")}`, target: "browser", multiple: false };
    const next = { ...request, id: "c9c43676-52e6-4fe2-9f4c-7087c40299d1" };
    const events = results[mode] = [];
    const closeAtFinish = mode.startsWith("finish");
    let release, signalStage, releaseStage;
    const picker = new Promise(resolve => { release = resolve; });
    const stageStarted = new Promise(resolve => { signalStage = resolve; });
    const stageDone = new Promise(resolve => { releaseStage = resolve; });
    window.cageNativeBridge = { async postMessage(body) {
      if (body.action === "chooseUploadFiles") {
        events.push("choose");
        if (events.length > 1) throw new Error("已有文件选择窗口打开，请先完成或取消当前操作");
        if (mode === "bridgeError") throw new Error("无法打开文件窗口");
        return picker;
      }
      if (body.action !== "uploadHostFiles" || body.id !== request.id ||
          body.target !== request.target || body.selection !== "sample") {
        events.push("unexpected bridge call");
        throw new Error("Unexpected native request");
      }
      events.push("upload");
      if (mode === "uploadCancel") {
        signalStage();
        await stageDone;
      }
      return { ok: true, count: 1, paths: [] };
    }};
    window.fetch = async (path, options) => {
      if (path.startsWith("/api/browser/upload-")) {
        const id = JSON.parse(options.body).id;
        if (mode === "finishReplaced" && id === next.id && path.endsWith("upload-cancel")) {
          events.push("cancel next");
          return Response.json({ ok: true });
        }
        const valid = options.method === "POST" && id === request.id;
        events.push(valid ? path.slice("/api/browser/upload-".length) : "wrong request");
        if (closeAtFinish && path.endsWith("upload-finish")) {
          signalStage();
          await stageDone;
          if (mode.startsWith("finishRejected")) {
            events.push("rejected");
            return new Response("环境尚未就绪", { status: 409 });
          }
          // Synchronous fixture data keeps the whole delayed reply in one
          // microtask chain, including cases where the session has gone stale.
          return { ok: true, status: 200, json: async () => ({ ok: !mode.startsWith("finishError") }) };
        }
      }
      return Response.json({ ok: true });
    };
    const render = requests => flushSync(() => root.render(React.createElement(BrowserUploads, {
      requests,
      onStatus: message => {
        if (!message) throw new Error("empty upload status");
        events.push(message === "所选文件已交给应用，请在应用中确认上传结果" ? "success" : "error");
      },
    })));
    render([request]);
    await wait(0);
    const button = container.querySelector(".browser-upload-body button.primary");
    button.click();
    if (mode === "sameTick") button.click();
    await wait(70);
    if (mode === "double" || mode === "doubleDismiss") {
      if (!button.disabled) events.push("picker still enabled");
      button.click();
    }
    if (mode === "cancel") container.querySelector(".modal-head button").click();
    await wait(0);
    const dismissed = mode === "dismiss" || mode === "doubleDismiss";
    release(dismissed ? { canceled: true } : { count: 1, fileSelection: "sample" });
    if (mode === "uploadCancel" || closeAtFinish) {
      await stageStarted;
      const footer = container.querySelector(".modal-footer button");
      if (closeAtFinish) await waitFor(() => footer.textContent === "关闭", "still offers cancellation");
      footer.click();
      await waitFor(() => !container.querySelector(".browser-upload-body"), "dialog still open");
      // The guest broadcasts the updated chooser list before sending the HTTP reply.
      // An update on the original session must preserve its receipt. A switched
      // account or connection must never see the old result, even before re-render.
      if (mode.endsWith("Cleared")) render([]);
      if (mode === "finishReplaced") render([next]);
      if (mode === "finishDetachedAccount") render([]);
      if (mode === "finishUnmount") flushSync(() => root.render(null));
      if (mode === "finishRelogin") account = { ...account, generation: 3 };
      if (mode === "finishAccount" || mode === "finishDetachedAccount") account = { ...account, binding: "account-B", generation: 2 };
      if (mode === "finishConnection") setClientContext({ mode: "local", connection_id: "other" });
      releaseStage();
      // Let the resolved JSON reply drain through the API client before checking
      // that the replacement chooser still works, or that stale replies stayed silent.
      await wait(0);
      if (mode === "finishReplaced") {
        const nextButton = container.querySelector(".browser-upload-body button.primary");
        if (!nextButton || nextButton.disabled) throw new Error("previous finish blocked the next chooser");
        container.querySelector(".modal-footer button").click();
      }
      if (closeAtFinish && (mode.endsWith("Close") || mode.endsWith("Cleared"))) {
        await waitFor(() => events.includes("success") || events.includes("error"), "missing finish result");
      }
    }
    await waitFor(() => !container.querySelector(".browser-upload-body"), mode + ": dialog did not close");
    // Let callbacks for canceled requests settle before replacing the bridge.
    await wait(0);
  }
  unregister();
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
      import { setClientContext } from "./client-context.mjs";
      import { registerActiveAccountSession } from "./account-lock.mjs";
      window.exercise = () => (${exercise})(React, createRoot, flushSync, BrowserUploads, setClientContext, registerActiveAccountSession);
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
  const success = ["choose", "upload", "finish", "success"];
  const canceled = ["choose", "cancel"];
  assert.deepEqual(actual, {
    choose: success, dismiss: canceled, cancel: canceled, double: success,
    sameTick: success, doubleDismiss: canceled, uploadCancel: ["choose", "upload", "cancel"],
    finishClose: success, finishErrorClose: ["choose", "upload", "finish", "error"],
    finishRejectedClose: ["choose", "upload", "finish", "rejected", "cancel", "error"],
    bridgeError: [...canceled, "error"], next: success,
    finishCleared: success, finishErrorCleared: ["choose", "upload", "finish", "error"],
    finishReplaced: [...success, "cancel next"],
    finishRejectedCleared: ["choose", "upload", "finish", "rejected", "error"],
    finishAccount: ["choose", "upload", "finish"], finishConnection: ["choose", "upload", "finish"],
    finishRelogin: ["choose", "upload", "finish"], finishDetachedAccount: ["choose", "upload", "finish"],
    finishUnmount: ["choose", "upload", "finish"],
  });
} finally {
  clearTimeout(timeout);
  if (chrome.pid && chrome.exitCode === null && chrome.signalCode === null) {
    chrome.kill();
    await once(chrome, "exit");
  }
  await rm(profile, { recursive: true, force: true, maxRetries: 3 });
}
