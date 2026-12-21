import React, { useEffect, useLayoutEffect, useRef, useState } from "react";
import { api, captureAccountGuard, uploadFile, native, nativeAvailable } from "./api";
import { checkFileReceipt, fileInputActionPayload, nativeSelectionCount } from "./desktop-file-routing.mjs";
import { getClientContext } from "./client-context.mjs";
import { Modal } from "./views";
import { useTranslation } from "./interface-language.mjs";
import { localizeBackendMessage } from "./backend-message.mjs";

function uploadAction(request, name) {
  const path = !request.target || request.target === "browser" ? `/browser/upload-${name}` : `/input/files/${name}`;
  return api(path, fileInputActionPayload(request));
}

// Retry only if a later poll still reports this chooser. The view filters
// requests on each render, but keeps the original objects from the poll.
function cancelUpload(request, pending, onError) {
  const current = captureAccountGuard();
  void uploadAction(request, "cancel").catch(error => {
    if (!current()) return;
    pending.set(request.id, { request, current });
    if (error.status !== 409) onError?.(error.message);
  });
}

export function BrowserUploads({ requests = [], onStatus }) {
  const tr = useTranslation();
  const connection = getClientContext().connection_id;
  const [hidden, setHidden] = useState([]);
  const request = requests.find((item) => !item.directory && !hidden.includes(item.id) && (!item.kind || item.kind === "chooser"));
  const [progress, setProgress] = useState("");
  const [phase, setPhase] = useState("idle");
  const [error, setError] = useState("");
  const [percent, setPercent] = useState(0);
  const transfer = useRef();
  const pendingCancels = useRef(new Map());
  const submissions = useRef(new Set());
  useLayoutEffect(() => {
    const pending = submissions.current;
    return () => {
      // Switching connections or unmounting ends all outstanding notifications.
      for (const job of pending) job.controller.abort();
      pending.clear();
    };
  }, [connection]);
  useEffect(() => {
    const pending = pendingCancels.current;
    for (const [id, previous] of pending) {
      const next = requests.find(item => item.id === id);
      if (next === previous.request) continue;
      // Delete before dispatch so an in-flight cancel is never repeated.
      pending.delete(id);
      if (next && previous.current() &&
          next.desktop === previous.request.desktop && next.target === previous.request.target)
        cancelUpload(next, pending);
    }
  }, [requests]);
  useLayoutEffect(() => {
    setPhase("idle");
    setProgress("");
    setError("");
    return () => {
      // The guest may remove the chooser before the finish reply arrives.
      // Cancel unfinished selection only. A submitted job owns its own reply.
      if (!transfer.current?.submitted) transfer.current?.controller.abort();
      transfer.current = undefined;
    };
  }, [connection, request?.target, request?.desktop, request?.id]);
  if (!request || phase === "dismissed") return null;
  const target = request.target || "browser";
  const active = () => connection === getClientContext().connection_id;
  const begin = () => {
    // Claim the request synchronously, before React can disable the button.
    const job = { controller: new AbortController(), current: captureAccountGuard(), submitted: false };
    transfer.current = job;
    setPhase("active");
    setError("");
    return job;
  };
  const valid = job => !job.controller.signal.aborted && job.current();
  const close = () => {
    // Several requests can finish before polling refreshes the list. Reset
    // phase/progress/error in the same batch so useLayoutEffect never triggers
    // a synchronous second render pass while dismissing the modal.
    setHidden(previous => [...previous.filter(id => requests.some(item => item.id === id)), request.id]);
    setPhase("idle");
    setProgress("");
    setError("");
  };
  const dismiss = () => {
    if (!active() || (transfer.current && !valid(transfer.current))) return;
    // After submission the application may already have the files. Hide the
    // dialog but keep listening for its receipt instead of racing it with cancel.
    if (transfer.current?.submitted) {
      setPhase("dismissed");
      return;
    }
    transfer.current?.controller.abort();
    close();
    cancelUpload(request, pendingCancels.current, onStatus);
  };
  const finish = async (job, count) => {
    if (!valid(job)) return;
    job.submitted = true;
    submissions.current.add(job);
    setPhase("finishing");
    setProgress("正在交给应用…");
    try {
      const receipt = await uploadAction(request, "finish");
      if (!valid(job)) return;
      checkFileReceipt(receipt, request, { count });
      if (transfer.current === job) close();
      onStatus("所选文件已交给应用，请在应用中确认上传结果");
    } finally {
      submissions.current.delete(job);
    }
  };
  const fail = (job, error) => {
    if (!valid(job)) return;
    const ownsChooser = transfer.current === job;
    if (ownsChooser) close();
    // A 400/409 rejects the handoff before delivery. A lost or invalid
    // receipt does not prove rejection, so don't cancel or suggest a retry.
    const rejected = error.status === 400 || error.status === 409;
    if (job.submitted && !rejected) {
      onStatus(localizeBackendMessage(error.message, tr));
      return;
    }
    // Never cancel a replacement chooser or a request the guest has removed.
    if (ownsChooser) cancelUpload(request, pendingCancels.current);
    onStatus(tr("{0}；请重新点击上传按钮", localizeBackendMessage(error.message, tr)));
  };
  const select = async (files) => {
    if (!files.length || transfer.current || !active()) return;
    if (
      files.length > (request.multiple ? 100 : 1) ||
      files.some((file) => file.size > 2 * 1024 ** 3)
    ) {
      setError("每个文件不能超过 2 GB；多选最多 100 个文件。");
      return;
    }
    const job = begin();
    try {
      for (let i = 0; i < files.length; i++) {
        if (!valid(job)) return;
        const file = files[i];
        setProgress(tr("正在传递 {0}/{1}：{2}", i + 1, files.length, file.name));
        setPercent(0);
        const receipt = await uploadFile(
          `/input/files/${target}/${request.id}?${new URLSearchParams({ name: file.name })}`,
          file,
          {
            owner: { ...request, target },
            signal: job.controller.signal,
            onProgress: (loaded, total) => {
              if (valid(job)) setPercent(total ? Math.min(100, Math.floor((loaded * 100) / total)) : 100);
            },
          },
        );
        if (!valid(job)) return;
        checkFileReceipt(receipt, request, { file, count: 1 });
      }
      await finish(job, files.length);
    } catch (error) {
      fail(job, error);
    }
  };
  const choose = async () => {
    if (transfer.current || !active()) return;
    const job = begin();
    try {
      const selection = await native("chooseUploadFiles", { multiple: request.multiple });
      if (!valid(job)) return;
      if (selection?.canceled) { dismiss(); return; }
      const count = nativeSelectionCount(selection, request.multiple);
      setProgress("正在传递所选文件…");
      const receipt = await native("uploadHostFiles", { target, id: request.id, selection: selection.fileSelection });
      if (!valid(job)) return;
      checkFileReceipt(receipt, request, { count, native: true });
      await finish(job, count);
    } catch (error) {
      fail(job, error);
    }
  };
  return (
    <Modal
      title={tr("上传本机文件")}
      onClose={dismiss}
      footer={<button onClick={dismiss}>{phase === "finishing" ? tr("关闭") : tr("取消上传")}</button>}
    >
      <div className="modal-body browser-upload-body">
        <p>
          {tr("选择要上传的图片、视频或文档。仅传递所选文件，目标网页或应用负责处理附件。")}
        </p>
        <p className="field-help">{tr("支持的格式自动清理定位、时区等元数据。无法安全清理时，可在设置→通用中明确开启“允许未支持格式原样传递”；原样文件可能保留元数据。")}</p>
        {nativeAvailable() ? <button className="primary" disabled={phase !== "idle"} onClick={() => void choose()}>{tr("选择本机文件")}</button> : <label className="field">
          {tr("选择本机文件")}
          <input
            key={request.id}
            type="file"
            multiple={request.multiple}
            disabled={Boolean(progress)}
            onChange={(event) =>
              void select(Array.from(event.target.files || []))
            }
          />
        </label>}
        {progress && (
          <>
            <p role="status">
              {tr(progress)}{nativeAvailable() ? "" : ` · ${percent}%`}
            </p>
            <progress aria-label={tr("文件传递进度")} max="100" value={nativeAvailable() ? undefined : percent} />
          </>
        )}
        {error && <p role="alert">{localizeBackendMessage(error, tr)}</p>}
      </div>
    </Modal>
  );
}
