"""leak-check.html: the verdicts, and the promises the page makes about what it contacts."""

import json
from pathlib import Path
import re
import shutil
import subprocess
import unittest

ROOT = Path(__file__).resolve().parent
PAGE = (ROOT / "leak-check.html").read_text(encoding="utf-8")
NODE = shutil.which("node")


@unittest.skipUnless(NODE, "Node not installed")
class VerdictTests(unittest.TestCase):
    def evaluate(self, expression):
        logic = PAGE.split("/* LOGIC-START", 1)[1].split("*/", 1)[1].split("/* LOGIC-END */", 1)[0]
        run = subprocess.run([NODE, "-e", logic + "\nconsole.log(JSON.stringify(" + expression + "))"],
                             capture_output=True, timeout=30)
        self.assertEqual(run.returncode, 0, run.stderr.decode("utf-8", "replace"))
        return json.loads(run.stdout.decode("utf-8"))

    def titles(self, web=(), rtc=(), real=(), **flags):
        seen = ", ".join(f"{key}: {json.dumps(list(value))}.map(parseIp)"
                         for key, value in (("web", web), ("rtc", rtc), ("real", real)))
        return [(c["level"], c["title"]) for c in self.evaluate(f"judge({{{seen}, ...{json.dumps(flags)}}})")]

    def test_only_public_addresses_count(self):
        for text in ("10.0.0.1", "172.20.1.1", "192.168.1.9", "100.64.0.1", "198.18.0.7", "127.0.0.1", "169.254.3.3",
                     "224.0.0.1", "999.1.1.1", "fe80::1", "fd00::1", "::1", "", "x.local", "1:2:3", "2001::1::2",
                     "3f1c6a9e-1c1b-4a0e-9d5c-2f0e7b1f3f11.local", "<b>8.8.8.8</b>"):
            with self.subTest(text):
                self.assertIsNone(self.evaluate(f"parseIp({json.dumps(text)})"))
        self.assertEqual(self.evaluate('parseIp(" 203.0.113.9\\n")')["text"], "203.0.113.9")
        self.assertEqual(self.evaluate('parseIp("2001:DB8:0:1::5").key'), "2001:db8:0:1")
        self.assertEqual(self.evaluate('candidateIp("candidate:1 1 udp 1677729535 203.0.113.9 51000 typ srflx raddr 0.0.0.0 rport 0").text'), "203.0.113.9")
        self.assertIsNone(self.evaluate('candidateIp("candidate:1 1 udp 2122260223 abc.local 51000 typ host")'))

    def test_webrtc_going_around_the_proxy_is_a_leak(self):
        leak = ("bad", "WebRTC 走了另一条路")
        self.assertEqual(self.titles(["203.0.113.9"], ["198.51.100.7"])[0], leak)
        # The proxy carries IPv4 only and WebRTC shows a native IPv6 address.
        self.assertEqual(self.titles(["203.0.113.9"], ["203.0.113.9", "2001:db8:1::5"])[0], leak)
        self.assertEqual(self.titles(["203.0.113.9"], ["198.51.100.7"], ["198.51.100.7"])[0], ("bad", "WebRTC 露出了真实 IP"))
        # Two temporary addresses of one computer inside the same IPv6 /64 are not two exits.
        self.assertNotIn("bad", dict(self.titles(["2001:db8:1:1::a"], ["2001:db8:1:1::b"])))

    def test_exit_is_compared_with_the_saved_real_address(self):
        # No candidate at all, and the browser said it was done: this is what switching it off looks like.
        self.assertEqual(self.titles(["203.0.113.9"], [], ["198.51.100.7"]),
                         [("good", "网页流量没有露出真实 IP"), ("good", "WebRTC 没有露出公网 IP")])
        self.assertEqual(self.titles(["203.0.113.9", "2001:db8:1::5"], [], ["198.51.100.7", "2001:db8:1::9"])[0],
                         ("bad", "网页流量没走代理，露出了真实 IP"))
        # An address family that was not recorded cannot be called safe.
        self.assertEqual(self.titles(["203.0.113.9", "2001:db8:1::5"], [], ["198.51.100.7"])[0][0], "warn")

    def test_no_answer_is_never_a_clean_bill(self):
        self.assertEqual(self.titles()[0], ("warn", "没查到网页的出口 IP"))
        self.assertEqual(self.titles(rtc=["198.51.100.7"])[1][0], "warn")
        self.assertEqual(self.titles(["203.0.113.9"])[0][0], "warn")
        self.assertEqual(self.titles(["203.0.113.9"], rtcFailed=True)[-1], ("warn", "WebRTC 检查没跑起来"))
        # The test servers did not answer: the browser was ready to send directly, or it was still waiting.
        unknown = ("warn", "WebRTC 没测到，无法判断")
        for flags in ({"rtcHost": True}, {"rtcTimedOut": True}, {"rtcHost": True, "rtcTimedOut": True}):
            with self.subTest(flags):
                self.assertEqual(self.titles(["203.0.113.9"], [], ["198.51.100.7"], **flags)[0], unknown)
        # A host candidate next to a real answer is normal and changes nothing.
        self.assertIn(("good", "WebRTC 和网页走同一个出口"), self.titles(["203.0.113.9"], ["203.0.113.9"], rtcHost=True))
        self.assertTrue(self.evaluate('isHostCandidate("candidate:1 1 udp 2122260223 abc.local 51000 typ host")'))
        self.assertTrue(self.evaluate('isHostCandidate("candidate:1 1 udp 2122260223 192.168.1.9 51000 typ host generation 0")'))
        self.assertFalse(self.evaluate('isHostCandidate("candidate:1 1 udp 1677729535 203.0.113.9 51000 typ srflx raddr 0.0.0.0 rport 0")'))
        self.assertFalse(self.evaluate('isHostCandidate("")'))
        self.assertIn(("good", "这个浏览器关掉了 WebRTC"), self.titles(["203.0.113.9"], rtcOff=True))


@unittest.skipUnless(NODE, "Node not installed")
class LiveLogTests(unittest.TestCase):
    def test_addresses_never_reach_the_public_log(self):
        script = ROOT / "tools" / "ci" / "leak_check_live.mjs"
        if not script.is_file():
            self.skipTest("tools/ is not part of the release package")
        line = re.search(r"^const mask = .*?;$", script.read_text(encoding="utf-8"), re.M | re.S).group(0)
        secret = ["198.51.100.7", "2600::1", "2a00::1234", "2001:db8:1:2:3:4:5:6", "2001:DB8::A:B", "::1", "2600:1::", "::ffff:198.51.100.7"]
        text = " ".join(f'"{ip}"、{ip}（x）' for ip in secret) + " 203.0.113.9 bad:WebRTC 11:00:22"
        run = subprocess.run([NODE, "-e", line + "\nprocess.stdout.write(mask(process.argv[1]))", text], capture_output=True, timeout=30)
        self.assertEqual(run.returncode, 0, run.stderr.decode("utf-8", "replace"))
        shown = run.stdout.decode("utf-8")
        self.assertNotRegex(shown, r"(?i)198\.51|2600|2a00|1234|db8|ffff|::1")
        self.assertTrue(shown.endswith(" 203.0.113.9 bad:WebRTC 11:00:22"), shown)


class PageTests(unittest.TestCase):
    def test_page_lists_every_server_it_contacts(self):
        policy = re.search(r'Content-Security-Policy" content="([^"]+)"', PAGE).group(1)
        allowed = set(re.findall(r"https://([a-z0-9.]+)", policy))
        used = set(re.findall(r'"https://([a-z0-9.]+)/"', PAGE))
        self.assertEqual(allowed, used)
        self.assertIn("default-src 'none'", policy)
        # Named before the buttons, so the reader knows before anything is contacted.
        text = PAGE.split('<div class="card" id="contacts">', 1)[1].split("</div>", 1)[0]
        self.assertLess(PAGE.index('id="contacts"'), PAGE.index("<button"))
        for host in used:
            self.assertIn(host, text)
        # STUN servers are not covered by the policy; the page prints the same list that it uses.
        self.assertEqual(PAGE.count('"stun:"'), 1)
        self.assertIn('$("stun").textContent = STUN', PAGE)

    def test_nothing_runs_before_a_click_and_nothing_external_is_loaded(self):
        self.assertNotRegex(PAGE, r"<(?:script|link|img|iframe)[^>]+(?:src|href)=")
        script = PAGE.split("/* LOGIC-END */", 1)[1]
        self.assertEqual(re.findall(r"^[a-zA-Z$].*\(\);$", script, re.M), ["showSaved();"])

    def test_page_is_the_only_root_html_that_git_keeps(self):
        # Reports are written next to it and hold personal details.
        rules = (ROOT / ".gitignore").read_text(encoding="utf-8").splitlines()
        self.assertLess(rules.index("/*.html"), rules.index("!/leak-check.html"))
        self.assertEqual([r for r in rules if r.startswith("!") and "html" in r], ["!/leak-check.html"])

    def test_page_makes_no_promise_about_accounts_or_regions(self):
        for word in ("封号", "风控", "时区", "地区"):
            self.assertNotIn(word, PAGE)


if __name__ == "__main__":
    unittest.main()
