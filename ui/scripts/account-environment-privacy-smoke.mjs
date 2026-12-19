// Isolated Windows launcher and guest fixtures. No account, service or VM is used.
import assert from "node:assert/strict";
import { createWorkbench } from "./workbench-fixture.mjs";

const connection = "a".repeat(64);
const profile = { id: "b".repeat(24), desktop_instance_id: "c".repeat(24), label: "Secret alias",
  email: "private@example.invalid", number: 9, status: "ready", enabled: true, source: "managed", browser_profile: true };
const rows = [{ id: "handle-1", name: "Private VM" }, { id: "handle-2", name: "other@example.invalid" }];
const secrets = [profile.label, profile.email, "Private default", ...rows.map(row => row.name)];
const actions = [], writes = [];
let pinned = false, prefsFailed = false;
const status = () => ({ phase: "idle", message: rows[0].name + " · " + rows[1].name,
  windows: rows.map((row, index) => ({ id: row.id, phase: "active", keepRunning: index === 0 && pinned })) });
const { browser, page, errors } = await createWorkbench({
  clientContext: { mode: "local", connection_id: connection, desktop_gateway: true, client_platform: "windows",
    server_platform: "windows", connection: { state: "connected" } },
  nativeRequest({ action, id, enabled, connection_id }) {
    if (action === "listAccountEnvironments") return { environments: rows, unavailable: 0 };
    if (action === "accountQueueStatus") return status();
    if (action === "setAccountKeepRunning" || action === "openAccountEnvironment") {
      const index = rows.findIndex(row => row.id === id);
      assert.notEqual(index, -1, "handle must be current");
      actions.push([action, id, connection_id, enabled]);
      rows[index].id = "rotated-" + actions.length;
      if (action === "setAccountKeepRunning") pinned = enabled;
      return { next: rows[index].id, status: status() };
    }
    return null;
  },
  beforeNavigate: async (page, state) => {
    await page.addInitScript(() => Object.defineProperty(window, "cageAccountMode", { value: "launcher" }));
    Object.assign(state.status, { ready: true, vm_running: true, single_browser: true, browser_owner: "main",
      standard_desktops: true, single_desktop: false, account_desktops_supported: true, desktop_catalog_revision: 1 });
    await page.route("**/api/claude-accounts*", route => {
      const request = route.request();
      if (request.method() !== "GET" && request.postDataJSON().action !== "usage_panel") writes.push(request.url());
      return route.fulfill({ json: { terminal_handoff: true, single_desktop: false, accounts: [profile], detection_status: "ready" } });
    });
    await page.route("**/api/desktop-instances", route => route.fulfill({ json: { supported: true, single_desktop: false,
      accounts: [profile], instances: [{ id: "default", label: "Private default", number: 0 }], redirects: {} } }));
    await page.route("**/api/desktop-instances/*/preferences", route => {
      if (route.request().method() !== "GET") writes.push(route.request().url());
      if (!prefsFailed) {
        prefsFailed = true;
        return route.fulfill({ status: 409, contentType: "text/plain", body: profile.label + " · " + profile.email });
      }
      return route.fulfill({ json: { timezone: "Asia/Taipei" } });
    });
  },
});
const button = name => page.getByRole("button", { name, exact: true });
const toggle = button("隐藏 Claude 账号名和邮箱");
const firstPin = button("保持运行 · #01 独立账号环境");
async function checkPrivacy() {
  await firstPin.waitFor();
  const markup = await page.locator("body").innerHTML();
  for (const secret of secrets) assert.ok(!markup.includes(secret), "visible identity: " + secret);
}
try {
  page.setDefaultTimeout(12000);
  await button("保持运行 · Private VM").waitFor();
  await button("Claude 账号管理").click();
  await page.getByRole("article", { name: "#09 Secret alias", exact: true }).waitFor();
  await toggle.click();
  await page.getByRole("article", { name: "#09", exact: true }).waitFor();
  assert.equal(await button("打开账号浏览器").count(), 0);
  assert.equal(await button("多环境工作台").count(), 0);
  await checkPrivacy();
  await button("桌面设置").click();
  const dialog = page.getByRole("dialog", { name: "桌面设置" });
  await dialog.getByText("#09", { exact: true }).waitFor();
  await dialog.getByRole("alert").waitFor();
  await checkPrivacy();
  await dialog.getByRole("button", { name: "重试", exact: true }).click();
  await dialog.getByText("Asia/Taipei", { exact: true }).first().waitFor();
  await checkPrivacy();
  await dialog.getByRole("button", { name: "取消", exact: true }).click();
  await firstPin.click();
  await firstPin.and(page.locator('[aria-pressed="true"]')).waitFor();
  await button("#01 独立账号环境").click();
  await page.locator('.account-desktop-list[aria-busy="false"]').waitFor();
  assert.deepEqual(actions, [["setAccountKeepRunning", "handle-1", connection, true],
    ["openAccountEnvironment", "rotated-1", connection, undefined]]);
  await checkPrivacy();
  await page.reload();
  await checkPrivacy();
  await page.locator("button[data-terminal-location]").first().click();
  await page.getByRole("menuitem", { name: /Claude/ }).first().click();
  await page.getByRole("combobox", { name: "启动账号" }).click();
  await page.getByRole("option", { name: "#09", exact: true }).waitFor();
  await checkPrivacy();
  await page.keyboard.press("Escape");
  await page.keyboard.press("Escape");
  await button("Claude 账号管理").click();
  await toggle.click();
  await button("保持运行 · Private VM").waitFor();
  await page.getByRole("article", { name: "#09 Secret alias", exact: true }).waitFor();
  assert.deepEqual(writes, []);
  assert.deepEqual(errors, []);
  console.log("Windows private environment names, queue, pins, desktop settings and terminal picker passed.");
} finally {
  await browser.close();
}
