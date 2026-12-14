// Use the production workbench with Playwright's isolated transport fixture.
import assert from "node:assert/strict";
import { createWorkbench } from "./workbench-fixture.mjs";

const { browser, page, state, errors } = await createWorkbench({ url: process.env.CAGE_UI_URL });
try {
  const id = "b".repeat(24);
  const rows = [{ id: "default", label: "演示", number: 0 }, { id, label: "演示", number: 2 }];
  const actions = [];
  let last;
  state.status.ready = state.status.vm_running = state.status.account_desktops_supported = true;
  state.status.desktop_catalog_revision = 1;
  const target = { id: "123456789abc", target: id, kind: "desktop-instance-start" };
  await page.route("**/api/desktop-instances", route => route.fulfill({ json: {
    supported: true, accounts: [], redirects: {}, instances: rows.map(r => ({ ...r, running: r.id === last })),
  }}));
  await page.route("**/api/desktop-picker", route => route.fulfill({ json: {
    rows, last, revision: (last ? "f" : "e").repeat(64),
  }}));
  await page.route("**/api/desktop-picker/*", route => {
    actions.push([new URL(route.request().url()).pathname, route.request().postDataJSON()]);
    return route.fulfill({ json: { ...target, running: true } });
  });
  await page.route("**/api/agent/jobs/*", route => {
    if (actions.length === 1) return route.fulfill({ json: { ...target, running: false, error: "test failure" } });
    last = id;
    return route.fulfill({ json: { ...target, running: false } });
  });
  await page.reload();
  await page.locator('.account-desktop-nav > button.sidebar-link[aria-expanded="false"]').click();
  const show = page.getByRole("button", { name: "切换 Desktop", exact: true });
  await show.click();
  const panel = page.locator(".desktop-picker-dialog");
  const search = panel.getByRole("searchbox");
  const button = panel.locator('[data-do="open"]');
  const row = panel.locator('[data-key="' + id + '"]');
  await row.click();
  await search.fill("nobody");
  assert.ok(await button.isDisabled());
  await search.press("Escape");
  await row.waitFor();
  assert.ok(await button.isEnabled());
  if (process.env.PICKER_CAPTURE) await page.screenshot({path: process.env.PICKER_CAPTURE});
  await button.click();
  await panel.getByRole("alert").waitFor();
  assert.equal(last, undefined);
  await panel.locator('[data-do="retry"]').click();
  await panel.waitFor({ state: "detached" });
  await page.locator("#desktop-pane-" + id).waitFor();
  assert.deepEqual(actions, Array(2).fill(["/api/desktop-picker/" + id, { revision:"e".repeat(64) }]));
  await show.click();
  await panel.locator('[aria-current="true"]').waitFor();
  assert.equal(await row.getAttribute("aria-current"), "true");
  assert.match(await row.innerText(), /上次使用/);
  await panel.getByRole("button", { name: "关闭", exact: true }).click();
  assert.deepEqual(errors, []);
  console.log("PASS picker: duplicate labels, filter, escape, failed job, retry, presentation and reopen");
} finally {
  await browser.close();
}
