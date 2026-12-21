// Isolated workbench with real dialog buttons and file polling, no guest or host files.
import assert from "node:assert/strict";
import { createWorkbench } from "./workbench-fixture.mjs";

let opens = [], downloads = [], polls = 0;
const completed = [], actions = [];
const { page, browser, errors } = await createWorkbench({
  clientContext: { mode: "local", connection_id: "local", client_platform: "windows",
    server_platform: "windows", connection: { state: "disconnected" } },
  nativeRequest: async ({ action }) => { actions.push(action); return null; },
  beforeNavigate: async (page, state) => {
    state.status.ready = state.status.vm_running = true;
    state.settings.project_file_cache = true;
    await page.route("**/api/input/files/desktop/requests", route => {
      polls++;
      return route.fulfill({ json: { uploads: [], opens, downloads } });
    });
    await page.route("**/api/input/files/desktop/open", route => {
      completed.push(route.request().postDataJSON());
      return route.fulfill({ json: { ok: true } });
    });
  },
});
try {
  page.setDefaultTimeout(8000);
  console.log("Chrome", browser.version());
  await page.getByRole("button", { name: "Claude Desktop", exact: true }).click();
  const reveal = page.getByRole("dialog", { name: "允许在本机显示文件位置？" });
  const quit = page.getByRole("dialog", { name: "退出 Claude Haven" });
  for (const method of ["取消", "Escape", "关闭面板"]) {
    opens = [{ id: method, desktop: "default" }];
    await reveal.waitFor();
    const before = polls;
    await page.evaluate(() => window.cageNativeAction("quit"));
    await quit.waitFor();
    if (method === "关闭面板") {
      opens = [{ id: "during-quit", desktop: "default" }];
      await page.waitForResponse(response => response.url().endsWith("/api/input/files/desktop/open") &&
        response.request().postDataJSON().id === "during-quit");
      assert.equal(await quit.isVisible(), true);
      assert.equal(completed.at(-1).error, "已取消在本机显示文件");
    }
    if (method === "Escape") await page.keyboard.press(method);
    else await quit.getByRole("button", { name: method, exact: true }).click();
    await quit.waitFor({ state: "hidden" });
    await page.waitForResponse("**/api/input/files/desktop/requests");
    assert.ok(polls > before);
    assert.deepEqual(completed.filter(r => r.id === method),
      [{ id: method, stage: "complete", error: "已取消在本机显示文件" }]);
    assert.ok(!actions.includes("desktopFileAction") && !actions.includes("quitNow"));
    console.log(method, { before, after: polls, completed: completed.length });
  }
  assert.equal(completed.length, 4);

  opens = [];
  const feedback = page.locator(".status-feedback");
  for (const delay of [150, 1200, 5200]) {
    downloads = [{ id: String(delay), name: "example", openError: "打开失败", autoPrompt: false }];
    await page.locator(".status-feedback.error").waitFor();
    const errorColor = await feedback.evaluate(el => getComputedStyle(el).color);
    await new Promise(resolve => setTimeout(resolve, delay));
    await page.getByRole("button", { name: "刷新项目文件", exact: true }).click();
    await feedback.filter({ hasText: "项目文件已刷新" }).waitFor();
    const color = await feedback.evaluate(el => getComputedStyle(el).color);
    assert.notEqual(color, errorColor);
    assert.equal(await feedback.evaluate(el => el.classList.contains("error")), false);
    console.log("refresh", { delay, errorColor, color });
  }
  assert.deepEqual(errors, []);
} finally {
  await browser.close();
}
