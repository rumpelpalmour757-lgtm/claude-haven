import assert from "node:assert/strict";
import test from "node:test";
import { observedBrowserValues, savedBrowserValues } from "./browser-settings-values.mjs";

const tr = text => text;

test("saved browser settings show automatic preferences and mask proxy details", () => {
  const saved = {
    timezone: "Asia/Tokyo", locale: "ja_JP.UTF-8", browser_language: "ja-JP",
    auto_language: true, balanced_display: false, proxy_url: "socks5://private.invalid",
    exit_policy: { mode: "static", ip: "192.0.2.1" },
  };
  assert.deepEqual(Object.fromEntries(savedBrowserValues(saved, tr)), {
    系统时区: "Asia/Tokyo", 系统语言: "ja_JP.UTF-8· 自动", 网页首选语言: "ja-JP· 自动",
    出口规则: "静态 IP", 优先流畅: "未开启",
  });
  const policy = { mode: "dynamic", scope: "city", city: "sensitive" };
  assert.equal(Object.fromEntries(savedBrowserValues({ exit_policy: policy }, tr)).出口规则, "同一城市");
  assert.equal(Object.fromEntries(savedBrowserValues({}, tr)).出口规则, "未知");
});

test("browser summary uses local readings only and preserves unknowns", () => {
  const measured = {
    timezone: "Asia/Taipei", locale: "zh_TW.UTF-8", browser_language: "zh-TW",
    width: 1360, height: 850, pixel_ratio: 1.5, renderer_class: "virtual-gpu",
  };
  assert.deepEqual(Object.fromEntries(observedBrowserValues(measured, tr)), {
    系统时区与语言: "Asia/Taipei · zh_TW.UTF-8", 浏览器时区与语言: "未观测 · zh-TW",
    显示尺寸: "1360 × 850，像素比 1.5", 实际图形后端: "虚拟 GPU",
  });
  const missing = { renderer_class: "arbitrary private data", width: 0, height: 550, pixel_ratio: 0 };
  for (const [, value] of observedBrowserValues(missing, tr)) assert.equal(value, "未观测");
});
