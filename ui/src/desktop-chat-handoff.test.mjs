import assert from "node:assert/strict";
import test from "node:test";
import { boundChatDesktop, commitChatDraft, confirmedChatTarget, draftBytes, draftLimit, parseConversations } from "./desktop-chat-handoff.mjs";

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
  assert.ok(draftBytes(one.text) <= draftLimit && !one.text.includes("�") && one.text.startsWith("Human: …") && one.text.endsWith("end"));
  assert.equal(Buffer.from(one.text).toString(), one.text);
});

test("only one live, signed-in owner may receive a draft in either mode", () => {
  for (const id of ["default", "b".repeat(24)]) {
    const desktop = { id, account_bound: true, chat_ready: true, account_id: "a".repeat(24), generation: 10, running: true };
    const owner = { id: desktop.account_id, desktop_instance_id: id, desktop_status: "ready", status: "signed_out" };
    const allowed = (instances, accounts, account = {}) => confirmedChatTarget(desktop, { supported: true, instances },
      { accounts }, { exists: true, unlocked: true, ...account });
    assert.ok(allowed([desktop], [owner]));
    assert.equal(allowed([{ ...desktop, chat_ready: false }], [owner]), false);
    assert.equal(allowed([{ ...desktop, chat_ready: undefined }], [owner]), false);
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

test("a reviewed draft uses one field-bound native commit and waits for its acknowledgement", async () => {
  const field = "a".repeat(32);
  const text = "🌿".repeat(2048);
  assert.equal(draftBytes(text), 8192);
  const calls = [];
  let acknowledge, sent;
  const pending = new Promise(resolve => { sent = resolve; });
  const receipt = new Promise(resolve => { acknowledge = resolve; });
  let done = false;
  const commit = commitChatDraft(async value => {
    calls.push(value);
    if (value.mode === "commit") { sent(); await receipt; }
    return { available: true, context: field };
  }, field, text, () => true).then(() => { done = true; });
  await pending;
  assert.equal(done, false);
  assert.deepEqual(calls.map(call => call.mode), ["status", "begin", "commit"]);
  assert.equal(calls[1].context, field);
  assert.match(calls[1].session, /^[a-f0-9]{32}$/);
  assert.deepEqual(calls[2], { mode: "commit", session: calls[1].session, sequence: 1, text });
  acknowledge();
  await commit;
  assert.equal(done, true);
});

test("a stale field, changed view, oversized UTF-8 text or rejected commit never triggers fallback or replay", async () => {
  const field = "a".repeat(32);
  for (const [failure, expected] of [
    ["oversize", []], ["status", ["status"]], ["begin", ["status", "begin"]],
    ["view", ["status", "begin"]], ["commit", ["status", "begin", "commit"]],
  ]) {
    let active = true;
    const calls = [];
    const request = async ({ mode }) => {
      calls.push(mode);
      if (mode === "begin" && failure === "view") active = false;
      if (mode === "commit" && failure === "commit") return { available: false };
      return { available: true, context: failure === mode ? "b".repeat(32) : field };
    };
    const text = failure === "oversize" ? "字".repeat(2731) : "private";
    await assert.rejects(commitChatDraft(request, field, text, () => active));
    assert.deepEqual(calls, expected, failure);
  }
});
