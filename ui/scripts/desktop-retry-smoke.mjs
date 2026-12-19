// A retry must recover without waiting for the next five-second polling cycle.
import assert from "node:assert/strict";
import { createWorkbench } from "./workbench-fixture.mjs";

const { browser, page, state, errors } = await createWorkbench({
  clientContext: { mode:"local", connection_id:"a".repeat(64), desktop_gateway:true,
    client_platform:"windows", server_platform:"windows", connection:{state:"connected"} },
  beforeNavigate: async page => page.addInitScript(() => {
    Object.defineProperty(window, "cageAccountMode", { value:"launcher" });
    const schedule = window.setTimeout.bind(window);
    window.setTimeout = (callback, delay, ...args) => schedule(callback, delay === 5000 ? 60000 : delay, ...args);
  }),
});
try {
  page.setDefaultTimeout(10000);
  let count = 0;
  await page.route("**/api/claude-desktop", route => {
    if (++count === 1) return route.fulfill({ status:400, body:"temporary failure" });
    return route.fulfill({ json:{ installed:false, running:false, failed:false } });
  });
  Object.assign(state.status, { ready:true, vm_running:true, single_browser:true, browser_owner:"main" });
  await page.reload();
  const button = name => page.getByRole("button", { name, exact:true });
  await button("Claude Desktop").click();
  const error = page.locator(".claude-desktop-view [role=alert]");
  await error.waitFor();
  assert.equal(count,1);
  await button("重新读取状态").click();
  await button("下载并安装").waitFor();
  await error.waitFor({state:"hidden"});
  assert.equal(count,2);
  assert.equal(await button("重新读取状态").count(),0);
  assert.deepEqual(errors,[]);
  console.log("PASS: Windows Desktop status recovered on manual retry without waiting for a poll");
} finally {
  await browser.close();
}
