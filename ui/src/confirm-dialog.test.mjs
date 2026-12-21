import test from "node:test";
import assert from "node:assert/strict";
import { createConfirmDialogs } from "./confirm-dialog.mjs";
import { confirmFileReveal } from "./desktop-file-routing.mjs";

test("quit dismisses the file request, and cancelling quit leaves the next request usable", async () => {
  let shown, exited = false;
  const dialogs = createConfirmDialogs(value => { shown = value; });
  const reveal = id => confirmFileReveal({ id }, {
    visible: () => true,
    confirm: () => dialogs.confirm({ title: "reveal" }),
  });
  const first = reveal("one");
  const stale = shown;
  dialogs.quit({ title: "quit", resolve: value => { exited = value; } });
  assert.equal(await first, false);
  await dialogs.finish(stale, true);
  assert.equal(await reveal("two"), false);
  assert.equal(shown.title, "quit");
  await dialogs.finish(shown, false);
  assert.equal(shown, null);
  assert.equal(exited, false);
  const next = reveal("three");
  await dialogs.finish(shown, true);
  assert.equal(await next, true);
});

test("quit cannot displace an in-flight submit; an error can be retried with its checkbox intact", async () => {
  let shown, reject;
  const dialogs = createConfirmDialogs(value => { shown = value; });
  let attempts = 0;
  const answer = dialogs.confirm({
    check: "save",
    submit: () => ++attempts === 1 ? new Promise((_, fail) => { reject = fail; }) : undefined,
  });
  dialogs.check(shown, true);
  const submitting = dialogs.finish(shown, true);
  dialogs.quit({ title: "quit", resolve: () => assert.fail("unexpected exit") });
  await dialogs.finish(shown, false);
  assert.equal(shown.pending, true);
  reject(new Error("try again"));
  await submitting;
  assert.equal(shown.error, "try again");
  await dialogs.finish(shown, true);
  assert.deepEqual(await answer, { checked: true });
  assert.equal(shown, null);
});

test("repeated quit cannot replace the first exit choice or run it twice", async () => {
  for (const choice of [true, "secondary"]) {
    const answers = [];
    let shown;
    const dialogs = createConfirmDialogs(value => { shown = value; });
    dialogs.quit({ resolve: value => answers.push(value) });
    const first = shown;
    dialogs.quit({ resolve: () => assert.fail("duplicate quit") });
    await dialogs.finish(first, choice);
    await dialogs.finish(first, choice);
    assert.deepEqual(answers, [choice]);
  }
});
