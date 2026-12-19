import React, { useEffect, useRef, useState } from "react";
import { ExternalLink } from "lucide-react";
import { api } from "./api";
import { activeInterfaceLanguage, useTranslation } from "./interface-language.mjs";
import { observedBrowserValues, savedBrowserValues } from "./browser-settings-values.mjs";

function Values({ rows }) {
  return <dl className="browser-environment-values">
    {rows.map(([label, value]) => <div key={label}><dt>{label}</dt><dd>{value}</dd></div>)}
  </dl>;
}

export function BrowserEnvironment({ settings, disabled, network, onOpen }) {
  const tr = useTranslation();
  const request = useRef(null);
  const [result, setResult] = useState(null);
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState(false);
  useEffect(() => () => request.current?.abort(), []);

  const measure = async () => {
    if (disabled || request.current) return;
    const controller = new AbortController();
    request.current = controller;
    setBusy(true);
    setFailed(false);
    setResult(null);
    try {
      const data = await api("/environment/device-check", { target: "browser-summary" }, "POST", {}, { signal: controller.signal });
      if (controller.signal.aborted) return;
      if (data?.target === "browser-summary" && Number.isFinite(Date.parse(data.checked_at))) setResult(data);
      else setFailed(true);
    } catch {
      if (!controller.signal.aborted) setFailed(true);
    } finally {
      request.current = null;
      if (!controller.signal.aborted) setBusy(false);
    }
  };

  return <section className="browser-environment" aria-label={tr("浏览器环境")}>
    <div className="browser-setting-heading">
      <h2>{tr("浏览器环境")}</h2>
      <span>{tr(network?.label || "外网状态待确认")}</span>
    </div>
    <h3>{tr("已保存的配置")}</h3>
    <Values rows={savedBrowserValues(settings || {}, tr)} />
    <div className="browser-setting-actions">
      {onOpen && [["region", tr("时区与语言")], ["network", tr("网络与代理")], ["keyboard", tr("通用")]].map(([section, title]) =>
        <button type="button" key={section} onClick={() => onOpen(section)}><ExternalLink size={15} />{title}</button>)}
    </div>
    <p>{tr("重启环境后生效。")}</p>
    <div className="browser-setting-heading">
      <h3>{tr("浏览器实际观测值")}</h3>
      <div className="browser-setting-actions">
        {result && <time dateTime={result.checked_at}>{new Date(result.checked_at).toLocaleTimeString(activeInterfaceLanguage())}</time>}
        <button type="button" disabled={busy || disabled} onClick={measure}>{busy ? tr("正在检测…") : tr("检测浏览器")}</button>
      </div>
    </div>
    <div aria-live="polite" aria-busy={busy}>
      {failed && <p className="browser-settings-error" role="alert">{tr("暂时无法读取")}</p>}
      {result && <Values rows={observedBrowserValues(result, tr)} />}
    </div>
  </section>;
}
