import React, { useLayoutEffect, useMemo, useRef } from "react";
import { createPortal } from "react-dom";
import { X } from "lucide-react";
import { api } from "../api";
import { assertConnection, getClientContext } from "../client-context.mjs";
import { useTranslation } from "../interface-language.mjs";
import { Panel } from "./Panel.mjs";
import { desktopSource } from "./source.mjs";
import "./panel.css";

export function DesktopPicker({ current, onPick, onDismiss }) {
  const tr = useTranslation();
  const element = useRef(null);
  const latest = useRef(null);
  latest.current = { current, onPick, onDismiss };
  const connection = getClientContext().connection_id;
  const source = useMemo(() => desktopSource({
    call: api, tr,
    current: () => latest.current.current,
    present: (entry) => {
      latest.current.onPick(entry);
      latest.current.onDismiss();
    },
    check() {
      assertConnection(connection);
      if (!element.current?.open) throw Error("Closed picker");
    },
    delay: (ms) => new Promise(resolve => setTimeout(resolve, ms)),
  }), [connection, tr]);
  useLayoutEffect(() => {
    const dialog = element.current;
    dialog.showModal();
    dialog.querySelector("input")?.focus();
    return () => dialog.close();
  }, []);
  const title = tr("请选择{0}", " Desktop");
  const waiting = tr("正在打开 {0}…", "Desktop");
  const words = {
    title, list: title, hint: tr("当前工作环境") + " · " + tr("从下方列表选"),
    refresh: tr("刷新"), loading: tr("正在读取…"), live: tr("当前"), locked: tr("不可用"),
    readError: tr("暂时无法读取"), openError: tr("操作失败") + " · " + tr("刷新状态"),
    retry: tr("等待重试"), empty: tr("无记录"), chosen: tr("已选择"), inUse: tr("当前使用"),
    none: "—", waiting, open: tr("打开 Desktop"), search: tr("搜索") + " · " + tr("Desktop 名称") + " / #",
    clear: tr("取消当前筛选"), noResults: tr("没有匹配筛选条件的环境"), retryAction: tr("重试"),
    willOpen: tr("已选择"), opening: waiting, opened: tr("已完成"),
    hiddenChoice: tr("取消当前筛选"), currentHidden: tr("取消当前筛选"),
  };
  return createPortal(
    <dialog ref={element} className="desktop-picker-dialog chrome" aria-label={title}
      onKeyDown={event => event.stopPropagation()}
      onCancel={event => { event.preventDefault(); onDismiss(); }}>
      <Panel source={source} words={words} onClose={onDismiss} closeLabel={tr("关闭")}
        closeIcon={<X size={16} aria-hidden="true" />} />
    </dialog>, document.body,
  );
}
