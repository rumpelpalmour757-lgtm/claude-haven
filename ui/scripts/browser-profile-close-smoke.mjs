import assert from "node:assert/strict";
import { createWorkbench } from "./workbench-fixture.mjs";

// Only the legacy multi-profile view is in scope. Windows retains its single-browser policy.
const account = {
  id: "a".repeat(24), label: "测试", email: "test@example.invalid", enabled: true,
  number: 1, status: "ready", source: "managed",
};
const clientContext = {
  mode: "local", connection_id: "a".repeat(64), client_platform: "darwin",
  server_platform: "darwin", connection: { state: "connected" },
};
const success = "已关闭环境并加密保存 Cookie";

for (const view of ["cards", "list"]) {
  for (const mode of ["missing", "save_failed", "close_failed", "unknown", "conflict", "success"]) {
    const profile = {
      id: "b".repeat(24), name: "合成档案", number: 1, running: true, tab_count: 1,
      group: "测试组", fingerprint: {},
    };
    const { page, browser, errors } = await createWorkbench({
      clientContext,
      beforeNavigate: async (page, state) => {
        Object.assign(state.status, {
          ready: true, vm_running: true, standard_desktops: true,
          account_desktops_supported: true, single_desktop: false, desktop_catalog_revision: 1,
        });
        await page.addInitScript((view) => localStorage.setItem("nativecage-bp-view", view), view);
        await page.route("**/api/claude-accounts*", (route) => route.fulfill({
          json: { terminal_handoff: true, single_desktop: false, isolated: false, accounts: [account], detection_status: "ready" },
        }));
        await page.route("**/api/desktop-instances", (route) => route.fulfill({
          json: { supported: true, single_desktop: false, accounts: [account], redirects: {}, instances: [{ id: "default", label: "主桌面", number: 0 }] },
        }));
        await page.route("**/api/browser-profiles", (route) => route.fulfill({ json: { ready: true, profiles: [profile] } }));
        await page.route("**/api/browser-profiles/*/close", (route) => {
          assert.equal(route.request().method(), "POST");
          assert.ok(route.request().url().endsWith("/" + profile.id + "/close"));
          if (mode === "unknown") {
            Object.assign(profile, { running: false, runtime_unknown: true });
            return route.fulfill({ status: 500, contentType: "text/plain", body: "Synthetic failure /private/synthetic" });
          }
          if (mode === "save_failed" || mode === "close_failed") profile.close_issue = mode;
          if (mode !== "close_failed" && mode !== "conflict") profile.running = false;
          const receipt = { ok: true, id: profile.id };
          if (mode !== "missing") Object.assign(receipt, { closed: mode !== "close_failed", cookie_saved: mode !== "save_failed" });
          return route.fulfill({ json: receipt });
        });
      },
    });
    try {
      const button = (name) => page.getByRole("button", { name, exact: true });
      await button("Claude 账号管理").click();
      await button("多环境工作台").click();
      const row = page.locator(view === "cards" ? ".bp-card" : ".bp-table tbody tr").filter({ hasText: profile.name });
      await row.getByRole("button", { name: "关闭", exact: true }).click();
      const status = { save_failed: "Cookie · 保存失败", close_failed: "关闭环境失败", unknown: "状态未知" }[mode] || "已停止";
      if (mode === "conflict") await row.getByText(/运行中/).first().waitFor();
      else await row.getByText(status, { exact: true }).waitFor();
      const toast = mode === "success" ? success : ["missing", "conflict"].includes(mode) ? "状态未知" : status;
      await page.locator(".status-feedback").filter({ hasText: toast }).waitFor();
      if (profile.close_issue) assert.ok(await row.getByRole("button", { name: "关闭", exact: true }).isEnabled());
      const text = await page.locator("body").innerText();
      assert.equal(text.includes(success), mode === "success");
      assert.doesNotMatch(text, /Synthetic failure|private\/synthetic/);
      assert.deepEqual(errors, []);
      console.log("Profile close passed", view, mode);
    } finally {
      await browser.close();
    }
  }
}
