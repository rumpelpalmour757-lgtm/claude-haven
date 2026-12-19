import React from "react";
import { createRoot } from "react-dom/client";
import { setClientContext } from "../src/client-context.mjs";
import { DesktopPanes } from "../src/account-desktops";
import { DesktopChatHandoff } from "../src/desktop-chat-handoff.jsx";
import "../src/style.css";

const root = createRoot(document.getElementById("test"));
const control = React.createRef();
window.drafts = [];
window.showDesktop = (desktop, connection) => {
  setClientContext(connection);
  const paste = (text, target = desktop) => { window.drafts.push([target.id, text]); return true; };
  if (desktop.id === "default") {
    window.cageAccountMode = "isolated";
    root.render(<DesktopPanes ref={control} model={{ panes: [], catalog: { instances: [desktop] } }}
      visible status={{ standard_desktops: false }} renderDefault={() => <canvas />}
      defaultControl={{ current: { pasteText: paste } }} />);
    return;
  }
  window.cageAccountMode = "launcher";
  root.render(<>
    <div id={"desktop-pane-" + desktop.id} data-focused="true"><canvas /></div>
    <DesktopChatHandoff desktop={desktop} inputStatus={async () => ({ available: true, context: window.field })} paste={paste} />
  </>);
};
