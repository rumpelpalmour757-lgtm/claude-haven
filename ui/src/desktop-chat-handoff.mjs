import { commitDesktopText } from "./desktop-text-input.mjs";

// A local Claude export may include tool calls, attachments, hidden reasoning
// and account metadata. Only the two visible roles and text blocks are drafts.
export const exportLimit = 32 * 1024 * 1024;
// native-ime.py accepts at most 8192 UTF-8 bytes in a single commit.
// Never split a reviewed draft across commits or retry a lost acknowledgement.
export const draftLimit = 8192;
const encoder = new TextEncoder();
export const draftBytes = text => encoder.encode(text).length;

export async function commitChatDraft(request, field, text, valid) {
  if (!valid() || !/^[a-f0-9]{32}$/.test(field) || !text.trim() || draftBytes(text) > draftLimit) throw new Error();
  const checked = async value => {
    if (!valid()) throw new Error();
    const response = await request(value);
    if (!valid() || response?.available !== true || response.context !== field) throw new Error();
    return response;
  };
  const state = await checked({ mode: "status" });
  await commitDesktopText(checked, state, text, valid);
}

export function visibleText(value) {
  if (typeof value !== "string") return "";
  return value.replace(/\r\n?/g, "\n")
    .replace(/[\x00-\x08\x0b\x0c\x0e-\x1f\x7f\u202a-\u202e\u2066-\u2069]/g, "");
}

function visible(value) {
  return value && !value.hidden && !value.is_hidden && !value.deleted && !value.deleted_at;
}

function messageText(message) {
  if (!visible(message)) return "";
  const role = message.sender === "human" ? "Human" : message.sender === "assistant" ? "Assistant" : "";
  if (!role) return "";
  // Never fall back to the flattened text of a structured tool-only message.
  const text = (message.content == null || (Array.isArray(message.content) && !message.content.length) ? visibleText(message.text) :
    Array.isArray(message.content) ? message.content
      .filter(block => visible(block) && block.type === "text")
      .map(block => visibleText(block.text)).join("\n") : "").trim();
  return text ? role + ": " + text : "";
}

export function parseConversations(source) {
  const items = JSON.parse(source.replace(/^\uFEFF/, ""));
  if (!Array.isArray(items) || items.length > 10000) return [];
  const chats = [];
  for (const item of items) {
    if (!visible(item) || !Array.isArray(item.chat_messages)) continue;
    const parts = [];
    let remaining = draftLimit, clipped = false;
    for (let i = item.chat_messages.length - 1; i >= 0; i--) {
      const part = messageText(item.chat_messages[i]);
      if (!part) continue;
      const bytes = encoder.encode(part);
      if (bytes.length > remaining) {
        clipped = true;
        if (!parts.length) {
          const prefix = part.slice(0, part.indexOf(": ") + 2) + "…";
          let start = bytes.length - draftLimit + draftBytes(prefix);
          // Align the suffix to the start of a UTF-8 character.
          while ((bytes[start] & 0xc0) === 0x80) start++;
          parts.push(prefix + new TextDecoder().decode(bytes.subarray(start)));
        }
        break;
      }
      parts.push(part);
      remaining -= bytes.length + 2;
    }
    if (!parts.length) continue;
    const text = parts.reverse().join("\n\n");
    const label = (visibleText(item.name).trim() || text).slice(0, 100).replace(/\s+/g, " ");
    chats.push({ label, text, clipped });
  }
  return chats;
}

export function boundChatDesktop(entry) {
  return Boolean(entry?.running === true && !entry.browser_only && entry.account_bound === true &&
    (entry.id === "default" || /^[a-f0-9]{24}$/.test(entry.id)) &&
    /^[a-f0-9]{24}$/.test(entry.account_id) &&
    Number.isSafeInteger(entry.generation) && entry.generation > 0);
}

export function confirmedChatTarget(target, catalog, registry, account) {
  if (!boundChatDesktop(target) || account?.exists !== true || account.unlocked !== true || account.require_authentication ||
      catalog?.supported !== true || catalog.legacy_conflict || registry?.legacy_conflict ||
      !Array.isArray(catalog.instances) || !Array.isArray(registry?.accounts)) return false;
  const entries = catalog.instances.filter(item => item?.id === target.id || item?.account_id === target.account_id);
  const owners = registry.accounts.filter(item => item?.desktop_instance_id === target.id || item?.id === target.account_id);
  return entries.length === 1 && boundChatDesktop(entries[0]) && entries[0].chat_ready === true &&
    entries[0].id === target.id && entries[0].account_id === target.account_id &&
    entries[0].generation === target.generation && owners.length === 1 &&
    owners[0].id === target.account_id && owners[0].desktop_instance_id === target.id && owners[0].desktop_status === "ready";
}
