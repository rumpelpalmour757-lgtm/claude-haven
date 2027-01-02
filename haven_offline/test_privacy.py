"""Check the standalone browser page without using real browser attributes."""

from pathlib import Path
import re
import shutil
import subprocess
import unittest

PAGE = (Path(__file__).resolve().parent / "privacy.html").read_text(encoding="utf-8")
NODE = shutil.which("node")


class PrivacyPageTests(unittest.TestCase):
    def test_no_requests_storage_or_device_sampling(self):
        policy = re.search(r'Content-Security-Policy" content="([^"]+)"', PAGE)[1]
        self.assertIn("default-src 'none'", policy)
        self.assertIn("connect-src 'none'", policy)
        self.assertIn("base-uri 'none'", policy)
        self.assertIn("form-action 'none'", policy)
        self.assertEqual(PAGE.count("<script>"), 1)
        self.assertNotRegex(PAGE, r"https?://|<(?:img|script|link|iframe|a)\b[^>]*\b(?:href|src)\s*=|\burl\(")
        self.assertNotRegex(PAGE, r"fetch\(|XMLHttpRequest|WebSocket|sendBeacon|RTCPeerConnection")
        self.assertNotRegex(PAGE, r"localStorage|sessionStorage|indexedDB|\.cookie|innerHTML")
        self.assertNotRegex(PAGE, r"getContext\(|toDataURL|getImageData|getUserMedia|\.userAgent|geolocation")

    def test_explains_limits_and_protects_existing_policy(self):
        for phrase in ("无法判断你的实际位置", "不含检查结果", "不会自动安装", "勿覆盖",
                       "about:policies", "撤销", "所有用户", "没有读取硬件参数"):
            self.assertIn(phrase, PAGE)
        self.assertLess(PAGE.index("勿覆盖"), PAGE.index('id="policy"'))
        self.assertLess(PAGE.index("不含检查结果"), PAGE.index('id="policy"'))

    def run_script(self, assertions):
        test = r"""
const assert = require('node:assert/strict');
const vm = require('node:vm');
const page = require('node:fs').readFileSync(0, 'utf8');
const script = page.match(/<script>([\s\S]+?)<\/script>/)[1];
const elements = Object.fromEntries(Array.from(page.matchAll(/\bid="([^"]+)"/g),
  ([, id]) => [id, {hidden: id === 'results', textContent: '', focus() {}}]));
"""
        result = subprocess.run([NODE, "-e", test + assertions], input=PAGE.encode("utf-8"),
                                capture_output=True, timeout=20)
        self.assertEqual(result.returncode, 0, result.stderr.decode("utf-8", "replace"))

    @unittest.skipUnless(NODE, "Node not installed")
    def test_explicit_firefox_download_is_only_the_unlocked_policy(self):
        self.run_script(r"""
const downloaded = [];
let revoked, content;
const sandbox = {
  document: {
    getElementById: id => elements[id],
    createElement(tag) {
      assert.equal(tag, 'a');
      return {click() {downloaded.push([this.download, this.href]);}};
    }
  },
  window: {addEventListener() {}},
  Blob: class {constructor(parts, options) {this.data = parts.join(''); this.type = options.type;}},
  URL: {
    createObjectURL(blob) {content = blob; return 'blob:local';},
    revokeObjectURL(url) {revoked = url;}
  },
  setTimeout(fn) {fn();}
};
vm.runInNewContext(script, sandbox);
assert.equal(content, undefined);
assert.equal(downloaded.length, 0);
elements.policy.onclick();
assert.deepEqual(downloaded, [['policies.json', 'blob:local']]);
assert.equal(content.type, 'application/json');
assert.deepEqual(JSON.parse(content.data), {policies: {EnableTrackingProtection: {
  Value: true, Fingerprinting: true, SuspectedFingerprinting: true, Locked: false
}}});
assert.equal(revoked, 'blob:local');
sandbox.URL = undefined;
elements.policy.onclick();
assert.equal(downloaded.length, 1);
assert.match(elements.policyStatus.textContent, /无法/);
""")

    @unittest.skipUnless(NODE, "Node not installed")
    def test_opt_in_recheck_and_clear_with_unavailable_fields(self):
        # The actual script runs in isolation. Access to hardware values is intentionally observable.
        self.run_script(r"""
let reads = 0, hardwareReads = 0, language = 'zh-TW', blocked = false;
const navigator = {
  get language() { reads++; if (blocked) throw new Error('denied'); return language; },
  get hardwareConcurrency() { hardwareReads++; throw new Error('must not read hardware'); }
};
let onHide;
const sandbox = {
  navigator,
  document: {getElementById: id => elements[id]},
  window: {HTMLCanvasElement: function() {}, addEventListener(type, fn) {if (type === 'pagehide') onHide = fn;}},
  Intl: {DateTimeFormat() { reads++; return {resolvedOptions: () => ({timeZone: 'Asia/Taipei'})}; }}
};
vm.runInNewContext(script, sandbox);
assert.equal(reads, 0);
assert.equal(elements.results.hidden, true);
elements.run.onclick();
assert.equal(elements.results.hidden, false);
assert.equal(elements.zone.textContent, 'Asia/Taipei');
assert.equal(elements.language.textContent, 'zh-TW');
assert.equal(elements.cores.textContent, '可见');
assert.equal(elements.canvas.textContent, '可见');
assert.equal(elements.webgl.textContent, '未发现');
language = 'en';
elements.run.onclick();
assert.equal(elements.language.textContent, 'en');
assert.match(elements.status.textContent, /首选语言/);
blocked = true;
elements.run.onclick();
assert.equal(elements.language.textContent, '无法读取');
assert.match(elements.status.textContent, /无法核实/);
assert.equal(elements.zone.textContent, 'Asia/Taipei');
sandbox.Intl = undefined;
elements.run.onclick();
assert.equal(elements.zone.textContent, '无法读取');
assert.equal(hardwareReads, 0);
elements.clear.onclick();
assert.equal(elements.results.hidden, true);
for (const key of ['zone','language','cores','screen','canvas','webgl','status']) {
  assert.equal(elements[key].textContent, '');
}
assert.equal(elements.clear.hidden, true);
assert.equal(elements.run.textContent, '开始检查');
blocked = false;
elements.run.onclick();
assert.doesNotMatch(elements.status.textContent, /首选语言/);
onHide();
assert.equal(elements.results.hidden, true);
for (const key of ['zone','language','cores','screen','canvas','webgl','status']) {
  assert.equal(elements[key].textContent, '');
}
""")


if __name__ == "__main__":
    unittest.main()
