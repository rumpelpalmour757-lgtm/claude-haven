// Exercise the production menu, account selection and live labels with an isolated terminal endpoint.
import assert from "node:assert/strict";
import { chooseInline, createWorkbench } from "./workbench-fixture.mjs";

const opened = [];
const { browser, page, errors } = await createWorkbench({
  clientContext: { mode:"local", connection_id:"local", client_platform:"windows", server_platform:"windows" },
  beforeNavigate: async (page, state) => {
    Object.assign(state.status, { ready:true, vm_running:true, standard_desktops:true, single_desktop:false });
    await page.route("**/api/claude-accounts*", route => route.fulfill({ json:{
      terminal_handoff:true, scheduling:{ mode:"balanced", switch_policy:"wait" },
      accounts:["a","b"].map((id,index) => ({ id, number:index + 1, label:id.toUpperCase(),
        enabled:true, status:"ready", handoff_group:"work" })),
    } }));
    await page.route("**/api/terminals", route => {
      const req = route.request();
      if (req.method() !== "POST") return route.fallback();
      const args = req.postDataJSON();
      opened.push(args);
      const tab = { id:"term-" + opened.length, kind:args.kind, title:"测试终端 " + opened.length,
        workspace:args.workspace, claude_account_id:args.claude_account_id,
        worktree:args.worktree === "" ? "auto-branch" : args.worktree };
      state.terminals.push(tab);
      return route.fulfill({ json:tab });
    });
  },
});
try {
  page.setDefaultTimeout(10000);
  const menu = page.getByRole("group", {name:"新建 Claude Code 终端", exact:true});
  const create = menu.getByRole("button", {name:"创建 Claude Code 终端", exact:true});
  const choose = menu.getByRole("checkbox", {name:"在独立 Git 工作树中启动", exact:true});
  const field = menu.getByRole("textbox", {name:"工作树名称", exact:true});
  const open = async () => {
    await page.locator("button[data-terminal-location]").first().click();
    await page.getByRole("menuitem", {name:/Claude/}).first().click();
    await menu.waitFor();
    assert.equal(await choose.isChecked(), false);
  };
  const start = async () => {
    const response = page.waitForResponse(r => r.url().endsWith("/api/terminals") && r.request().method() === "POST");
    await create.click();
    assert((await response).ok());
  };
  await open();
  await choose.check();
  await field.fill("../other");
  await menu.getByRole("alert").waitFor();
  assert.equal(await create.isDisabled(), true);
  assert.equal(opened.length,0);
  await field.fill("  demo-42  ");
  await chooseInline(menu.getByRole("combobox", {name:"启动账号"}), "a");
  assert.equal((await field.inputValue()).trim(),"demo-42");
  await start();
  assert.equal(opened[0].worktree,"demo-42");
  assert.equal(opened[0].claude_account_id,"a");
  await page.getByText("工作树 demo-42", {exact:true}).first().waitFor();
  await open();
  await choose.check();
  await start();
  assert.equal(opened[1].worktree,"");
  await page.getByText("工作树 auto-branch", {exact:true}).first().waitFor();
  await open();
  await start();
  assert(!Object.hasOwn(opened[2],"worktree"));
  assert.deepEqual(errors,[]);
  console.log("PASS: only explicit Git worktrees, safe names, account retained, automatic naming and labels");
} finally {
  await browser.close();
}
