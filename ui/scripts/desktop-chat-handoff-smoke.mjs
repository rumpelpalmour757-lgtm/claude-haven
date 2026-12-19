// Run against the UI dev server. Both input fields and accounts are synthetic.
import assert from "node:assert/strict";
import { mkdtemp, rm, writeFile } from "node:fs/promises";
import { createRequire } from "node:module";
import { tmpdir } from "node:os";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)(process.env.CAGE_PLAYWRIGHT_MODULE || "playwright");
const origin = process.env.CAGE_UI_URL || "http://127.0.0.1:5173";
const browser = await chromium.launch({ headless: true, executablePath: process.env.CAGE_TEST_BROWSER_PATH });
const page = await browser.newPage();
const errors = [], writes = [];
const folder = await mkdtemp(join(tmpdir(), "desktop-chat-"));
const file = join(folder, "conversations.json");
const connection = { desktop_gateway: true, mode: "local", client_only: false, client_platform: "windows",
  connection_id: "a".repeat(64), connection: { state: "connected" } };
const first = { id: "default", label: "A", account_id: "1".repeat(24), generation: 1, running: true, account_bound: true };
const second = { ...first, id: "b".repeat(24), label: "B", account_id: "2".repeat(24) };
let current = first;
const show = (desktop, context = connection) => {
  current = desktop;
  return page.evaluate(args => window.showDesktop(...args), [desktop, context]);
};
const dialog = page.getByRole("dialog");
const open = () => page.getByRole("button", { name: "接续聊天" }).click();
const editor = dialog.getByRole("textbox");
const confirm = dialog.getByRole("checkbox");
const submit = dialog.getByRole("button", { name: "粘贴草稿" });
const closed = () => dialog.waitFor({ state: "detached" });
try {
  page.on("pageerror", error => errors.push(error.message));
  await page.route("**/api/**", route => {
    const request = route.request();
    if (request.method() !== "GET") writes.push(request.postDataJSON());
    const responses = {
      "/api/client/context": connection,
      "/api/account": { exists: true, unlocked: true },
      "/api/input": { available: true, context: "a".repeat(32) },
      "/api/desktop-instances": { supported: true, instances: [{ ...current, chat_ready: true }] },
      "/api/claude-accounts": { accounts: [{ id: current.account_id, desktop_instance_id: current.id, desktop_status: "ready" }] },
    };
    const json = responses[new URL(request.url()).pathname];
    return json ? route.fulfill({ json }) : route.abort();
  });
  await page.route(new URL("/", origin).href, route => route.fulfill({
    contentType: "text/html; charset=utf-8", body: '<div id="test"></div>',
  }));
  await page.goto(origin);
  await page.evaluate(async () => {
    const { default: runtime } = await import("/@react-refresh");
    runtime.injectIntoGlobalHook(window);
    window.$RefreshReg$ = () => {};
    window.$RefreshSig$ = () => type => type;
    window.__vite_plugin_react_preamble_installed__ = true;
    window.field = "a".repeat(32);
    await import("/scripts/desktop-chat-handoff-fixture.jsx");
    window.cageNativeBridge = { postMessage: () => new Promise(() => {}) };
  });
  await show(first);
  await open();
  await page.waitForFunction(() => document.activeElement?.tagName === "TEXTAREA");
  await writeFile(file, "{invalid private content");
  await dialog.locator('input[type="file"]').setInputFiles(file);
  await dialog.getByRole("alert").waitFor();
  assert.doesNotMatch(await dialog.innerText(), /private content/);
  assert.equal(await editor.inputValue(), "");
  await writeFile(file, JSON.stringify([
    { name: "Skip", chat_messages: [{ sender: "human", text: "other chat" }] },
    { name: "Pick", chat_messages: [{ sender: "human", text: "question" },
      { sender: "assistant", content: [{ type: "thinking", text: "secret" }, { type: "text", text: "answer" }] }] },
  ]));
  const chooser = page.waitForEvent("filechooser");
  await dialog.getByRole("button", { name: "打开文件" }).click();
  await (await chooser).setFiles(file);
  await dialog.getByRole("combobox").focus();
  assert.equal(await editor.inputValue(), "");
  await page.keyboard.press("End");
  await page.keyboard.press("Enter");
  await page.waitForFunction(() => document.querySelector("textarea")?.value === "Human: question\n\nAssistant: answer");
  assert.ok(await submit.isDisabled());
  await confirm.check();
  await editor.fill("edited");
  assert.ok(await submit.isDisabled());
  await confirm.check();
  await submit.click();
  await closed();
  await show(second);
  await open();
  await editor.fill("🌿".repeat(2049));
  await dialog.getByRole("alert").waitFor();
  assert.ok(await confirm.isDisabled());
  await editor.fill("fresh chat");
  await confirm.check();
  await submit.click();
  await closed();
  await open();
  await editor.fill("stale");
  await confirm.check();
  await page.evaluate(() => { window.field = "b".repeat(32); });
  await submit.click();
  await dialog.getByRole("alert").waitFor();
  assert.equal(await editor.inputValue(), "");
  await page.keyboard.press("Escape");
  await closed();
  await open();
  await editor.fill("commit rejected");
  await confirm.check();
  await page.evaluate(() => { window.rejectCommit = true; });
  await submit.click();
  await dialog.getByRole("alert").waitFor();
  await page.keyboard.press("Escape");
  await closed();
  await open();
  await editor.fill("discard on lock");
  await confirm.check();
  let resume;
  const hold = new Promise(resolve => { resume = resolve; });
  await page.route("**/api/desktop-instances", async route => {
    await hold;
    await route.fallback();
  }, { times: 1 });
  const pending = page.waitForRequest("**/api/desktop-instances");
  await submit.click();
  await pending;
  await page.evaluate(() => window.dispatchEvent(new Event("cage-account-locked")));
  await closed();
  const finished = page.waitForResponse("**/api/desktop-instances");
  resume();
  await finished;
  await open();
  assert.equal(await editor.inputValue(), "");
  await show({ ...second, generation: 2 });
  await closed();
  await show(first, { ...connection, mode: "remote" });
  await page.locator(".desktop-chat-toolbar").waitFor({ state: "detached" });
  assert.deepEqual(writes.map(value => value.mode), ["status", "status", "begin", "commit"]);
  assert.ok(writes.every(value => value.target === "desktop" && value.id === "desktop"));
  assert.equal(writes[2].context, "a".repeat(32));
  assert.equal(writes[3].session, writes[2].session);
  assert.equal(writes[3].text, "edited");
  const requests = await page.evaluate(() => window.requests);
  assert.ok(requests.every(([id]) => id === second.id));
  assert.deepEqual(requests.filter(([, value]) => value.mode === "commit").map(([, value]) => value.text),
    ["fresh chat", "commit rejected"]);
  assert.equal(requests[2][1].context, "a".repeat(32));
  assert.equal(requests[3][1].session, requests[2][1].session);
  assert.deepEqual(errors, []);
  console.log("Desktop chat handoff passed");
} finally {
  await browser.close();
  await rm(folder, { recursive: true, force: true });
}
