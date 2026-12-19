import React from "react";
import { createRoot } from "react-dom/client";
import { setClientContext } from "../src/client-context.mjs";
import { DesktopPanes } from "../src/account-desktops";
import { DesktopChatHandoff } from "../src/desktop-chat-handoff.jsx";
import "../src/style.css";

const root = createRoot(document.getElementById("test"));
const control = React.createRef();
window.requests = [];
window.showDesktop = (desktop, connection) => {
  setClientContext(connection);
  const requestInput = async value => {
    window.requests.push([desktop.id, value]);
    if (value.mode === "commit" && window.rejectCommit) return { available: false };
    return { available: true, context: window.field };
  };
  if (desktop.id === "default") {
    window.cageAccountMode = "isolated";
    root.render(<DesktopPanes ref={control} model={{ panes: [], catalog: { instances: [desktop] } }}
      visible status={{ standard_desktops: false }} renderDefault={() => <canvas />}
      defaultControl={{ current: { pasteText() { throw new Error("Unexpected clipboard paste"); } } }} />);
    return;
  }
  window.cageAccountMode = "launcher";
  root.render(<>
    <div id={"desktop-pane-" + desktop.id} data-focused="true"><canvas /></div>
    <DesktopChatHandoff desktop={desktop} requestInput={requestInput} />
  </>);
};
