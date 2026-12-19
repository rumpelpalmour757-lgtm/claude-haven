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

export function savedBrowserValues(settings = {}, tr) {
  const value = (name, auto) => name ? name + (auto ? tr("· 自动") : "") : tr("未知");
  const rows = [
    [tr("系统时区"), value(settings.timezone, settings.auto_timezone)],
    [tr("系统语言"), value(settings.locale, settings.auto_language)],
    [tr("网页首选语言"), value(settings.browser_language, settings.auto_language)],
    [tr("出口规则"), exitRule(settings.exit_policy, tr)],
  ];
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
  const size = width > 0 && height > 0 ? `${width} × ${height}` : missing;
  return [
    [tr("系统时区与语言"), pair(report.timezone, report.locale)],
    [tr("浏览器时区与语言"), pair(report.browser_timezone, report.browser_language)],
    [tr("显示尺寸"), ratio > 0 ? `${size}${tr("，像素比")} ${ratio}` : size],
    [tr("实际图形后端"), renderer],
  ];
}
