import { nativeChooserDesktops } from "./desktop-file-routing.mjs";

export const desktopLanguages = {
  "zh-CN": "简体中文", "zh-TW": "繁體中文", "en-US": "English", "ja-JP": "日本語",
};
export const desktopTimezones = [
  "Asia/Macau", "Asia/Taipei", "Asia/Shanghai", "Asia/Hong_Kong", "Asia/Singapore",
  "Asia/Tokyo", "UTC", "America/New_York", "Europe/London",
];
export const desktopScales = ["1", "1.5", "2"];

// Bind the form to a numbered instance once. Never substitute the focused
// pane, an account name or a generic global URL when the catalog changes.
export function desktopPreferencePath(id) {
  return typeof id === "string" && /^[0-9a-f]{24}$/.test(id)
    ? "/desktop-instances/" + id + "/preferences" : "";
}

export function desktopPreferences(value) {
  if (!value || typeof value !== "object" || Array.isArray(value)) return null;
  const { language = "", timezone = "", scale = "" } = value;
  if (typeof language !== "string" || (language && !Object.hasOwn(desktopLanguages, language))) return null;
  if (timezone !== "" && !desktopTimezones.includes(timezone)) return null;
  if (scale !== "" && !desktopScales.includes(scale)) return null;
  return { language, timezone, scale };
}

// The Windows launcher also has a separate menu for independent VMs. Keep it
// available after opt-in, but never offer conversion inside an independent VM.
export function canEnableStandard({ available, launcher, isolated, conflict, standard, accounts }) {
  return Boolean(available && launcher && !isolated && !conflict && !standard &&
    Array.isArray(accounts) && accounts.length === 0);
}

// A manual retry of a failed paste belongs to the original viewer. A stale
// dialog may outlive a focus change, a restarted display or a reconnection.
export function sameDesktopTarget(previous, current) {
  if (!previous || !current || !previous.id) return false;
  return previous.id === current.id &&
    previous.account_id === current.account_id &&
    previous.generation === current.generation;
}

// Installation changes the whole VM. Ask once, follow only that job, then
// verify the package before POSTing anything that reserves a login directory.
export async function prepareAccountDesktop({
  standard, action, account, create, instances, request, confirmInstall,
  checkConnection, wait = () => new Promise(resolve => setTimeout(resolve, 500)),
}) {
  const send = async (...args) => {
    checkConnection();
    const result = await request(...args);
    checkConnection();
    return result;
  };
  const isDefault = create
    ? account.id && (account.desktop_instance_id === "default" ||
      instances?.some(item => item.id === "default" && item.account_id === account.id))
    : account.id === "default";
  if (standard && action === "start" && !isDefault) {
    const state = await send("/claude-desktop");
    if (typeof state?.installed !== "boolean") throw new Error("操作失败");
    if (!state.installed) {
      if (!await confirmInstall()) return null;
      let job = await send("/claude-desktop/install", {});
      const id = job?.id;
      for (;;) {
        if (typeof id !== "string" || !id || job?.id !== id || job.kind !== "claude-desktop-install" ||
            typeof job.running !== "boolean" || job.account_locked || job.canceled || job.superseded_by) {
          throw new Error("操作已取消，请核对状态后重试。");
        }
        if (job.error) throw new Error(job.error);
        if (!job.running) break;
        await wait();
        job = await send("/agent/jobs/" + encodeURIComponent(id));
      }
      if ((await send("/claude-desktop"))?.installed !== true) {
        throw new Error("Claude Desktop 未能启动，可重试打开或修复安装。");
      }
    }
  }
  return create ? send("/desktop-instances", { account_id: account.id }) : account;
}

// An empty pane list normally means the default desktop. While switching
// accounts there is no safe destination, even if that list is empty.
export function desktopChooserTargets({ standard, activeDesktopID, accountDesktops, ...view }) {
  if (view.pluginDesktopOpen) return nativeChooserDesktops(view);
  if (standard && (accountDesktops.pending || accountDesktops.blocked || !activeDesktopID)) return null;
  return nativeChooserDesktops({
    ...view, accountPaneIDs: standard ? [activeDesktopID] : accountDesktops.panes.map(pane => pane.id),
  });
}
