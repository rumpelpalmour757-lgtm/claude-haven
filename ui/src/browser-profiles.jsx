import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  AlertTriangle,
  Copy,
  Eye,
  EyeOff,
  Globe2,
  Info,
  Layers,
  LayoutGrid,
  List,
  Play,
  Plus,
  RefreshCw,
  Search,
  ShieldCheck,
  Shuffle,
  SlidersHorizontal,
  Square,
  Trash2,
  X,
} from "lucide-react";
import { api } from "./api";
import { Modal } from "./views";
import { useTranslation } from "./interface-language.mjs";
import {
  CLOSE_OUTCOME_KINDS,
  describePanelRuntimeState,
  describeProfileEffectiveRegion,
  describeProfileRuntimeNotices,
  evaluateProfileCloseResult,
  formatProfileNoticesToast,
  mergeProfileRuntimeSnapshot,
  sanitizeProfileErrorText,
} from "./browser-profile-notices.mjs";
import "./browser-profiles.css";

const NOTICE_STYLES = {
  bannerRow: {
    justifyContent: "space-between",
    flexWrap: "wrap",
  },
  bannerWarning: {
    justifyContent: "space-between",
    flexWrap: "wrap",
    borderColor: "color-mix(in srgb, var(--warning) 45%, var(--line))",
    background: "color-mix(in srgb, var(--warning) 11%, var(--paper))",
    color: "var(--warning)",
  },
  bannerBody: {
    display: "flex",
    alignItems: "center",
    gap: "8px",
    minWidth: 0,
    flex: "1 1 240px",
  },
  icon: {
    flex: "none",
  },
  heroWarningPill: {
    borderColor: "color-mix(in srgb, var(--warning) 45%, var(--line))",
    background: "color-mix(in srgb, var(--warning) 10%, var(--paper))",
    color: "var(--warning)",
  },
  heroWarningDot: {
    background: "var(--warning)",
  },
  stateUnknown: {
    color: "var(--warning)",
    fontWeight: 500,
  },
  stateUnknownDot: {
    background: "var(--warning)",
  },
  effectiveLine: {
    fontSize: "0.77rem",
    fontFamily: "var(--font-mono)",
    color: "var(--muted)",
    lineHeight: 1.4,
  },
  effectiveLineWarn: {
    fontSize: "0.77rem",
    fontFamily: "var(--font-mono)",
    color: "var(--warning)",
    fontWeight: 500,
    lineHeight: 1.4,
  },
  noticeStack: {
    display: "flex",
    flexDirection: "column",
    gap: "6px",
  },
  noticeStackCompact: {
    display: "flex",
    flexDirection: "column",
    gap: "5px",
    marginTop: "6px",
  },
  noticeBase: {
    display: "flex",
    alignItems: "flex-start",
    gap: "7px",
    padding: "7px 9px",
    borderRadius: "var(--radius-sm)",
    border: "1px solid var(--line)",
    fontSize: "0.8rem",
    lineHeight: 1.45,
  },
  noticeCompact: {
    display: "flex",
    alignItems: "flex-start",
    gap: "6px",
    padding: "5px 8px",
    borderRadius: "var(--radius-xs)",
    border: "1px solid var(--line)",
    fontSize: "0.77rem",
    lineHeight: 1.4,
  },
  noticeSeverity: {
    error: {
      borderColor: "color-mix(in srgb, var(--danger) 42%, var(--line))",
      background: "color-mix(in srgb, var(--danger) 9%, var(--paper))",
      color: "var(--danger)",
    },
    warning: {
      borderColor: "color-mix(in srgb, var(--warning) 45%, var(--line))",
      background: "color-mix(in srgb, var(--warning) 10%, var(--paper))",
      color: "var(--warning)",
    },
    info: {
      borderColor: "color-mix(in srgb, var(--accent) 35%, var(--line))",
      background: "var(--accent-soft)",
      color: "var(--strong)",
    },
    success: {
      borderColor: "color-mix(in srgb, var(--success) 40%, var(--line))",
      background: "color-mix(in srgb, var(--success) 10%, var(--paper))",
      color: "var(--success)",
    },
  },
  noticeText: {
    minWidth: 0,
    flex: 1,
    wordBreak: "break-word",
  },
  noticeDismiss: {
    flex: "none",
    display: "inline-flex",
    alignItems: "center",
    justifyContent: "center",
    width: "20px",
    height: "20px",
    padding: 0,
    border: 0,
    borderRadius: "var(--radius-xs)",
    background: "transparent",
    color: "inherit",
    opacity: 0.75,
    cursor: "pointer",
  },
};

const CONFIG_ONLY_FP_TITLE = "仅保存于档案配置，尚未在客机浏览器中应用";

const DEFAULT_GROUP = "默认分组";
const SUGGESTED_GROUPS = ["默认分组", "跨境店铺", "社媒矩阵", "AI 多账号", "开发测试"];

const WINDOW_PRESETS = [
  { w: 1920, h: 1080, label: "1920×1080" },
  { w: 1600, h: 900, label: "1600×900" },
  { w: 1440, h: 900, label: "1440×900" },
  { w: 1366, h: 768, label: "1366×768" },
  { w: 1280, h: 800, label: "1280×800" },
  { w: 1280, h: 720, label: "1280×720" },
];

const DISPLAY_PRESETS = [
  { w: 3840, h: 2160, label: "3840×2160 (4K)" },
  { w: 2880, h: 1800, label: "2880×1800" },
  { w: 2560, h: 1440, label: "2560×1440 (2K)" },
  { w: 1920, h: 1200, label: "1920×1200" },
  { w: 1920, h: 1080, label: "1920×1080 (FHD)" },
];

const COMMON_TIMEZONES = [
  "America/New_York",
  "America/Los_Angeles",
  "America/Chicago",
  "Europe/London",
  "Europe/Berlin",
  "Europe/Paris",
  "Asia/Tokyo",
  "Asia/Singapore",
  "Asia/Seoul",
  "Asia/Taipei",
  "Australia/Sydney",
];

const COMMON_LANGUAGES = [
  "en-US",
  "en-GB",
  "ja-JP",
  "ko-KR",
  "de-DE",
  "fr-FR",
  "es-ES",
  "zh-TW",
  "zh-HK",
];

function randomHex(bytesLen) {
  const buf = new Uint8Array(bytesLen);
  crypto.getRandomValues(buf);
  return [...buf].map((v) => v.toString(16).padStart(2, "0")).join("");
}

function randomHostnameHint() {
  const prefixes = ["workstation", "desktop", "studio", "office", "devbox", "laptop"];
  const prefix = prefixes[Math.floor(Math.random() * prefixes.length)];
  return `${prefix}-${randomHex(2)}`;
}

function maskIP(ip, fuzzy) {
  if (!ip) return "";
  if (!fuzzy) return ip;
  if (ip.includes(":")) return "••••:••••:••••";
  return "•••.•••.•••.•••";
}

function createDraft(profile, audioModels) {
  if (profile) {
    const fp = profile.fingerprint || {};
    return {
      id: profile.id,
      name: profile.name || "",
      group: profile.group || DEFAULT_GROUP,
      tagsText: (profile.tags || []).join(", "),
      notes: profile.notes || "",
      proxy_node_id: profile.proxy_node_id || "",
      exit_policy: profile.exit_policy || undefined,
      auto_timezone: profile.auto_timezone !== false,
      auto_language: profile.auto_language !== false,
      timezone: profile.timezone || "America/New_York",
      locale: profile.locale || "",
      browser_language: profile.browser_language || "en-US",
      startupUrlsText: (profile.startup_urls || []).join("\n"),
      fingerprint: {
        display_width: fp.display_width || 1920,
        display_height: fp.display_height || 1080,
        browser_width: fp.browser_width || 1440,
        browser_height: fp.browser_height || 900,
        display_scale: fp.display_scale || 2,
        graphics_backend: fp.graphics_backend || "auto",
        webgl: fp.webgl || "native",
        canvas: fp.canvas || "native",
        webrtc_policy: fp.webrtc_policy || "disable_non_proxied_udp",
        audio_model: fp.audio_model || (audioModels?.[0]?.id ?? ""),
        audio_description: fp.audio_description || (audioModels?.[0]?.label ?? ""),
        hostname_hint: fp.hostname_hint || randomHostnameHint(),
        extension_suffix: fp.extension_suffix || randomHex(8),
      },
    };
  }
  const win = WINDOW_PRESETS[Math.floor(Math.random() * WINDOW_PRESETS.length)];
  const audio = audioModels?.length
    ? audioModels[Math.floor(Math.random() * audioModels.length)]
    : null;
  return {
    id: "",
    name: "",
    group: DEFAULT_GROUP,
    tagsText: "",
    notes: "",
    proxy_node_id: "",
    auto_timezone: true,
    auto_language: true,
    timezone: "America/New_York",
    locale: "",
    browser_language: "en-US",
    startupUrlsText: "",
    fingerprint: {
      display_width: Math.max(1920, win.w),
      display_height: Math.max(1080, win.h),
      browser_width: win.w,
      browser_height: win.h,
      display_scale: 2,
      graphics_backend: "auto",
      webgl: "native",
      canvas: "native",
      webrtc_policy: "disable_non_proxied_udp",
      audio_model: audio?.id || "",
      audio_description: audio?.label || "",
      hostname_hint: randomHostnameHint(),
      extension_suffix: randomHex(8),
    },
  };
}

function ProfileEditorModal({
  initial,
  groups,
  proxyNodes,
  audioModels,
  multiExitSupported,
  saving,
  error,
  onClose,
  onSave,
}) {
  const tr = useTranslation();
  const [tab, setTab] = useState("basic");
  const [draft, setDraft] = useState(() => createDraft(initial, audioModels));

  const groupOptions = useMemo(() => {
    const merged = new Set([...SUGGESTED_GROUPS, ...(groups || [])]);
    return [...merged];
  }, [groups]);

  const nodesBySource = useMemo(() => {
    const map = new Map();
    for (const node of proxyNodes || []) {
      const source = node.source_name || tr("默认代理源");
      if (!map.has(source)) map.set(source, []);
      map.get(source).push(node);
    }
    return [...map.entries()];
  }, [proxyNodes, tr]);

  const updateField = (key, value) => {
    setDraft((prev) => ({ ...prev, [key]: value }));
  };

  const updateFP = (patch) => {
    setDraft((prev) => ({
      ...prev,
      fingerprint: { ...prev.fingerprint, ...patch },
    }));
  };

  const randomizeFingerprint = () => {
    const win = WINDOW_PRESETS[Math.floor(Math.random() * WINDOW_PRESETS.length)];
    const audio = audioModels?.length
      ? audioModels[Math.floor(Math.random() * audioModels.length)]
      : null;
    updateFP({
      browser_width: win.w,
      browser_height: win.h,
      display_width: Math.max(draft.fingerprint.display_width || 1920, win.w),
      display_height: Math.max(draft.fingerprint.display_height || 1080, win.h),
      audio_model: audio?.id || draft.fingerprint.audio_model,
      audio_description: audio?.label || draft.fingerprint.audio_description,
      hostname_hint: randomHostnameHint(),
      extension_suffix: randomHex(8),
    });
  };

  const handleSubmit = (event) => {
    event?.preventDefault();
    const tags = draft.tagsText
      .split(/[,，]/)
      .map((item) => item.trim())
      .filter(Boolean);
    const startup_urls = draft.startupUrlsText
      .split(/\r?\n/)
      .map((item) => item.trim())
      .filter(Boolean);
    const displayWidth = Math.max(800, Math.min(3840, Number(draft.fingerprint.display_width) || 1920));
    const displayHeight = Math.max(600, Math.min(2160, Number(draft.fingerprint.display_height) || 1080));
    const browserWidth = Math.max(800, Math.min(displayWidth, Number(draft.fingerprint.browser_width) || 1440));
    const browserHeight = Math.max(600, Math.min(displayHeight, Number(draft.fingerprint.browser_height) || 900));
    onSave({
      id: draft.id,
      payload: {
        name: draft.name.trim(),
        group: draft.group.trim() || DEFAULT_GROUP,
        tags,
        notes: draft.notes.trim(),
        proxy_node_id: draft.proxy_node_id,
        ...(draft.exit_policy ? { exit_policy: draft.exit_policy } : {}),
        auto_timezone: draft.auto_timezone,
        auto_language: draft.auto_language,
        timezone: draft.auto_timezone ? "" : draft.timezone.trim(),
        locale: draft.auto_language ? "" : draft.locale.trim(),
        browser_language: draft.auto_language ? "" : draft.browser_language.trim(),
        startup_urls,
        fingerprint: {
          ...draft.fingerprint,
          display_width: displayWidth,
          display_height: displayHeight,
          browser_width: browserWidth,
          browser_height: browserHeight,
          graphics_backend: draft.fingerprint.webgl === "disabled" ? "auto" : draft.fingerprint.graphics_backend,
        },
      },
    });
  };

  return (
    <Modal
      wide
      title={initial ? tr("编辑浏览器环境") : tr("新建浏览器环境")}
      onClose={saving ? undefined : onClose}
      footer={
        <div className="bp-modal-footer">
          <button type="button" className="bp-btn bp-btn-ghost" disabled={saving} onClick={onClose}>
            {tr("取消")}
          </button>
          <button type="button" className="bp-btn bp-btn-primary" disabled={saving} onClick={handleSubmit}>
            {saving ? tr("保存中…") : initial ? tr("保存更改") : tr("创建环境")}
          </button>
        </div>
      }
    >
      <div className="bp-modal-tabs" role="tablist" aria-label={tr("环境配置分类")}>
        <button
          type="button"
          role="tab"
          aria-selected={tab === "basic"}
          className={`bp-modal-tab ${tab === "basic" ? "active" : ""}`}
          onClick={() => setTab("basic")}
        >
          {tr("基础与代理")}
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === "fingerprint"}
          className={`bp-modal-tab ${tab === "fingerprint" ? "active" : ""}`}
          onClick={() => setTab("fingerprint")}
        >
          {tr("指纹与身份")}
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === "display"}
          className={`bp-modal-tab ${tab === "display" ? "active" : ""}`}
          onClick={() => setTab("display")}
        >
          {tr("窗口与显示")}
        </button>
      </div>

      {error && (
        <div className="bp-inline-error" role="alert">
          <AlertTriangle size={15} aria-hidden="true" />
          <span>{error}</span>
        </div>
      )}

      <form className="bp-form" onSubmit={handleSubmit}>
        {tab === "basic" && (
          <div className="bp-form-section">
            <div className="bp-field-row">
              <label className="bp-field">
                <span>{tr("环境名称")}</span>
                <input
                  type="text"
                  maxLength={64}
                  placeholder={tr("留空自动编号（如 环境 #1）")}
                  value={draft.name}
                  onChange={(e) => updateField("name", e.target.value)}
                />
              </label>
              <label className="bp-field">
                <span>{tr("分组")}</span>
                <input
                  type="text"
                  list="bp-group-suggestions"
                  maxLength={64}
                  placeholder={DEFAULT_GROUP}
                  value={draft.group}
                  onChange={(e) => updateField("group", e.target.value)}
                />
                <datalist id="bp-group-suggestions">
                  {groupOptions.map((g) => (
                    <option key={g} value={g} />
                  ))}
                </datalist>
              </label>
            </div>

            <label className="bp-field">
              <span>{tr("标签（逗号分隔）")}</span>
              <input
                type="text"
                placeholder={tr("例如：美区主号, 住宅静态IP, Amazon")}
                value={draft.tagsText}
                onChange={(e) => updateField("tagsText", e.target.value)}
              />
            </label>

            <label className="bp-field">
              <span>{tr("独立代理出口（VM 级 netns 隔离）")}</span>
              <select
                value={draft.proxy_node_id}
                onChange={(e) => updateField("proxy_node_id", e.target.value)}
              >
                <option value="">{tr("跟随隔离环境默认出口（VM 全局 EgressGate）")}</option>
                {nodesBySource.map(([source, items]) => (
                  <optgroup key={source} label={source}>
                    {items.map((node) => (
                      <option key={node.node_id} value={node.node_id}>
                        {node.node_name}
                        {node.node_type ? ` [${node.node_type}]` : ""}
                        {node.country_code ? ` · ${node.country_code}` : ""}
                      </option>
                    ))}
                  </optgroup>
                ))}
              </select>
              <small className="bp-field-help">
                {!multiExitSupported
                  ? tr("当前客机版本暂未开启每环境独立 netns 路由；打开独立节点前请在设置中更新客机组件。")
                  : proxyNodes?.length
                    ? tr("选择独立节点后，该环境的全部流量将走独立 Linux 网络命名空间与 EgressGate 校验，绝不回落至宿主机或默认出口。")
                    : tr("尚未在代理设置中导入节点，当前将默认跟随 VM 隔离出口。")}
              </small>
            </label>

            <label className="bp-field">
              <span>{tr("默认启动页（每行一个 http/https 网址）")}</span>
              <textarea
                rows={3}
                placeholder={"https://browserleaks.com/ip\nhttps://www.bing.com/"}
                value={draft.startupUrlsText}
                onChange={(e) => updateField("startupUrlsText", e.target.value)}
              />
            </label>

            <label className="bp-field">
              <span>{tr("备注")}</span>
              <textarea
                rows={2}
                maxLength={1000}
                placeholder={tr("记录店铺信息、登录账号提示或风控观察")}
                value={draft.notes}
                onChange={(e) => updateField("notes", e.target.value)}
              />
            </label>
          </div>
        )}

        {tab === "fingerprint" && (
          <div className="bp-form-section">
            <div className="bp-fp-header">
              <div className="bp-fp-note">
                <ShieldCheck size={16} aria-hidden="true" />
                <span>
                  {tr("真实隔离模式：不伪造虚假 GPU/UA 字符串；通过 VM + 独立 netns + 独立 Chromium BrowserContext + AES-256-GCM Cookie 隔离，并配合真实硬件参数与 CDP 区域一致性。")}
                </span>
              </div>
              <button
                type="button"
                className="bp-btn bp-btn-secondary"
                onClick={randomizeFingerprint}
              >
                <Shuffle size={14} aria-hidden="true" />
                {tr("随机指纹")}
              </button>
            </div>

            <div className="bp-field-row">
              <div className="bp-field">
                <label className="bp-checkbox">
                  <input
                    type="checkbox"
                    checked={draft.auto_timezone}
                    onChange={(e) => updateField("auto_timezone", e.target.checked)}
                  />
                  <span>{tr("时区自动跟随出口 IP")}</span>
                </label>
                {!draft.auto_timezone && (
                  <input
                    type="text"
                    list="bp-tz-options"
                    value={draft.timezone}
                    placeholder="America/New_York"
                    onChange={(e) => updateField("timezone", e.target.value)}
                  />
                )}
                <datalist id="bp-tz-options">
                  {COMMON_TIMEZONES.map((tz) => (
                    <option key={tz} value={tz} />
                  ))}
                </datalist>
              </div>

              <div className="bp-field">
                <label className="bp-checkbox">
                  <input
                    type="checkbox"
                    checked={draft.auto_language}
                    onChange={(e) => updateField("auto_language", e.target.checked)}
                  />
                  <span>{tr("浏览器语言自动跟随出口地区")}</span>
                </label>
                {!draft.auto_language && (
                  <input
                    type="text"
                    list="bp-lang-options"
                    value={draft.browser_language}
                    placeholder="en-US"
                    onChange={(e) => updateField("browser_language", e.target.value)}
                  />
                )}
                <datalist id="bp-lang-options">
                  {COMMON_LANGUAGES.map((lang) => (
                    <option key={lang} value={lang} />
                  ))}
                </datalist>
              </div>
            </div>

            <div className="bp-field-row">
              <label className="bp-field">
                <span>WebGL</span>
                <select
                  value={draft.fingerprint.webgl}
                  onChange={(e) => {
                    const nextWebGL = e.target.value;
                    updateFP({
                      webgl: nextWebGL,
                      ...(nextWebGL === "disabled" ? { graphics_backend: "auto" } : {}),
                    });
                  }}
                >
                  <option value="native">{tr("原生（推荐，保持真实一致性）")}</option>
                  <option value="disabled">{tr("禁用 WebGL")}</option>
                </select>
              </label>

              <label className="bp-field">
                <span>Canvas</span>
                <select
                  value={draft.fingerprint.canvas}
                  onChange={(e) => updateFP({ canvas: e.target.value })}
                >
                  <option value="native">{tr("原生（推荐）")}</option>
                  <option value="blocked">{tr("拦截读取（更强防追踪）")}</option>
                </select>
              </label>
            </div>

            <div className="bp-field-row">
              <label className="bp-field">
                <span>WebRTC</span>
                <select
                  value={draft.fingerprint.webrtc_policy}
                  onChange={(e) => updateFP({ webrtc_policy: e.target.value })}
                >
                  <option value="disable_non_proxied_udp">
                    {tr("仅允许代理路由（disable_non_proxied_udp）")}
                  </option>
                  <option value="disabled">{tr("彻底禁用 WebRTC")}</option>
                </select>
              </label>

              <label className="bp-field">
                <span>{tr("图形渲染后端")}</span>
                <select
                  value={draft.fingerprint.graphics_backend}
                  disabled={draft.fingerprint.webgl === "disabled"}
                  onChange={(e) => updateFP({ graphics_backend: e.target.value })}
                >
                  <option value="auto">{tr("自动（跟随客机）")}</option>
                  <option value="opengl">OpenGL</option>
                  <option value="vulkan">Vulkan</option>
                  <option value="software">SwiftShader (Software)</option>
                </select>
              </label>
            </div>

            <label className="bp-field">
              <span>{tr("虚拟 USB 音频设备（真实型号库）")}</span>
              <select
                value={draft.fingerprint.audio_model}
                onChange={(e) => {
                  const selected = (audioModels || []).find((m) => m.id === e.target.value);
                  updateFP({
                    audio_model: e.target.value,
                    audio_description: selected?.label || "",
                  });
                }}
              >
                <option value="">{tr("自动随机选择")}</option>
                {(audioModels || []).map((model) => (
                  <option key={model.id} value={model.id}>
                    {model.label} ({model.vendor})
                  </option>
                ))}
              </select>
            </label>

            <div className="bp-field-row">
              <label className="bp-field">
                <span>{tr("主机标识提示")}</span>
                <input
                  type="text"
                  maxLength={15}
                  value={draft.fingerprint.hostname_hint}
                  onChange={(e) => updateFP({ hostname_hint: e.target.value })}
                />
              </label>
              <label className="bp-field">
                <span>{tr("扩展实例后缀（16 位十六进制）")}</span>
                <input
                  type="text"
                  maxLength={16}
                  className="bp-mono"
                  value={draft.fingerprint.extension_suffix}
                  onChange={(e) => updateFP({ extension_suffix: e.target.value.toLowerCase() })}
                />
              </label>
            </div>
          </div>
        )}

        {tab === "display" && (
          <div className="bp-form-section">
            <div className="bp-field">
              <span>{tr("浏览器窗口预设")}</span>
              <div className="bp-preset-chips">
                {WINDOW_PRESETS.map((preset) => {
                  const active =
                    draft.fingerprint.browser_width === preset.w &&
                    draft.fingerprint.browser_height === preset.h;
                  return (
                    <button
                      key={preset.label}
                      type="button"
                      className={`bp-chip ${active ? "active" : ""}`}
                      onClick={() =>
                        updateFP({
                          browser_width: preset.w,
                          browser_height: preset.h,
                          display_width: Math.max(draft.fingerprint.display_width || 1920, preset.w),
                          display_height: Math.max(draft.fingerprint.display_height || 1080, preset.h),
                        })
                      }
                    >
                      {preset.label}
                    </button>
                  );
                })}
              </div>
            </div>

            <div className="bp-field-row">
              <label className="bp-field">
                <span>{tr("窗口宽度 (800–3840)")}</span>
                <input
                  type="number"
                  min={800}
                  max={3840}
                  value={draft.fingerprint.browser_width}
                  onChange={(e) => updateFP({ browser_width: Number(e.target.value) })}
                />
              </label>
              <label className="bp-field">
                <span>{tr("窗口高度 (600–2160)")}</span>
                <input
                  type="number"
                  min={600}
                  max={2160}
                  value={draft.fingerprint.browser_height}
                  onChange={(e) => updateFP({ browser_height: Number(e.target.value) })}
                />
              </label>
            </div>

            <div className="bp-field">
              <span>{tr("虚拟显示器分辨率预设")}</span>
              <div className="bp-preset-chips">
                {DISPLAY_PRESETS.map((preset) => {
                  const active =
                    draft.fingerprint.display_width === preset.w &&
                    draft.fingerprint.display_height === preset.h;
                  return (
                    <button
                      key={preset.label}
                      type="button"
                      className={`bp-chip ${active ? "active" : ""}`}
                      onClick={() =>
                        updateFP({
                          display_width: preset.w,
                          display_height: preset.h,
                          browser_width: Math.min(draft.fingerprint.browser_width || 1440, preset.w),
                          browser_height: Math.min(draft.fingerprint.browser_height || 900, preset.h),
                        })
                      }
                    >
                      {preset.label}
                    </button>
                  );
                })}
              </div>
            </div>

            <div className="bp-field-row">
              <label className="bp-field">
                <span>{tr("显示宽度")}</span>
                <input
                  type="number"
                  min={800}
                  max={3840}
                  value={draft.fingerprint.display_width}
                  onChange={(e) => updateFP({ display_width: Number(e.target.value) })}
                />
              </label>
              <label className="bp-field">
                <span>{tr("显示高度")}</span>
                <input
                  type="number"
                  min={600}
                  max={2160}
                  value={draft.fingerprint.display_height}
                  onChange={(e) => updateFP({ display_height: Number(e.target.value) })}
                />
              </label>
              <label className="bp-field">
                <span>{tr("DPI 缩放")}</span>
                <select
                  value={String(draft.fingerprint.display_scale)}
                  onChange={(e) => updateFP({ display_scale: Number(e.target.value) })}
                >
                  <option value="2">2× (HiDPI)</option>
                  <option value="1.5">1.5×</option>
                  <option value="1">1×</option>
                </select>
              </label>
            </div>
          </div>
        )}
      </form>
    </Modal>
  );
}

export function BrowserProfilesPanel({
  status,
  running,
  busy,
  onConfirm,
  onNotify,
  onOpenSettings,
  onOpened,
}) {
  const tr = useTranslation();
  const [data, setData] = useState(null);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");
  const [selectedGroup, setSelectedGroup] = useState("ALL");
  const [query, setQuery] = useState("");
  const [viewMode, setViewMode] = useState(() => {
    try {
      return localStorage.getItem("nativecage-bp-view") || "cards";
    } catch {
      return "cards";
    }
  });
  const [fuzzyIP, setFuzzyIP] = useState(() => {
    try {
      return localStorage.getItem("nativecage-fuzzy-ip") === "1";
    } catch {
      return false;
    }
  });
  const [editorTarget, setEditorTarget] = useState(null);
  const [saving, setSaving] = useState(false);
  const [modalError, setModalError] = useState("");
  const [actingIds, setActingIds] = useState(() => new Set());
  const [profileNotices, setProfileNotices] = useState({});
  const mountedRef = useRef(true);
  const refreshSeqRef = useRef(0);
  const actingIdsRef = useRef(new Set());

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const beginProfileAction = useCallback((id) => {
    if (!id || actingIdsRef.current.has(id)) return false;
    actingIdsRef.current.add(id);
    if (mountedRef.current) {
      setActingIds((prev) => {
        const next = new Set(prev);
        next.add(id);
        return next;
      });
    }
    return true;
  }, []);

  const endProfileAction = useCallback((id) => {
    if (!id) return;
    actingIdsRef.current.delete(id);
    if (!mountedRef.current) return;
    setActingIds((prev) => {
      if (!prev.has(id)) return prev;
      const next = new Set(prev);
      next.delete(id);
      return next;
    });
  }, []);

  const setProfileNotice = useCallback((id, notice) => {
    if (!id || !mountedRef.current) return;
    setProfileNotices((prev) => {
      if (!notice) {
        if (!(id in prev)) return prev;
        const next = { ...prev };
        delete next[id];
        return next;
      }
      return { ...prev, [id]: notice };
    });
  }, []);

  const refresh = useCallback(async (silent = false) => {
    const seq = ++refreshSeqRef.current;
    if (!silent && mountedRef.current) setLoading(true);
    try {
      const next = await api("/browser-profiles");
      if (!mountedRef.current || seq !== refreshSeqRef.current) {
        return { ok: false, stale: true, data: next, error: null };
      }
      setData(next);
      setLoadError("");
      if (Array.isArray(next?.profiles)) {
        const liveIds = new Set(next.profiles.map((item) => item?.id).filter(Boolean));
        setProfileNotices((prev) => {
          let changed = false;
          const kept = {};
          for (const [id, notice] of Object.entries(prev)) {
            if (liveIds.has(id)) kept[id] = notice;
            else changed = true;
          }
          return changed ? kept : prev;
        });
      }
      return { ok: true, stale: false, data: next, error: null };
    } catch (error) {
      if (!mountedRef.current || seq !== refreshSeqRef.current) {
        return { ok: false, stale: true, data: null, error };
      }
      setLoadError(
        sanitizeProfileErrorText(error, { fallback: tr("无法读取多环境列表") }),
      );
      return { ok: false, stale: false, data: null, error };
    } finally {
      if (!silent && mountedRef.current && seq === refreshSeqRef.current) {
        setLoading(false);
      }
    }
  }, [tr]);

  useEffect(() => {
    void refresh();
  }, [refresh, status?.ready, running]);

  useEffect(() => {
    if (!status?.ready) return undefined;
    const timer = setInterval(() => {
      if (!document.hidden && actingIdsRef.current.size === 0) void refresh(true);
    }, 8000);
    return () => clearInterval(timer);
  }, [refresh, status?.ready]);

  const toggleViewMode = (mode) => {
    setViewMode(mode);
    try {
      localStorage.setItem("nativecage-bp-view", mode);
    } catch {
      // Ignore storage quota issues.
    }
  };

  const toggleFuzzyIP = () => {
    setFuzzyIP((prev) => {
      const next = !prev;
      try {
        localStorage.setItem("nativecage-fuzzy-ip", next ? "1" : "0");
      } catch {
        // Ignore storage quota issues.
      }
      return next;
    });
  };

  const profiles = useMemo(() => (Array.isArray(data?.profiles) ? data.profiles : []), [data]);
  const groups = useMemo(() => data?.groups || [DEFAULT_GROUP], [data]);
  const panelRuntime = useMemo(
    () => describePanelRuntimeState(data, status, tr),
    [data, status, tr],
  );
  const vmReady = panelRuntime.vmReady;
  const runtimeUnavailable = panelRuntime.runtimeUnavailable;

  const groupCounts = useMemo(() => {
    const counts = { ALL: profiles.length };
    for (const p of profiles) {
      const g = p.group || DEFAULT_GROUP;
      counts[g] = (counts[g] || 0) + 1;
    }
    return counts;
  }, [profiles]);

  const filteredProfiles = useMemo(() => {
    const q = query.trim().toLowerCase();
    return profiles.filter((p) => {
      if (selectedGroup !== "ALL" && (p.group || DEFAULT_GROUP) !== selectedGroup) {
        return false;
      }
      if (!q) return true;
      const haystack = [
        `#${p.number}`,
        p.name,
        p.group,
        ...(p.tags || []),
        p.notes,
        p.proxy?.node_name,
        p.proxy?.country_code,
      ]
        .filter(Boolean)
        .join(" ")
        .toLowerCase();
      return haystack.includes(q);
    });
  }, [profiles, selectedGroup, query]);

  const dedicatedProxyCount = useMemo(
    () => profiles.filter((p) => Boolean(p.proxy_node_id)).length,
    [profiles],
  );

  const handleSaveProfile = async ({ id, payload }) => {
    setSaving(true);
    setModalError("");
    try {
      if (id) {
        await api(`/browser-profiles/${id}`, payload, "POST");
        if (mountedRef.current) onNotify?.(tr("已更新环境配置"));
      } else {
        await api("/browser-profiles", payload, "POST");
        if (mountedRef.current) onNotify?.(tr("已创建新的隔离浏览器环境"));
      }
      if (mountedRef.current) setEditorTarget(null);
      await refresh(true);
    } catch (error) {
      if (mountedRef.current) {
        setModalError(sanitizeProfileErrorText(error, { fallback: tr("保存环境失败") }));
      }
    } finally {
      if (mountedRef.current) setSaving(false);
    }
  };

  const handleOpen = async (profile) => {
    if (!vmReady) {
      onNotify?.(tr("请先启动隔离环境，再打开浏览器档案"));
      return;
    }
    if (!beginProfileAction(profile.id)) return;
    try {
      const result = await api(`/browser-profiles/${profile.id}/open`, {}, "POST");
      const refreshResult = await refresh(true);
      const refreshedProfile =
        refreshResult.ok && Array.isArray(refreshResult.data?.profiles)
          ? refreshResult.data.profiles.find((item) => item?.id === profile.id) || null
          : null;
      const mergedProfile = mergeProfileRuntimeSnapshot(refreshedProfile || profile, result?.runtime);
      const openNotices = describeProfileRuntimeNotices(mergedProfile, {
        runtimeUnavailable: Boolean(refreshResult.data?.runtime_unavailable === true),
      });
      if (mountedRef.current) {
        setProfileNotice(profile.id, null);
        const toast = formatProfileNoticesToast(profile.name, openNotices);
        if (toast) onNotify?.(toast);
        onOpened?.(result);
      }
    } catch (error) {
      const message = sanitizeProfileErrorText(error, {
        fallback: tr("打开浏览器环境失败"),
      });
      await refresh(true);
      if (mountedRef.current) {
        setProfileNotice(profile.id, {
          key: "open:error",
          severity: "error",
          title: "打开环境失败",
          message,
        });
        onNotify?.(message);
      }
    } finally {
      endProfileAction(profile.id);
    }
  };

  const handleClose = async (profile) => {
    if (!beginProfileAction(profile.id)) return;
    const wasRunning =
      !runtimeUnavailable && typeof profile.running === "boolean"
        ? profile.running
        : undefined;
    try {
      let closeReceipt = null;
      let closeError = null;
      try {
        closeReceipt = await api(`/browser-profiles/${profile.id}/close`, {}, "POST");
      } catch (error) {
        closeError = error;
      }
      const refreshResult = await refresh(true);
      const outcome = evaluateProfileCloseResult({
        profileId: profile.id,
        wasRunning,
        closeReceipt,
        closeError,
        refreshData: refreshResult.data,
        refreshError: refreshResult.error,
        refreshStale: refreshResult.stale,
        localize: tr,
      });
      if (mountedRef.current) {
        if (outcome.kind === CLOSE_OUTCOME_KINDS.CLOSED_AND_COOKIE_SAVED) {
          setProfileNotice(profile.id, null);
        } else {
          setProfileNotice(profile.id, {
            key: `close:${outcome.kind}`,
            kind: outcome.kind,
            severity: outcome.severity,
            title: outcome.title,
            message: outcome.message,
            code: outcome.code,
          });
        }
        onNotify?.(outcome.message);
      }
    } finally {
      endProfileAction(profile.id);
    }
  };

  const handleClone = async (profile) => {
    if (!beginProfileAction(profile.id)) return;
    try {
      await api(`/browser-profiles/${profile.id}/clone`, {}, "POST");
      if (mountedRef.current) {
        setProfileNotice(profile.id, null);
        onNotify?.(tr("已克隆环境并生成独立新指纹"));
      }
      await refresh(true);
    } catch (error) {
      const message = sanitizeProfileErrorText(error, {
        fallback: tr("克隆环境失败"),
      });
      await refresh(true);
      if (mountedRef.current) {
        setProfileNotice(profile.id, {
          key: "clone:error",
          severity: "error",
          title: "克隆环境失败",
          message,
        });
        onNotify?.(message);
      }
    } finally {
      endProfileAction(profile.id);
    }
  };

  const handleRotate = async (profile) => {
    if (actingIdsRef.current.has(profile.id)) return;
    const ok = await onConfirm?.({
      title: tr("一键换机 · {0}", profile.name),
      body: tr("将关闭该环境当前标签页、清除该环境的加密 Cookie 仓库，并重新随机音频型号、窗口尺寸、主机标识与扩展后缀（不影响其他环境与宿主机）。是否继续？"),
      confirm: tr("确认换机"),
      danger: true,
    });
    if (!ok || !beginProfileAction(profile.id)) return;
    try {
      await api(`/browser-profiles/${profile.id}/rotate`, {}, "POST");
      if (mountedRef.current) {
        setProfileNotice(profile.id, null);
        onNotify?.(tr("已完成一键换机，环境 Cookie 已清空并分配新指纹"));
      }
      await refresh(true);
    } catch (error) {
      const message = sanitizeProfileErrorText(error, {
        fallback: tr("一键换机失败"),
      });
      await refresh(true);
      if (mountedRef.current) {
        setProfileNotice(profile.id, {
          key: "rotate:error",
          severity: "error",
          title: "一键换机失败",
          message,
        });
        onNotify?.(message);
      }
    } finally {
      endProfileAction(profile.id);
    }
  };

  const handleDelete = async (profile) => {
    if (actingIdsRef.current.has(profile.id)) return;
    const ok = await onConfirm?.({
      title: tr("删除浏览器环境 · {0}", profile.name),
      body: tr("删除后将关闭此环境的标签页并永久清除该环境的加密 Cookie 与下载目录。"),
      confirm: tr("删除环境"),
      danger: true,
    });
    if (!ok || !beginProfileAction(profile.id)) return;
    try {
      await api(`/browser-profiles/${profile.id}`, undefined, "DELETE");
      if (mountedRef.current) {
        setProfileNotice(profile.id, null);
        onNotify?.(tr("已删除浏览器环境"));
      }
      await refresh(true);
    } catch (error) {
      const message = sanitizeProfileErrorText(error, {
        fallback: tr("删除环境失败"),
      });
      await refresh(true);
      if (mountedRef.current) {
        setProfileNotice(profile.id, {
          key: "delete:error",
          severity: "error",
          title: "删除环境失败",
          message,
        });
        onNotify?.(message);
      }
    } finally {
      endProfileAction(profile.id);
    }
  };

  const renderProfileStateBadge = (profile, compact = false) => {
    if (runtimeUnavailable || typeof profile.running !== "boolean") {
      return (
        <span className="bp-state" style={NOTICE_STYLES.stateUnknown}>
          <i aria-hidden="true" style={NOTICE_STYLES.stateUnknownDot} />
          运行态未确认
        </span>
      );
    }
    return (
      <span className={`bp-state ${profile.running ? "running" : "idle"}`}>
        <i aria-hidden="true" />
        {profile.running
          ? compact
            ? tr("运行中 ({0})", profile.tab_count || 1)
            : tr("运行中 · {0} 标签", profile.tab_count || 1)
          : tr("已停止")}
      </span>
    );
  };

  const renderProfileNotices = (profile, notices, compact = false) => {
    if (!notices.length) return null;
    return (
      <div style={compact ? NOTICE_STYLES.noticeStackCompact : NOTICE_STYLES.noticeStack}>
        {notices.map((notice) => {
          const severityStyle =
            NOTICE_STYLES.noticeSeverity[notice.severity] || NOTICE_STYLES.noticeSeverity.warning;
          const isAlert = notice.severity === "error" || notice.severity === "warning";
          return (
            <div
              key={notice.key || notice.message}
              role={isAlert ? "alert" : "status"}
              style={{
                ...(compact ? NOTICE_STYLES.noticeCompact : NOTICE_STYLES.noticeBase),
                ...severityStyle,
              }}
            >
              {isAlert ? (
                <AlertTriangle size={compact ? 13 : 14} aria-hidden="true" style={{ ...NOTICE_STYLES.icon, marginTop: "2px" }} />
              ) : (
                <Info size={compact ? 13 : 14} aria-hidden="true" style={{ ...NOTICE_STYLES.icon, marginTop: "2px" }} />
              )}
              <div style={NOTICE_STYLES.noticeText}>
                {notice.title && <strong>{notice.title}：</strong>}
                <span>{notice.message}</span>
              </div>
              {notice.transient && (
                <button
                  type="button"
                  aria-label={tr("关闭")}
                  title={tr("关闭")}
                  style={NOTICE_STYLES.noticeDismiss}
                  onClick={() => setProfileNotice(profile.id, null)}
                >
                  <X size={13} aria-hidden="true" />
                </button>
              )}
            </div>
          );
        })}
      </div>
    );
  };

  const renderProxySummary = (profile) => {
    if (profile.proxy) {
      return (
        <div className={`bp-proxy-pill ${profile.proxy.available ? "" : "bp-proxy-missing"}`}>
          <Globe2 size={13} aria-hidden="true" />
          <span className="bp-proxy-name">{profile.proxy.node_name}</span>
          {profile.proxy.country_code && (
            <span className="bp-proxy-tag">{profile.proxy.country_code}</span>
          )}
          {profile.proxy.ip && (
            <span className={`bp-proxy-ip ${fuzzyIP ? "bp-blurred" : ""}`}>
              {maskIP(profile.proxy.ip, fuzzyIP)}
            </span>
          )}
        </div>
      );
    }
    const def = data?.default_exit;
    return (
      <div className="bp-proxy-pill bp-proxy-default">
        <ShieldCheck size={13} aria-hidden="true" />
        <span className="bp-proxy-name">{tr("跟随 VM 默认出口")}</span>
        {def?.country_code && <span className="bp-proxy-tag">{def.country_code}</span>}
        {def?.ip && (
          <span className={`bp-proxy-ip ${fuzzyIP ? "bp-blurred" : ""}`}>
            {maskIP(def.ip, fuzzyIP)}
          </span>
        )}
      </div>
    );
  };

  return (
    <div className="bp-workbench">
      <section className="bp-hero">
        <div className="bp-hero-info">
          <div className="bp-hero-badges">
            <span
              className={`bp-status-pill ${panelRuntime.mode === "online" ? "online" : "offline"}`}
              style={runtimeUnavailable ? NOTICE_STYLES.heroWarningPill : undefined}
            >
              <i
                className="bp-dot"
                aria-hidden="true"
                style={runtimeUnavailable ? NOTICE_STYLES.heroWarningDot : undefined}
              />
              {panelRuntime.badgeText}
            </span>
            {data?.default_exit?.country_code && (
              <span className="bp-exit-chip">
                {tr("默认出口")} · {data.default_exit.country_code}
                {data.default_exit.city ? ` / ${data.default_exit.city}` : ""}
                {data.default_exit.ip ? ` · ${maskIP(data.default_exit.ip, fuzzyIP)}` : ""}
              </span>
            )}
          </div>
          <div className="bp-stats">
            <div className="bp-stat">
              <strong>{profiles.length}</strong>
              <span>{tr("环境总数")}</span>
            </div>
            <div className="bp-stat" title={panelRuntime.runningCountKnown ? undefined : "运行态暂不可用，运行数量未确认"}>
              <strong>{panelRuntime.runningCountLabel}</strong>
              <span>{tr("运行中")}</span>
            </div>
            <div className="bp-stat">
              <strong>{dedicatedProxyCount}</strong>
              <span>{tr("独立出口")}</span>
            </div>
          </div>
        </div>

        <div className="bp-hero-actions">
          <button
            type="button"
            className={`bp-btn bp-btn-ghost ${fuzzyIP ? "active" : ""}`}
            title={tr("截图或录屏时隐藏出口 IP")}
            onClick={toggleFuzzyIP}
          >
            {fuzzyIP ? <EyeOff size={15} aria-hidden="true" /> : <Eye size={15} aria-hidden="true" />}
            {fuzzyIP ? tr("已隐藏 IP") : tr("模糊 IP")}
          </button>
          {onOpenSettings && (
            <button
              type="button"
              className="bp-btn bp-btn-ghost"
              onClick={() => onOpenSettings("network")}
            >
              <Globe2 size={15} aria-hidden="true" />
              {tr("代理节点")}
            </button>
          )}
          <button
            type="button"
            className="bp-btn bp-btn-primary"
            disabled={busy}
            onClick={() => {
              setModalError("");
              setEditorTarget({ mode: "create", profile: null });
            }}
          >
            <Plus size={16} aria-hidden="true" />
            {tr("新建环境")}
          </button>
        </div>
      </section>

      <section className="bp-toolbar">
        <div className="bp-groups" role="tablist" aria-label={tr("环境分组")}>
          <button
            type="button"
            role="tab"
            aria-selected={selectedGroup === "ALL"}
            className={`bp-group-pill ${selectedGroup === "ALL" ? "active" : ""}`}
            onClick={() => setSelectedGroup("ALL")}
          >
            {tr("全部")}
            <span>{groupCounts.ALL || 0}</span>
          </button>
          {groups.map((group) => (
            <button
              key={group}
              type="button"
              role="tab"
              aria-selected={selectedGroup === group}
              className={`bp-group-pill ${selectedGroup === group ? "active" : ""}`}
              onClick={() => setSelectedGroup(group)}
            >
              {group}
              <span>{groupCounts[group] || 0}</span>
            </button>
          ))}
        </div>

        <div className="bp-toolbar-right">
          <label className="bp-search">
            <Search size={14} aria-hidden="true" />
            <input
              type="search"
              placeholder={tr("搜索编号、名称、标签或节点…")}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
            />
          </label>
          <div className="bp-view-switch" role="group" aria-label={tr("切换视图")}>
            <button
              type="button"
              className={viewMode === "cards" ? "active" : ""}
              title={tr("卡片视图")}
              aria-label={tr("卡片视图")}
              onClick={() => toggleViewMode("cards")}
            >
              <LayoutGrid size={15} />
            </button>
            <button
              type="button"
              className={viewMode === "list" ? "active" : ""}
              title={tr("列表视图")}
              aria-label={tr("列表视图")}
              onClick={() => toggleViewMode("list")}
            >
              <List size={15} />
            </button>
          </div>
          <button
            type="button"
            className="icon-button"
            title={tr("刷新环境状态")}
            aria-label={tr("刷新环境状态")}
            disabled={loading}
            onClick={() => void refresh()}
          >
            <RefreshCw size={15} className={loading ? "spin" : undefined} />
          </button>
        </div>
      </section>

      {panelRuntime.banner && (
        <div className="bp-inline-error" role="alert" style={NOTICE_STYLES.bannerWarning}>
          <div style={NOTICE_STYLES.bannerBody}>
            <AlertTriangle size={15} aria-hidden="true" style={NOTICE_STYLES.icon} />
            <span>{panelRuntime.banner}</span>
          </div>
          <button
            type="button"
            className="bp-btn bp-btn-ghost bp-btn-sm"
            disabled={loading}
            onClick={() => void refresh()}
          >
            <RefreshCw size={13} aria-hidden="true" className={loading ? "spin" : undefined} />
            {tr("重试")}
          </button>
        </div>
      )}

      {loadError && (
        <div className="bp-inline-error" role="alert" style={NOTICE_STYLES.bannerRow}>
          <div style={NOTICE_STYLES.bannerBody}>
            <AlertTriangle size={15} aria-hidden="true" style={NOTICE_STYLES.icon} />
            <span>{loadError}</span>
          </div>
          <button
            type="button"
            className="bp-btn bp-btn-ghost bp-btn-sm"
            disabled={loading}
            onClick={() => void refresh()}
          >
            <RefreshCw size={13} aria-hidden="true" className={loading ? "spin" : undefined} />
            {tr("重试")}
          </button>
        </div>
      )}

      {!loading && data === null && loadError ? (
        <div className="bp-empty" role="status">
          <AlertTriangle size={34} aria-hidden="true" />
          <h3>{tr("无法读取多环境列表")}</h3>
          <p>{loadError}</p>
          <button
            type="button"
            className="bp-btn bp-btn-primary"
            disabled={loading}
            onClick={() => void refresh()}
          >
            <RefreshCw size={15} aria-hidden="true" />
            {tr("重试")}
          </button>
        </div>
      ) : !loading && data !== null && filteredProfiles.length === 0 ? (
        <div className="bp-empty">
          <Layers size={34} aria-hidden="true" />
          <h3>{profiles.length === 0 ? tr("还没有浏览器环境档案") : tr("没有匹配筛选条件的环境")}</h3>
          <p>
            {profiles.length === 0
              ? tr("每个环境都运行在 NativeCage 虚拟机防泄露底座内，拥有独立 BrowserContext、AES-256-GCM 加密 Cookie 仓库与可选的独立代理出口。")
              : tr("尝试清空搜索关键词或切换到“全部”分组。")}
          </p>
          {profiles.length === 0 && (
            <button
              type="button"
              className="bp-btn bp-btn-primary"
              onClick={() => {
                setModalError("");
                setEditorTarget({ mode: "create", profile: null });
              }}
            >
              <Plus size={15} aria-hidden="true" />
              {tr("立即创建第一个环境")}
            </button>
          )}
        </div>
      ) : data === null ? null : viewMode === "list" ? (
        <div className="bp-table-wrap">
          <table className="bp-table">
            <thead>
              <tr>
                <th>{tr("编号 / 环境")}</th>
                <th>{tr("状态")}</th>
                <th>{tr("代理出口")}</th>
                <th>{tr("指纹与区域")}</th>
                <th>{tr("操作")}</th>
              </tr>
            </thead>
            <tbody>
              {filteredProfiles.map((p) => {
                const isActing = actingIds.has(p.id);
                const isConfirmedRunning = !runtimeUnavailable && p.running === true;
                const fp = p.fingerprint || {};
                const region = describeProfileEffectiveRegion(p, { runtimeUnavailable });
                const notices = describeProfileRuntimeNotices(p, {
                  runtimeUnavailable,
                  actionNotice: profileNotices[p.id] || null,
                });
                return (
                  <tr key={p.id} className={isConfirmedRunning ? "is-running" : ""}>
                    <td>
                      <div className="bp-row-name">
                        <span className="bp-num">#{p.number}</span>
                        <div>
                          <strong>{p.name}</strong>
                          <div className="bp-row-sub">
                            <span>{p.group || DEFAULT_GROUP}</span>
                            {(p.tags || []).map((tag) => (
                              <em key={tag} className="bp-tag">
                                {tag}
                              </em>
                            ))}
                          </div>
                        </div>
                      </div>
                      {renderProfileNotices(p, notices, true)}
                    </td>
                    <td>{renderProfileStateBadge(p, true)}</td>
                    <td>{renderProxySummary(p)}</td>
                    <td>
                      <div className="bp-fp-mini">
                        <span>配置:{fp.browser_width || 1440}×{fp.browser_height || 900}</span>
                        <span>配置时区:{region.configuredTimezone}</span>
                        <span>配置语言:{region.configuredLanguage}</span>
                        <span title={CONFIG_ONLY_FP_TITLE}>配置WebGL:{fp.webgl || "native"}</span>
                        <span title={CONFIG_ONLY_FP_TITLE}>配置Canvas:{fp.canvas || "native"}</span>
                      </div>
                      <div
                        style={
                          region.overrideWarning || region.hasMismatch || region.runtimeState === "unknown"
                            ? NOTICE_STYLES.effectiveLineWarn
                            : NOTICE_STYLES.effectiveLine
                        }
                      >
                        {region.compactEffectiveLabel}
                      </div>
                    </td>
                    <td>
                      <div className="bp-row-actions">
                        <button
                          type="button"
                          className="bp-btn bp-btn-primary bp-btn-sm"
                          disabled={!vmReady || busy || isActing}
                          onClick={() => void handleOpen(p)}
                        >
                          <Play size={13} aria-hidden="true" />
                          {isActing ? tr("处理中…") : isConfirmedRunning ? tr("切换") : tr("打开")}
                        </button>
                        {isConfirmedRunning && (
                          <button
                            type="button"
                            className="bp-btn bp-btn-ghost bp-btn-sm"
                            disabled={busy || isActing}
                            onClick={() => void handleClose(p)}
                          >
                            <Square size={12} aria-hidden="true" />
                            {tr("关闭")}
                          </button>
                        )}
                        <button
                          type="button"
                          className="icon-button"
                          title={tr("克隆环境")}
                          aria-label={tr("克隆环境")}
                          disabled={busy || isActing}
                          onClick={() => void handleClone(p)}
                        >
                          <Copy size={14} />
                        </button>
                        <button
                          type="button"
                          className="icon-button"
                          title={tr("一键换机")}
                          aria-label={tr("一键换机")}
                          disabled={busy || isActing}
                          onClick={() => void handleRotate(p)}
                        >
                          <Shuffle size={14} />
                        </button>
                        <button
                          type="button"
                          className="icon-button"
                          title={tr("编辑指纹与代理")}
                          aria-label={tr("编辑指纹与代理")}
                          disabled={busy || isActing}
                          onClick={() => {
                            setModalError("");
                            setEditorTarget({ mode: "edit", profile: p });
                          }}
                        >
                          <SlidersHorizontal size={14} />
                        </button>
                        <button
                          type="button"
                          className="icon-button bp-danger-icon"
                          title={tr("删除环境")}
                          aria-label={tr("删除环境")}
                          disabled={busy || isActing}
                          onClick={() => void handleDelete(p)}
                        >
                          <Trash2 size={14} />
                        </button>
                      </div>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      ) : (
        <div className="bp-grid">
          {filteredProfiles.map((p) => {
            const isActing = actingIds.has(p.id);
            const isConfirmedRunning = !runtimeUnavailable && p.running === true;
            const fp = p.fingerprint || {};
            const region = describeProfileEffectiveRegion(p, { runtimeUnavailable });
            const notices = describeProfileRuntimeNotices(p, {
              runtimeUnavailable,
              actionNotice: profileNotices[p.id] || null,
            });
            return (
              <article key={p.id} className={`bp-card ${isConfirmedRunning ? "is-running" : ""}`}>
                <header className="bp-card-head">
                  <div className="bp-card-title">
                    <span className="bp-num">#{p.number}</span>
                    <h3>{p.name}</h3>
                  </div>
                  {renderProfileStateBadge(p, false)}
                </header>

                <div className="bp-card-meta">
                  <span className="bp-group-badge">{p.group || DEFAULT_GROUP}</span>
                  {(p.tags || []).map((tag) => (
                    <span key={tag} className="bp-tag">
                      {tag}
                    </span>
                  ))}
                  {p.rotation_count > 0 && (
                    <span className="bp-tag bp-tag-rotate">{tr("换机 ×{0}", p.rotation_count)}</span>
                  )}
                  {p.cookie_count > 0 && (
                    <span className="bp-tag">{tr("Cookie: {0}", p.cookie_count)}</span>
                  )}
                </div>

                {renderProxySummary(p)}

                <div className="bp-card-fp">
                  <span>
                    配置视口:{fp.browser_width || 1440}×{fp.browser_height || 900} @{fp.display_scale || 2}x
                  </span>
                  <span>配置时区:{region.configuredTimezone}</span>
                  <span>配置语言:{region.configuredLanguage}</span>
                  {region.configuredLocale && <span>配置区域:{region.configuredLocale}</span>}
                  <span title={CONFIG_ONLY_FP_TITLE}>配置WebGL:{fp.webgl || "native"}</span>
                  <span title={CONFIG_ONLY_FP_TITLE}>配置Canvas:{fp.canvas || "native"}</span>
                  {fp.audio_description && (
                    <span className="bp-fp-audio" title={CONFIG_ONLY_FP_TITLE}>
                      配置音频:{fp.audio_description}
                    </span>
                  )}
                </div>

                <div
                  style={
                    region.overrideWarning || region.hasMismatch || region.runtimeState === "unknown"
                      ? NOTICE_STYLES.effectiveLineWarn
                      : NOTICE_STYLES.effectiveLine
                  }
                >
                  {region.effectiveLabel}
                </div>

                {p.notes && <p className="bp-card-notes">{p.notes}</p>}

                {renderProfileNotices(p, notices, false)}

                <footer className="bp-card-actions">
                  <div className="bp-card-primary">
                    <button
                      type="button"
                      className="bp-btn bp-btn-primary bp-btn-sm"
                      disabled={!vmReady || busy || isActing}
                      onClick={() => void handleOpen(p)}
                    >
                      <Play size={13} aria-hidden="true" />
                      {isActing ? tr("处理中…") : isConfirmedRunning ? tr("切入窗口") : tr("打开环境")}
                    </button>
                    {isConfirmedRunning && (
                      <button
                        type="button"
                        className="bp-btn bp-btn-ghost bp-btn-sm"
                        disabled={busy || isActing}
                        onClick={() => void handleClose(p)}
                      >
                        <Square size={12} aria-hidden="true" />
                        {tr("关闭")}
                      </button>
                    )}
                  </div>
                  <div className="bp-card-tools">
                    <button
                      type="button"
                      className="icon-button"
                      title={tr("克隆环境")}
                      aria-label={tr("克隆环境")}
                      disabled={busy || isActing}
                      onClick={() => void handleClone(p)}
                    >
                      <Copy size={14} />
                    </button>
                    <button
                      type="button"
                      className="icon-button"
                      title={tr("一键换机（清空 Cookie 并轮换指纹）")}
                      aria-label={tr("一键换机")}
                      disabled={busy || isActing}
                      onClick={() => void handleRotate(p)}
                    >
                      <Shuffle size={14} />
                    </button>
                    <button
                      type="button"
                      className="icon-button"
                      title={tr("编辑代理与指纹")}
                      aria-label={tr("编辑代理与指纹")}
                      disabled={busy || isActing}
                      onClick={() => {
                        setModalError("");
                        setEditorTarget({ mode: "edit", profile: p });
                      }}
                    >
                      <SlidersHorizontal size={14} />
                    </button>
                    <button
                      type="button"
                      className="icon-button bp-danger-icon"
                      title={tr("删除环境")}
                      aria-label={tr("删除环境")}
                      disabled={busy || isActing}
                      onClick={() => void handleDelete(p)}
                    >
                      <Trash2 size={14} />
                    </button>
                  </div>
                </footer>
              </article>
            );
          })}
        </div>
      )}

      {editorTarget && (
        <ProfileEditorModal
          initial={editorTarget.profile}
          groups={groups}
          proxyNodes={data?.proxy_nodes || []}
          audioModels={data?.audio_models || []}
          multiExitSupported={Boolean(data?.multi_exit_supported)}
          saving={saving}
          error={modalError}
          onClose={() => setEditorTarget(null)}
          onSave={handleSaveProfile}
        />
      )}
    </div>
  );
}
