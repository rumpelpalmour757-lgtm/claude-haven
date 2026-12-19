import React, { useEffect, useState } from "react";
import { createPortal } from "react-dom";
import { api } from "./api";
import { showText } from "./account-privacy-state.mjs";
import { isRemoteClient } from "./client-context.mjs";
import { InlineSelect } from "./inline-select";
import { useTranslation } from "./interface-language.mjs";
import { Modal } from "./modal";
import {
  desktopLanguages, desktopPreferencePath, desktopPreferences, desktopScales, desktopTimezones,
} from "./standard-desktops.mjs";

function PreferencesDialog({ name, path, close, redact }) {
  const tr = useTranslation();
  const [values, setValues] = useState(null);
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  const [attempt, retry] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    setError("");
    api(path, undefined, "GET", {}, { signal }).then((response) => {
      if (signal.aborted) return;
      const prefs = desktopPreferences(response);
      if (!prefs) throw new Error(tr("操作失败"));
      setValues(prefs);
    }).catch((e) => { if (!signal.aborted) setError(e.message); });
    return () => controller.abort();
  }, [path, attempt]);
  const save = async () => {
    if (!values || saving) return;
    setSaving(true);
    setError("");
    try {
      await api(path, values, "PUT");
      close();
    } catch (e) {
      setSaving(false);
      setError(e.message);
    }
  };
  const field = (key, label, options) => (
    <label className="claude-config-field">
      <span>{label}</span>
      <InlineSelect inline aria-label={label} value={values[key]} disabled={saving}
        onValueChange={value => setValues(old => ({ ...old, [key]: value }))}>
        <option value="">{tr("默认")}</option>
        {options.map(([value, text]) => <option key={value} value={value}>{text}</option>)}
      </InlineSelect>
    </label>
  );
  return createPortal(
    <Modal title={tr("桌面设置")} onClose={saving ? undefined : close} footer={<>
      <button type="button" disabled={saving} onClick={close}>{tr("取消")}</button>
      <button type="button" className="primary" disabled={!values || saving} onClick={save}>{tr("保存")}</button>
    </>}>
      <div className="account-desktop-preferences" aria-busy={saving || (!values && !error)}>
        <strong><bdi>{name}</bdi></strong>
        <small>{tr("保存后，下次启动这个 Desktop 时生效。默认 Desktop 跟随全局设置。")}</small>
        {values && <>
          {field("language", tr("界面语言"), Object.entries(desktopLanguages))}
          {field("timezone", tr("系统时区"), desktopTimezones.map(zone => [zone, zone]))}
          {field("scale", tr("显示大小"), desktopScales.map(scale => [scale, Number(scale) * 100 + "%"]))}
        </>}
        {error && <p className="account-error" role="alert">{redact(error)}</p>}
        {error && !values && <button type="button" onClick={() => retry(n => n + 1)}>{tr("重试")}</button>}
      </div>
    </Modal>, document.body,
  );
}

export function DesktopPreferences({ id, name, disabled, redact = showText }) {
  const tr = useTranslation();
  const [open, setOpen] = useState(false);
  const path = desktopPreferencePath(id);
  if (!path || isRemoteClient()) return null;
  return <>
    <button type="button" className="quiet-button" disabled={disabled} aria-haspopup="dialog"
      onClick={() => setOpen(true)}>{tr("桌面设置")}</button>
    {open && <PreferencesDialog key={id} path={path} name={name} redact={redact} close={() => setOpen(false)} />}
  </>;
}
