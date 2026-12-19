import test from "node:test";
import assert from "node:assert/strict";
import { browserDispatch, browserIntent, validBrowserCommand } from "./main-browser-relay.mjs";

const connection = "a".repeat(64);
const issue = (mode = "focus", extras = {}) => ({ mode, connection, id: crypto.randomUUID(), ...extras });

function harness() {
  const actions = [], replies = [];
  let now = 0;
  const page = {
    status:{ ready:true, vm_running:true, job:{ running:false, id:"old" } }, canStart:true, blocked:false, tabsReady:true,
    focus:async () => { actions.push("focus"); return true; },
    open:async (url, incognito) => { actions.push([url,incognito]); return { id:"new-tab" }; },
    start:async () => { actions.push("start"); return {id:"boot-1"}; },
  };
  const model = {page, actions, replies, connection, expire(){now += 180000;}};
  model.controller = browserDispatch({context:()=>model.connection, view:()=>page, reply:value=>replies.push(value), time:()=>now});
  return model;
}

test("only a public HTTPS navigation or a fixed browsing command can cross workbenches", () => {
  for (const url of ["file:///etc/hosts","https://localhost","https://user:pw@example.org","https://[::1]/",
    "https://127.0.0.1","http://example.org","https://example.local/","https://example.org/auth",
    "https://example.org/?token=123","https://example.org/%61","https://example.org/#head","https://foo:1234/"]) {
    assert.equal(browserIntent(url,false), null, url);
    assert.equal(validBrowserCommand(issue("link",{url}),connection),false);
  }
  assert.deepEqual(browserIntent("https://example.org",false),{mode:"link",url:"https://example.org/"});
  assert.equal(browserIntent("https://example.org",true),null);
  assert.equal(validBrowserCommand(issue("new",{url:"https://example.org/"}),connection),false);
  assert.equal(validBrowserCommand(issue("login"),connection),false);
});

test("repeated focus, private tab, Claude, ordinary link and stale routes remain distinct", async () => {
  const {controller,actions,replies} = harness();
  for (const item of [issue(),issue("private"),issue("claude"),issue("link",{url:"https://example.org/docs"})]) {
    await controller.command(item);
    await controller.command(item);
  }
  await controller.command(issue("new",{connection:"b".repeat(64)}));
  assert.deepEqual(actions,["focus",[undefined,true],["https://claude.ai/",false],["https://example.org/docs",false]]);
  assert.deepEqual(replies.map(s=>s.state),Array(4).fill("opened"));
});

test("cold start opens one browser only when the original main job is ready", async () => {
  for (const invalid of [false,"locked","changed","stale","expired","failed","unmounted"]) {
    const {controller,page,actions,expire} = harness();
    page.status.ready = page.status.vm_running = false;
    await controller.command(issue("link",{url:"https://example.org/"}));
    await controller.command(issue());
    await controller.command(issue());
    assert.deepEqual(actions,["start"]);
    if (invalid === "locked") controller.invalidate();
    if (invalid === "expired") expire();
    if (invalid === "unmounted") controller.dispose();
    if (invalid === "changed") page.blocked = true;
    page.status = {ready:true,vm_running:true,job:{id:invalid === "stale"?"wrong":"boot-1",error:invalid === "failed"}};
    await controller.resume();
    await controller.resume();
    assert.deepEqual(actions,invalid?["start"]:["start","focus"],invalid);
  }
});

test("locking while startup is awaiting its job id cancels delayed focus", async () => {
  const {controller, page, actions, replies} = harness();
  page.status.ready = page.status.vm_running = false;
  const wait = Promise.withResolvers();
  page.start = () => wait.promise;
  const request = controller.command(issue());
  controller.invalidate();
  wait.resolve({id:"boot-1"});
  await request;
  page.status = { ready:true, vm_running:true, job:{id:"boot-1"} };
  await controller.resume();
  assert.deepEqual(actions, []);
  assert.equal(replies[0].state,"unavailable");
});

test("ready status waits for the restored tabs, ignoring a previous job error", async () => {
  const {controller, page, actions} = harness();
  page.status.ready = page.status.vm_running = page.tabsReady = false;
  page.status.job.error = "old failure";
  await controller.command(issue());
  page.status = { ready:true, vm_running:true, job:{id:"boot-1"} };
  await controller.resume();
  assert.deepEqual(actions,["start"]);
  page.tabsReady = true;
  await controller.resume();
  await controller.resume();
  assert.deepEqual(actions,["start","focus"]);
});

test("cold launch replays only the requested fixed shortcut, never a website address", async () => {
  for (const [mode,expected] of [["new",[undefined,false]],["claude",["https://claude.ai/",false]],["private",[undefined,true]]]) {
    const {controller,page,actions} = harness();
    page.status.ready = page.status.vm_running = false;
    await controller.command(issue("link",{url:"https://example.org/"}));
    assert.equal(actions.length,0);
    await controller.command(issue(mode));
    page.status = {ready:true,vm_running:true,job:{id:"boot-1"}};
    await controller.resume();
    await controller.resume();
    assert.deepEqual(actions, ["start", expected]);
  }
});

test("startup time counts toward the three-minute limit before a job ID arrives", async () => {
  const {controller, page, actions, replies, expire} = harness();
  page.status.ready = page.status.vm_running = false;
  const wait = Promise.withResolvers();
  page.start = () => wait.promise;
  const result = controller.command(issue("private"));
  expire();
  page.status = { ready: true, vm_running: true, job: { id: "boot-1" } };
  wait.resolve({ id: "boot-1" });
  await result;
  await controller.resume();
  assert.deepEqual(actions, []);
  assert.equal(replies[0].state, "unavailable");
});

test("a pending request expires before the next shortcut even without a render", async () => {
  const {controller, page, actions, replies, expire} = harness();
  page.status.ready = page.status.vm_running = false;
  await controller.command(issue("claude"));
  expire();
  page.status = { ready: true, vm_running: true, job: { id: "boot-1" } };
  await controller.command(issue("private"));
  await controller.resume();
  assert.deepEqual(actions, ["start", [undefined, true]]);
  assert.equal(replies.at(-1).state, "opened");
});

test("only the originally accepted shortcut can finish after startup", async () => {
  const {controller, page, actions} = harness();
  page.status.ready = page.status.vm_running = false;
  const wait = Promise.withResolvers();
  page.start = () => wait.promise;
  const value = issue("private");
  const result = controller.command(value);
  value.mode = "new";
  wait.resolve({ id: "boot-1" });
  await result;
  page.status = { ready: true, vm_running: true, job: { id: "boot-1" } };
  await controller.resume();
  assert.deepEqual(actions, [[undefined, true]]);
});
