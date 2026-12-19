// Real workbench and browser. The Windows launcher and CLI API use local fixtures.
import assert from "node:assert/strict";
import { chooseInline, createWorkbench } from "./workbench-fixture.mjs";

const scheduling = { mode: "balanced", switch_policy: "wait", manual_usage_only: false };
const accounts = ["a", "b", "c"].map((id, index) => ({
  id, label: "账号 " + id.toUpperCase(), number: index + 1, email: id + "@example.invalid",
  enabled: true, status: "ready", handoff_group: index ? "项目组" : "",
}));
const opened = { id: "new-session", account_id: "a", account_label: "账号 A", desktop_terminal_id: "new-terminal" };
const history = { id: "history", title: "上次的项目", account_id: "a", account_label: "账号 A", terminal_available: true };
let source = "12345678-1234-4321-abcd-123456789abc";
let isolated = false;
let policy = "wait";
const changes = [], switches = [], created = [];
const { browser, page, state, errors } = await createWorkbench({
  clientContext: { mode: "local", connection_id: "local", client_platform: "windows", server_platform: "windows" },
  beforeNavigate: async (page, state) => {
    Object.assign(state.status, { ready: true, vm_running: true, standard_desktops: true, single_desktop: false });
    history.workspace = state.settings.workspace;
    await page.route("**/api/claude-accounts*", route => {
      const body = route.request().postDataJSON();
      if (body?.action === "scheduling") {
        changes.push(body);
        Object.assign(scheduling, body.scheduling);
        if (body.order) accounts.sort((a, b) => body.order.indexOf(a.id) - body.order.indexOf(b.id));
      }
      if (body?.action === "update") Object.assign(accounts.find(a => a.id === body.id), body);
      return route.fulfill({ json: {
        terminal_handoff: !isolated, single_desktop: isolated, isolated,
        accounts: isolated ? accounts.slice(0, 1) : accounts, scheduling, detection_status: "ready",
      } });
    });
    await page.route("**/api/terminals", route => {
      if (route.request().method() !== "POST") return route.fallback();
      const body = route.request().postDataJSON();
      created.push(body);
      const terminal = {
        id: "new-terminal", kind: "claude", workspace: body.workspace, title: "新会话",
        cli_session_id: "new-session", claude_account_id: "a",
      };
      state.terminals = [terminal];
      return route.fulfill({ json: terminal });
    });
  },
  cliRequest: async (route, path, body) => {
    if (path === "/cli/sessions") return route.fulfill({ json: { sessions: [history] } });
    if (path === "/cli/sessions/new-session/open") {
      // Keep /terminals stale until the account control requests a reconnect.
      state.terminals = [{ ...state.terminals[0], id: opened.desktop_terminal_id, claude_account_id: opened.account_id }];
      return route.fulfill({ json: opened });
    }
    if (!path.endsWith("/account")) return route.fulfill({ json: {} });
    const unopened = path.includes("/history/");
    const session = unopened ? history : opened;
    if (body.action === "policy") policy = body.policy;
    if (body.action === "switch") {
      switches.push(body);
      session.account_id = body.target;
      session.account_label = "账号 " + body.target.toUpperCase();
      session.account_switch = { id: body.request_id, phase: "completed", target_label: session.account_label };
      source = "12345678-1234-4321-abcd-123456789def";
    }
    const candidates = accounts.filter(a => a.id !== session.account_id && a.handoff_group === "项目组");
    return route.fulfill({ json: { session, switch_policy: policy, candidates, source_id: source, supported: true, unopened } });
  },
});
page.setDefaultTimeout(9000);
const control = (role, name) => page.getByRole(role, { name, exact: true });
const button = name => control("button", name);
const check = name => control("checkbox", name);
const combo = name => control("combobox", name);
const openMenu = async () => {
  await button("新建终端").first().click();
  await page.getByRole("menuitem", { name: /Claude/ }).first().click();
  await combo("启动账号").waitFor();
};
try {
  await button("Claude 账号管理").click();
  await button("均衡分配").click();
  await chooseInline(combo("新会话分配"), "sequential");
  await button("账号优先顺序 · 账号 B").press("ArrowUp");
  await page.getByRole("article").first().getByRole("button", { name: "账号优先顺序 · 账号 B" }).waitFor();
  assert.deepEqual(changes[1], { action: "scheduling", order: ["b", "a", "c"] });
  await chooseInline(combo("新会话切换授权"), "allow");
  await check("仅手动查询额度").click();
  await page.getByRole("checkbox", { name: "仅手动查询额度", checked: true }).waitFor();
  assert.deepEqual(changes.slice(2), [
    { action: "scheduling", scheduling: { switch_policy: "allow" } },
    { action: "scheduling", scheduling: { manual_usage_only: true } },
  ]);
  const accountA = page.getByRole("article", { name: /账号 A$/ });
  await accountA.getByRole("button", { name: "设置", exact: true }).click();
  await control("textbox", "账号 A 的接续分组").fill("项目组");
  const group = accountA.locator("form").filter({ has: control("textbox", "账号 A 的接续分组") });
  await group.getByRole("button", { name: "保存", exact: true }).click();
  await group.getByRole("button", { name: "保存", exact: true, disabled: true }).waitFor();
  assert.equal(accounts.find(a => a.id === "a").handoff_group, "项目组");
  await page.reload();
  await button("上次的项目").hover({ position: { x: 10, y: 10 } });
  await button("用其他账号继续").click();
  const confirm = check("允许将此会话历史交给所选账号");
  const resume = check("恢复后继续未完成的任务");
  const transfer = button("用所选账号继续");
  await confirm.check();
  await resume.check();
  await chooseInline(combo("接续账号"), "c");
  assert.equal(await confirm.isChecked(), false);
  assert.equal(await resume.isChecked(), false);
  assert.equal(await transfer.isDisabled(), true);
  await confirm.check();
  await resume.check();
  const originalSource = source;
  await transfer.click();
  await page.getByText("已接续至账号 C").waitFor();
  assert.equal(switches.length, 1);
  assert.equal(switches[0].source_id, originalSource);
  assert.equal(switches[0].target, "c");
  assert.equal(switches[0].continue, true);
  assert.equal(switches[0].confirm, true);
  assert.ok(switches[0].request_id);
  await page.reload();
  await button("上次的项目").waitFor();
  await openMenu();
  const automatic = check("额度用尽后自动接续");
  assert.equal(await automatic.isChecked(), true);
  await chooseInline(combo("启动账号"), "a");
  assert.equal(await automatic.isChecked(), false);
  await automatic.check();
  await button("创建 Claude Code 终端").click();
  await button("账号 A · 会话绑定").click();
  assert.equal(created.length, 1);
  assert.equal(created[0].claude_account_id, "a");
  assert.equal(created[0].auto_handoff, true);
  assert.equal(created[0].workspace, history.workspace);
  // The listbox is rendered in a portal. Clicking it must not close the header.
  await chooseInline(combo("此会话切换授权"), "ask");
  await combo("此会话切换授权").filter({ hasText: "每次询问" }).waitFor();
  assert.equal(policy, "ask");
  await chooseInline(combo("接续账号"), "c");
  await confirm.check();
  await button("切换并恢复历史").click();
  await button("账号 C · 会话绑定").waitFor();
  assert.equal(switches.length, 2);
  assert.equal(switches[1].continue, false);
  // Simulate the source terminal exiting before the new terminal is ready.
  // The UI should reconnect without sending a second manual switch.
  await chooseInline(combo("此会话切换授权"), "allow");
  await combo("此会话切换授权").filter({ hasText: "额度耗尽后自动接续" }).waitFor();
  opened.account_switch = { id: "automatic", phase: "starting", target_label: "账号 B" };
  delete opened.desktop_terminal_id;
  await page.getByText(/正在等待目标账号连接/).waitFor();
  const reconnect = page.waitForResponse(response => response.url().endsWith("/cli/sessions/new-session/open"));
  Object.assign(opened, { desktop_terminal_id: "resumed-terminal", account_id: "b", account_label: "账号 B" });
  opened.account_switch.phase = "completed";
  assert.ok((await reconnect).ok());
  await button("账号 B · 会话绑定").waitFor();
  assert.equal(switches.length, 2);
  isolated = true;
  Object.assign(state.status, { standard_desktops: false, single_desktop: true });
  state.terminals = [];
  await page.reload();
  await button("上次的项目").hover({ position: { x: 10, y: 10 } });
  assert.equal(await button("用其他账号继续").count(), 0);
  await openMenu();
  assert.equal(await automatic.count(), 0);
  assert.deepEqual(errors, []);
  console.log("PASS: standard terminal scheduling, history consent, manual and automatic handoff controls, isolated VM restrictions");
} finally {
  await browser.close();
}
