// Real XMLHttpRequest against a local fixture. Drop B's reply after its bytes
// arrived. A matching single-use receipt is the only reason to continue to C.
import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { createWorkbench } from "./workbench-fixture.mjs";

for (const mode of ["matched", "wrong owner", "missing"]) {
  const { browser, page, state, errors } = await createWorkbench();
  try {
    const id = randomUUID();
    const received = [], probes = [], actions = [];
    let selections = [], key;
    await page.route("**/api/browser/tabs", route => route.fulfill({
      json: { tabs: state.tabs, active: state.active, downloads: [], uploads: selections },
    }));
    await page.route(`**/api/input/files/browser/${id}?*`, async route => {
      const request = route.request();
      const name = new URL(request.url()).searchParams.get("name");
      received.push([name, request.postDataBuffer().toString()]);
      if (name === "B.txt") {
        key = request.headers()["x-haven-upload-receipt"];
        return route.abort("failed");
      }
      return route.fulfill({ json: { ok: true, name } });
    });
    await page.route("**/api/input/files/receipt", route => {
      const query = route.request().postDataJSON();
      probes.push(query);
      if (mode === "missing") return route.fulfill({ status: 409, body: "" });
      if (mode === "wrong owner") return route.fulfill({ json: { ...query, ok: true, id: randomUUID() } });
      return route.fulfill({ json: { ...query, ok: true } });
    });
    await page.route("**/api/browser/upload-*", route => {
      actions.push([route.request().url().split("-").at(-1), route.request().postDataJSON().id]);
      selections = [];
      return route.fulfill({ json: { ok: true } });
    });
    state.status.vm_running = state.status.ready = true;
    await page.reload();
    await page.getByRole("button", { name: "打开浏览器", exact: true }).click();
    await page.evaluate(() => { delete window.webkit; delete window.cageNativeBridge; });
    selections = [{ id, tabId: "tab-1", multiple: true }];
    const dialog = page.getByRole("dialog", { name: "上传本机文件" });
    const files = ["A", "B", "C"].map(text => ({
      name: text + ".txt", mimeType: "text/plain", buffer: Buffer.from(text),
    }));
    await dialog.locator('input[type="file"]').setInputFiles(files, { timeout: 10000 });
    await dialog.waitFor({ state: "hidden", timeout: 10000 });
    assert.match(key, /^[0-9a-f-]{36}$/);
    assert.deepEqual(probes, [{ target: "browser", id, name: "B.txt", receipt: key }]);
    assert.deepEqual(received, files.slice(0, mode === "matched" ? 3 : 2).map(f => [f.name, f.buffer.toString()]));
    assert.deepEqual(actions, [[mode === "matched" ? "finish" : "cancel", id]]);
    assert.deepEqual(errors, []);
    console.log("PASS: browser upload receipt", mode);
  } finally {
    await browser.close();
  }
}
