// Workbench + live framebuffer, with a stale file list and isolated chooser bridge.
import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import http from "node:http";
import { createWorkbench } from "./workbench-fixture.mjs";
import { startDisplay } from "./rfb-wire-fixture.mjs";

const plugin = { name: "qa", supported: true, enabled: true,
  contributes: { desktop_apps: [{ id: "editor", title: "QA Editor" }] } };
const editor = "e".repeat(24);
const account = { id: "1234567890abcdef12345678", account_id: "a".repeat(24), number: 1, label: "工作账号", running: true };
const request = (desktop, multiple = false) => ({ desktop, multiple, id: randomUUID(), target: "desktop" });
const body = ({ id, target, desktop }) => ({ id, target, desktop });

// The shared RFB fixture serves a single /api/vnc URL. Adapt only the two
// desktop routes used here, retaining the browser's real WebSocket and file
// POST bodies (WebKit omits the latter from Playwright request interception).
async function uploadDisplay(onUpload) {
  const display = await startDisplay(process.env.CAGE_UI_URL || "http://127.0.0.1:5198", { frameInterval: 200 });
  const server = http.createServer((req, res) => {
    if (req.method === "POST" && req.url.startsWith("/api/input/files/desktop/")) return onUpload(req, res);
    const upstream = http.get(new URL(req.url, display.url), response => {
      res.writeHead(response.statusCode, response.headers);
      response.pipe(res);
    });
    upstream.on("error", () => res.writeHead(502).end());
  });
  server.on("upgrade", (req, socket, head) => {
    const path = new URL(req.url, display.url).pathname;
    if (!["/api/desktop-apps/qa/editor/vnc", `/api/desktop-instances/${account.id}/vnc`].includes(path)) {
      socket.destroy();
      return;
    }
    const upstream = http.get(display.url + "/api/vnc", { headers: req.headers });
    upstream.on("error", () => socket.destroy());
    upstream.on("upgrade", (response, remote, data) => {
      socket.on("error", () => remote.destroy());
      remote.on("error", () => socket.destroy());
      socket.write("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n" +
        "Sec-WebSocket-Accept: " + response.headers["sec-websocket-accept"] + "\r\n\r\n");
      if (data.length) socket.write(data);
      if (head.length) remote.write(head);
      socket.pipe(remote).pipe(socket);
    });
  });
  await new Promise(resolve => server.listen(0, "127.0.0.1", resolve));
  return {
    url: `http://127.0.0.1:${server.address().port}`,
    async close() {
      await display.close();
      server.closeAllConnections();
      await new Promise(resolve => server.close(resolve));
    },
  };
}

for (const native of [false, true]) {
  const first = request(editor, true), second = request(editor), last = request(editor);
  const independent = request(account.id);
  const uploads = [request("default"), first, independent, second, last];
  const choices = [], transfers = [], actions = [];
  let release;
  const delayedCancel = new Promise(resolve => { release = resolve; });
  const display = await uploadDisplay(async (req, res) => {
    const url = new URL(req.url, display.url);
    const id = url.pathname.split("/").at(-1);
    const chunks = [];
    for await (const chunk of req) chunks.push(chunk);
    transfers.push([id, url.searchParams.get("name"), Buffer.concat(chunks).toString()]);
    if (id === last.id) res.writeHead(400).end("文件传递失败");
    else res.end('{"ok":true}');
  });
  let fixture;
  try {
    fixture = await createWorkbench({
      mockWebSockets: false, url: display.url,
      nativeRequest({ action, multiple, id }) {
        if (action === "chooseUploadFiles") {
          choices.push(multiple);
          return choices.length === 1 ? { canceled: true } : { fileSelection: "opaque", count: 1 };
        }
        if (action === "uploadHostFiles") {
          transfers.push(id);
          if (id === second.id) throw new Error("文件传递失败");
          return { ok: true, count: 1, paths: [] };
        }
        return true;
      },
      async beforeNavigate(page, state) {
        await page.clock.install();
        state.status.ready = state.status.local_vm_storage = state.status.vm_running = true;
        state.status.account_desktops_supported = true;
        state.status.desktop_catalog_revision = 1;
        await page.route("**/api/desktop-instances**", route => route.fulfill({ json: {
          supported: true, instances: [{ id: "default", running: true }, account], accounts: [], redirects: {}, password: "fixture",
        } }));
        await page.route("**/api/host-tools**", route => route.fulfill({ json: {
          enabled: true, available: true, plugins: [plugin], catalog: [], entries: [], drafts: [],
        } }));
        await page.route("**/api/desktop-apps/qa/editor/**", route => route.fulfill({ json: {
          installed: true, running: true, id: editor, password: "fixture",
        } }));
        await page.route("**/api/input/files/**", async route => {
          const req = route.request(), url = new URL(req.url()), path = url.pathname.split("/").at(-1);
          if (path === "requests") return route.fulfill({ json: { uploads, downloads: [], opens: [] } });
          if (url.pathname.startsWith("/api/input/files/desktop/")) return route.continue();
          actions.push([path, req.postDataJSON()]);
          if (path === "cancel" && actions.length <= (native ? 2 : 3)) {
            return route.fulfill({ status: native || actions.length === 2 ? 409 : 503, body: "暂时无法取消" });
          }
          if (!native && path === "cancel" && req.postDataJSON().id === last.id) await delayedCancel;
          return route.fulfill({ json: { ok: true } });
        });
      },
    });
    const { page, errors } = fixture;
    page.setDefaultTimeout(10000);
    if (!native) await page.evaluate(() => { delete window.webkit.messageHandlers.cage; });
    const open = page.getByRole("button", { name: "打开 QA Editor", exact: true });
    await open.waitFor();
    // Do not let a wall-clock poll race the first cancellations on slow CI.
    await page.clock.pauseAt(new Date(await page.evaluate(() => Date.now()) + 1000));
    await open.click();
    const canvas = page.locator(".plugin-desktop-app canvas");
    await canvas.waitFor();
    const dialog = page.locator(".browser-upload-body");
    const waitActions = async (count, advanceMs = 0) => {
      for (let i = 0; i < 80 && actions.length < count; i++) {
        // The route sees finish before its response schedules the next poll.
        // Step the paused clock within the same budget while the reply settles.
        if (advanceMs > 0) {
          const step = Math.min(100, advanceMs);
          await page.clock.fastForward(step);
          advanceMs -= step;
        }
        await page.waitForTimeout(25);
      }
      assert.equal(actions.length, count);
    };
    const nextPoll = async () => {
      const response = page.waitForResponse("**/api/input/files/desktop/requests");
      await page.clock.fastForward(5000);
      await (await response).finished();
      await page.clock.runFor(50);
    };
    if (!native) {
      const file = { name: "中文 +.txt", mimeType: "text/plain", buffer: Buffer.from("shared sample") };
      await dialog.locator("input[multiple]").setInputFiles(file);
      await dialog.locator("input:not([multiple]):enabled").waitFor();
      await page.getByRole("button", { name: "取消上传" }).click();
      await dialog.locator("input:enabled").setInputFiles(file);
      await dialog.waitFor({ state: "detached" });
      await page.getByText(/请重新点击上传按钮/).first().waitFor();
      await waitActions(3);
      assert.deepEqual(transfers, [first, last].map(item => [item.id, file.name, file.buffer.toString()]));
      await page.clock.fastForward(5000);
      await waitActions(5);
      const cancel = id => actions.filter(([path, payload]) => path === "cancel" && payload.id === id).length;
      assert.equal(cancel(second.id), 2);
      assert.equal(cancel(last.id), 2);
      assert.deepEqual(actions[0], ["finish", body(first)]);
      for (const [, payload] of actions.slice(1)) assert.equal(payload.desktop, editor);
      // Don't repeat an acknowledged or still in-flight cancellation.
      await nextPoll();
      assert.equal(actions.length, 5);
      const confirmed = page.waitForResponse("**/api/input/files/cancel");
      release();
      await (await confirmed).finished();
      await nextPoll();
      assert.equal(actions.length, 5);
      assert.ok(!await dialog.isVisible());
    } else {
      await waitActions(3);
      await waitActions(5, 5000);
      assert.deepEqual(choices, [true, false, false], "reopening a native chooser or blocking other uploads");
      assert.deepEqual(transfers, [second.id, last.id]);
      assert.deepEqual(actions, [["cancel", body(first)], ["cancel", body(second)], ["finish", body(last)], ["cancel", body(first)], ["cancel", body(second)]]);
    }
    await page.clock.resume();
    await canvas.click();
    await page.getByRole("button", { name: "工作台", exact: true }).click();
    await page.getByRole("button", { name: "Claude Desktop", exact: true }).click();
    await page.getByRole("button", { name: /工作账号.*运行中/ }).press("Enter");
    if (!native) await page.getByRole("button", { name: "取消上传" }).click();
    await waitActions(6);
    assert.deepEqual(actions.at(-1), [native ? "finish" : "cancel", body(independent)]);
    await page.locator(".account-desktop-screen canvas").click();
    assert.deepEqual(errors, []);
    console.log(native ? "Native bridge" : "Web", "PASS: plugin upload, cancel, failure and stale requests across three instances");
  } finally {
    release();
    await fixture?.browser.close();
    await display.close();
  }
}
