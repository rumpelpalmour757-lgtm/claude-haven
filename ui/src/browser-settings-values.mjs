// Only show coarse routing policy here, never the actual address or proxy URL.
function exitRule(policy, tr) {
  if (policy?.mode === "static") return tr("静态 IP");
  if (policy?.mode === "dynamic") {
    switch (policy.scope) {
      case "city": return tr("同一城市");
      case "region": return tr("同一州／省");
      case "country": return tr("同一国家／地区");
      case "any": return tr("不限地区（中国大陆除外）");
    }
  }
  return tr("未知");
}

function dimensions(width, height) {
  return Number.isInteger(width) && width > 0 && width <= 32768 &&
    Number.isInteger(height) && height > 0 && height <= 32768 ? `${width} × ${height}` : "";
}

// Older guests can supply screen measurements without graphics checks.
// A timestamp and the saved preferences alone are never a successful probe.
export function hasBrowserMeasurement(report) {
  return report?.target === "browser-summary" && typeof report.checked_at === "string" &&
    Number.isFinite(Date.parse(report.checked_at)) && Boolean(
      dimensions(report.width, report.height) ||
      dimensions(report.viewport_width, report.viewport_height) ||
      ["passed", "failed", "readback_blocked", "unavailable"].includes(report.webgl_state) ||
      ["passed", "failed", "blocked", "unavailable"].includes(report.canvas_state)
    );
}

export function savedBrowserValues(settings = {}, tr, report) {
  const value = (name, auto) => name ? name + (auto ? tr("· 自动") : "") : tr("未知");
  const rows = [
    [tr("系统时区"), value(settings.timezone, settings.auto_timezone)],
    [tr("系统语言"), value(settings.locale, settings.auto_language)],
    [tr("网页首选语言"), value(settings.browser_language, settings.auto_language)],
    [tr("出口规则"), exitRule(settings.exit_policy, tr)],
  ];
  const initial = dimensions(report?.initial_width, report?.initial_height);
  if (initial) rows.push([tr("浏览器初始窗口"), initial]);
  if (typeof settings.balanced_display === "boolean") {
    rows.push([tr("优先流畅"), settings.balanced_display ? tr("已启用") : tr("未开启")]);
  }
  return rows;
}

// Missing evidence is unknown. Never substitute preferences or host display data.
export function observedBrowserValues(report, tr) {
  const missing = tr("未观测");
  const pair = (zone, language) => zone || language ? [zone || missing, language || missing].join(" · ") : missing;
  let renderer = missing;
  switch (report.renderer_class) {
    case "software": renderer = tr("软件渲染"); break;
    case "virtual-gpu": renderer = tr("虚拟 GPU"); break;
    case "driver-reported": renderer = tr("驱动报告的渲染器"); break;
  }
  const { width, height, pixel_ratio: ratio } = report;
  const size = dimensions(width, height) || missing;
  const viewport = dimensions(report.viewport_width, report.viewport_height);
  const check = state => {
    switch (state) {
      case "passed": return tr("已通过");
      case "failed": return tr("未通过");
      case "blocked": case "readback_blocked": case "unavailable": return tr("不可用");
      default: return missing;
    }
  };
  const rows = [
    [tr("系统时区与语言"), pair(report.timezone, report.locale)],
    [tr("浏览器时区与语言"), pair(report.browser_timezone, report.browser_language)],
    [tr("显示尺寸"), ratio > 0 ? `${size}${tr("，像素比")} ${ratio}` : size],
    [tr("实际图形后端"), renderer],
  ];
  if (viewport) rows.push([tr("诊断文档视口"), viewport]);
  if (report.webgl_state) rows.push([tr("WebGL 渲染正确性"), check(report.webgl_state)]);
  if (report.canvas_state) rows.push([tr("Canvas 渲染与读取"), check(report.canvas_state)]);
  return rows;
}
