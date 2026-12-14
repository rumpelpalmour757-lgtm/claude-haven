import { productName, workbenchName } from "./product-name.mjs";

// Vite supplies these keys at build time. Node-based consumers read the same
// catalog index directly. Keep backend message keys and wire formats stable.
const productSources = new Set(import.meta.productSources ?? (await import("./product-sources.mjs")).default);
// Select by trusted source key so all languages use the same short label.
// Application settings, account actions and About retain the full name.
const workspaceLabel = /Cage (?:隔离环境|环境|工作台|已准备就绪|准备独立环境)/;
let messages = {};

export function setMessages(catalog) {
  messages = catalog;
}

export function formatMessage(message, ...values) {
  return values.length ? message.replace(/\{(\d+)\}/g, (match, index) =>
    Number(index) < values.length ? String(values[index]) : match,
  ) : message;
}

export function translate(source, ...values) {
  const localized = Object.hasOwn(messages, source);
  let template = localized ? messages[source] : source;
  // Apply the name to trusted templates *before* interpolation. Keep original
  // publisher / relay attribution and the example Windows config path.
  if ((localized || productSources.has(source)) && template.includes("Cage") &&
      !source.startsWith("Cage 官方") && !source.includes("Cage Remote")) {
    const label = workspaceLabel.test(source) ? workbenchName : productName;
    template = template.replace(/\b(?:NativeCage|Claude Cage|Cage)\b/g, label);
  }
  return formatMessage(template, ...values);
}
