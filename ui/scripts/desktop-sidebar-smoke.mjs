// Real workbench, isolated native launcher and API. No guest or OS account is used.
import assert from "node:assert/strict";
import { createWorkbench } from "./workbench-fixture.mjs";

const rows = [{id:"default",label:"主桌面",number:0}, {id:"a".repeat(24),label:"项目开发",number:2}];
const windows = {mode:"local",connection_id:"windows-main",client_platform:"windows",server_platform:"windows",connection:{state:"disconnected"}};
let mode = "launcher", strict = true, conflict = false, version = 0, added = false, fail = true;
const requests = [], opened = [], queueRequests = [];
const idle = {phase:"idle", active:"", pending:"", message:"", canCancel:false};
const active = {...idle, phase:"active", active:"文档整理"};
let queue = idle, parallel = false;
const commands = [], pins = [false, false];
let handles, renewals = 0;
const liveStatus = () => ({...idle, windows:handles.map((id,i) => ({id,phase:"active",keepRunning:pins[i]}))});
function renew(id) {
  const index = handles.indexOf(id);
  assert.notEqual(index,-1,"stale shortcut replay");
  const next = "next-" + ++renewals;
  handles[index] = next;
  return {next,status:liveStatus()};
}
const { browser, page, state, errors } = await createWorkbench({
  url: process.env.CAGE_UI_URL, clientContext: windows,
  nativeRequest(request) {
    const { action, id } = request;
    if (action === "listAccountEnvironments") {
      version++;
      const environments = [{id:"handle-" + version,name:"文档整理"}];
      if (added) environments.push({id:"another-" + version,name:"资料库"});
      handles = environments.map(item => item.id);
      return { environments, unavailable:0 };
    }
    if (action === "openAccountEnvironment") {
      opened.push(request);
      if (parallel) return renew(id);
      if (id === "another-" + version) {
        assert.equal(queue.phase,"active");
        queue = {...active, phase:"waiting", pending:"资料库", canCancel:true};
        return true;
      }
      assert.equal(id, "handle-" + version);
      if (fail) throw new Error("请先停止原环境");
      if (queue.phase === "idle") queue = active;
      return true;
    }
    if (action === "setAccountKeepRunning") {
      assert.ok(parallel);
      assert.deepEqual(Object.keys(request).sort(),["action","connection_id","enabled","id"]);
      assert.equal(request.connection_id,windows.connection_id);
      assert.equal(typeof request.enabled,"boolean");
      assert.equal(handles.indexOf(id),0);
      pins[0] = request.enabled;
      return renew(id);
    }
    if (action === "accountQueueStatus" || action === "cancelAccountQueue") {
      queueRequests.push(request);
      if (parallel) return liveStatus();
      if (action === "cancelAccountQueue") queue = active;
      return queue;
    }
    if (["shareAccountProject","tileAccountWindows"].includes(action)) {
      assert.equal(parallel,true);
      assert.deepEqual(Object.keys(request).sort(),["action","connection_id"]);
      commands.push(action);
      return true;
    }
    if (action === "accountEnvironments") { added = true; return true; }
    return null;
  },
  async beforeNavigate(page, state) {
    await page.addInitScript(() => {
      Object.defineProperty(window, "cageAccountMode", {value:sessionStorage.getItem("test-mode") || "launcher"});
    });
    Object.assign(state.status, {ready:true,vm_running:true,account_desktops_supported:true,desktop_catalog_revision:1,single_desktop:true});
    await page.route("**/api/desktop-instances", route => route.fulfill({json:{
      supported:true, single_desktop:strict, legacy_conflict:conflict, accounts:[], redirects:{},
      instances:conflict ? [] : strict ? rows.slice(0,1) : rows,
    }}));
    await page.route("**/api/claude-accounts*", route => route.fulfill({json:{
      single_desktop:strict, legacy_conflict:conflict, accounts:[], detection_status:"ready",
    }}));
    await page.route("**/api/desktop-instances/*/start", route => route.fulfill({json:{id:"123456789abc",running:false}}));
    await page.route("**/api/desktop-instances/*/vnc-credentials", route => route.fulfill({json:{password:"fixture1"}}));
    page.on("request", r => {
      const path = new URL(r.url()).pathname;
      if (path.includes("/desktop-picker") || (path.includes("/desktop-instances") && r.method() !== "GET")) requests.push(path);
    });
  },
});
const button = name => page.getByRole("button",{name,exact:true});
const nav = page.locator(".account-desktop-nav");
const row = nav.locator("button.account-environment-row").filter({hasText:"文档整理"});
const assertDirectNavigation = async () => {
  assert.equal(await button("切换 Desktop").count(), 0);
  assert.equal(await page.locator(".desktop-picker-dialog").count(), 0);
};
async function changeMode(next) {
  mode = next;
  await page.evaluate(value => sessionStorage.setItem("test-mode",value), mode);
  await page.reload();
}
try {
  page.setDefaultTimeout(7000);
  await row.waitFor();
  const local = nav.getByRole("button",{name:/Claude Desktop · 主桌面/});
  await local.waitFor();
  assert.equal(await local.isEnabled(),true);
  await local.hover();
  await assertDirectNavigation();
  assert.equal(await nav.getByRole("button",{name:/新建 Desktop|并排打开|恢复默认 Desktop|删除/}).count(),0);
  if (process.env.SIDEBAR_CAPTURE) await page.screenshot({path:process.env.SIDEBAR_CAPTURE});
  await row.click();
  await nav.getByRole("alert").waitFor();
  assert.equal(opened.length,1);
  fail = false;
  await row.click();
  await nav.getByRole("alert").waitFor({state:"hidden"});
  assert.equal(opened.length,2);
  assert.notEqual(opened[0].id, opened[1].id);
  assert.deepEqual(Object.keys(opened[1]).sort(),["action","connection_id","id"]);
  assert.equal(opened[1].connection_id,windows.connection_id);
  await nav.getByRole("button",{name:"独立账号环境",exact:true}).click();
  await button("资料库").waitFor();
  const status = nav.locator(".account-queue");
  await status.getByText("运行中",{exact:true}).waitFor();
  // The main VM can be off while the launcher is supervising another one.
  state.status.vm_running = false;
  await page.reload();
  await status.getByText("运行中",{exact:true}).waitFor();
  await button("资料库").click();
  await status.getByText("等待当前任务结束",{exact:true}).waitFor();
  assert.equal(await button("资料库").isDisabled(),true);
  assert.equal(await row.isEnabled(),true);
  await row.click(); // Wake the current desktop without replacing the queue.
  await status.getByText("资料库",{exact:true}).waitFor();
  queue = {...queue,phase:"review",message:"测试任务需要确认"};
  await status.getByText("测试任务需要确认",{exact:true}).waitFor();
  await status.getByRole("button",{name:"取消排队"}).click();
  await status.getByText("运行中",{exact:true}).waitFor();
  assert.equal(await button("资料库").isEnabled(),true);
  assert.equal(await status.getByRole("button",{name:"取消排队"}).count(),0);
  assert.equal(queueRequests.filter(r => r.action === "cancelAccountQueue").length,1);
  for (const request of queueRequests) {
    assert.deepEqual(Object.keys(request).sort(),["action","connection_id"]);
    assert.equal(request.connection_id,windows.connection_id);
  }
  parallel = true;
  await status.getByText(/已打开的独立桌面.*2/).waitFor();
  const focusVersion = version;
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  assert.equal(await button("资料库").isEnabled(),true);
  assert.equal(version,focusVersion);
  const pin = button("保持运行 · 文档整理");
  await pin.click();
  // IconHints temporarily removes title while the pointer is resting on
  // the icon. Verify the actual per-desktop toggle, including its owner.
  const pinned = nav.getByRole("button", {name:"保持运行 · 文档整理", exact:true, pressed:true});
  await pinned.waitFor();
  assert.deepEqual(pins,[true,false]);
  const switches = opened.length;
  for (let i = 0; i < 100; ++i) {
    const expected = handles[i % 2 ? 0 : 1];
    await page.evaluate(() => window.dispatchEvent(new Event("focus")));
    await (i % 2 ? row : button("资料库")).click();
    await nav.locator('.account-desktop-list[aria-busy="false"]').waitFor();
    assert.equal(opened[switches + i]?.id, expected);
  }
  assert.equal(version,focusVersion,"hot switches must not spawn another authenticated listing");
  assert.equal(await pin.getAttribute("aria-pressed"),"true");
  assert.equal(await button("保持运行 · 资料库").getAttribute("aria-pressed"),"false");
  await pin.click();
  await nav.getByRole("button", {name:"保持运行 · 文档整理", exact:true, pressed:false}).waitFor();
  assert.deepEqual(pins,[false,false]);
  await button("并排显示").click();
  await button("共享本机项目").click();
  await status.getByText(/已打开的独立桌面.*2/).waitFor();
  assert.deepEqual(commands,["tileAccountWindows","shareAccountProject"]);
  assert.equal(await nav.locator(".account-environment-row .account-desktop-status").count(),2);
  parallel = false;
  await button("Claude 账号管理").click();
  await page.locator(".claude-queue-note summary").click();
  await page.locator(".claude-queue-note").getByText(/同一个本机项目目录/).waitFor();
  assert.equal(await button("多环境工作台").count(),0);
  assert.equal(await button("均衡分配").count(),0);
  assert.equal(await button("添加账号").count(),0);
  conflict = true;
  state.status.vm_running = true;
  await page.reload();
  await nav.getByRole("alert").waitFor();
  assert.equal(await nav.getByRole("button",{name:"Claude Desktop",exact:true}).isDisabled(),true);
  await row.click();
  await status.getByText("运行中",{exact:true}).waitFor();
  assert.equal(opened.length,switches + 101);
  assert.deepEqual(requests,[]);
  conflict = false;
  const before = version;
  await changeMode("isolated");
  await local.waitFor();
  const beforeIsolated = queueRequests.length;
  assert.equal(await row.count(),0);
  assert.equal(version,before);
  await assertDirectNavigation();
  // Older servers expose multiple desktops. A row click must open the target directly.
  strict = false;
  state.status.single_desktop = false;
  await page.reload();
  await nav.locator('button[aria-expanded="false"]').first().click();
  await assertDirectNavigation();
  await nav.getByRole("button",{name:/项目开发/}).click();
  await page.locator("#desktop-pane-" + rows[1].id).waitFor();
  assert.deepEqual(requests,["/api/desktop-instances/" + rows[1].id + "/start"]);
  assert.equal(queueRequests.length,beforeIsolated);
  assert.deepEqual(errors,[]);
  console.log("PASS: direct click, single desktop, stale handle retry, queue, cancel, 100 alternating hot switches, independent pins, tile, share, wake, account launcher, legacy conflict and old-server compatibility");
} finally {
  await browser.close();
}
