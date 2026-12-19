// The native file chooser answers only the desktop the user is looking at.
// A pending chooser from any other instance (a hidden Claude Desktop, another
// plugin application, a desktop that is not on screen) stays pending until its
// own view is shown.

const desktopKey = (id) => (id ? String(id) : "default");

// nativeChooserDesktops returns the desktop IDs whose upload choosers the
// native bridge may answer now, or null when none may be answered.
export function nativeChooserDesktops({
  settingsOpen = false,
  storageRecovery = false,
  windowVisible = true,
  managementPage = "",
  desktopOpen = false,
  accountPaneIDs = [],
  pluginDesktopOpen = false,
  pluginKey = "",
  pluginInstance = null,
}) {
  if (settingsOpen || storageRecovery || !windowVisible) return null;
  if (pluginDesktopOpen) {
    // Only the running instance the visible application itself reported.
    if (!pluginKey || pluginInstance?.key !== pluginKey || !pluginInstance.id) return null;
    return [pluginInstance.id];
  }
  if (managementPage || !desktopOpen) return null;
  return accountPaneIDs.length ? [...accountPaneIDs] : ["default"];
}

export function nativeChooserMatches(request, desktops) {
  if (!desktops?.length || !request) return false;
  return desktops.includes(desktopKey(request.desktop));
}

// Standard-mode polls cover all accounts. Re-filter on each render so a
// switch takes effect before the next poll, even while a chooser is open.
export function visibleDesktopFiles(files, desktops) {
  const visible = item => item?.desktop && nativeChooserMatches(item, desktops);
  return {
    uploads: files.uploads.filter(visible),
    downloads: files.downloads.filter(visible),
    // Hidden transfers still block idle suspension.
    activity: files,
  };
}

// Shared payload for /browser/upload-* and /input/files/* actions so plugin and
// isolated account desktop requests always carry their owning desktop instance ID.
export function fileInputActionPayload(request) {
  const target = request.target || "browser";
  if (target === "browser") return { id: request.id };
  return {
    id: request.id,
    target,
    ...(request.desktop ? { desktop: request.desktop } : {}),
  };
}

const invalidReceipt = () => new Error("上传文件后未收到有效确认。请先核对目标是否已收到文件，避免重复上传；仍失败时导出诊断包。");
const validCount = count => Number.isSafeInteger(count) && count >= 1 && count <= 100;
const validPath = path => typeof path === "string" && path.length > 0 && !/[\0\r\n]/.test(path);

export function nativeSelectionCount(selection, multiple) {
  const count = selection?.count === undefined && Array.isArray(selection?.files)
    ? selection.files.length : selection?.count;
  if (typeof selection?.fileSelection !== "string" || !selection.fileSelection.trim() ||
      !validCount(count) || (!multiple && count !== 1)) throw invalidReceipt();
  return count;
}

// Go returns {ok, count, paths} for native uploads, while guest brokers may
// reply with just {ok} on finish. Check ownership whenever an ID is supplied.
export function checkFileReceipt(receipt, request, { count, native = false, file } = {}) {
  const target = request.target || "browser";
  if (receipt?.ok !== true || Array.isArray(receipt) ||
      ("id" in receipt && receipt.id !== request.id) ||
      ("target" in receipt && receipt.target !== target) ||
      ("desktop" in receipt && receipt.desktop !== (target === "desktop" ? desktopKey(request.desktop) : request.desktop)) ||
      ((native || "count" in receipt) && (!validCount(receipt.count) ||
        (count !== undefined && receipt.count !== count)))) throw invalidReceipt();
  // A cleaner may remove metadata, changing the byte count.
  if (file && (("name" in receipt && receipt.name !== file.name) ||
      ("size" in receipt && (!Number.isSafeInteger(receipt.size) || receipt.size < 0 ||
        receipt.size > 2 * 1024 ** 3)))) throw invalidReceipt();
  if (native && ("paths" in receipt || target === "terminal") &&
      (!Array.isArray(receipt.paths) || !receipt.paths.every(validPath) ||
        (target === "terminal" && receipt.paths.length !== receipt.count))) throw invalidReceipt();
  if (file && ("path" in receipt || target === "terminal") && !validPath(receipt.path)) throw invalidReceipt();
}

// The next poll can still report a chooser if its cancellation didn't reach
// the application. Only repeat the cancellation, never the user's selection.
export async function runNativeDesktopChooser({
  request, state, connection, assertConnection, native, api, onStatus, stillVisible = () => true,
}) {
  const body = fileInputActionPayload({ ...request, target: "desktop" });
  assertConnection(connection);
  let failed = false;
  if (state !== "cancel") {
    try {
      const selection = await native("chooseUploadFiles", { multiple: request.multiple });
      assertConnection(connection);
      if (!selection?.canceled && stillVisible(request)) {
        const count = nativeSelectionCount(selection, request.multiple);
        const upload = await native("uploadHostFiles", { target: "desktop", id: request.id, selection: selection.fileSelection });
        assertConnection(connection);
        // The account can change without changing the VM connection.
        if (stillVisible(request)) {
          checkFileReceipt(upload, body, { native: true, count });
          const finish = await api("/input/files/finish", body);
          assertConnection(connection);
          checkFileReceipt(finish, body, { count });
          if (stillVisible(request)) onStatus?.("所选文件已交给应用，请在应用中确认上传结果");
          return "done";
        }
      }
    } catch (error) {
      assertConnection(connection);
      failed = true;
      if (stillVisible(request)) onStatus?.(error.message);
    }
  }
  try {
    await api("/input/files/cancel", body);
    return "done";
  } catch (error) {
    assertConnection(connection);
    if (!failed && !state && error.status !== 409 && stillVisible(request)) onStatus?.(error.message);
    return "cancel";
  }
}

// Never carry a decision across an account switch or a hidden window.
export async function confirmFileReveal(request, { visible, confirm }) {
  if (!request?.id || !visible() || !confirm) return false;
  // Older controllers include unverified guest text in the poll result.
  // The native helper resolves the real file only after the user agrees.
  return await confirm() === true && visible();
}
