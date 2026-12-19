import { createWorkbench } from "./workbench-fixture.mjs";
import assert from 'node:assert/strict';
let posts = [], fail = false;
const { browser, page, errors } = await createWorkbench({
  clientContext: { mode:"local", connection_id:"a".repeat(64), desktop_gateway:true,
    client_platform:"windows", server_platform:"windows", connection:{state:"connected"} },
  nativeRequest: async r => r.action === "listAccountEnvironments" ? { environments:[], unavailable:0 } : r.action === "accountQueueStatus" ? {phase:"idle", windows:[]} : null,
  beforeNavigate: async (page, state) => {
    await page.addInitScript(() => Object.defineProperty(window, "cageAccountMode", { value:"launcher" }));
    Object.assign(state.status, { ready:true, vm_running:true, single_browser:true, browser_owner:"main" });
    Object.assign(state.settings,{timezone:"Asia/Tokyo", locale:"ja_JP.UTF-8", browser_language:"ja-JP", auto_language: true, exit_policy:{mode:"static",ip:"10.10.10.10"}, balanced_display:false});
    await page.route("**/api/environment/device-check", route=>{
      posts.push(route.request().postDataJSON());
      if (fail === "unavailable") return route.fulfill({status:503,body:"暂时无法读取"});
      if (fail === "incomplete") return route.fulfill({json:{target:"browser-summary", checked_at:new Date().toISOString(),timezone:"Asia/Taipei"}});
      return route.fulfill({json:fail?{}:{target:"browser-summary", checked_at:new Date().toISOString(),
        timezone:"Asia/Taipei",locale:"zh_TW.UTF-8",browser_timezone:"Asia/Taipei",browser_language:"zh-TW", renderer_class:"software", width:1340,height:830,pixel_ratio:1.5,
        initial_width:1200,initial_height:800,viewport_width:910,viewport_height:740,webgl_state:"passed",canvas_state:"failed"}});
    });
  },
});
page.setDefaultTimeout(8000);
const button=(name,root=page)=>root.getByRole('button',{name,exact:true});
try{
  await button('打开浏览器').click();
  await button('浏览器菜单').click();
  await page.getByRole('menuitem',{name:'设置',exact:true}).click();
  await button('浏览器环境').click();
  const env=page.getByRole('region',{name:'浏览器环境',exact:true});
  await env.waitFor();
  const search=page.getByRole('textbox',{name:'搜索浏览器设置',exact:true});
  await search.fill('系统时区');
  await env.waitFor();
  assert.equal(posts.length,0);
  const text = await env.innerText();
  assert.match(text,/ja-JP· 自动/);
  assert.match(text,/静态 IP/);
  assert.doesNotMatch(text,/10.10.10.10/);
  await button('检测浏览器',env).click();
  await env.getByText(/1340 × 830，像素比 1.5/).waitFor();
  assert.deepEqual(posts,[{target:"browser-summary"}]);
  assert.match(await env.innerText(),/软件渲染/);
  const rows = env.locator('dl > div');
  for (const [label, value] of [["浏览器初始窗口","1200 × 800"],["诊断文档视口","910 × 740"],
    ["WebGL 渲染正确性","已通过"],["Canvas 渲染与读取","未通过"]]) {
    assert.equal(await rows.filter({hasText:label}).locator('dd').innerText(),value);
  }
  for (const failure of [true, "incomplete", "unavailable"]) {
    fail=failure;
    await button('检测浏览器',env).click();
    await env.getByText('暂时无法读取').waitFor();
    assert.equal(await env.locator('time').count(),0);
    assert.doesNotMatch(await env.innerText(),/Asia\/Taipei|1200 × 800|软件渲染|已通过|未通过/);
    assert.match(await env.innerText(),/Asia\/Tokyo/);
    if (failure === "unavailable") break;
    fail=false;
    await button('检测浏览器',env).click();
    await env.getByText(/1340 × 830，像素比 1.5/).waitFor();
  }
  await button('时区与语言',env).click();
  await button('返回工作台').waitFor();
  assert.deepEqual(errors,[]);
  console.log('PASS',posts.length,'requests, separate window, display, graphics and failure recovery');
}catch(error){console.log('Errors',errors,'Body:',(await page.locator('body').innerText()).slice(-780));throw error}
finally{await browser.close()}
