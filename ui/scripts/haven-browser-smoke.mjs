// Real workbench, synthetic Windows clients. No actual VM, website or identity.
import assert from "node:assert/strict";
import { EventEmitter, once } from "node:events";
import { createWorkbench } from "./workbench-fixture.mjs";

const connection = "a".repeat(64);
const account = { id:"b".repeat(24), label:"工作", email:"owner@example.invalid", source:"managed",
  number:1, status:"ready", enabled:true, browser_profile:true, desktop_instance_id:"c".repeat(24) };
const handoffs = [], logins = [], extraBrowsers = [];
const nativeEvents = new EventEmitter();
const waitFor = action => once(nativeEvents,action,{signal:AbortSignal.timeout(12000)});
let isolated = false;
const { browser, page, state, errors } = await createWorkbench({
  clientContext: { mode:"local", connection_id:connection, desktop_gateway:true,
    client_platform:"windows", server_platform:"windows", connection:{state:"connected"} },
  nativeRequest: async request => {
    if (request.action === "listAccountEnvironments") return { environments:[], unavailable:0 };
    if (request.action === "accountQueueStatus") return { phase:"idle", windows:[] };
    if (request.action === "mainBrowserReply") { nativeEvents.emit(request.action,request); return true; }
    if (request.action === "openMainBrowser") {
      handoffs.push(request);
      nativeEvents.emit(request.action,request);
      return true;
    }
    return null;
  },
  beforeNavigate: async (page, state) => {
    await page.addInitScript(() => {
      Object.defineProperty(window, "cageAccountMode", {value:sessionStorage.getItem("mode") || "launcher"});
    });
    Object.assign(state.status, { ready:true, vm_running:true, single_browser:true, browser_owner:"main",
      standard_desktops:true, account_desktops_supported:true, single_desktop:false, desktop_catalog_revision:1 });
    state.settings.reuse_claude_login = true; // a legacy saved setting
    await page.route("**/api/claude-accounts*", route => route.fulfill({json:{
      terminal_handoff:!isolated, single_desktop:isolated, isolated, accounts:[account], detection_status:"ready",
    }}));
    await page.route("**/api/desktop-instances", route => route.fulfill({json:{
      supported:true, single_desktop:isolated, accounts:[account], redirects:{},
      instances:[{id:"default",label:"主桌面",number:0}],
    }}));
    await page.route("**/api/terminals", route => {
      if (route.request().method() !== "POST") return route.fallback();
      const value = route.request().postDataJSON();
      logins.push(value);
      const login = { id:"login", background_login:true, claude_account_id:value.claude_account_id };
      state.terminals = [login];
      return route.fulfill({json:login});
    });
    page.on("request", request => {
      const path = new URL(request.url()).pathname;
      if (/^\/api\/(?:browser-profiles|claude-account-browsers)|^\/api\/desktop-instances\/.*\/browser/.test(path))
        extraBrowsers.push(path);
    });
  },
});
page.setDefaultTimeout(12000);
const button = name => page.getByRole("button",{name, exact:true});
async function focusFromDesktop() {
  const [[reply],id] = await Promise.all([waitFor("mainBrowserReply"),page.evaluate(connection => {
    const id = crypto.randomUUID();
    const unhandled = window.dispatchEvent(new CustomEvent("haven-main-browser",{
      detail:{id,mode:"focus",connection},cancelable:true,
    }));
    if (unhandled) throw new Error("No listener in the main window");
    return id;
  },connection)]);
  assert.deepEqual(reply,{action:"mainBrowserReply",requestId:id,state:"opened",connection_id:connection});
}
try {
  await button("设置").click();
  await page.getByText("Claude 终端启动命令",{exact:true}).waitFor();
  assert.equal(await page.getByText("使用无痕标签页登录 Claude",{exact:true}).count(),0);
  await button("12 小时制（AM/PM）").click();
  await button("保存设置").click();
  await button("返回工作台").waitFor({state:"hidden"});
  assert.equal(state.saves.at(-1)?.reuse_claude_login,false);
  await button("打开浏览器").click();
  await page.getByText("网页登录独立于桌面账号",{exact:true}).waitFor();
  assert.equal(state.tabs.length,1);
  await focusFromDesktop();
  assert.equal(state.tabs.length,1);
  await button("打开浏览器").click();
  await button("Claude 账号管理").click();
  await button("重新授权 Code").waitFor();
  assert.equal(state.tabs.length,1);
  assert.equal(await button("多环境工作台").count(),0);
  assert.equal(await button("打开账号浏览器").count(),0);
  await button("添加账号").click();
  await button("开始授权").waitFor();
  assert.equal(await button("先在浏览器核验出口").count(),0);
  await button("取消").click();
  // Keep an old authorization tab open while a new, initially tab-less
  // login is accepted. Its tab must not be promoted to the new account.
  const oldLogin = {id:"old-auth", kind:"web", title:"账号授权", login:true, incognito:true, url:""};
  state.tabs.push(oldLogin);
  state.active = oldLogin.id;
  await page.locator('[data-tab-id="old-auth"] [role="tab"]').waitFor();
  await button("Claude 账号管理").click();
  assert.equal(state.active, oldLogin.id);
  const started = page.waitForResponse(response => response.url().endsWith("/api/terminals") &&
    response.request().method() === "POST");
  await button("重新授权 Code").click();
  assert.ok((await started).ok());
  await button("取消授权").waitFor();
  assert.equal(state.tabs.at(-1).id, oldLogin.id);
  assert.deepEqual(logins,[{kind:"claude-login",background_login:true,claude_account_id:account.id}]);
  assert.deepEqual(extraBrowsers,[]);
  assert.deepEqual(handoffs,[]);
  const freshLogin = {...oldLogin, id:"fresh-auth"};
  state.tabs.push(freshLogin);
  state.active = freshLogin.id;
  await page.locator('[data-tab-id="fresh-auth"] [aria-selected="true"]').waitFor();
  assert.equal(await page.locator('[data-tab-id="old-auth"] [aria-selected="true"]').count(), 0);
  state.terminals = [];
  state.tabs.splice(-2);
  state.active = state.tabs[0].id;
  // The behavior of an older shell without a single-browser launcher is retained.
  await page.evaluate(() => sessionStorage.setItem("mode","unavailable"));
  Object.assign(state.status,{single_browser:false,browser_owner:""});
  await page.reload();
  await button("Claude 账号管理").click();
  await button("多环境工作台").waitFor();
  await button("打开账号浏览器").waitFor();
  await button("添加账号").click();
  await button("先在浏览器核验出口").waitFor();
  isolated = true;
  Object.assign(state.status,{ready:false,vm_running:false,standard_desktops:false,
    single_desktop:true,single_browser:true,browser_owner:"launcher"});
  state.tabs = [];
  state.active = "";
  await page.evaluate(() => sessionStorage.setItem("mode","isolated"));
  await page.reload();
  for (const name of ["打开浏览器","claude.ai"])
    await Promise.all([waitFor("openMainBrowser"),button(name).click()]);
  for (const keys of ["Control+t","Control+Shift+n"])
    await Promise.all([waitFor("openMainBrowser"),page.keyboard.press(keys)]);
  assert.deepEqual(handoffs.map(request => request.mode),["focus","claude","new","private"]);
  for (const request of handoffs) {
    assert.equal(request.connection_id,connection);
    assert.deepEqual(Object.keys(request).sort(),["action","connection_id","mode"]);
  }
  assert.deepEqual(state.tabs,[]);
  assert.deepEqual(extraBrowsers,[]);
  // A powered-off main VM may restore an existing tab. Hold that first
  // response until after the child received acknowledgment of the start.
  isolated = false;
  await page.evaluate(() => sessionStorage.setItem("mode","launcher"));
  Object.assign(state.status,{ ready:false, vm_running:false, local_vm_storage:true,
    standard_desktops:true, single_desktop:false, browser_owner:"main", job:{id:"old",running:false} });
  const waiting = Promise.withResolvers();
  const restore = Promise.withResolvers();
  const activated = Promise.withResolvers();
  let newTabs = 0, starts = 0;
  page.on("request", req => {
    const path = new URL(req.url()).pathname;
    if (path === "/api/browser/new") newTabs++;
    if (path === "/api/start") starts++;
    if (path === "/api/browser/activate") activated.resolve(req.postDataJSON().id);
  });
  await page.route("**/api/browser/tabs", async route => {
    waiting.resolve();
    await restore.promise;
    await route.fallback();
  });
  await page.reload();
  await button("Claude 账号管理").waitFor();
  const bounded = promise => Promise.race([promise, once(AbortSignal.timeout(12000),"abort")
    .then(() => { throw new Error("Expected browser restore action"); })]);
  try {
    await focusFromDesktop();
    await bounded(waiting.promise);
    assert.equal(newTabs,0);
    state.tabs = [{kind:"web", id:"restored-tab", title:"恢复的标签", url:"https://example.org/"}];
    state.active = "restored-tab";
  } finally { restore.resolve(); }
  assert.equal(await bounded(activated.promise),"restored-tab");
  assert.equal(starts,1);
  assert.equal(newTabs,0);
  assert.deepEqual(errors,[]);
  console.log("PASS: one Windows browser, ordinary tabs, fresh authorization above an old tab, isolated handoff, cold restore without duplicate");
} finally {
  await browser.close();
}
