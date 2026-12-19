import assert from "node:assert/strict";
import test from "node:test";
import { boundChatDesktop, confirmedChatTarget, draftLimit, parseConversations } from "./desktop-chat-handoff.mjs";

const parse = items => parseConversations("\uFEFF" + JSON.stringify(items));

test("exports retain only visible human and assistant text and keep chats separate", () => {
  const chats = parse([
    { name: "First", uuid: "private", chat_messages: [
      { sender: "human", text: "A\r\nB", attachments: [{ text: "private" }], files: ["private"] },
      { sender: "assistant", text: "private", content: [
        { type: "thinking", text: "private" }, { type: "tool_result", text: "private" },
        { type: "text", text: "private", hidden: true }, { type: "text", text: "visible" },
        { type: "text", text: "next", citations: ["private"] },
      ] },
      { sender: "system", text: "private" }, { sender: "tool", text: "private" },
      { sender: "assistant", text: "private", content: [{ type: "tool_use", text: "private" }] },
      { sender: "assistant", text: "private", content: {} },
      { sender: "human", deleted_at: "yesterday", text: "private" },
      { sender: "assistant", is_hidden: true, text: "private" },
    ] },
    { name: "Second", chat_messages: [{ sender: "human", content: [], text: "other\u202e\x00" }] },
  ]);
  assert.deepEqual(chats, [
    { label: "First", text: "Human: A\nB\n\nAssistant: visible\nnext", clipped: false },
    { label: "Second", text: "Human: other", clipped: false },
  ]);
});

test("unrecognized and empty exports never become serialized draft text", () => {
  assert.throws(() => parseConversations("{"), SyntaxError);
  for (const item of [null, {}, [{ messages: ["x"] }], [{ chat_messages: [null, 1, {}] }],
    [{ hidden: true, chat_messages: [{ sender: "human", text: "hidden" }] }], Array(10001).fill(null)]) {
    assert.deepEqual(parse(item), []);
  }
});

test("long chats retain the latest complete messages and flag any shortened draft", () => {
  const [recent, one] = parse([{ chat_messages: [
    { sender: "human", text: "x".repeat(draftLimit) },
    { sender: "assistant", text: "recent" },
  ] }, { chat_messages: [{ sender: "human", text: "🌿".repeat(draftLimit) + "end" }] }]);
  assert.equal(recent.text, "Assistant: recent");
  assert.ok(recent.clipped && one.clipped);
  assert.ok(one.text.length <= draftLimit && one.text.startsWith("Human: …") && one.text.endsWith("end"));
  assert.equal(Buffer.from(one.text).toString(), one.text);
});

test("only one live, signed-in owner may receive a draft in either mode", () => {
  for (const id of ["default", "b".repeat(24)]) {
    const desktop = { id, account_bound: true, account_id: "a".repeat(24), generation: 10, running: true };
    const owner = { id: desktop.account_id, desktop_instance_id: id, desktop_status: "ready", status: "signed_out" };
    const allowed = (instances, accounts, account = {}) => confirmedChatTarget(desktop, { supported: true, instances },
      { accounts }, { exists: true, unlocked: true, ...account });
    assert.ok(allowed([desktop], [owner]));
    for (const change of [{ running: false }, { browser_only: true }, { account_bound: false }, { generation: 0 }]) {
      assert.equal(boundChatDesktop({ ...desktop, ...change }), false);
    }
    for (const change of [{ id: "d".repeat(24) }, { account_id: "e".repeat(24) }, { generation: 11 }]) {
      assert.equal(allowed([{ ...desktop, ...change }], [owner]), false);
    }
    assert.equal(allowed([desktop], [owner], { unlocked: false }), false);
    assert.equal(allowed([desktop], [owner], { require_authentication: true }), false);
    assert.equal(allowed([desktop], [{ ...owner, desktop_status: "signed_out" }]), false);
    assert.equal(allowed([desktop], [{ ...owner, id: "f".repeat(24) }]), false);
    assert.equal(allowed([desktop, desktop], [owner]), false);
    assert.equal(allowed([desktop], [owner, owner]), false);
  }
});
