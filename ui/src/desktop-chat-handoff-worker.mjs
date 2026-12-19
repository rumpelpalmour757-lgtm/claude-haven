import { exportLimit, parseConversations } from "./desktop-chat-handoff.mjs";

// Keep the archive out of the UI thread. Return labels first, then one
// selected draft. Closing the dialog also terminates an in-flight read.
let chats;
self.onmessage = async ({ data }) => {
  try {
    if (!chats && data instanceof File && data.size > 0 && data.size <= exportLimit) {
      chats = parseConversations(await data.text());
      if (chats.length) {
        self.postMessage({ labels: chats.map(chat => chat.label) });
        return;
      }
    } else if (Number.isInteger(data) && chats?.[data]) {
      self.postMessage({ chat: chats[data] });
      chats = null;
      return;
    }
  } catch { /* Never surface source text from a failed JSON parse. */ }
  self.postMessage({ error: true });
};
