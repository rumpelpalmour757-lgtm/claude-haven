import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
import test from "node:test";
import { localizeBackendMessage } from "./backend-message.mjs";
import { setMessages, translate } from "./message-catalog.mjs";
import { productName, workbenchName } from "./product-name.mjs";

const read = path => readFileSync(new URL(path, import.meta.url), "utf8");

test("desktop, mobile and the public icon share the same artwork", () => {
  for (const entry of ["../index.html", "../mobile.html"]) {
    assert.match(read(entry), /<link\b[^>]*rel="icon"[^>]*href="\/src\/logo\.png"/);
  }
  const png = path => readFileSync(new URL(path, import.meta.url));
  assert.deepEqual(png("../public/cage.png"), png("./logo.png"));
});

test("the workbench uses Haven while the installed application retains its full name", () => {
  assert.equal(productName, "Claude Haven");
  assert.equal(workbenchName, "Haven");
  assert.ok(read("../index.html").includes(`<title>${workbenchName}</title>`));
  assert.equal(translate("关于 Cage"), "关于 Claude Haven");
  assert.equal(translate("Cage 隔离环境"), "Haven 隔离环境");
  assert.equal(translate("Cage 环境正在连接"), "Haven 环境正在连接");
  assert.equal(translate("Cage 已准备就绪"), "Haven 已准备就绪");
  assert.ok(read("../mobile.html").includes(`<title>Claude Code · ${productName}</title>`));
  assert.equal(translate("为 Cage 准备独立环境"), "为 Haven 准备独立环境");
  assert.equal(translate("Cage 环境已就绪"), "Haven 环境已就绪");
  assert.equal(translate("请在电脑上启动 Cage 环境。"), "请在电脑上启动 Haven 环境。");
  assert.equal(localizeBackendMessage("正在启动 Cage 环境…"), "正在启动 Haven 环境…");
});

test("desktop confirmation messages are localized without a filename or ambiguous Touch ID label", t => {
  t.after(() => setMessages({}));
  const title = "允许在本机显示文件位置？";
  const body = "当前桌面中的应用请求在本机显示文件所在位置。只有当你刚刚发起了这个操作时才允许。";
  for (const file of readdirSync(new URL("./locales/", import.meta.url))) {
    setMessages(JSON.parse(read("./locales/" + file)));
    for (const text of [title, body]) {
      assert.notEqual(translate(text), text, file);
      assert.doesNotMatch(translate(text), /\{\d+\}/, file);
    }
    const touch = translate("开启 Touch ID 前验证账户密码");
    assert.match(touch, /Touch ID/, file);
    assert.notEqual(touch, translate("验证账户密码"), file);
  }
});

test("display names cover every desktop locale without altering user data or upstream attribution", t => {
  t.after(() => setMessages({}));
  const path = "例如 C:\\ProgramData\\Cage Remote\\config.json";
  for (const file of readdirSync(new URL("./locales/", import.meta.url))) {
    const catalog = JSON.parse(read("./locales/" + file));
    setMessages(catalog);
    for (const source of ["启动 Cage 环境", "Cage 环境已就绪", "Cage 隔离环境", "为 Cage 准备独立环境"]) {
      const text = translate(source);
      assert.ok(text.includes(workbenchName) && !text.includes(productName), file + ": " + source);
    }
    for (const source of ["关于 Cage", "注册 Cage 账户"]) {
      assert.ok(translate(source).includes(productName), file + ": " + source);
    }
    for (const source of ["Cage 官方", "Cage 官方中继", path]) {
      assert.equal(translate(source), catalog[source], file + ": " + source);
    }
    assert.ok(translate("Cage 无法保留此连接设置：{0}", "Cage ID.txt").includes("Cage ID.txt"));
    assert.equal(translate("我的 Cage 文件"), "我的 Cage 文件");
    assert.equal(translate("X-Cage-Connection"), "X-Cage-Connection");
    assert.equal(translate("https://github.com/Lee-xeo/Claude-Cage"), "https://github.com/Lee-xeo/Claude-Cage");
  }
});
