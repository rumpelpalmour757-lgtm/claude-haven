"""Seeded invariants for the account tools. Set HAVEN_TEST_SEED to replay another search.

Covers audit_account_export, risk_model, claude_local_data and account_review.
KnownDefects retains minimal counterexamples as regression tests.
"""
from collections import Counter
from contextlib import redirect_stderr, redirect_stdout
from datetime import date, datetime, timedelta, timezone
from io import BytesIO, StringIO
import ipaddress
from itertools import combinations, product
import json
import os
from pathlib import Path
import random
import re
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch
import warnings
import zipfile

import account_review as review
import audit_account_export as audit
from build_routing import CLAUDE_ECOSYSTEM_DOMAINS
import claude_local_data as local
from config_snapshot import SnapshotError
import risk_model as risk


SEED = int(os.environ.get("HAVEN_TEST_SEED", "1729"), 0)
ROOT = Path(__file__).resolve().parent
UTC = timezone.utc
CANARY = "zqPRIVATEzq"
TZ, SWITCH, MOBILE, BASE = ("timezone_date_split", "rapid_multi_client_switch", "mobile_native_exposure",
                            "account_baseline_profile")
# Which conclusions need which export file. Written from the user's point of view.
NEEDED_BY = {"login_history": {TZ, SWITCH, MOBILE, BASE}, "time_spent": {TZ, BASE}, "manifest": {TZ},
             "users": {BASE}, "conversations": {BASE}, "artifacts": set()}


def smaller(value):
    """Every value one reduction step away from a JSON-like test case."""
    if isinstance(value, (list, tuple)):
        make = type(value)
        if isinstance(value, list):
            if len(value) > 3:
                yield value[:len(value) // 2]
                yield value[len(value) // 2:]
            for i in range(len(value)):
                yield value[:i] + value[i + 1:]
        for i, item in enumerate(value):
            for part in smaller(item):
                yield make([*value[:i], part, *value[i + 1:]])
    elif isinstance(value, dict):
        for key in value:
            yield {k: v for k, v in value.items() if k != key}
        for key, item in value.items():
            for part in smaller(item):
                yield {**value, key: part}


def event(ts="2026-11-01T10:00:00+00:00", ip="8.8.4.4", system="Windows", browser="Chrome", country="US",
          method="google"):
    return {"timestamp": ts, "ip_address": ip, "method": method, "location_info": {"country": country},
            "user_agent": {"os_family": system, "browser_family": browser}}


def clean_export():
    """A complete export in which all four data checks are 'no_signal'."""
    return {
        "manifest": {"created_at": "2026-12-01T18:00:00+00:00", "total_files": 5, "data_files": []},
        "users": [{"verified_phone_number": "+15550100"}],
        "login_history": {"login_events": [event(), event("2026-11-25T10:00:00+00:00")]},
        "time_spent": {"reflections": [{"date": "2026-11-30", "seconds": 900, "unfocused_seconds": 9}]},
        "conversations": [{"uuid": "c"}],
        "artifacts": {"artifacts": [{"type": "code"}]},
    }


def alarming_export():
    """A complete export in which all four data checks are 'signal'."""
    return {**clean_export(),
            "manifest": {"created_at": "2026-12-01T18:00:00+00:00", "total_files": 5,
                         "data_files": [{"export_url": f"https://x.invalid/{CANARY}"}]},
            "users": [{"verified_phone_number": None}],
            "login_history": {"login_events": [event(), event(ip="1.1.1.1", system="iOS"),
                                               event(ip="2001:4860::8", system="Linux", method="magic_link")]},
            "time_spent": {"reflections": [{"date": "2026-12-02", "seconds": 900, "unfocused_seconds": 800}]},
            "conversations": []}


def nameable(names):
    """The names this system can store. An ASCII locale on Linux cannot create Chinese file names."""
    def fits(name):
        try:
            return bool(os.fsencode(name))
        except UnicodeEncodeError:
            return False
    return tuple(filter(fits, names))


def encode(value):
    return value if isinstance(value, bytes) else json.dumps(value).encode("utf-8")


def pack(files):
    out = BytesIO()
    with warnings.catch_warnings(), zipfile.ZipFile(out, "w") as archive:
        warnings.simplefilter("ignore")  # Duplicate names are intended.
        for name, value in files:
            archive.writestr(name, encode(value))
    return out.getvalue()


def statuses(report):
    return {check["id"]: check["status"] for check in report["checks"]}


def command(main, argv):
    """Run an entry point in process. Anything but SystemExit is a traceback for the user."""
    out, err = StringIO(), StringIO()
    with redirect_stdout(out), redirect_stderr(err):
        try:
            code = main([str(item) for item in argv])
        except SystemExit as stop:
            code = stop.code
    return code, out.getvalue(), err.getvalue()


def strict_json(text):
    def refuse(name):
        raise AssertionError(f"{name} is not JSON")
    return json.loads(text, parse_constant=refuse)


class Properties(unittest.TestCase):
    def setUp(self):
        self.rng = random.Random(f"{SEED}:{self.id()}")
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name).resolve()
        self.used = 0

    def check(self, prop, case):
        """Run one case. On failure report the seed and the smallest input failing the same way."""
        def failure(value):
            try:
                prop(value)
            except Exception as error:  # A crash in product code is a counterexample too.
                return error

        error = failure(case)
        if error is None:
            return
        kind, tries, progress = type(error), 400, True
        while progress and tries:
            progress = False
            for part in smaller(case):
                tries -= 1
                found = failure(part)
                if type(found) is kind:
                    case, error, progress = part, found, True
                    break
                if not tries:
                    break
        self.fail(f"seed={SEED} minimal={case!r}\n{kind.__name__}: {error}")

    def folder(self, files=()):
        self.used += 1
        folder = self.root / f"case{self.used}"
        folder.mkdir()
        for name, value in files:
            (folder / name).write_bytes(encode(value))
        return folder

    def export(self, docs, **options):
        return audit.audit_export_paths([self.folder((f"{k}.json", v) for k, v in docs.items())], **options)


class ExportProperties(Properties):
    def hostile(self):
        rng = self.rng
        mail = f"{CANARY}@example.com"
        return rng.choice((
            None, True, -1, 0.5, 1e6, 1e300, float("nan"), float("inf"), 10 ** 400, "@@DIGITS@@", "", " \t",
            "\ud800" + CANARY, "\u202e" + CANARY, CANARY * 9, mail, f"https://x.invalid/{CANARY}", [mail], {mail: mail},
            "0001-01-01T00:00:00+14:00", "9999-12-31T23:59:59-12:00", "2026-02-30", "203.0.113.77", "fe80::1%eth0",
            [[[[]]]], "Windows\x00" + CANARY, "US" + CANARY,
        ))

    def spoil(self, tree, chance):
        rng = self.rng
        if rng.random() < chance:
            return self.hostile()
        if isinstance(tree, dict):
            out = {(CANARY + key if rng.random() < chance / 3 else key): self.spoil(v, chance)
                   for key, v in tree.items()}
            out["full_name"] = CANARY
            return out
        return [self.spoil(item, chance) for item in tree] if isinstance(tree, list) else tree

    def test_hostile_export_never_leaks_crashes_or_differs_between_text_and_json(self):
        """b650e52: fixed labels only, no traceback on odd data. Any field, key or file name may be hostile."""
        labels = {"signal": "风险信号", "no_signal": "未见信号", "unknown": "待核实/盲区"}

        def prop(case):
            files, zipped = case
            raw = [(name, json.dumps(doc).replace('"@@DIGITS@@"', "9" * 5000).encode()) for name, doc in files]
            folder = self.folder([("light_metadata.zip", pack(raw))] if zipped else raw)
            code, text, err = command(audit.main, [folder])
            code2, body, err2 = command(audit.main, [folder, "--json"])
            self.assertEqual((code, err), (code2, err2))
            everything = (text + body + err).lower()
            risky, risk_text, risk_err = command(risk.main, ["--export", folder])
            risky2, risk_body, _ = command(risk.main, ["--export", folder, "--json"])
            self.assertEqual((risky, risky2), (code, code))
            everything += (risk_text + risk_body + risk_err).lower()
            for private in (CANARY.lower(), "@", "203.0.113", "8.8.4.4", "1.1.1.1", "2001:4860", "x.invalid", "traceback"):
                self.assertNotIn(private, everything)
            if not code:
                strict_json(risk_body)
            if code:
                self.assertEqual((code, text, body), (1, "", ""))
                return
            report = strict_json(body)
            self.assertEqual(report["summary"]["counts"],
                             {s: list(statuses(report).values()).count(s) for s in labels})
            for check in report["checks"]:
                self.assertIn(f"[{labels[check['status']]}] {check['title']}\n   {check['detail']}", text)
            for item in report["notChecked"]:
                self.assertIn(f"{item['category']}：{item['reason']}，{item['count']} 项", text)
            rows = [line for line in text.splitlines() if line.startswith("  - 20")]
            self.assertEqual(len(rows), report["loginSummary"]["eventCount"])

        for _ in range(90):
            chance = self.rng.choice((0, 0.01, 0.03, 0.1, 0.25))
            files = [(self.rng.choice((k, k.upper(), f"{k} ({CANARY})", f"{CANARY}-{k}", CANARY)) + ".json",
                      self.spoil(doc, chance)) for k, doc in self.rng.choice((clean_export, alarming_export))().items()]
            files = list({name.lower(): (name, doc) for name, doc in files}.values())
            self.check(prop, (files, self.rng.random() < 0.5))

    def damage(self, doc):
        rng, raw = self.rng, encode(doc)
        return rng.choice((
            b"", b" \n\t", raw[:rng.randrange(1, len(raw))], b"\xff" + raw, raw.decode().encode("utf-16"),
            raw + b"}", b'{"a":1,"a":2}', b"5", b'"text"', b"[" * 50_000, raw + b" " * 9000,
            b"9" * 5000, b'{"a":NaN,}', raw[:-1],
        ))

    def test_damaged_input_never_passes_a_check_and_leaves_the_others_alone(self):
        """b650e52, 6c66800: a skipped file of any kind, name style or damage blocks 'no_signal'."""
        names = nameable(("{}.json", "{} (1).json", "{}-copy.JSON", "old {} backup.json", "{}副本.json"))

        def prop(case):
            kind, name, raw, replace, zipped = case
            files = [(f"{k}.json", v) for k, v in clean_export().items() if not (replace and k == kind)]
            files.append((name.format(kind) if not replace else f"{kind}.json", raw))
            with patch.object(audit, "MAX_MEMBER_BYTES", 4096):
                folder = self.folder([("x.zip", pack(files))] if zipped else files)
                report = audit.audit_export_paths([folder])
            self.assertTrue(report["notChecked"])
            for check in (TZ, SWITCH, MOBILE, BASE):
                if check in NEEDED_BY[kind]:
                    self.assertNotEqual(statuses(report)[check], "no_signal")
                else:
                    self.assertEqual(statuses(report)[check], "no_signal")

        for kind, doc in clean_export().items():
            for _ in range(28):
                replace = self.rng.random() < 0.4
                self.check(prop, (kind, self.rng.choice(names), self.damage(doc), replace, self.rng.random() < 0.5))

    def test_switching_matches_every_triple_of_logins(self):
        """6c66800: judge every window, and treat a missing field as unknown rather than different."""
        systems = {"win": ("Windows", "windows 11", "WINDOWS"), "mac": ("Mac OS X", "macOS", " mac  os x "),
                   "ios": ("iOS", "iPadOS"), None: (None, "", "Other", "unknown", 5, "n/a")}
        browsers = {"chrome": ("Chrome", "chrome "), "safari": ("Safari",), "new": ("NewThing",),
                    None: (None, "undefined", ["x"], "Unknown")}
        addresses = {1: ("198.51.100.1", " 198.51.100.1"), 2: ("198.51.100.2",),
                     3: ("2001:db8::1", "2001:0DB8:0:0::0001"), None: (None, "redacted", "0.0.0.0", "::", 7, "1.2.3")}
        start = datetime(2026, 11, 1, tzinfo=UTC)

        def prop(case):
            minutes, rows = case
            report = self.export({"login_history": {"login_events": [
                event(*fields) for _, fields in rows]}},
                burst_window_minutes=minutes)
            facts = sorted(row[0] for row in rows)
            known = {n: [f for f in facts if f[n] is not None] for n in (1, 2, 3)}
            close = [trio for trio in combinations(facts, 3) if trio[2][0] - trio[0][0] <= minutes * 60]
            switching = any(a[n] is not None and b[n] is not None and a[n] != b[n]
                            for trio in close for a, b in combinations(trio, 2) for n in (1, 2, 3))
            days = report["loginSummary"]["spanDays"]
            self.assertAlmostEqual(days, (facts[-1][0] - facts[0][0]) / 86400, delta=0.0051)
            # The limit applies to the printed span, so 14 days and one second still counts as 14.0.
            short_life = len({f[2] for f in known[2]}) >= 3 and days <= 14
            vague = any(None in f for trio in close for f in trio)
            want = "signal" if switching or short_life else "unknown" if vague or not facts else "no_signal"
            self.assertEqual(statuses(report)[SWITCH], want)
            self.assertEqual(report["loginSummary"]["distinctIpCount"], len({f[1] for f in known[1]}))
            if any(fields[2] == 5 for _, fields in rows):
                return  # Counted by printed label in the risk model, see KnownDefects.
            ids = {s["id"] for s in risk.evaluate_risk(export_report=report)["signals"]}
            self.assertEqual(bool(ids & {"export_burst_multi_client_switch", "export_multi_os_short_span"}),
                             want == "signal")

        def pick(pool):
            key = self.rng.choice(list(pool))
            return key, self.rng.choice(pool[key])

        for _ in range(150):
            minutes = self.rng.choice((5, 60, 61, 1440))
            at, rows = 0, []
            shared = {id(pool): pick(pool) for pool in (addresses, systems, browsers)}
            for _ in range(self.rng.randrange(1, 9)):
                at += self.rng.choice((0, 1, minutes * 30, minutes * 30 + 1, minutes * 60, 3 * 86400))
                (ip, raw_ip), (system, raw_system), (browser, raw_browser) = (
                    shared[id(pool)] if self.rng.random() < 0.7 else pick(pool)
                    for pool in (addresses, systems, browsers))
                zone = timezone(timedelta(minutes=self.rng.choice((-720, -210, 0, 345, 840))))
                when = (start + timedelta(seconds=at)).astimezone(zone).isoformat()
                rows.append((_Fact((at, ip, system, browser)), (when, raw_ip, raw_system, raw_browser)))
            self.rng.shuffle(rows)
            self.check(prop, (minutes, rows))

    def test_date_check_agrees_with_the_calendar_at_every_real_offset(self):
        """b650e52: only manifest time with a zone counts, and nothing beyond UTC+14 is explained by a zone."""
        # Furthest-ahead legal offset of each country, as public facts.
        furthest = {"US": -4, "CA": -2.5, "GB": 1, "DE": 2, "JP": 9, "SG": 8, "AU": 11}
        americas = {"US": -4, "CA": -2.5, "UY": -3, "PA": -5}

        def local_day(moment, hours):
            return (moment + timedelta(hours=hours)).date()

        def prop(case):
            text, days, countries, stated, older = case
            if not countries:
                return  # Only shrinking gets here.
            moment = datetime.fromisoformat(text)
            shown = moment.isoformat() if stated else moment.replace(tzinfo=None).isoformat()
            docs = {**clean_export(), "manifest": {"created_at": shown},
                    "login_history": {"login_events": [event(country=c) for c in countries]},
                    "time_spent": {"reflections": [{"date": d, "seconds": 60} for d in days]}}
            # An older manifest of the same account must not replace the newest time, whatever the order.
            for name, hours in older:
                docs[name] = {"created_at": (moment - timedelta(hours=hours)).isoformat()}
            report = self.export(docs)
            spent, last = report["timeSpentSummary"], max(map(date.fromisoformat, days), default=None)
            if last is None or not stated or last > local_day(moment, 14):
                want = "unknown"
            else:
                want = "signal" if last > moment.date() else "no_signal"
            self.assertEqual(statuses(report)[TZ], want)
            self.assertEqual(spent["conflictsWithLoginCountries"],
                             want == "signal" and "IN" not in countries  # Not on the list: no claim.
                             and all(last > local_day(moment, {**americas, **furthest}[c]) for c in countries))
            if want == "signal":
                hours = spent["minImpliedUtcOffsetHours"]
                self.assertGreaterEqual(local_day(moment, hours), last)
                self.assertLess(local_day(moment, hours - 0.5), last)
            ids = {s["id"] for s in risk.evaluate_risk(export_report=report)["signals"]}
            self.assertEqual(bool(ids & {"export_timezone_date_split", "export_timezone_ahead_of_utc"}),
                             want == "signal")

        for _ in range(130):
            midnight = datetime(2026, self.rng.randint(1, 12), self.rng.randint(1, 28), tzinfo=UTC)
            country = self.rng.choice(list(furthest))
            # The instant the new day starts in that country, or at UTC+14, is the boundary that matters.
            dawn = (24 - self.rng.choice((furthest[country], 14))) % 24 * 3600
            moment = midnight + timedelta(seconds=self.rng.choice((dawn, dawn, dawn - 1, 0, self.rng.randrange(86400))),
                                          microseconds=self.rng.choice((0, 0, 1, 999999)))
            days = [(local_day(moment, self.rng.uniform(-12, 14)) - timedelta(days=self.rng.randrange(4))).isoformat()
                    for _ in range(self.rng.randrange(4))]
            if self.rng.random() < 0.5:
                days.append((moment.date() + timedelta(days=self.rng.choice((1, 1, 1, 2)))).isoformat())
            pool = self.rng.choice((list(furthest), list(americas), [country, "IN"]))
            countries = [country] if self.rng.random() < 0.5 else self.rng.sample(pool, 2)
            older = [(name, self.rng.randint(1, 400)) for name in ("manifest-0", "manifest-z") if self.rng.random() < 0.3]
            self.check(prop, (moment.isoformat(), days, countries, self.rng.random() < 0.9, older))

    def test_usage_numbers_are_bounded_and_repeated_files_count_once(self):
        """b650e52: every bad number or date is dropped and counted. Copies never inflate totals."""
        good = (0, 1, 1.5, 999_999.5, 1_000_000)
        bad = (-1, -0.5, 1_000_000.5, 10 ** 400, float("nan"), float("inf"), -float("inf"), True, "5", [5], None)
        days = ("2000-01-01", "2024-02-29", "2026-12-01", "2100-12-31")
        bad_days = ("2026-02-29", "1999-12-31", "2101-01-01", "9999-12-31", "2026-1-1", 5, None, "", "0000-00-00")

        def prop(parts):
            # parts: files, each a list of (date, seconds, unfocused, valid)
            names = ("time_spent.json", "time_spent (1).json", "renamed.json")
            report = audit.audit_export_paths([self.folder(
                [("conversations.json", [])]
                + [(name, {"reflections": [{"date": d, "seconds": s, "unfocused_seconds": u} for d, s, u, _ in part]})
                   for name, part in zip(names, parts) if part])])
            merged = Counter()
            for part in parts:
                merged |= Counter((d, s, u) for d, s, u, valid in part if valid)
            rows = list(merged.elements())
            spent = report["timeSpentSummary"]
            self.assertEqual((spent["daysRecorded"], spent["totalSeconds"], spent["unfocusedSeconds"]),
                             (len(rows), sum(int(s) for _, s, _ in rows), sum(int(u or 0) for _, _, u in rows)))
            if spent["unfocusedRatio"] is not None:
                self.assertLessEqual(spent["unfocusedRatio"], 1)
            invalid = any(not valid for part in parts for *_, valid in part)
            self.assertEqual(any(item["reason"] == "含无效条目" for item in report["notChecked"]), invalid)
            strict_json(json.dumps(report))

        for _ in range(120):
            pool = []
            for _ in range(self.rng.randrange(1, 6)):
                flaw = self.rng.choice((None, None, None, "day", "seconds", "unfocused"))
                day = self.rng.choice(bad_days if flaw == "day" else days)
                seconds = self.rng.choice(bad if flaw == "seconds" else good)
                unfocused = self.rng.choice(bad[:-1] if flaw == "unfocused" else (*good, None))
                valid = flaw is None and (unfocused is None or unfocused <= seconds)
                pool.append((day, seconds, unfocused, valid))
            self.check(prop, [self.rng.choices(pool, k=self.rng.randrange(5)) for _ in range(3)])

    def test_size_limits_are_exact_for_files_and_members(self):
        """b650e52: a file of exactly the limit is read and one byte more is skipped, never cut short."""
        def prop(case):
            limit, extra, zipped, kind = case
            raw = encode(clean_export()[kind]).ljust(limit + extra)
            files = [("conversations.json" if kind != "conversations" else "users.json", b"[]"), (f"{kind}.json", raw)]
            with patch.object(audit, "MAX_MEMBER_BYTES", limit), \
                    patch.object(audit, "READ_CHUNK_BYTES", self.rng.choice((1, 7, limit))):
                report = audit.audit_export_paths([self.folder([("x.zip", pack(files))] if zipped else files)])
            self.assertEqual(kind in report["sourcesLoaded"], extra <= 0)
            self.assertEqual(bool(report["notChecked"]), extra > 0)
            path = self.folder([("env.json", raw)]) / "env.json"
            if extra > 0:
                self.assertRaises(risk.RiskModelError, risk._read_safe_bytes, path, limit)
            else:
                self.assertEqual(risk._read_safe_bytes(path, limit), raw)
            # The stream limit also holds on its own, for a file that grows after it was measured.
            try:
                self.assertEqual(audit._read_bounded(BytesIO(raw), limit), raw)
                self.assertLessEqual(extra, 0)
            except audit.ExportAuditError:
                self.assertGreater(extra, 0)

        for kind, extra, zipped in product(clean_export(), (-1, 0, 1, 5000), (True, False)):
            self.check(prop, (self.rng.randrange(700, 3000), extra, zipped, kind))

    def test_corrupted_archives_never_crash_or_change_a_passed_check(self):
        """b650e52: random byte damage anywhere in a zip, including the central directory."""
        whole = pack([(f"{k}.json", v) for k, v in clean_export().items()])
        clean = audit.audit_export_paths([self.folder([("x.zip", whole)])])

        def prop(edits):
            raw = bytearray(whole)
            for at, byte in edits:
                raw[at % len(raw):at % len(raw) + 1] = b"" if byte is None else bytes((byte,))
            try:
                report = audit.audit_export_paths([self.folder([("x.zip", bytes(raw))])])
            except audit.ExportAuditError:
                return
            status = statuses(report)
            for check, part in ((TZ, "timeSpentSummary"), (SWITCH, "loginSummary"), (MOBILE, "loginSummary")):
                if status[check] == "no_signal":
                    self.assertEqual(report[part], clean[part])
            if status[BASE] == "no_signal":
                for field in ("userRecords", "phoneVerified", "conversationsCount"):
                    self.assertEqual(report["accountBaseline"][field], clean["accountBaseline"][field])

        directory = whole.index(b"PK\x01\x02")
        for _ in range(200):
            low = self.rng.choice((0, directory))
            self.check(prop, [(self.rng.randrange(low, len(whole)), self.rng.choice((None, 0, 255, 1, self.rng.randrange(256))))
                              for _ in range(self.rng.randint(1, 4))])

    def test_read_failure_skips_only_the_affected_file(self):
        """bf35a89: the disk may fail at any read of any loose file or archive, with any OSError."""
        real = os.fdopen

        def prop(case):
            order, victim, nth, error, zipped = case
            files = [(f"{k}.json", clean_export()[k]) for k in order]
            paths = [self.folder([("x.zip", pack(files))]) / "x.zip"] if zipped else [
                folder / name for folder in [self.folder(files)] for name, _ in files]
            opened, hit = [], []

            def fdopen(*args, **kwargs):
                stream = real(*args, **kwargs)
                opened.append(stream)
                return _Flaky(stream, nth, error, hit) if len(opened) - 1 == victim else stream

            with patch.object(audit.os, "fdopen", fdopen), patch.object(audit, "READ_CHUNK_BYTES", 64):
                try:
                    report = audit.audit_export_paths(paths)
                except audit.ExportAuditError:
                    self.assertTrue(hit and zipped)
                    return
            self.assertTrue(all(stream.closed for stream in opened))
            self.assertEqual(bool(report["notChecked"]), bool(hit))
            if not zipped:
                blocked = NEEDED_BY[order[victim]] if hit else set()
                for check in (TZ, SWITCH, MOBILE, BASE):
                    self.assertEqual(statuses(report)[check] != "no_signal", check in blocked)

        for _ in range(90):
            zipped = self.rng.random() < 0.4
            order = tuple(self.rng.sample(sorted(NEEDED_BY), 6))
            self.check(prop, (order, 0 if zipped else self.rng.randrange(6), self.rng.randint(1, 20 if zipped else 4),
                              self.rng.choice((OSError, PermissionError, TimeoutError, BlockingIOError)), zipped))


class _Fact(tuple):
    """(seconds, ip, system, browser), ordered by time only so that None never needs ordering."""
    def __lt__(self, other):
        return self[0] < other[0]


class _Flaky:
    def __init__(self, stream, nth, error, hit):
        self.stream, self.left, self.error, self.hit = stream, nth, error, hit

    def read(self, *args):
        self.left -= 1
        if self.left <= 0:
            self.hit.append(True)
            raise self.error(5, CANARY)
        return self.stream.read(*args)

    def __enter__(self):
        return self

    def __exit__(self, *_):
        self.stream.close()

    def __getattr__(self, name):
        return getattr(self.stream, name)


class RiskProperties(Properties):
    def test_score_text_json_and_saved_row_agree_and_stay_private(self):
        offsets = {"US": range(-10, -3), "GB": (0, 1), "DE": (1, 2), "JP": (9,), "AU": (8, 9.5, 10, 11)}

        def prop(case):
            country, hours, locale, servers, files, gap, closed, channel, leak = case
            env = {"clientBoundary": {"data": {
                "hostEnvironment": {"utcOffsetHours": hours, "detectedLocale": locale, "home": CANARY},
                "localMcpBridges": {"claudeCliMcpServerCount": servers, "names": [CANARY]}}},
                "summary": {"checks": [{"id": "host_client_boundary", "status": gap, "detail": CANARY}, CANARY]},
                "network": {"data": {"FailClosedVerified": closed, "ip": "203.0.113.9"}},
                "claudeLocalData": {"data": {"telemetryDirectory": {"files": files}}}}
            folder = self.folder([("env.json", env), ("log.txt", f"{CANARY} accepted tcp:claude.ai:443 [tun -> direct]".encode()),
                                  ("rules.json", [{"remarks": CANARY}])])
            rows = folder / "rows.jsonl"
            argv = ["--env-json", folder / "env.json", "--expected-country", country, "--billing-window", channel]
            if leak:
                argv += ["--vaccess-log", folder / "log.txt", "--routing-file", folder / "rules.json"]
            code, text, _ = command(risk.main, argv)
            code2, body, _ = command(risk.main, [*argv, "--json", "--append-jsonl", rows])
            report, saved = strict_json(body), strict_json(rows.read_text(encoding="utf-8"))
            self.assertEqual((code, code2, saved), (0, 0, report["featureRow"]))
            # No observed footprint was supplied. A stale summary cannot fill it in.
            self.assertIsNone(saved["hostNativeFootprintGap"])
            self.assertNotIn("env_host_native_footprint", saved["triggeredRuleIds"])
            for private in (CANARY, "203.0.113", str(folder)):
                self.assertNotIn(private, text + body)
            shown = report["observableAssessment"]
            self.assertEqual(shown["rawScore"], sum(s["points"] for s in report["signals"]))
            self.assertEqual(shown["score"], min(100, shown["rawScore"]))
            self.assertIn(f"规则分 {shown['score']}/100，原始分 {shown['rawScore']}", text)
            for signal in report["signals"]:
                self.assertIn(f"+{signal['points']}] {signal['title']}（{signal['layer']} / {signal['id']}）", text)
                self.assertIn(signal["detail"], text)
            real = country.strip().upper()
            distance = min(abs(hours - h) for h in offsets[real])
            if distance == 0 or distance >= 3:
                self.assertEqual(saved["hostTimezoneMismatch"], distance != 0)

        for _ in range(70):
            country = self.rng.choice(list(offsets))
            hours = self.rng.choice((*offsets[country], *(h / 4 for h in range(-48, 57, 7))))
            self.check(prop, (self.rng.choice((country, country.lower(), f" {country} ")), hours,
                              self.rng.choice((None, "", "zh_CN", "en_US", CANARY)), self.rng.choice((None, 0, 3)),
                              self.rng.choice((None, 0, 4, "x", True)), self.rng.choice(("gap", "pass", None)),
                              self.rng.choice((True, False, None, "no")), self.rng.choice(risk.BILLING_WINDOWS),
                              self.rng.random() < 0.5))

    def test_log_counts_match_constructed_connections(self):
        claude = ("claude.ai", "API.Anthropic.com", "claude.ai.", "a.b.claude.com", "160.79.104.0", "160.79.111.255",
                  "[2607:6bc0::10]", "2607:6bc0::10", "browser-intake-us5-datadoghq.com")
        others = ("example.com", "notclaude.example", "claude.ai.example.com", "160.79.103.255", "160.79.112.0",
                  "[2607:6bc1::1]", "xanthropic.com", "127.0.0.1")
        # A custom outbound name cannot establish which path was used.
        tags = {"proxyHits": ("proxy", "PROXY"), "directHits": ("direct", "Direct"),
                "blockHits": ("block",), "otherHits": ("warp", "dns-out", "proxy-2", "not-proxy", "out")}

        def prop(lines):
            want, text = Counter(), []
            for host, port, network, arrow, bucket, tag in lines:
                if network:
                    text.append(f"2026/12/01 10:00:00 from tcp:192.0.2.7:5 accepted {network}:{host}:{port} "
                                f"[socks {arrow} {tag}] email: {CANARY}".encode())
                    want[bucket] += host in claude
                else:
                    text.append(tag)  # Junk bytes.
            result = risk.inspect_vaccess_logs([self.folder([("a.txt", b"\n".join(text) + b"\n")]) / "a.txt"])
            self.assertEqual({k: result[k] for k in tags}, {k: want[k] for k in tags})
            self.assertEqual(result["claudeMatchedConnections"], sum(want.values()))
            self.assertNotIn(CANARY, repr(result))

        # Check tags separately so two misclassifications cannot cancel out.
        for bucket, names in tags.items():
            for tag in names:
                self.check(prop, [(claude[7], 65535, "udp", "->", bucket, tag)])
        for _ in range(80):
            lines = []
            for _ in range(self.rng.randrange(12)):
                bucket = self.rng.choice(list(tags))
                junk = self.rng.random() < 0.2
                lines.append((self.rng.choice(claude + others), self.rng.choice((1, 443, 65535)),
                              "" if junk else self.rng.choice(("tcp", "udp", "TCP")), self.rng.choice(("->", ">>")), bucket,
                              self.rng.randbytes(40).replace(b"\n", b"") if junk else self.rng.choice(tags[bucket])))
            self.check(prop, lines)

    def test_routing_file_without_any_one_protection_is_invalid(self):
        names = ("routing-claude-ecosystem.json", "routing-claude-global.json",
                 "mobile/android-v2rayng-claude-routing.json")
        protections = {"quic": lambda r: r.get("network") == "udp",
                       "ipv6": lambda r: r["outboundTag"] == "block" and r.get("ip"),
                       "domains": lambda r: "domain:claude.ai" in (r.get("domain") or ()),
                       "ipv4": lambda r: "160.79.104.0/21" in (r.get("ip") or ())}
        opened = {"all4": {"ip": ["0.0.0.0/0"]}, "all6": {"ip": ["fc00::/7", "::/0"]}}
        for name, change in product(names, (None, *protections, *opened, "off", "open", "tag", "part", "port")):
            rules = json.loads((ROOT / name).read_text(encoding="utf-8-sig"))
            if change in protections:
                rules = [rule for rule in rules if not protections[change](rule)]
            elif change == "off":
                self.rng.choice(rules)["enabled"] = self.rng.choice((False, None, 1, "true"))
            elif change == "open":
                rules.insert(self.rng.randrange(len(rules)), {"enabled": True, "outboundTag": "direct"})
            elif change in opened:
                rules.insert(self.rng.randrange(len(rules)), {"enabled": True, "outboundTag": "direct", **opened[change]})
            elif change == "port":
                next(r for r in rules if protections["quic"](r))["port"] = self.rng.choice(("80", "", "4430"))
            elif change == "tag":
                self.rng.choice(rules)["outboundTag"] = self.rng.choice((None, "PROXY", 5, CANARY))
            elif change == "part":
                domains = next(r["domain"] for r in rules if protections["domains"](r))
                domains.remove(self.rng.choice(CLAUDE_ECOSYSTEM_DOMAINS))
            with self.subTest(seed=SEED, file=name, change=change):
                result = risk.inspect_routing_file(self.folder([("r.json", rules)]) / "r.json")
                self.assertEqual(result["valid"], change is None)
                self.assertNotIn(CANARY, repr(result))

    def test_a_direct_rule_may_not_catch_claude_before_the_claude_rules(self):
        """The first match wins, so every place above the matching Claude rule is a leak."""
        names = ("routing-claude-ecosystem.json", "routing-claude-global.json",
                 "mobile/android-v2rayng-claude-routing.json")
        leaks = [("domain", d) for d in (
            "domain:claude.ai", "DOMAIN:Claude.AI", "full:api.anthropic.com", "domain:ai", "claude", "keyword:anthropic",
            "api.claude", "www.", "keyword:console", "domain:eu", "ext:x.dat:y",
            "regexp:.*", "geosite:cn", "geosite:geolocation-!cn", "domain:browser-intake-datadoghq.com")]
        leaks += [("ip", i) for i in ("160.79.104.0/21", "160.79.105.7", "160.0.0.0/8", "2607:6bc0::1", "geoip:us", "geoip:cn")]
        harmless = [{"domain": ["domain:example.org", "geosite:private"]}, {"ip": ["192.0.2.0/24", "fd00::/8", "geoip:private"]},
                    {"domain": ["dotless:", "domain:lan", "domain:in", "full:intake"]},
                    {"domain": ["domain:notclaude.ai"]}, {"ip": ["223.5.5.5", "ff02::/16", "100.64.0.0/10"]}, {"domain": ["domain:claude.ai"], "ip": ["10.0.0.0/8"]},
                    {"domain": "full:nas.example.org,domain:example.net"}]
        for name in names:
            good = json.loads((ROOT / name).read_text(encoding="utf-8-sig"))
            done = {"domain": next(i for i, r in enumerate(good) if "domain:claude.ai" in (r.get("domain") or ())),
                    "ip": max(i for i, r in enumerate(good) if {"160.79.104.0/21", "2607:6bc0::/48"} & set(r.get("ip") or ()))}

            def valid(at, rule):
                rules = [*good[:at], {"enabled": True, "outboundTag": "direct", **rule}, *good[at:]]
                result = risk.inspect_routing_file(self.folder([("r.json", rules)]) / "r.json")
                self.assertEqual(result["valid"], result["error"] is None)
                return result["valid"]

            for field, entry in leaks:
                last = max(done.values()) if entry.startswith("geoip:") else done[field]
                for at in range(last + 1):
                    with self.subTest(file=name, at=at, rule=entry):
                        self.assertFalse(valid(at, {field: [entry]}))
                        self.assertFalse(valid(at, {field: ["192.0.2.1" if field == "ip" else "full:a.example", entry]}))
                with self.subTest(file=name, rule=entry, place="below the Claude rules"):
                    self.assertTrue(valid(len(good) - 1, {field: [entry]}))
            for rule in harmless:
                for at in range(len(good)):
                    with self.subTest(file=name, at=at, rule=rule):
                        self.assertTrue(valid(at, rule))
            for junk in (5, None, {}, ["a"]):  # no traceback, and not taken for a harmless rule
                with self.subTest(file=name, junk=junk):
                    self.assertFalse(valid(0, {"domain": [junk]}))
            with self.subTest(file=name, junk="not a list"):  # a number in "ip" is a known defect of its own
                self.assertFalse(valid(0, {"domain": 5}))
            with self.subTest(file=name, place="damaged rule that is not direct"):
                valid(0, {"outboundTag": "block", "domain": 5})
            for at in range(done["domain"] + 1):  # both conditions match a partner host on a CDN
                with self.subTest(file=name, at=at, rule="domain and public ip"):
                    self.assertFalse(valid(at, {"domain": ["domain:stripe.com"], "ip": ["104.16.0.0/12"]}))
            for extra in ({"port": "1-65535"}, {"network": "TCP, UDP"}, {"network": ["tcp", "udp"]}):  # no condition at all
                rules = json.loads(json.dumps(good))
                rules[done["domain"]].update(extra)
                with self.subTest(file=name, extra=extra):
                    self.assertTrue(risk.inspect_routing_file(self.folder([("r.json", rules)]) / "r.json")["valid"])
            # A Claude rule with a further condition lets Claude through to the rules below it.
            for field, extra in product(("domain", "ip"), (
                    {"port": "80"}, {"network": "udp"}, {"protocol": ["bittorrent"]}, {"inboundTag": ["x"]}, None)):
                rules = json.loads(json.dumps(good))
                other = {"ip": ["160.79.104.0/21"]} if field == "domain" else {"domain": ["domain:claude.ai"]}
                rules[done[field]].update(other if extra is None else extra)
                leak = {"domain": ["domain:claude.ai"]} if field == "domain" else {"ip": ["160.79.104.1", "2607:6bc0::1"]}
                rules.insert(-1, {"enabled": True, "outboundTag": "direct", **leak})
                with self.subTest(file=name, narrowed=field, extra=extra):
                    self.assertFalse(risk.inspect_routing_file(self.folder([("r.json", rules)]) / "r.json")["valid"])

    def test_only_a_rule_for_all_traffic_counts_as_the_proxy_fallback(self):
        rules = json.loads((ROOT / "routing-claude-ecosystem.json").read_text(encoding="utf-8-sig"))[:-1]
        whole = {"enabled": True, "outboundTag": "proxy", "port": "0-65535"}
        for change in ({}, {"network": "udp"}, {"network": "tcp"}, {"domain": ["domain:a.example"]}, {"ip": ["192.0.2.0/24"]},
                       {"port": "443"}, {"enabled": False}, {"outboundTag": "direct"}, None):
            with self.subTest(change=change):
                last = [] if change is None else [{**whole, **change}]
                result = risk.inspect_routing_file(self.folder([("r.json", rules + last)]) / "r.json")
                self.assertEqual(result["hasExplicitProxyFallback"], change == {})

    def test_points_and_levels_follow_the_rule_table(self):
        """Pins today's v1 scores and thresholds on purpose: a cleanup must not move them.

        The numbers below are a copy of the rules, not proof that the rules are right.
        """
        quiet = dict(hours=None, locale="en_US", gap=False, mcp=0, closed=True, telemetry=0, direct=0, routing=None,
                     countries=("US",), ahead=False, burst=False, mobile=0, phone="+1555", days=30, chats=1,
                     background=0, billing="none")

        def prop(case):
            countries = case["countries"]
            start = datetime(2026, 10, 1, tzinfo=UTC)
            count = max(2, case["mobile"])
            logins = [event((start + timedelta(days=case["days"] * i / (count - 1))).isoformat(),
                            system="iOS" if i < case["mobile"] else "Windows", country=countries[i % len(countries)])
                      for i in range(count)]
            if case["burst"]:
                logins += [{**logins[0], "ip_address": ip} for ip in ("1.1.1.1", "1.0.0.1")]
                case = {**case, "mobile": case["mobile"] and case["mobile"] + 2}
            report = self.export({
                "manifest": {"created_at": "2026-12-01T18:00:00Z"}, "users": [{"verified_phone_number": case["phone"]}],
                "login_history": {"login_events": logins}, "conversations": [{}] * case["chats"],
                "time_spent": {"reflections": [{"date": "2026-12-02" if case["ahead"] else "2026-12-01", "seconds": 1000,
                                                "unfocused_seconds": case["background"]}]}})
            # Supply the observed state independently of the cached summary.
            footprints = {"claudeCliStateFilePresent": case["gap"], "claudeCliConfigDirPresent": False,
                          "claudeDesktopDataPresent": False, "claudeDesktopMsixPresent": False}
            result = risk.evaluate_risk(
                env_report={"clientBoundary": {"data": {
                    "localClientFootprints": footprints,
                    "hostEnvironment": {"utcOffsetHours": case["hours"], "detectedLocale": case["locale"]},
                    "localMcpBridges": {"claudeCliMcpServerCount": case["mcp"]}}},
                    "summary": {"checks": [{"id": "host_client_boundary",
                                            "status": case.get("cached", "gap" if case["gap"] else "pass")}]},
                    "network": {"data": {"FailClosedVerified": case["closed"]}},
                    "claudeLocalData": {"data": {"telemetryDirectory": {"files": case["telemetry"]}}}},
                vaccess_summary={"filesRead": 1, "claudeMatchedConnections": case["direct"], "directHits": case["direct"]},
                routing_summary=case["routing"] and {"valid": case["routing"] != "bad",
                                                     "hasExplicitProxyFallback": case["routing"] == "good"},
                export_report=report, billing_window=case["billing"])
            # The exit country is taken from the logins only when they agree on one.
            country = countries[0] if len(set(countries)) == 1 else None
            fits = {"US": -10 <= (case["hours"] or -5) <= -4, "JP": case["hours"] in (None, 9), None: True}[country]
            conflict = case["ahead"] and "JP" not in countries
            thin = [points for points, hit in ((8, not case["phone"]), (6, case["days"] <= 14), (4, not case["chats"]),
                                               (4, case["background"] >= 400)) if hit]
            want = {
                "env_host_timezone_mismatch": 18 * (not fits),
                "env_host_locale_mismatch": 8 * (country == "US" and case["locale"] == "zh_CN"),
                "env_host_native_footprint": 10 * case["gap"], "env_local_mcp_bridges": 6 * (case["mcp"] > 0),
                "env_unverified_fail_closed": 6 * (not case["closed"]), "env_telemetry_files_present": 4 * (case["telemetry"] > 0),
                "vaccess_claude_direct_leak": 35 * (case["direct"] > 0), "routing_validation_failed": 15 * (case["routing"] == "bad"),
                "routing_missing_proxy_fallback": 8 * (case["routing"] == "no fallback"),
                "export_timezone_date_split": 35 * conflict, "export_timezone_ahead_of_utc": 15 * (case["ahead"] and not conflict),
                "export_burst_multi_client_switch": 30 * case["burst"],
                "export_mobile_native_exposure": 0 if not case["mobile"] else 18 if case["mobile"] >= 3 else 12,
                "export_fragile_baseline": min(20, sum(thin)),
            }
            high = sum(want[name] > 0 for name in ("env_host_timezone_mismatch", "vaccess_claude_direct_leak",
                                                   "export_timezone_date_split", "export_burst_multi_client_switch"))
            want["compound_multi_high_convergence"] = 15 * (high >= 2)
            want["compound_first_payment_window"] = 20 * (case["billing"] == "first_payment_24h" and (high > 0 or len(thin) >= 2))
            want["compound_renewal_window"] = 10 * (case["billing"] == "renewal_24h" and high > 0)
            self.assertEqual({s["id"]: s["points"] for s in result["signals"]}, {k: v for k, v in want.items() if v})
            self.assertIs(result["featureRow"]["hostNativeFootprintGap"], case["gap"])
            total = min(100, sum(want.values()))
            self.assertEqual(result["observableAssessment"]["rawScore"], sum(want.values()))
            self.assertEqual(result["observableAssessment"]["score"], total)
            self.assertEqual(result["observableAssessment"]["tier"],
                             "high" if total >= 50 else "elevated" if total >= 20 else "low")
            self.assertEqual(result["targetCountry"], country)

        def one(case):  # Shrinking would drop required keys, so report the case as it is.
            with self.subTest(seed=SEED, case=case):
                prop(case)

        one(quiet)
        one({**quiet, "cached": "gap"})
        one({**quiet, "gap": True, "cached": "pass"})
        one({**quiet, "mcp": 1, "closed": False, "locale": "zh_CN"})  # Exactly 20 points.
        one({**quiet, "direct": 1, "routing": "bad"})  # Exactly 50 points.
        for _ in range(110):
            change = dict(
                hours=self.rng.choice((-11, -10, -4, -3, 8, 9)), locale="zh_CN", gap=True, mcp=self.rng.choice((1, 3)),
                closed=False, telemetry=self.rng.choice((1, 50)), direct=self.rng.choice((1, 9)),
                routing=self.rng.choice(("good", "bad", "no fallback")), countries=self.rng.choice((("JP",), ("US", "JP"))),
                ahead=True, burst=True, mobile=self.rng.randint(1, 5), phone=None, days=self.rng.choice((13.9, 14, 14.1)),
                chats=0, background=self.rng.choice((399, 400, 401)),
                billing=self.rng.choice(("first_payment_24h", "renewal_24h")))
            one({**quiet, **{k: change[k] for k in self.rng.sample(list(change), self.rng.randint(1, 7))}})

    def test_saved_rows_stay_one_json_object_per_line(self):
        for trial in range(12):
            target = self.folder() / "rows.jsonl"
            rows = [{"caseTag": self.rng.choice((None, "a\nb", "\u2028", "中文", '"', "长" * 9000)), "n": self.rng.random()}
                    for _ in range(self.rng.randint(1, 6))]
            for row in rows:
                risk.append_feature_row_jsonl(target, row)
            with self.subTest(seed=SEED, trial=trial):
                self.assertEqual([json.loads(x) for x in target.read_bytes().splitlines()], rows)
                if os.name == "posix":
                    self.assertEqual(target.stat().st_mode & 0o777, 0o600)


class LocalDataProperties(Properties):
    def work(self, files):
        base = self.folder()
        for name in ("config", "out"):
            (base / name).mkdir()
        for name, value in files.items():
            path = base / "config" / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(encode(value))
        return base / "config", base / "out"

    def token(self):
        return "q" + "".join(self.rng.choices("abcdefghjkmnpqrstuvwxyz23456789", k=14)) + "7"

    def secret_place(self, value):
        """One documented way to write a secret in a checked file, under random neutral nesting."""
        rng = self.rng
        broad = rng.choice(("GH_PAT", "DB_PWD", "SERVICE_KEY", "X-Auth", "COOKIE", "MyPassword"))
        flag = rng.choice(("--api-key", "--token", "--auth_token", "--client-secret"))
        node = rng.choice((
            {rng.choice(("apiKey", "API-KEY", "api_key", "accessToken", "client_secret", "dbPassword", "x.token")): value},
            {"env": {broad: value}}, {"headers": {broad: value}}, {"args": ["run", flag, value]},
            {"args": [f"{flag}={value}"]}, {"args": ["-H", f"Authorization: Bearer {value}"]},
            {"args": [f"--header=X-Api-Key: {value}"]}, {"url": f"https://user:{value}@host.example/x"},
            {"url": f"https://host.example/?a=1&access_token={value}"}, {"command": f"tool --flag {flag}={value}"},
        ))
        for _ in range(rng.randrange(4)):
            node = rng.choice((lambda n: {"theme": "dark", "mcpServers": n}, lambda n: [1, None, n], lambda n: {"项": n}))(node)
        return node if isinstance(node, dict) else {"list": node}

    def test_documented_secrets_stop_the_backup_without_being_printed(self):
        def prop(case):
            value, token, name, document, safe = case
            config, out = self.work({name: document})
            if CANARY not in json.dumps(document):
                return  # Shrinking removed the secret itself.
            document = json.loads(json.dumps(document).replace(CANARY, value))
            (config / name).write_text(json.dumps(document), encoding="utf-8")
            code, text, err = command(local.main, ["backup", "--config-dir", config, "--destination", out])
            self.assertEqual((code, len(list(out.iterdir()))), (0, 1) if safe else (1, 0), err)
            if not safe:
                self.assertIn(name, err)
                code, text2, err2 = command(local.main, ["backup", "--config-dir", config, "--destination", out,
                                                         "--allow-inline-secrets"])
                self.assertEqual(code, 0)
                self.assertIn(name, err2)
                self.assertNotIn(token, text + err + text2 + err2)

        for _ in range(60):
            safe = self.rng.random() < 0.4
            value = self.rng.choice(("${MY_VALUE}", "$env:MY_VALUE", "%MY_VALUE%", "${A:-${B:-${C}}}")) if safe else None
            token = self.token()
            # A literal default of a reference is a secret too, however deep.
            value = value or self.rng.choice((token, token, f"${{A:-{token}}}", f"${{A:-${{B:-{token}}}}}"))
            self.check(prop, (value, token, self.rng.choice(("settings.json", "settings.local.json", ".mcp.json")),
                              self.secret_place(CANARY), safe))

    def test_secrets_right_after_other_text_are_found(self):
        """Chinese text has no spaces, so a secret often follows a character that is part of a word."""
        for _ in range(200):
            token = self.token()
            glue = self.rng.choice(("代理", "令牌", "，", "：", "（", "é", "１")) + self.rng.choice(("", "", "\u3000", "”"))
            for secret in (f"http://user:{token}@host.example:8080", f"socks5://user:{token}@192.0.2.1:1080",
                           f"Bearer {token}", f"token={token}", f"--api-key={token}", f"Authorization: {token}",
                           f"Cookie: sid={token}", "sk-ant-" + token, "ghp_" + token):
                with self.subTest(text=glue + secret):
                    self.assertTrue(local._string_has_secret(glue + secret))
            for prefix in ("1", "_", "x_"):
                with self.subTest(text=prefix):
                    self.assertTrue(local._string_has_secret(f"{prefix}http://user:{token}@host.example"))
            for harmless in ("http://host.example:8080/a@b", "token=${MY_TOKEN}", "Bearer ${MY_TOKEN}", "monotoken",
                             "http://user@host.example", "Authorization: $MY_TOKEN", "tokens=" + str(len(token))):
                with self.subTest(text=glue + harmless):
                    self.assertFalse(local._string_has_secret(glue + harmless))

    def tree(self):
        """Random work files: (kept, left out by name or not selected)."""
        kept, left = {}, {}
        for i in range(self.rng.randint(1, 7)):
            parts = [self.rng.choice(("projects", "skills", "hooks", "agents"))]
            parts += [self.rng.choice(nameable(("a b", "中文", "x.y", "-p", "é"))) + str(i) for _ in range(self.rng.randrange(3))]
            data = self.rng.randbytes(self.rng.choice((0, 1, 300)))
            kept["/".join([*parts, f"file{i}.json"])] = data
            if self.rng.random() < 0.6:
                secret = self.rng.choice((".ENV", ".env.local", f"k{i}.PeM", "Token.json", "id_rsa", "AUTH.JSON"))
                left["/".join([*parts, f"d{i}", secret])] = CANARY.encode()
        left["other.txt"] = left[".claude.json"] = CANARY.encode()
        return kept, left

    def test_backup_and_recovery_keep_exactly_the_selected_bytes(self):
        def contents(folder):
            return {p.relative_to(folder).as_posix(): p.read_bytes() for p in folder.rglob("*") if p.is_file()}

        def prop(case):
            kept, left = case
            if not kept:
                return
            config, out = self.work({**kept, **left})
            before = contents(config)
            modes = {}
            if os.name == "posix":
                for name in kept:
                    mode = self.rng.choice((0o600, 0o644, 0o755, 0o664, 0o666, 0o777))
                    (config / name).chmod(mode)
                    modes[name] = mode & ~0o022  # Nobody else may write to the copy.
            snapshot = local.backup(config, None, out)
            recovered = local.recover(snapshot, out)
            self.assertEqual(contents(recovered / "user-config"), kept)
            for name, mode in modes.items():
                self.assertEqual((recovered / "user-config" / name).stat().st_mode & 0o777, mode)
            self.assertEqual(contents(config), before)
            self.assertEqual(len(list(out.iterdir())), 2)
            for path in snapshot.rglob("*"):
                if path.is_file():
                    self.assertNotIn(CANARY.encode(), path.read_bytes())

        for _ in range(12):
            self.check(prop, self.tree())

    def test_tampered_snapshot_is_refused_and_leaves_nothing_behind(self):
        def prop(case):
            kept, kind, pick = case
            if not any(kept.values()):
                return
            config, out = self.work(kept)
            snapshot = local.backup(config, None, out)
            manifest = json.loads((snapshot / "manifest.json").read_text(encoding="utf-8"))
            files = sorted(p for p in (snapshot / "work").rglob("*") if p.is_file() and p.stat().st_size)
            target = files[pick % len(files)]
            name = target.relative_to(snapshot / "work").as_posix()
            if kind == "byte":
                raw = bytearray(target.read_bytes())
                raw[pick % len(raw)] ^= 1 << pick % 8
                target.write_bytes(raw)
            elif kind == "remove":
                target.unlink()
            elif kind == "add":
                (target.parent / "extra").write_bytes(b"")
            elif kind == "escape":
                manifest["inventory"]["files"]["../escape"] = manifest["inventory"]["files"].pop(name)
            elif kind == "stray":
                (snapshot / ("run.cmd", "work2", "manifest.json.bak")[pick % 3]).write_bytes(b"x")
            elif kind == "unsigned mode":
                manifest["posix_modes"] = dict.fromkeys(manifest["inventory"]["files"], 0o700 if pick % 2 else 0)
            elif kind == "no modes":
                del manifest["posix_modes"]
            elif kind == "hash":
                manifest["inventory"]["files"][name]["sha256"] = "0" * 64
            else:
                modes = manifest["posix_modes"] = manifest["posix_modes"] or dict.fromkeys(manifest["inventory"]["files"], 0)
                modes[name] = (0o777, True, 4.0, "420", -1, None)[pick % 6]
                manifest["posix_modes_sha256"] = local.permissions_digest(modes)
            (snapshot / "manifest.json").write_text(json.dumps(manifest), encoding="utf-8")
            self.assertRaises(SnapshotError, local.verify, snapshot)
            self.assertRaises(SnapshotError, local.recover, snapshot, out)
            self.assertEqual(list(out.iterdir()), [snapshot])

        cases = [(kind, self.rng.randrange(10 ** 6)) for kind in ("byte", "remove", "add", "escape", "hash", "stray", "unsigned mode", "no modes") * 3]
        for kind, pick in cases + [("mode", i) for i in range(6)]:
            files = {**self.tree()[0], "CLAUDE.md": b"text"}
            self.check(prop, (files, kind, pick))

    def test_read_failure_during_backup_publishes_nothing(self):
        """bf35a89, same input class: a disk error while a file is read must not leave a partial snapshot."""
        real = os.fdopen
        for trial in range(15):
            config, out = self.work(self.tree()[0])
            hit, turn = [], [self.rng.randrange(6)]
            nth, error = self.rng.randint(1, 2), self.rng.choice((OSError, PermissionError, TimeoutError))

            def fdopen(*args, **kwargs):
                turn[0] -= 1
                stream = real(*args, **kwargs)
                return _Flaky(stream, nth, error, hit) if turn[0] == -1 else stream

            with self.subTest(seed=SEED, trial=trial), patch.object(local.os, "fdopen", fdopen):
                code, _, err = command(local.main, ["backup", "--config-dir", config, "--destination", out])
                self.assertEqual(code, 1 if hit else 0, err)
                self.assertEqual(len(list(out.iterdir())), 0 if hit else 1)
                self.assertNotIn(CANARY, err)


    def test_copy_that_differs_from_what_was_read_is_never_published(self):
        """A disk or another program may change the copy after it was written."""
        real = local.copy_file
        for trial in range(8):
            config, out = self.work({"CLAUDE.md": b"text", **self.tree()[0]})
            turn = [self.rng.randrange(2)]

            def copy_file(entry, destination):
                result = real(entry, destination)
                if turn[0] == 0:
                    destination.write_bytes(destination.read_bytes() + b"?")
                turn[0] -= 1
                return result

            with self.subTest(seed=SEED, trial=trial), patch.object(local, "copy_file", copy_file):
                self.assertRaises(SnapshotError, local.backup, config, None, out)
                self.assertEqual(list(out.iterdir()), [])


class ReviewProperties(Properties):
    OWNER, KEY = "1000", bytes(range(12))

    def targets(self):
        def public(version):
            while True:
                bits = self.rng.getrandbits(32) if version == 4 else 0x26 << 120 | self.rng.getrandbits(120)
                address = ipaddress.ip_address(bits) if version == 4 else ipaddress.IPv6Address(bits)
                if review.live._public_ip(str(address)):
                    return str(address)
        every = {"ipv4": public(4), "ipv6": public(6)}
        return {k: every[k] for k in self.rng.choice((("ipv4",), ("ipv6",), ("ipv4", "ipv6")))}

    def test_receipt_loads_only_unmodified_for_its_owner_role_code_and_day(self):
        refused = (ValueError, OSError, RuntimeError, SnapshotError)
        for trial in range(12):
            path, targets, created = self.folder() / "receipt", self.targets(), self.rng.randrange(10 ** 10)
            clock = SimpleNamespace(time=lambda: now)
            with patch.object(review, "time", clock):
                now = created + self.rng.random()
                review._save(path, self.KEY, "work", self.OWNER, targets)
                original = path.read_bytes()
                if os.name == "posix":
                    self.assertEqual(path.stat().st_mode & 0o777, 0o600)
                    for mode in (0o640, 0o604, 0o620):
                        path.chmod(mode)
                        self.assertRaises(refused, review._load, path, self.KEY, "work", self.OWNER)
                    path.chmod(0o600)
                    with patch.object(review.os, "getuid", lambda uid=os.getuid(): uid + 1):  # Another account's file.
                        self.assertRaises(refused, review._load, path, self.KEY, "work", self.OWNER)
                load = (path, self.KEY, "work", self.OWNER)
                for age in (0, 1, 86399, 86399.99, 86400, -1, 10 ** 9, self.rng.uniform(-200000, 200000)):
                    now = created + age
                    with self.subTest(seed=SEED, trial=trial, age=age):
                        if 0 <= age < 24 * 3600:
                            self.assertEqual(review._load(*load), targets)
                        else:
                            self.assertRaises(refused, review._load, *load)
                now = created
                for other in ((path, self.rng.randbytes(12), "work", self.OWNER), (path, self.KEY, "main", self.OWNER),
                              (path, self.KEY, "work", self.OWNER + "0")):
                    self.assertRaises(refused, review._load, *other)

                # Well-formed records whose content changed: only the signature can tell.
                record = json.loads(original)
                for change in ({"created": record["data"]["created"] - 1}, {"targets": self.targets()}):
                    if change != {"targets": targets}:
                        path.write_text(json.dumps({**record, "data": {**record["data"], **change}}), encoding="ascii")
                        self.assertRaises(refused, review._load, *load)

                def prop(edits):
                    raw = bytearray(original)
                    for at, insert, drop in edits:
                        raw[at:at + drop] = insert
                    path.write_bytes(raw)
                    try:
                        loaded = review._load(*load)
                    except refused:
                        return
                    self.assertEqual(loaded, targets)  # Only harmless JSON spacing may survive.

                for _ in range(40):
                    self.check(prop, [(self.rng.randrange(len(original)), self.rng.choice((
                        b"", b" ", b"0", b"1", b"-", b'"', b"[" * 200, b"NaN", self.rng.randbytes(1))),
                        self.rng.choice((0, 1, 1, 9))) for _ in range(self.rng.randint(1, 3))])

    def test_receipt_is_written_only_for_public_targets_in_standard_form(self):
        four, six = "8.8.4.4", "2001:4860:4860::8844"
        for targets in ({}, None, {"ipv4": six}, {"ipv6": four}, {"ipv4": "192.168.1.1"}, {"ipv4": "127.0.0.1"},
                        {"ipv6": "fe80::1"}, {"ipv6": "2001:4860:4860:0::8844"}, {"ipv6": "2A00:1450::1"},
                        {"ipv4": four, "other": four}, {"ipv4": "example.com"}, {"ipv4": None}):
            path = self.folder() / "receipt"
            with self.subTest(targets=targets):
                self.assertRaises(ValueError, review._save, path, self.KEY, "work", self.OWNER, targets)
                self.assertFalse(path.exists())

    def test_verdict_passes_only_on_complete_expected_evidence(self):
        """Exhaustive over every valid sample, plus malformed rounds."""
        samples = [{"ipv4": a, "ipv6": b} for a, b in product(review.live.RESULTS, repeat=2)
                   if (a == "dns_timeout") == (b == "dns_timeout")]
        cases = [([a], False) for a in samples] + [([a, b], True) for a, b in product(samples, repeat=2)]
        for rows, restricted in cases:
            seen = [v for row in rows for v in row.values()]
            code = review._verdict(rows, restricted)
            # A reached server while restricted, or an explicit refusal while open, is always an alarm.
            alarm = any(v in (("tls", "unverified") if restricted else ("denied",)) for v in seen)
            fine = set(seen) == {"denied" if restricted else "tls"}
            if code != (1 if alarm else 0 if fine else 2) or code != review._verdict(rows[::-1], restricted):
                self.fail(f"seed={SEED} rows={rows} restricted={restricted} code={code}")
        good = {"ipv4": "denied", "ipv6": "denied"}
        for rows in ([], [good], [good] * 3, [good, None], [good, {}], [good, {"ipv4": "denied"}],
                     [good, {**good, "x": "denied"}], [good, {**good, "ipv6": "DENIED"}]):
            self.assertEqual(review._verdict(rows, True), 2, rows)


class KnownDefects(Properties):
    """Minimal counterexamples found by the property tests."""

    def log(self, line):
        return risk.inspect_vaccess_logs([self.folder([("a.txt", line.encode() + b"\n")]) / "a.txt"])

    def test_log_line_of_an_http_proxy_connection_is_counted(self):
        # Synthetic HTTP CONNECT records use //host:port instead of tcp:host:port.
        self.assertEqual(self.log("from 127.0.0.1:5 accepted //claude.ai:443 [socks -> direct]")["directHits"], 1)
        self.assertEqual(self.log("accepted //api.claude.ai:443 [http >> proxy]")["proxyHits"], 1)
        for bad in ("unaccepted //claude.ai:443", "accepted //other.invalid/path/claude.ai:443"):
            self.assertEqual(self.log(bad + " [http -> direct]")["claudeMatchedConnections"], 0)

    def test_routing_order_that_sends_claude_direct_is_invalid(self):
        # The first match wins even when all the original rules are still present.
        rules = json.loads((ROOT / "routing-claude-ecosystem.json").read_text(encoding="utf-8-sig"))
        rules.insert(0, {"enabled": True, "outboundTag": "direct", "domain": ["domain:claude.ai"]})
        self.assertFalse(risk.inspect_routing_file(self.folder([("r.json", rules)]) / "r.json")["valid"])

    def test_risk_model_does_not_confirm_what_the_audit_left_open(self):
        # An incomplete login history cannot establish a confirmed conflict.
        report = self.export({"manifest": {"created_at": "2026-12-01T18:00:00Z"},
                              "time_spent": {"reflections": [{"date": "2026-12-02", "seconds": 1}]},
                              "login_history": {"login_events": [event(), "damaged"]}})
        ids = {s["id"] for s in risk.evaluate_risk(export_report=report)["signals"]}
        self.assertEqual(statuses(report)[TZ], "unknown")
        self.assertNotIn("export_timezone_date_split", ids)

    def test_risk_model_sees_three_systems_when_two_have_no_fixed_label(self):
        # Two distinct systems can share one redacted display label.
        report = self.export({"login_history": {"login_events": [
            event(f"2026-11-0{i + 1}T10:00:00Z", system=name) for i, name in enumerate(("Windows", "FreeBSD", "Tizen"))]}})
        ids = {s["id"] for s in risk.evaluate_risk(export_report=report)["signals"]}
        self.assertEqual(statuses(report)[SWITCH], "signal")
        self.assertIn("export_multi_os_short_span", ids)

    def test_unusable_expected_country_is_refused(self):
        folder = self.folder([("env.json", {"clientBoundary": {"data": {"hostEnvironment": {"utcOffsetHours": 8}}}})])
        code, out, err = command(risk.main, ["--env-json", folder / "env.json", "--expected-country", "USA"])
        self.assertEqual((code, out), (1, ""))
        self.assertNotIn("USA", err)

    def offset_mismatch(self, country, hours):
        env = {"clientBoundary": {"data": {"hostEnvironment": {"utcOffsetHours": hours}}}}
        return risk.evaluate_risk(env_report=env, expected_country=country)["featureRow"]["hostTimezoneMismatch"]

    def test_canary_islands_time_is_spanish_time(self):
        self.assertIs(self.offset_mismatch("ES", 0), False)
        self.assertIs(self.offset_mismatch("ES", -1), True)

    def test_azores_time_is_portuguese_time(self):
        self.assertIs(self.offset_mismatch("PT", -1), False)
        self.assertIs(self.offset_mismatch("PT", -2), True)

    def risk_row(self, flag, document):
        path = self.folder([("x.json", document)]) / "x.json"
        code, out, err = command(risk.main, [flag, path, "--expected-country", "US", "--json"])
        self.assertEqual((code, err), (0, ""))
        return strict_json(out)["featureRow"]

    def test_environment_section_of_the_wrong_type_stays_unknown(self):
        row = self.risk_row("--env-json", {"clientBoundary": [1]})
        self.assertIsNone(row["hostNativeFootprintGap"])
        self.assertIsNone(row["hostTimezoneMismatch"])
        self.assertEqual(row["observableRawScore"], 0)

    def test_environment_offset_that_is_not_a_number_is_not_scored(self):
        row = self.risk_row("--env-json", {"clientBoundary": {"data": {"hostEnvironment": {"utcOffsetHours": float("nan")}}}})
        self.assertIsNone(row["hostUtcOffsetHours"])
        self.assertIsNone(row["hostTimezoneMismatch"])
        self.assertEqual(row["observableRawScore"], 0)

    def test_routing_rule_with_a_number_for_a_list_is_invalid_not_a_crash(self):
        row = self.risk_row("--routing-file", [{"enabled": True, "outboundTag": "direct", "ip": 5}])
        self.assertIs(row["routingValid"], False)
        self.assertIn("routing_validation_failed", row["triggeredRuleIds"])

    def test_saved_row_is_not_glued_to_an_unfinished_line(self):
        # An editor may drop the last newline. Then two samples share one line and neither can be read.
        for ending in (b"", b"\n", b"\r", b"\r\n"):
            target = self.folder([("rows.jsonl", b'{"a":1}' + ending)]) / "rows.jsonl"
            risk.append_feature_row_jsonl(target, {"b": 2})
            lines = target.read_text(encoding="utf-8").splitlines()
            self.assertEqual([strict_json(line) for line in lines], [{"a": 1}, {"b": 2}])

    def test_archive_and_extracted_copy_count_conversations_once(self):
        docs = [("conversations.json", [{"uuid": "c"}])]
        folder = self.folder([("conversations.zip", pack(docs)), *docs])
        self.assertEqual(audit.audit_export_paths([folder])["accountBaseline"]["conversationsCount"], 1)

    def test_exact_document_copies_keep_distinct_kinds_shards_and_repeated_rows(self):
        docs = [("conversations.json", [{"uuid": CANARY}] * 2),
                ("users.json", [{"uuid": CANARY}] * 2),
                ("artifacts.json", {"artifacts": [{"type": "code"}] * 2})]
        folder = self.folder([*docs, ("copy.zip", pack(docs)), ("conversations (1).json", [{"uuid": "other"}])])
        report = audit.audit_export_paths([folder])
        baseline = report["accountBaseline"]
        self.assertEqual((baseline["conversationsCount"], baseline["userRecords"], baseline["artifactsCount"]), (3, 2, 2))
        self.assertNotIn(CANARY, repr(report))

    def test_background_share_never_exceeds_the_whole(self):
        report = self.export({"time_spent": {"reflections": [
            {"date": "2026-12-01", "seconds": 1, "unfocused_seconds": 10}]}})
        self.assertLessEqual(report["timeSpentSummary"]["unfocusedRatio"] or 0, 1)
        self.assertIsNone(report["timeSpentSummary"]["unfocusedRatio"])
        self.assertEqual(report["timeSpentSummary"]["daysRecorded"], 0)
        self.assertTrue(any(item["reason"] == "含无效条目" for item in report["notChecked"]))

    def test_mapped_ipv4_is_the_same_address(self):
        # Two notations for the same address must not trigger a switching signal.
        report = self.export({"login_history": {"login_events": [
            event(ip=ip) for ip in ("8.8.4.4", "8.8.4.4", "::ffff:8.8.4.4")]}})
        self.assertEqual(report["loginSummary"]["distinctIpCount"], 1)
        self.assertEqual(report["loginSummary"]["distinctSubnetCount"], 1)
        self.assertEqual(statuses(report)[SWITCH], "no_signal")
        self.assertIsNone(audit._ip_address("::ffff:0.0.0.0"))


if __name__ == "__main__":
    unittest.main()
