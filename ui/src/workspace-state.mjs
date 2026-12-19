// Guests that mount projects directly have no cache to refresh.
export function projectCacheAvailable(system) {
  return !/^(macos|windows)(?:-|$)/i.test(system || "");
}

export function readLocal(key, fallback) {
  try {
    return JSON.parse(localStorage.getItem(key)) ?? fallback;
  } catch {
    return fallback;
  }
}

// A stale order can contain duplicates. First occurrence wins, and
// unsaved IDs keep their input order after every saved ID in their pin group.
function orderByPin(items, order, id, pinned) {
  const slots = new Map();
  if (Array.isArray(order)) for (const key of order) slots.set(key, []);
  const unseen = [], first = [], rest = [];
  for (const item of items) (slots.get(id(item)) ?? unseen).push(item);
  const append = item => (pinned(id(item)) ? first : rest).push(item);
  for (const slot of slots.values()) slot.forEach(append);
  unseen.forEach(append);
  return first.concat(rest);
}

export function orderedTabs(tabs, saved) {
  return orderByPin(tabs, saved.order, tab => tab.id, id => Boolean(saved[id]?.pinned));
}

export function moveItem(items, from, to, after) {
  const source = items.indexOf(from);
  const target = items.indexOf(to);
  if (source < 0 || target < 0 || source === target) return items;
  const position = target - Number(source < target) + Number(after);
  if (position === source) return items;
  const order = [...items];
  order.splice(source, 1);
  order.splice(position, 0, from);
  return order;
}

export function dropAfter(row, clientY) {
  const { top, height } = row.getBoundingClientRect();
  return clientY > top + height / 2;
}

const clientMount = /^\/run\/cage-client-projects\/[0-9a-f]{32}$/;
const folderName = (path) => path?.split(/[\\/]/).filter(Boolean).at(-1);

export function isClientProjectPath(path) {
  return clientMount.test(path || "");
}

export function orderedProjects(projects = [], projectOrder = [], pinnedProjects = []) {
  const pinned = new Set(Array.isArray(pinnedProjects) ? pinnedProjects : []);
  return orderByPin(projects, projectOrder, path => path, path => pinned.has(path));
}

export function togglePinnedProject(pinnedProjects = [], path) {
  const current = Array.isArray(pinnedProjects) ? pinnedProjects : [];
  if (!path) return current;
  return current.includes(path)
    ? current.filter((item) => item !== path)
    : [...current, path];
}

// Sidebar-only project markers. Stored values are matched against these fixed
// ids and never used as CSS, HTML or paths; anything else means "default".
export const PROJECT_COLORS = ["blue", "green", "yellow", "red", "purple"];
export const PROJECT_ICONS = ["code", "star", "book", "spark"];

export function projectAppearance(saved, path) {
  const entry = saved && typeof saved === "object" && Object.hasOwn(saved, path) ? saved[path] : null;
  return {
    color: PROJECT_COLORS.includes(entry?.color) ? entry.color : "",
    icon: PROJECT_ICONS.includes(entry?.icon) ? entry.icon : "",
  };
}

function normalizedAppearance(value) {
  const entry = {};
  if (PROJECT_COLORS.includes(value?.color)) entry.color = value.color;
  if (PROJECT_ICONS.includes(value?.icon)) entry.icon = value.icon;
  return entry.color || entry.icon ? entry : null;
}

function applyAppearance(target, path, value) {
  if (typeof path !== "string" || !path || path === "__proto__") return target;
  const entry = normalizedAppearance(value);
  if (entry) target[path] = entry;
  else delete target[path];
  return target;
}

export function setProjectAppearance(saved, path, value) {
  const next = saved && typeof saved === "object" && !Array.isArray(saved) ? { ...saved } : {};
  return applyAppearance(next, path, value);
}

function appearanceJSON(raw) {
  try { return JSON.parse(raw); }
  catch { return null; }
}

export function readProjectAppearances(key, storage = globalThis.localStorage) {
  const legacy = appearanceJSON(storage.getItem(key));
  const result = legacy && typeof legacy === "object" && !Array.isArray(legacy) ? legacy : {};
  const prefix = key + "/";
  for (let i = 0; i < storage.length; i++) {
    const entryKey = storage.key(i);
    if (!entryKey?.startsWith(prefix)) continue;
    const pair = appearanceJSON(entryKey.slice(prefix.length));
    if (!Array.isArray(pair) || pair.length !== 2) continue;
    const [scope, path] = pair;
    if (typeof scope !== "string" || scope === "__proto__" || typeof path !== "string") continue;
    const value = appearanceJSON(storage.getItem(entryKey));
    // All objects came from JSON.parse in this call. Build each scope once.
    const existing = Object.hasOwn(result, scope) && result[scope];
    if (!existing || typeof existing !== "object" || Array.isArray(existing)) result[scope] = {};
    applyAppearance(result[scope], path, value);
  }
  return result;
}

// Separate storage entries let independent windows save different projects
// without replacing each other's edits. The old scope map stays readable.
export function persistProjectAppearance(key, scope, path, value, storage = globalThis.localStorage) {
  if (typeof scope !== "string" || !scope || scope === "__proto__" ||
      typeof path !== "string" || !path || path === "__proto__") return;
  const entryKey = key + "/" + JSON.stringify([scope, path]);
  const entry = normalizedAppearance(value);
  if (entry) {
    storage.setItem(entryKey, JSON.stringify(entry));
  } else {
    const legacy = appearanceJSON(storage.getItem(key));
    // A reset must also override any color or icon saved in the old map.
    if (Object.hasOwn(legacy?.[scope] || {}, path)) storage.setItem(entryKey, "null");
    else storage.removeItem(entryKey);
  }
}

// /projects/save already connects every folder; opening after a sidebar edit
// would only switch the active project away from the user's current work.
export function projectSaveOpens(mode, editing) {
  return !(mode === "edit" && editing);
}

export function rememberClientProjectName(share) {
  if (!clientMount.test(share.guest_path)) return;
  try { sessionStorage.setItem(share.guest_path, folderName(share.path)); }
  catch { /* The mount is usable without browser storage. */ }
}

export function projectGroups(status) {
  return status?.project_groups || (status?.projects || []).map(path => ({ workspace: path, name: projectName(path), folders: [path] }));
}

export function projectName(path, groups = [], fallback = "新项目") {
  if (clientMount.test(path)) {
    try { return sessionStorage.getItem(path) || "本机共享项目"; }
    catch { return "本机共享项目"; }
  }
  const group = groups.find(item => item.workspace === path || item.folders.includes(path));
  if (group?.name) return group.name;
  return folderName(path) || fallback;
}

export function tabName(tab, saved, project, localize = value => value) {
  const title = tab.terminalKind === "claude-login" && tab.title === "Claude 账号登录"
    ? localize("Claude 账号登录") : tab.title;
  const name = saved[tab.id]?.title || (tab.kind === "editor"
    ? `${localize("文件")} · ${tab.workspace ? localize(projectName(tab.workspace)) : project}`
    : title) || localize("新标签页");
  return tab.incognito ? `${localize("无痕")} · ${name}` : name;
}

// The focused tab and its neighbour retain their screen positions on focus changes.
export function focusTab(layout, id) {
  if (layout.active === id) return layout;
  if (!id) return { active: "" };
  if (layout.other === id)
    return { active: id, other: layout.active, side: layout.side === "left" ? "right" : "left" };
  if (layout.other && id.startsWith("terminal:") !== layout.active.startsWith("terminal:") &&
      id.startsWith("terminal:") === layout.other.startsWith("terminal:"))
    return { ...focusTab(layout, layout.other), active: id };
  return { ...layout, active: id };
}

export function splitTab(layout, tabs, id, side) {
  if (!tabs.some(tab => tab.id === id)) return layout;
  const opposite = layout.side === side ? layout.other : layout.active;
  const other = [opposite, layout.other, layout.active, ...tabs.map(tab => tab.id)]
    .find(candidate => candidate !== id && tabs.some(tab => tab.id === candidate));
  return other ? { active: id, other, side } : layout;
}

export function sameState(a, b) {
  if (Object.is(a, b)) return true;
  if (!a || !b || typeof a !== "object" || typeof b !== "object") return false;
  if (Array.isArray(a) || Array.isArray(b)) {
    if (!Array.isArray(a) || !Array.isArray(b) || a.length !== b.length) return false;
    for (let i = 0; i < a.length; i++) if (!sameState(a[i], b[i])) return false;
    return true;
  }
  const keysA = Object.keys(a);
  const keysB = Object.keys(b);
  if (keysA.length !== keysB.length) return false;
  for (const key of keysA) {
    if (!Object.prototype.hasOwnProperty.call(b, key) || !sameState(a[key], b[key])) return false;
  }
  return true;
}

// A handoff replaces the PTY while preserving the CLI session. If the catalog
// refresh wins the race with the account panel, keep that session in focus.
export function replacementTerminalID(active, previous, incoming) {
  if (!active || incoming.some(tab => tab.id === active)) return "";
  const source = previous.find(tab => tab.id === active);
  if (source?.kind !== "terminal" || !source.cli_session_id || !source.workspace) return "";
  const targets = incoming.filter(tab => tab.kind === "terminal" && !tab.closed &&
    tab.workspace === source.workspace && tab.cli_session_id === source.cli_session_id);
  return targets.length === 1 ? targets[0].id : "";
}

// Preserve the previous order and object identity for unchanged rows.
// A repeated incoming ID takes the last snapshot at the first position.
export function mergeTabs(previous, incoming, keepTerminals = false) {
  const pending = new Map();
  for (const tab of incoming) pending.set(tab.id, tab);
  const next = [];
  for (const tab of previous) {
    const updated = pending.get(tab.id);
    pending.delete(tab.id);
    if (keepTerminals && tab.kind === "terminal") next.push(tab);
    else if (updated) next.push(sameState(tab, updated) ? tab : updated);
  }
  for (const tab of pending.values()) next.push(tab);
  return next.length === previous.length && next.every((tab, i) => previous[i] === tab)
    ? previous : next;
}

export function mergeBrowserTabs(previous, browserTabs) {
  return mergeTabs(previous, browserTabs, true);
}

export function shouldShowBrowserError({
  browserError,
  browserVisible,
  managementPage,
  running,
  connectionError,
}) {
  return Boolean(
    browserError && browserVisible && !managementPage && running && !connectionError,
  );
}
