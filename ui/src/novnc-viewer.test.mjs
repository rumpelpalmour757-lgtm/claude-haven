import test from "node:test";
import assert from "node:assert/strict";
import { setClientContext } from "./client-context.mjs";
import { paceLocalViewer } from "./novnc-viewer.mjs";

test("only the Windows desktop gateway viewing its local VM paces frame requests", () => {
  const local = { mode: "local", client_platform: "windows", desktop_gateway: true };
  for (const patch of [{ mode: "remote" }, { mode: "none" }, { client_platform: "linux" },
    { client_platform: "darwin" }, { client_only: true }, { desktop_gateway: false }]) {
    assert.equal(paceLocalViewer({ ...local, ...patch }), false);
  }
  setClientContext(local);
  assert.equal(paceLocalViewer(), true);
  setClientContext({ ...local, mode: "remote" });
  assert.equal(paceLocalViewer(), false, "switching to an SSH environment cannot reuse local pacing");
});
