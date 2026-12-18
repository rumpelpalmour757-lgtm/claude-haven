import { api, native, uploadFile } from "./api";
import { getClientContext } from "./client-context.mjs";

export const shellFilePaths = (paths) => paths.map(path => `'${path.replaceAll("'", /^[A-Za-z]:\\/.test(path) ? "''" : "'\\''")}'`).join(" ") + " ";

// Both native selection handles and browser File objects use the same guest
// upload window. A failed batch is canceled before it can be delivered.
export async function sendFiles(content, target, id, { valid = () => true, onProgress, windowTarget, desktop } = {}) {
  const connection = getClientContext().connection_id;
  const connected = () => getClientContext().connection_id === connection;
  const check = () => { if (!connected() || !valid()) throw new Error("文件接收目标已切换，请返回原位置重试"); };
  check();
  const files = content.files || [];
  if (!content.fileSelection && (!files.length || files.length > 100 || files.some(file => file.size > 2 * 1024 ** 3)))
    throw new Error("每个文件不能超过 2 GB；一次最多 100 个文件。");
  const owner = target === "desktop" ? { target, desktop: desktop ?? "default" } : { target };
  const request = await api("/input/files/start", { ...owner, id, kind: content.kind || "paste", x: content.x, y: content.y, pid: windowTarget?.pid, window: windowTarget?.window, surface: windowTarget?.surface });
  const body = { ...owner, id: request.id };
  const paths = [];
  try {
    check();
    if (content.fileSelection) {
      const result = await native("uploadHostFiles", { target, id: request.id, selection: content.fileSelection });
      paths.push(...(result.paths || []));
    } else {
      for (const file of files) {
        check();
        const result = await uploadFile(`/input/files/${target}/${request.id}?${new URLSearchParams({ name: file.name })}`, file, { onProgress });
        if (result.path) paths.push(result.path);
      }
    }
    check();
    await api("/input/files/finish", body);
    return { paths };
  } catch (error) {
    if (connected()) await api("/input/files/cancel", body).catch(() => {});
    throw error;
  }
}
