// Two WebViews sharing a synthetic controller. State changes in the first
// view are observed by the second through its normal status reads, never by
// calling React handlers or injecting a "locked" event.
import assert from "node:assert/strict";
import { createWorkbench } from "./workbench-fixture.mjs";

const account = (label, unlocked) => ({
  exists: true,
  device_binding: "fixture-directory-" + label,
  username: "fixture-name-" + label,
  unlocked,
  recovery_ready: true,
  require_authentication: !unlocked,
});
const fixture = await createWorkbench({
  clientContext: {
    mode: "local", desktop_gateway: true, connection_id: "fixture-windows",
    client_platform: "windows", server_platform: "windows", connection: { state: "connected" },
  },
  beforeNavigate: async (_page, state) => { state.account = account("A", true); },
  nativeRequest: async ({ action }) => action === "accountDevice" ? { supported: false } : true,
});
const { browser, context, page, state, errors } = fixture;
const menu = (tab, label) => tab.getByRole("button", { name: "账户菜单，fixture-name-" + label, exact: true });
const password = tab => tab.getByLabel("账户密码", { exact: true });
const freshPassword = async tab => {
  await password(tab).waitFor({ timeout: 17000 });
  assert.equal(await password(tab).inputValue(), "");
  assert.equal(await password(tab).getAttribute("type"), "password");
  assert.equal(await tab.locator(".account-trigger").count(), 0);
  assert.doesNotMatch(await tab.locator("body").innerText(), /fixture-name-/);
};
const lock = async (tab, label) => {
  await menu(tab, label).click();
  await tab.getByRole("menuitem", { name: /锁定 Claude Haven/ }).click();
};
try {
  const second = await context.newPage();
  await second.goto(page.url());
  await menu(second, "A").waitFor();
  await lock(page, "A");
  await Promise.all([page, second].map(freshPassword));
  assert.equal(state.account.unlocked, false);

  // Password typing on one page, recovery fields on the other.
  await password(page).fill("previous-password-draft");
  await page.getByRole("button", { name: "显示账户密码", exact: true }).click();
  assert.equal(await password(page).getAttribute("type"), "text");
  await second.getByRole("button", { name: "忘记密码？" }).click();
  await second.getByLabel("已保存的恢复密钥", { exact: true }).fill("previous-recovery-draft");
  await second.getByLabel("新密码", { exact: true }).fill("new-password-draft");
  await second.getByLabel("确认新密码", { exact: true }).fill("new-password-draft");
  // A routine read of the same locked account must not erase active typing.
  await Promise.all([page, second].map(tab => tab.waitForResponse(
    r => new URL(r.url()).pathname === "/api/account" && r.ok(), { timeout: 17000 },
  )));
  assert.equal(await password(page).inputValue(), "previous-password-draft");
  assert.equal(await second.getByLabel("已保存的恢复密钥", { exact: true }).inputValue(), "previous-recovery-draft");
  state.account = account("B", false);
  await page.waitForFunction(() => document.querySelector("input[type=password]")?.value === "", null, { timeout: 17000 });
  await Promise.all([page, second].map(freshPassword));
  assert.equal(await second.locator(".account-recovery").count(), 0);
  await second.getByRole("button", { name: "忘记密码？" }).click();
  for (const name of ["已保存的恢复密钥", "新密码", "确认新密码"]) {
    assert.equal(await second.getByLabel(name, { exact: true }).inputValue(), "");
  }
  await second.getByRole("button", { name: "返回密码登录" }).click();
  await password(page).fill(state.accountPassword);
  await page.getByRole("button", { name: "解锁 Claude Haven", exact: true }).click();
  await Promise.all([page, second].map(tab => menu(tab, "B").waitFor({ timeout: 17000 })));

  // No intermediate lock screen between two open environments.
  await menu(second, "B").click();
  await second.getByRole("menuitem", { name: "设置", exact: true }).click();
  await second.getByLabel("用户名", { exact: true }).fill("previous-profile-draft");
  state.account = account("A", true);
  await Promise.all([page, second].map(tab => menu(tab, "A").waitFor({ timeout: 17000 })));
  assert.equal(await second.locator(".account-profile").count(), 0);
  await menu(second, "A").click();
  await second.getByRole("menuitem", { name: "设置", exact: true }).click();
  assert.equal(await second.getByLabel("用户名", { exact: true }).inputValue(), "fixture-name-A");
  assert.deepEqual(errors, []);
  console.log("PASS: shared lock, locked A/B password and recovery forms, unlocked B/A profile draft");
} finally { await browser.close(); }
