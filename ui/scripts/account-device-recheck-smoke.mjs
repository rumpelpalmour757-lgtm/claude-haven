// A lock can invalidate an in-flight native check while the current result is
// still null. The old check must not be the only way to unblock registration.
import assert from "node:assert/strict";
import { createWorkbench } from "./workbench-fixture.mjs";

const pending = Promise.withResolvers();
let checks = 0;
const { browser, page, errors } = await createWorkbench({
  waitForReady: false,
  beforeNavigate: async (tab, state) => {
    Object.assign(state.account, { exists: false, unlocked: false, username: "", devices: {} });
    await tab.exposeFunction("fixtureDeviceChecks", () => checks);
    // Isolate the lock notification below from unrelated background requests.
    await tab.route("**/api/appearance/guest-theme", route => route.fulfill({ json: {} }));
  },
  nativeRequest: async ({ action, operation }) => {
    if (action !== "accountDevice" || operation !== "status") return true;
    checks++;
    return checks === 1 ? pending.promise : { supported: false };
  },
});
try {
  await page.getByLabel("用户名", { exact: true }).fill("fixture");
  await page.getByLabel("设置密码", { exact: true }).fill("synthetic-password");
  await page.getByLabel("确认密码", { exact: true }).fill("synthetic-password");
  await page.waitForFunction(async () => await window.fixtureDeviceChecks() > 0);
  const submit = page.getByRole("button", { name: "创建本地账户", exact: true });
  assert.equal(await submit.isDisabled(), true);
  await page.evaluate(() => window.dispatchEvent(new Event("cage-account-locked")));
  await page.waitForFunction(async () => await window.fixtureDeviceChecks() > 1, null, { timeout: 5000 });
  await submit.click({ trial: true, timeout: 5000 });
  // The old reply would advertise support for automatic device login.
  pending.resolve({ supported: true, device_status: { automatic: "available" } });
  await page.waitForResponse(r => new URL(r.url()).pathname === "/api/account", { timeout: 17000 });
  assert.equal(await submit.isEnabled(), true);
  assert.equal(await page.getByRole("checkbox", { name: /记住登录/ }).count(), 0);
  assert.deepEqual(errors, []);
  console.log("PASS: lock during device check starts a new check and discards the stale reply");
} finally {
  pending.resolve({ supported: false });
  await browser.close();
}
