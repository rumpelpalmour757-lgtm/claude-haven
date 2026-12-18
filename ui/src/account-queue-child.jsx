import { useLayoutEffect, useRef } from "react";
import { useAccount } from "./account";
import { api, native, nativeAvailable } from "./api";
import { getClientContext } from "./client-context.mjs";
import { managedAccountWindow, createAccountQueueChild } from "./account-queue-child.mjs";

// Keep the listener outside the two gates. The launcher needs to distinguish
// a locked/first-run screen from a workbench that is still loading.
export function AccountQueueChild({ queue }) {
  const { account, error } = useAccount();
  const local = useRef();
  const connection = getClientContext().connection_id;
  useLayoutEffect(() => {
    local.current = error ? null : account;
    if (!local.current?.unlocked) queue.current.child?.invalidate();
  }, [queue, account, error]);
  useLayoutEffect(() => {
    if (!managedAccountWindow(window, nativeAvailable)) return;
    const slot = queue.current;
    const child = slot.child = createAccountQueueChild({
      context: getClientContext,
      account: () => local.current,
      view: () => slot.view,
      request: api,
      reply: native,
      hasDialog: () => Boolean(document.querySelector('[role="dialog"],[role="alertdialog"],dialog[open]')),
      freeze: value => { document.body.inert = value; },
    });
    const command = event => {
      if (event.target === window && managedAccountWindow(window, nativeAvailable)) {
        event.preventDefault();
        void child.command(event.detail).catch(() => { /* Native timeout leaves the queue paused. */ });
      }
    };
    const invalidate = event => {
      if (event.type === "cage-account-locked" || event.type === "pagehide") child.invalidate();
      else child.activity();
    };
    const events = ["cage-account-locked", "pagehide", "pointerdown", "keydown", "paste", "drop"];
    for (const name of events) window.addEventListener(name, invalidate, true);
    window.addEventListener("haven-account-command", command);
    return () => {
      window.removeEventListener("haven-account-command", command);
      for (const name of events) window.removeEventListener(name, invalidate, true);
      child.dispose();
      slot.child = null;
    };
  }, [queue, connection]);
  return null;
}

export function useAccountQueueView(queue, view) {
  useLayoutEffect(() => {
    queue.current.view = view;
    void queue.current.child?.restore();
  });
  useLayoutEffect(() => () => {
    queue.current.view = null;
    queue.current.child?.invalidate();
  }, [queue]);
}
