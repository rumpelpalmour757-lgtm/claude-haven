"""Implicit invariants of recovery, recorder, monitor, live probe and exit check.

All clocks, queues, sockets and child processes are simulated. HAVEN_TEST_SEED replays
another search. A failing case is shrunk, then printed with its seed. The minimal
regressions also run with the ordinary assertions on every seed.
"""
from contextlib import ExitStack, redirect_stderr, redirect_stdout
from copy import deepcopy
import errno
import io
from itertools import product
import json
from pathlib import Path
from queue import Empty, Queue
import random
import re
import ssl
import subprocess
from threading import Event
from types import SimpleNamespace
import unittest
from unittest.mock import patch

import exit_check as check
import live_network as live
import network_monitor as monitor
from test_recovery_properties import PID, SEED, snapshot
import v2rayn_recovery as rec
import v2rayn_watch as watch


class Clock:
    def __init__(self):
        self.now = 0.0

    def monotonic(self):
        return self.now

    def sleep(self, seconds):
        self.now += seconds


class Timeline:
    """A queue.Queue stand-in fed by a producer that runs on the same virtual clock."""

    def __init__(self, clock, events, wrap, stalls=()):
        self.clock, self.events, self.wrap, self.stalls = clock, list(events), wrap, list(stalls)

    def get(self, block=True, timeout=None):
        now = self.clock.now
        if not self.events or self.events[0][0] > now + (timeout if block else 0):
            self.clock.now += timeout if block else 0
            raise Empty
        event = self.events.pop(0)
        self.clock.now = max(now, event[0]) + (self.stalls.pop(0) if self.stalls else 0)
        return self.wrap(event)

    def get_nowait(self):
        return self.get(block=False)


class Property(unittest.TestCase):
    def falsify(self, trials, generate, violates, keep=0):
        """Search for a list of steps on which violates() returns a reason, then shrink it after 'keep' items."""
        rng = random.Random(f"{SEED}:{self._testMethodName}")  # the same search under every runner

        def reason(case):
            try:
                return violates(case)
            except Exception as error:  # a crash is a counterexample as well
                return f"{type(error).__name__}: {error}"

        for trial in range(trials):
            case = generate(rng)
            if not reason(case):
                continue
            size = len(case)
            while size:
                for i in range(keep, len(case), size):
                    smaller = case[:i] + case[i+size:]
                    if reason(smaller):
                        case = smaller
                        break
                else:
                    size //= 2
            self.fail(f"seed={SEED} trial={trial}: {reason(case)}\nminimal input: {case!r}")


# Readings by meaning. Only the first group proves a loss.
OK = snapshot()
FAULTS = {"core": snapshot(cores=()), "route": snapshot(routes=()), "tunnel": dict(OK, cards=OK["cards"][:1])}
NEUTRAL = {"gap": {"samplingGap": True}, "noRoutes": dict(OK, routes=None), "noApps": dict(OK, sessionApps=None),
           "noOwner": dict(OK, ownedCores=None), "offline": dict(OK, routes=OK["routes"][1:]),
           "half": snapshot(routes=("lo4",)) | {"cards": [OK["cards"][0], dict(OK["cards"][1], state="Unknown")]},
           "proxy": dict(OK, proxy="missing")}
FOREIGN = dict(OK, cards=OK["cards"] + [dict(id=9, kind="tun", state="Up", target=False)])
READINGS = {"ok": OK, "foreign": FOREIGN, "other": dict(OK, sessionApps=[PID+1]), **FAULTS, **NEUTRAL}


def steady(a, b):
    return 0 <= b - a <= 15


def expected_action(log, requests):
    """What RECOVERY.md promises, computed from the whole history instead of from state."""
    now, kind = log[-1]
    if kind == "other":
        return "stop"
    run = len(log)
    while run and log[run-1][1] in FAULTS and (run == len(log) or steady(log[run-1][0], log[run][0])):
        run -= 1
    if run == len(log) or now - log[run][0] < 20:
        return "wait"
    reset = max([i for i, (_, k) in enumerate(log) if k == "foreign"] + [i for i, _ in requests], default=-1)
    healthy = any(all(log[j][1] == "ok" for j in (i, i+1, i+2)) and steady(log[i][0], log[i+1][0])
                  and steady(log[i+1][0], log[i+2][0]) for i in range(reset+1, len(log)-2))
    if not healthy or requests and now - requests[-1][1] < 300:
        return "wait"
    return "stop" if len(requests) == 2 else "confirm"


def outage_steps(rng):
    """Healthy and broken stretches with realistic noise and clock jumps, as (delta, kind)."""
    steps = []
    for _ in range(rng.randint(1, 5)):
        steps += [(rng.choice((4, 4, 4, 15)), "ok")] * rng.choice((2, 3, 3, 4, rng.randint(55, 80)))
        delta, length = rng.choice(((4, 4), (4, 6), (4, 7), (4, 9), (15, 30)))  # 30 outlasts the cooldown
        steps += [(delta, rng.choice(list(FAULTS))) for _ in range(length)]
        for _ in range(rng.choice((0, 0, 1, 2))):
            steps.insert(rng.randrange(len(steps)), (
                rng.choice((0, 4, 15, 15.01, 16, 400, 7000, -0.5, -4, -900)),
                rng.choice(list(FAULTS) + list(NEUTRAL) + ["ok", "foreign"] + ["other"] * (rng.random() < .1))))
    return steps


class PolicyInvariants(Property):
    def test_every_decision_follows_from_the_history(self):
        """29cd9b8, 95d314e, 56578e8: a request needs a baseline, 20 s of unbroken loss, a cooldown and a free attempt."""
        seen = {"request": 0, "stop": 0, "cancelled": 0}

        def violates(steps):
            policy, now, log, requests = rec.RecoveryPolicy(PID), 0, [], []
            for delta, kind in steps:
                confirmed = bool(log) and expected_action(log, requests) == "confirm"
                now += delta
                log.append((now, kind))
                want = expected_action(log, requests)
                if want == "confirm" and confirmed:
                    want = "request"
                seen["cancelled"] += confirmed and want == "wait"
                before = policy.attempts
                got = policy.observe(now, READINGS[kind], confirmed=confirmed)
                if got != want:
                    return f"at {now} after {len(log)} readings: {got}, expected {want}"
                if got == "request":
                    requests.append((len(log)-1, now))
                if policy.attempts - before != (got == "request"):
                    return f"{got} changed the number of used attempts"
                seen[got] = seen.get(got, 0) + 1
                if got == "stop":
                    break

        self.falsify(700, outage_steps, violates)
        self.assertTrue(all(seen.values()), seen)  # the search must reach every branch

    def test_supervisor_never_restarts_on_superseded_evidence(self):
        """29cd9b8 for any stall: everything produced before the request must still show an unbroken loss."""
        sent = []

        def generate(rng):
            steps = [("step", *step) for step in outage_steps(rng) if step[0] >= 0]
            return steps + [("stall", rng.choice((0, 0, 0, 0, 3, 11, 17, 60))) for _ in range(rng.randint(0, 40))] \
                + [("recheck", rng.choice((1, 1, 5, 9, 14, 16, 20)), rng.choice(("route", "core") * 3 + ("ok", "gap", "other")))
                   for _ in range(4)]

        def violates(case):
            clock, events, requests = Clock(), [], []
            at = 0
            for step in case:
                if step[0] == "step":
                    at += step[1]
                    events.append((at, step[2]))
            rechecks = [s[1:] for s in case if s[0] == "recheck"]
            used = []
            stream = Timeline(clock, events, lambda e: ("fast", READINGS[e[1]], e[0]),
                              [s[1] for s in case if s[0] == "stall"])

            def read_fast():
                delay, kind = rechecks.pop(0) if rechecks else (1, "route")
                clock.now += delay
                used.append((kind, delay))
                return READINGS[kind]

            def request(pid, automatic):
                requests.append((clock.now, *used[-1]))
                clock.now += 16
                return True

            worker = SimpleNamespace(start=lambda: None, join=lambda timeout: None, is_alive=lambda: clock.now <= at)
            with patch.object(rec, "Queue", return_value=stream), patch.object(rec, "Thread", return_value=worker), \
                    patch.object(rec, "time", clock), patch.object(rec, "read_fast", read_fast), \
                    patch.object(rec, "verify_request", request), redirect_stdout(io.StringIO()):
                rec.supervise(PID)
            if clock.now > 7200 + 25 + 60 + 7000:
                return "did not end near the two hour limit"
            previous = []
            for when, confirmation, delay in requests:
                log = [e for e in events if e[0] <= when]
                done = [(max(i for i, e in enumerate(log) if e[0] <= r), r) for r in previous]
                # The independent reading is one more piece of evidence, at the time of the request.
                if when >= 7200 or confirmation not in FAULTS or expected_action(log + [(when, confirmation)], done) != "confirm":
                    return f"restart at {when}, last readings {log[-3:]}, confirmation {confirmation}"
                if delay > 15:  # new faults in the backlog must not extend the life of a slow confirmation
                    return f"restart at {when} on a confirmation that took {delay} s"
                previous.append(when)
            sent.extend(requests)

        self.falsify(350, generate, violates)
        self.assertGreater(len(sent), 20)

    def test_bug_a_restart_forgets_the_lost_address_family(self):
        # BUG: after a request (or a passing foreign adapter) the baseline is relearned from scratch, so an
        # IPv6 route that never came back is accepted as normal. RECOVERY.md promises a hint in that case.
        both, only4, lost = snapshot(routes=("v4", "v6")), snapshot(routes=("v4",)), snapshot(routes=())
        policy = rec.RecoveryPolicy(PID)
        for now in (0, 4, 8):
            policy.observe(now, both)
        for now in (12, 16, 20, 24, 28):
            policy.observe(now, lost)
        self.assertEqual(policy.observe(32, lost, confirmed=True), "request")
        for now in (50, 54, 58):
            policy.observe(now, only4)
        self.assertEqual(policy.state(only4), "partial")


class ReadingInvariants(Property):
    def test_damaged_inventory_is_never_health_or_a_provable_loss(self):
        """56578e8, 29cd9b8: one unreadable table, row or ID must block both verdicts, and never crash."""
        junk = (None, 0, -1, True, 1.5, "7", "", [], {}, [None], {"id": 7})

        def violates(edits):
            data = deepcopy(READINGS[edits[0]])
            for table, place, value in edits[1:]:
                rows, value = data[table], deepcopy(value)
                if not isinstance(rows, list) or not rows or place is None:
                    data[table] = {"bad": 1} if isinstance(value, list) else value
                elif place == "foreign":  # a well-formed ID that no other table knows
                    rows[0] = dict(rows[0], id=9999) if table == "apps" else 9999
                elif place == "row" or not isinstance(rows[0], dict):
                    rows[0] = [] if type(value) is int and value > 0 else value
                    if value == {"id": 7} and table == "apps":
                        rows[0] = {}
                else:
                    rows[0]["id"] = value
            before = deepcopy(data)
            state = rec.classify(data, last_tun_id=7)
            if data != before:
                return "the reading was modified"
            if state not in rec.STATUS or len(edits) > 1 and (state == "ready" or state in rec.RECOVERABLE):
                return f"classified as {state}"

        def generate(rng):
            tables = ("cards", "routes", "apps", "sessionApps", "sessionCores", "ownedCores")
            start = [rng.choice(("ok", "route", "tunnel"))]
            if rng.random() < .1:
                return start + [(rng.choice(tables[2:]), "foreign", 1)]
            return start + [
                (rng.choice(tables), rng.choice((None, "row", "id")), rng.choice(junk)) for _ in range(rng.randint(0, 3))]

        self.falsify(2500, generate, violates, keep=1)

    def test_stream_keeps_order_producer_time_and_the_end_signal(self):
        """29cd9b8: reading late must not move, drop or merge a reading."""
        def violates(ops):
            clock = Clock()
            clock.now = 100.0
            waiting = []
            with patch.object(rec, "time", clock), patch.object(rec, "Thread", return_value=SimpleNamespace()):
                stream = rec._FastStream()
                for op, value in ops:
                    if op == "put":
                        stream.put(("fast", value))
                        waiting.append((clock.now, value or {}))
                    elif op == "wait":
                        clock.now += value
                    elif op == "pending":
                        got = list(stream.pending())
                        if got != waiting:
                            return f"{got} instead of {waiting}"
                        waiting = []
                    elif waiting:
                        data = stream()
                        if (stream.received_at, data) != waiting.pop(0):
                            return f"wrong reading or time {stream.received_at}"
                    else:
                        # Nothing arrived for 25 s: a live worker is a gap, a dead one is the end.
                        stream.worker.is_alive = lambda: value
                        with patch.object(stream.queue, "get", side_effect=Empty):
                            if stream() != ({"samplingGap": True} if value else {}):
                                return "silence misread"

        def generate(rng):
            return [(op, {"put": rng.choice((None, {"n": rng.random()})), "wait": rng.choice((1, 30)),
                          "pending": 0, "get": rng.random() < .5}[op])
                    for op in rng.choices(("put", "wait", "get", "pending"), (4, 2, 2, 1), k=30)]

        self.falsify(150, generate, violates)

    def test_controller_output_is_a_closed_list_and_block_counts_are_told(self):
        """65a7c27: whatever PowerShell prints, only fixed words leave, and both guards are named correctly."""
        words = ["cleared", "requested", "changed", "hidden", "toggle", "owner", "unsupported", "unavailable"]

        def violates(case):
            for raw, dns, kill in case:
                reply = SimpleNamespace(stdout=raw)
                with patch.object(rec, "sys", SimpleNamespace(platform="win32")), \
                        patch.object(rec.storage, "_trusted_windows_system_root", return_value="C:\\Windows"), \
                        patch.object(rec.storage, "windows_powershell", return_value="powershell"), \
                        patch.object(rec.subprocess, "CREATE_NO_WINDOW", 0, create=True), \
                        patch.object(rec.subprocess, "run", return_value=reply):
                    result = rec._powershell("")
                    notice = rec.guard_notice()
                if dns is None:
                    if result not in words or "secret" in notice or "没读到" not in notice:
                        return f"{result!r} / {notice}"
                elif (("断网开关正开着" in notice) != (kill > 0) or ("DNS 防护正开着" in notice) != (dns > 0)
                      or ("没有在起作用" in notice) != (not dns and not kill) or (rec.UNLOCK in notice) != bool(dns or kill)
                      or kill and f"{kill} 条" not in notice or dns and f"{dns} 条" not in notice):
                    return notice

        def generate(rng):
            case = []
            for _ in range(8):
                if rng.random() < .5:
                    dns, kill = (rng.choice((0, 0, 1, 9, rng.randint(0, 99999))) for _ in "ab")
                    case.append((f"guard {dns} {kill}{rng.choice(('', chr(10), chr(13)+chr(10)))}".encode(), dns, kill))
                else:
                    text = rng.choice(words + ["guard 1", "guard -1 2", "guard 1 2 secret", "guard 1 1\nsecret",
                                               "secret", "", "guard 1e3 2", "GUARD 1 2", "guard 1 100000"])
                    case.append((text.encode() + rng.choice((b"", b"\xff", b" secret\r\n")), None, None))
            return case

        self.falsify(60, generate, violates)

    def test_no_powershell_method_call_contains_a_bare_format_list(self):
        """a98907c: in .Method('..' -f a, b) the comma splits the arguments, so -f sees only the first value."""
        sources = {"reload": rec._RELOAD, "flush": rec._FLUSH, "guard": rec._GUARD, "fast": watch.FAST, "slow": watch.SLOW}
        sources.update((p.name, p.read_text(encoding="utf-8-sig")) for p in Path(rec.__file__).parent.glob("*.ps1"))
        bare = re.compile(r"(?:\.|::)\w+\(\s*(?:'[^'\n]*'|\"[^\"\n]*\")\s+-f\s+[^()\n]*,")
        self.assertTrue(bare.search("[Console]::Out.WriteLine('guard {0} {1}' -f $dns, ($on.Count - $dns))"))
        self.assertEqual([name for name, text in sources.items() if bare.search(text)], [])


class WorkerInvariants(Property):
    def test_rebuild_budget_and_exactly_one_end_signal(self):
        """56578e8: at most 2 rebuilds in a row and 3 per minute, each announced, then one final None."""
        def violates(lives):
            clock, sent, started, left, stopped = Clock(), [], [], list(lives), Event()

            def stream(*_):
                length, sampled = left.pop(0) if left else (0, True)
                started.append(sampled)
                clock.now += length
                if not left:
                    stopped.set()
                return sampled

            outbox = SimpleNamespace(put=lambda item: sent.append((clock.now, item[1])))
            with patch.object(watch, "time", clock), patch.object(watch, "_sample_stream", stream), \
                    patch.object(stopped, "wait", side_effect=clock.sleep), \
                    patch.object(watch.config_snapshot, "_trusted_windows_system_root", return_value=r"C:\Windows"):
                watch.start_worker("", "fast", outbox, stopped, 4)
            gaps = [t for t, value in sent if value == {"samplingGap": True}]
            ended = [t for t, value in sent if value is None]
            if len(started) != len(gaps) + 1 or len(sent) != len(gaps) + len(ended):
                return f"{len(started)} starts, announced as {sent}"
            if any(sum(t <= u < t + 60 for u in gaps) > 3 for t in gaps):
                return f"more than three rebuilds in a minute at {gaps}"
            hopeless = [i for i in range(2, len(started)) if not started[i] and not started[i-1]]
            if hopeless and hopeless[0] != len(started) - 1:
                return "went on after two useless rebuilds"
            if ended:
                full = sum(ended[0] - t < 60 for t in gaps) == 3
                if len(ended) > 1 or stopped.is_set() or sent[-1][1] is not None or not (hopeless or full):
                    return f"gave up early or twice: {sent}"
            elif not stopped.is_set():
                return "ended without telling anyone"

        def generate(rng):
            return [(rng.choice((0, 1, 5, 19, 30, 59, 61, 400)), rng.random() < .6) for _ in range(rng.randint(0, 12))]

        self.falsify(1200, generate, violates)

    def test_only_complete_records_pass_and_the_child_is_always_reaped(self):
        """56578e8: the first broken line ends the stream; everything before it is delivered in order."""
        good = [b'{"n":1}\r\n', b'{}\n', '{"状态":null}\r\n'.encode()]
        bad = [b"[]\n", b"null\n", b"7\n", b"\r\n", b"WARNING\r\n", b'{"n":1\r\n', b'{"n":"\xff"}\n', b'{"n":1}{}\n']

        def violates(case):
            lines, actions = [line for line in case if line != "stuck"], []
            stopped, out = Event(), Queue()
            asked = []

            def timeout(timeout):
                actions.append("wait")
                if "stuck" in case and "kill" not in actions:
                    raise subprocess.TimeoutExpired("x", timeout)

            child = SimpleNamespace(
                stdin=SimpleNamespace(write=asked.append, flush=lambda: None, close=lambda: actions.append("close")),
                stdout=io.BytesIO(b"".join(lines)), wait=timeout, kill=lambda: actions.append("kill"))
            with patch.object(watch.subprocess, "Popen", return_value=child), \
                    patch.object(stopped, "wait", return_value=False):
                sampled = watch._sample_stream("x", None, "", "fast", out, stopped, 4)
            want = []
            for line in lines:
                if line in bad:
                    break
                want.append(json.loads(line))
            if [data for _, data in out.queue] != want or sampled != bool(want):
                return f"delivered {list(out.queue)}"
            if len(asked) != len(want) + 1:
                return f"{len(asked)} requests for {len(want)} records"
            if actions[:2] != ["close", "wait"] or ("kill" in actions) != ("stuck" in case) or not child.stdout.closed:
                return f"child left behind: {actions}"

        def generate(rng):
            return rng.choices(good, k=rng.randint(0, 5)) + rng.sample(bad, rng.randint(0, 2)) + rng.choices(good) \
                + ["stuck"] * (rng.random() < .3)

        self.falsify(150, generate, violates)


PROXY_TEXT = {"off": "未开手动代理", "listening": "本机端口有监听", "missing": "本机端口未见监听"}


def record(events, *, stall=None, mark_at=10**9, duration=300):
    """Run the real recorder on (time, kind, proxy | 'gap' | None) events. Returns (time, text) lines."""
    clock, stop, stalls = Clock(), Event(), [stall] if stall else []

    class Report(io.StringIO):
        def write(self, text):
            if stalls and stalls[0][0] in text:
                clock.now += stalls.pop()[1]  # a console that is being selected blocks its writer
            return super().write(text)

    def value(event):
        when, kind, what = event
        data = {"dns": 1, "kill": len(what or ""), "events": 0} if kind == "slow" else dict(OK, proxy=what)
        return kind, (None if what is None else {"samplingGap": True} if what == "gap" else data), when

    report = Report()
    with patch.object(watch, "time", clock), redirect_stdout(io.StringIO()):
        watch.capture(report, Timeline(clock, events, value), SimpleNamespace(is_set=lambda: clock.now >= mark_at),
                      stop, duration=duration)
    lines = [re.fullmatch(r"\+(\d+\.\d)秒  (.*)", line).groups() for line in report.getvalue().splitlines()]
    return [(float(t), text) for t, text in lines], stop.is_set()


class RecorderInvariants(Property):
    def test_the_log_always_reflects_the_last_reading_and_every_silence(self):
        """56578e8, 01ab44c: replaying the report gives the sampled state back, and no silence goes unmentioned."""
        def violates(steps):
            events, now, mark = [], 0, 10**9
            for delta, kind, what in steps:
                now += delta
                if kind == "mark":
                    mark = min(mark, now)
                elif (kind, None) not in [e[1:] for e in events]:  # None is always a worker's last word
                    events.append((now, kind, what))
            lines, stopped = record(events, mark_at=mark)
            end, last = lines[-1]
            if not stopped or last != "记录结束。":
                return "the recorder did not stop its workers"
            lost = [t for t, kind, what in events if kind == "fast" and what is None]
            if abs(end - min([300, mark + 20] + lost)) > .6:  # only losing the main source may end it early
                return f"ran until {end}"
            for source, limit, title in (("fast", 6, "网卡与进程"), ("slow", 28, "规则与事件")):
                quiet, before = 0, ""
                for t, what in [(t, what) for t, kind, what in events if kind == source and t < end - .3]:
                    said = [text for when, text in lines if quiet + .1 < when <= t + .3]
                    silence = any(title + "采样间隔过长" in text for text in said)
                    if (t - quiet > limit + .6 and not silence and before not in ("gap", None)
                            or t - quiet < limit - .1 and silence):
                        return f"{source}: silence of {t-quiet} s before {t}: {said}"
                    wanted = {"gap": title + "采样中断", None: title + "读取中断"}.get(what) or (
                        PROXY_TEXT[what] if source == "fast" else f"严格断网 {len(what)}")
                    status = [(when, text) for when, text in lines if when <= t + .06 and (
                        title in text or ("系统代理" if source == "fast" else "严格断网") in text)]
                    # Repeated once a minute, and in full right after the user marks a fault.
                    since = t - .06 if quiet < mark < t - .3 else t - 60.1
                    if not status or wanted not in status[-1][1] or status[-1][0] < since:
                        return f"reading {what} at {t} is not what the log says: {status[-1:]}"
                    quiet, before = t, what

        def generate(rng):
            rare = rng.choice(([], [], [("fast", None)], [("mark", None)]))
            steady_run = [(5, "fast", "off"), (.3, "slow", "a")] * rng.choice((0, 0, 15))
            return steady_run + [(rng.choice((.3, 1, 1, 1, 4, 5.8, 7, 30, 70)),) + rng.choice(
                [("fast", "off"), ("fast", "listening"), ("fast", "missing")] * 4 + [("fast", "gap")] * 2
                + [("slow", "a"), ("slow", "bb"), ("slow", "gap"), ("slow", None)] + rare)
                for _ in range(rng.randint(1, 25))]

        self.falsify(350, generate, violates)

    def test_bug_a_stalled_console_is_reported_as_missing_samples(self):
        # BUG: readings are stamped and checked for silence when consumed, not when produced. Selecting text
        # in the console blocks print(). Samples kept arriving every second, yet the report says that this
        # period cannot be judged, and dates the loss at 5 s to second 40. 29cd9b8 fixed this in recovery only.
        events = [(t, "fast", "off" if t < 5 else "missing") for t in range(1, 60)]
        lines, _ = record(events, stall=("未开手动代理", 39), duration=60)
        self.assertEqual([line for line in lines if "间隔过长，这段时间无法判断" in line[1] and "网卡" in line[1]], [])
        self.assertEqual([t for t, line in lines if PROXY_TEXT["missing"] in line], [5.0])

    def test_aliases_are_stable_and_nothing_private_is_printed(self):
        """One adapter keeps one alias across tables and time, two never share one, unknown text never shows."""
        def violates(rows):
            redactor, alias = watch.Redactor(), {}
            for number, secret, state in rows:
                data = {"cards": [dict(id=number, kind=secret, state=state)], "routes": [dict(id=number, route="v4")],
                        "apps": [dict(id=secret, name=secret)], "proxy": secret}
                text = redactor.format("fast", data)
                if "private" in text or str(number) in text and number > 99999:
                    return text
                labels = set(re.findall(r"#(\d+|\?) (?:已连|断开|\?|IPv4默认)", text))
                valid = type(number) is int and 0 < number < 2**32
                if len(labels) != 1 or (labels == {"?"}) == valid:
                    return f"{number}: {labels}"
                if valid and alias.setdefault(number, labels) != labels:
                    return f"alias of {number} changed"
            if len({min(v) for v in alias.values()}) != len(alias):
                return f"shared alias {alias}"

        def generate(rng):
            pool = [rng.randint(100000, 2**32-1) for _ in range(4)] + [0, -1, True, None, "private-7", 2**32, 1.5]
            return [(rng.choice(pool), f"private-{rng.random()}", rng.choice(("Up", "Down", "private"))) for _ in range(12)]

        self.falsify(150, generate, violates)


class MonitorWorld:
    """Virtual computer. Each local or network operation consumes one (seconds, suspend, code) step."""

    def __init__(self, steps, cancel_at=10**9, tunnel=b"tunnel"):
        self.now, self.wall, self.drift, self.cancel_at = 0.0, 1.7e9, 0.0, cancel_at
        self.steps, self.trace, self.tunnel = list(steps), [], tunnel

    def step(self, name):
        start = self.now
        seconds, suspend, code = self.steps.pop(0) if self.steps else (.05, 0, 0)
        self.now += seconds
        self.wall += seconds + suspend
        self.drift += suspend
        self.trace.append([name, start, self.now, code])
        if code == 10:
            raise KeyboardInterrupt
        return code

    def sleep(self, seconds):
        self.now += seconds
        self.wall += seconds

    def token(self):
        return {7: b"other", 8: None}.get(self.step("token"), self.tunnel)

    def resolve(self):
        return {9: {"dns_timeout": True}, 8: {}, 7: {"ipv4": "a"}}.get(self.step("resolve"), {"ipv4": "a", "ipv6": "b"})

    def connect(self, _):
        code = self.step("connect")
        return live.RESULTS[code-4] if 5 <= code <= 8 else "tls"

    def collect(self, seconds):
        with ExitStack() as stack:
            for name, value in dict(
                    monotonic=lambda: self.now, wall_now=lambda: self.wall, sleep=self.sleep,
                    observe_wifi=lambda: {5: None, 6: "w2"}.get(self.step("wifi"), "w1"),
                    observe_tunnel_token=self.token,
                    windows_tunnel_unchanged=lambda _: self.step("check") < 5).items():
                stack.enter_context(patch.object(monitor, name, value))
            stack.enter_context(patch.object(live, "_resolve", self.resolve))
            stack.enter_context(patch.object(live, "_connect", self.connect))
            return monitor.collect(seconds, on_sample=lambda _: self.step("callback"),
                                   cancelled=lambda: self.now >= self.cancel_at)


class MonitorInvariants(Property):
    def test_complete_needs_an_unbroken_unchanged_run(self):
        """7220e23, 01ab44c: no suspend, skipped round, adapter change or cancel may end as complete."""
        ends, interim = {}, [0]

        def violates(case):
            (seconds, cancel_at, tunnel), steps = case[0], case[1:]
            world = MonitorWorld(steps, cancel_at, tunnel)
            raw = world.collect(seconds)
            ends[raw["end"]] = ends.get(raw["end"], 0) + 1
            io_steps = [t for t in world.trace if t[0] != "callback"]
            if any(start >= min(seconds, cancel_at) for _, start, _, _ in io_steps):
                return "an operation was started after the deadline or a cancel"
            rounds = [start for name, start, _, _ in world.trace if name == "wifi"]
            if any(b - a < 3 - 1e-6 for a, b in zip(rounds, rounds[1:])):
                return f"burst of rounds at {rounds}"
            if bool(raw["samples"] or "partial" in raw) != monitor.measured(raw):
                return f"own validation rejects {raw}"
            tls = sum(t[0] == "connect" and not 5 <= t[3] <= 8 for t in world.trace)
            shown = sum(v == "tls" for row in monitor.samples(raw) for v in row.values())
            if shown > tls or shown < tls - (raw["end"] != "complete"):
                return f"{tls} connections, {shown} reported"
            if any(v not in live.RESULTS for row in raw["samples"] for v in row.values()):
                return "unknown outcome"
            status = monitor.evaluate(json.loads(json.dumps(raw)))[0]
            clean = raw["end"] == "complete" and len(raw["samples"]) >= 3
            if (status == "pass") != (clean and all(set(r.values()) == {"tls"} for r in raw["samples"])):
                return f"{status} for {raw}"
            tokens = [(t[1], {7: 7, 8: None}.get(t[3], tunnel)) for t in world.trace if t[0] == "token"]
            changed = [t for t, token in tokens if token != tokens[0][1]]
            if changed and any(t[0] in ("resolve", "connect") and t[1] > changed[0] for t in world.trace):
                return "a request was sent on a changed path"
            if raw["end"] != "complete":
                interim[0] += world.trace[-1][0] == "check" and 5 <= world.trace[-1][3] < 10
                return None
            if tokens[0][1] is None:
                return "complete without ever reading the adapters"
            if changed or any(t[3] == 10 or t[0] == "check" and t[3] >= 5 for t in world.trace):
                return "complete although the tunnel changed or the run was interrupted"
            if max(t[2] for t in world.trace if t[0] == "token") > seconds:
                return "complete although the last look at the adapters ended after the deadline"
            if suspended(world, steps):
                return "complete across a suspend"
            ends_of_round = [max(t[2] for t in world.trace if t[0] == "token" and a <= t[1] < b)
                             for a, b in zip(rounds, rounds[1:] + [10**9])]
            due = [max(a + 3, e) for a, e in zip(rounds, ends_of_round)]
            if any(b - a >= 3 for a, b in zip(due, rounds[1:])) or due[-1] < seconds - 3:
                return f"complete with a missing round, rounds {rounds}"

        def suspended(world, steps):
            total = 0
            for (name, *_), (_, suspend, _) in zip(world.trace, steps):
                total += suspend
                # A suspend during the last quiet moments hides no round that was still due.
                if total > 3.05 and name in ("wifi", "resolve", "connect"):
                    return True
            return False

        def generate(rng):
            weird = rng.choice((0, .03, .1))
            back = rng.random() < .3  # backwards steps alone are harmless; mixed with a suspend see below
            return [(rng.randint(10, 60), rng.choice((10**9,) * 4 + (rng.uniform(0, 40),)),
                     rng.choice((b"tunnel", b"", b"", None)))] + [
                (rng.choice((.05, .05, .2, .5, 2.9)) if rng.random() > weird else rng.choice((3.1, 4, 9)),
                 0 if rng.random() > weird else rng.choice((-1, -3600)) if back else rng.choice((1, 2.9, 3.1, 3600)),
                 rng.randint(0, 4) if rng.random() > weird else rng.randint(5, 10)) for _ in range(rng.choice((20, 120, 400)))]

        self.falsify(700, generate, violates, keep=1)
        self.assertGreater(interim[0], 0)  # a change seen between two rounds must occur
        self.assertEqual(set(ends), {"complete", "incomplete", "cancelled"})

    def test_bug_a_clock_set_back_hides_a_later_suspend(self):
        # BUG: drift is measured only against the first reading. A clock correction of -60 s in round one
        # leaves 60 s of suspend undetected for the rest of the run, which then ends as complete and passes.
        world = MonitorWorld([(.05, 0, 0)] * 2 + [(.05, -60, 0)] + [(.05, 0, 0)] * 7 + [(.05, 60, 0)])
        raw = world.collect(30)
        self.assertEqual(world.drift, 0)
        self.assertEqual(raw["end"], "incomplete")
        # Backward corrections alone must not turn a clean run into a failure.
        for correction in (5, 60, 600):
            for jump in (0, 1, 2, 4, correction):
                with self.subTest(correction=correction, jump=jump):
                    steps = [(.05, -correction, 0), (.05, 0, 0), (.05, jump, 0)]
                    raw = MonitorWorld(steps).collect(30)
                    self.assertEqual(raw["end"], "incomplete" if jump >= 3 else "complete")

    def test_altered_records_never_pass_or_echo_their_content(self):
        """A saved record is untrusted: one foreign value anywhere means no result at all."""
        def violates(case):
            raw = {"schema": 1, "end": "incomplete", "samples": [dict(ipv4="tls", ipv6="tls") for _ in range(4)],
                   "wifiSeen": 3, "wifiChanges": 1, "partial": {"ipv4": "tls"}}
            for where, value in case:
                spot, key = raw, where[-1]
                for part in where[:-1]:
                    spot = spot[part]
                spot[key] = value
            if monitor.samples(raw) or monitor.baseline(raw) or monitor.measured(raw):
                return f"accepted {raw}"
            status, text = monitor.evaluate(raw)
            if status != "unknown" or "private" in text or monitor.reason(raw) != "insufficient":
                return f"{status} {text}"

        def generate(rng):
            value = rng.choice(("private", None, True, 1.0, -1, 10**9, [], {}, ["tls"], "TLS", float("nan")))
            where = rng.choice((("schema",), ("end",), ("samples", rng.randrange(4)), ("samples", rng.randrange(4), "ipv6"),
                                ("samples", 0, "private"), ("wifiSeen",), ("wifiChanges",), ("partial",),
                                ("partial", "ipv4"), ("partial", "ipv6"), ("private",)))
            return [(where, value)]

        self.falsify(600, generate, violates, keep=1)

    def test_a_saved_session_may_not_contradict_its_own_first_sample(self):
        """A missing copy is restored from the first round. Any other copy, or a drill next to it, is a conflict."""
        for row in product(("tls", "denied", "timeout", "no_address"), repeat=2):
            first = dict(zip(live.FAMILIES, row))
            report = {"networkMonitor": {"schema": 1, "end": "incomplete", "samples": [first], "wifiSeen": 0, "wifiChanges": 0}}
            copy = monitor.live_observations(report)
            self.assertEqual(copy, {"schema": 1, "baseline": first})
            self.assertFalse(monitor.conflicts(report) or monitor.conflicts(dict(report, liveNetwork=copy)))
            for change in ({"wifi": {}}, {"disconnect": None}, {"schema": True}, {"schema": 2}, {"baseline": None},
                           {"baseline": dict(first, ipv6="unverified")}):
                self.assertTrue(monitor.conflicts(dict(report, liveNetwork=copy | change)), (first, change))
            self.assertTrue(monitor.conflicts(dict(report, liveNetwork=None)))

    def test_a_gap_is_claimed_only_after_the_same_family_worked(self):
        """Order matters: denied after tls in one family is a gap, anything else is at most unknown."""
        def violates(rows):
            raw = {"schema": 1, "end": "complete", "samples": [dict(zip(live.FAMILIES, r)) for r in rows],
                   "wifiSeen": 0, "wifiChanges": 0}
            blocked = any(re.search("tls.*denied", " ".join(column)) for column in zip(*rows))
            all_good = len(rows) > 2 and all(v == "tls" for r in rows for v in r)
            want = "gap" if blocked else "pass" if all_good else "unknown"
            if monitor.evaluate(raw)[0] != want:
                return f"{monitor.evaluate(raw)}, expected {want}"

        codes = ("tls",) * 9 + tuple(live.RESULTS[1:-1])
        self.falsify(1500, lambda rng: [rng.choices(codes, k=2) for _ in range(rng.randint(1, 6))], violates, keep=1)


def connect(stage, error, alert=False):
    """Run the real probe against a socket that fails with error at the given stage."""
    def fail(name):
        if stage == name:
            raise error

    class Sock(SimpleNamespace):
        __enter__ = lambda self: self
        __exit__ = lambda self, *_: False

    sock = Sock(settimeout=lambda _: None, connect=lambda _: fail("tcp"))
    context = SimpleNamespace(load_default_certs=lambda: fail("setup"),
                              wrap_socket=lambda *_, **__: fail("tls") or Sock())
    with patch.object(live.socket, "socket", lambda *_: fail("create") or sock), \
            patch.object(live.ssl, "SSLContext", lambda _: context):
        return live._connect("1.1.1.1", alert_on_tls_error=alert)


class LiveInvariants(Property):
    def test_every_system_error_is_classified_by_stage(self):
        """56578e8: 'denied' needs a local refusal of TCP itself, 'unverified' a bad certificate or an alert."""
        codes = sorted(errno.errorcode) + [10013, 10060]
        tls_errors = (ssl.SSLError, ssl.SSLEOFError, ssl.SSLZeroReturnError, ssl.SSLWantReadError, ssl.SSLSyscallError)

        def violates(case):
            for stage, code, alert in case:
                error = code("x") if isinstance(code, type) else OSError(code, "x")
                refused = not isinstance(code, type) and code in (errno.EACCES, errno.EPERM)
                want = ("denied" if stage == "tcp" and refused
                        else "unverified" if (stage == "tls" and alert) or isinstance(error, ssl.SSLCertVerificationError)
                        else "timeout" if isinstance(error, TimeoutError) else "unavailable")
                got = connect(stage, error, alert)
                if got != want:
                    return f"{got}, expected {want}"

        def generate(rng):
            stage = rng.choice(("create", "setup", "tcp", "tls"))
            pool = tls_errors + (ssl.SSLCertVerificationError,) if stage == "tls" and rng.random() < .5 else codes
            return [(stage, rng.choice(pool), rng.random() < .5)]

        self.falsify(1500, generate, violates)
        self.assertEqual(connect(None, None), "tls")

    def test_bug_restricted_probe_loses_the_tcp_warning_on_reset_or_timeout(self):
        # BUG: the alert covers only ssl.SSLError. A reset or a timeout during the handshake also follows a
        # successful TCP connect, but is reported as 'unavailable' or 'timeout'. account_review then says
        # "to be verified" instead of "TCP may have been established, stop using this account".
        errors = ConnectionResetError(errno.ECONNRESET, "x"), TimeoutError("x")
        self.assertEqual([connect("tls", error, alert=True) for error in errors], ["unverified"] * 2)

    def test_lookup_result_holds_at_most_one_public_address_per_family(self):
        """The child's output is untrusted: keep the first public address, drop everything else."""
        public = ["1.1.1.1", "93.184.216.34", "2606:4700::1", "2a00:1450::1"]
        other = ["10.0.0.1", "127.0.0.1", "192.168.1.1", "169.254.1.1", "198.18.0.9", "100.64.0.1", "224.0.0.1",
                 "240.0.0.1", "0.0.0.0", "::1", "fe80::1", "fc00::1", "ff02::1", "::ffff:8.8.8.8", "1.1.1.1%x",
                 "2606:4700::1%3", "1.1.1", "", "private", None, 1, True, [], {}, 16843009]

        def violates(values):
            with patch.object(live.subprocess, "run", return_value=SimpleNamespace(stdout=json.dumps(values).encode())):
                got = live._resolve()
            want = {}
            for value in values:
                if value in public:
                    want.setdefault("ipv6" if ":" in value else "ipv4", value)
            return None if got == want else f"{got}, expected {want}"

        self.falsify(400, lambda rng: [rng.choice(rng.choice((public, other))) for _ in range(rng.randint(0, 8))], violates)

    def test_saved_drills_are_judged_per_family(self):
        """A family that did not work before proves nothing later, and a pass needs every attempt of both families."""
        seen = set()

        def violates(case):
            (changed, restored), before, after, *attempts = case
            named = lambda row: dict(zip(live.FAMILIES, row))
            raw = {"schema": 1, "wifi": {"changed": changed, "before": named(before), "after": named(after)},
                   "disconnect": {"connected": True, "down": changed, "before": named(before), "after": named(after),
                                  "attempts": [named(row) for row in attempts], "restored": restored}}
            kept = {now for was, now in zip(before, after) if was == "tls"}
            wifi = "unknown" if not changed else "pass" if kept == {"tls"} else "gap" if "denied" in kept else "unknown"
            usable = changed and "tls" in before and len(attempts) == 2
            tried = {code for row in attempts for code in row}
            cut = ("unknown" if not usable else "gap" if "tls" in tried else
                   "pass" if restored and {*before, *after} == {"tls"} and tried == {"denied"} else "unknown")
            got = live.evaluate(raw)
            seen.update((("wifi", wifi), ("disconnect", cut)))
            if (got["live_wifi"][0], got["live_disconnect"][0]) != (wifi, cut):
                return f"{got}, expected {wifi} and {cut}"

        def generate(rng):
            def row(*usual):
                return [rng.choice(usual * 6 + tuple(live.RESULTS[:-1])) for _ in live.FAMILIES]
            return [(rng.random() < .9, rng.random() < .8), row("tls"), row("tls", "tls", "denied")] + [
                row("denied") for _ in range(rng.choice((0, 1, 2, 2, 2, 2, 3)))]

        self.falsify(1500, generate, violates, keep=3)
        self.assertEqual(len(seen), 6, seen)

    def test_drills_query_dns_only_behind_the_tunnel_and_pass_only_on_proof(self):
        """The human may answer wrongly or do something else: the claims must match what really happened."""
        verdicts = set()

        def violates(answers):
            world = SimpleNamespace(queries=[])
            guarded = len(answers) % 2 == 0

            def ask(_):
                go, world.up, world.wifi, world.flip = world.steps.pop(0) if world.steps else (True, True, world.wifi, 0)
                world.phases.append([])
                return go

            def attempt(address, **_):
                outcome = "tls" if world.up or not guarded else "denied"
                world.phases[-1].append(world.up)
                world.flip -= 1
                world.up ^= world.flip == 0  # the tunnel may come or go by itself after any attempt
                return outcome

            for drill in ("disconnect", "both"):
                world.up, world.wifi, world.steps, world.phases = True, "private-a", list(answers), []
                with patch.object(live, "observe_tunnel", lambda: world.up), patch.object(live, "observe_wifi", lambda: world.wifi), \
                        patch.object(live, "_resolve", lambda: world.queries.append(world.up) or {"ipv4": "private-4", "ipv6": "private-6"}), \
                        patch.object(live, "_connect", attempt), redirect_stderr(io.StringIO()):
                    raw = live.collect(drill, ask)
                if not all(world.queries):
                    return "a DNS query left while the tunnel was down"
                if "private" in json.dumps(raw):
                    return "an address or a network name was kept"
                results = live.evaluate(raw)
                status = results["live_disconnect"][0]
                if drill == "both" and results["live_wifi"][0] != "pass" and raw["disconnect"]:
                    return "the disconnect drill followed a failed Wi-Fi drill"
                verdicts.add(status)
                # Only the disconnected phase makes four attempts. All of them must really have been without a tunnel.
                offline = [phase for phase in world.phases if len(phase) == 4]
                if status != "unknown" and (guarded != (status == "pass") or len(offline) != 1 or any(offline[0])
                                            or status == "pass" and not world.up):
                    return f"{status}, guarded={guarded}, tunnel at each attempt: {world.phases}, in the end: {world.up}"

        def generate(rng):
            return [(rng.random() < .9, rng.random() < .5, rng.choice(("private-a", "private-b", None)), rng.choice((0, 0, 1, 2, 3, 4)))
                    for _ in range(rng.randint(0, 6))]

        self.falsify(500, generate, violates)
        self.assertEqual(verdicts, {"pass", "gap", "unknown"})


class ExitInvariants(Property):
    KINDS = ("tunnel", "direct", "other", "blocked", "none", "unknown")

    def test_every_possible_evidence_gets_an_honest_verdict(self):
        """All 864 combinations: a direct path is always bad, good needs a tunnel and an answer."""
        for v4, v6, up, reply, changed in product(self.KINDS, self.KINDS, (True, False, None),
                                                  ("answered", "silent", "blocked", None), (True, False)):
            seen = dict(ipv4=v4, ipv6=v6, tunnelUp=up, reply=reply, changed=changed)
            with self.subTest(seen):
                level, title, text = check.judge(seen)
                self.assertTrue(title and text)
                kinds = {v4, v6}
                self.assertEqual(level == "good", not changed and reply == "answered" and "tunnel" in kinds
                                 and v4 != "blocked" and kinds <= {"tunnel", "none", "blocked"})
                if changed:
                    self.assertEqual(level, "warn")
                elif "direct" in kinds:
                    self.assertEqual((level, "真实 IP" in text or "直接从网线" in text), ("bad", True))
                elif level == "bad":
                    self.assertEqual((reply, "tunnel" in kinds), ("silent", True))
                self.assertFalse("IPv4 和 IPv6 都走" in text and kinds != {"tunnel"})
                self.assertFalse("没有 IPv6 出口" in text and v6 != "none" or "没有 IPv4 出口" in text and v4 != "none")

    def test_half_covered_address_space_and_unasked_servers_never_look_good(self):
        """From single routes to the verdict: every half counts, and DNS questions leave through the tunnel only."""
        levels = set()
        halves = [(name, i) for name in check.DESTINATIONS for i in (0, 1)]

        def violates(case):
            routes, servers = dict(zip([check.DESTINATIONS[name][i] for name, i in halves], case[0])), case[1:]
            routes.update((f"10.0.0.{i}", kind) for i, (kind, _) in enumerate(servers))
            asked = []

            def ask(server):
                asked.append(server)
                return servers[int(server[-1])][1]

            with patch.object(check, "path", routes.get), patch.object(check, "_refused", lambda _: False), \
                    patch.object(check, "_ask", ask), \
                    patch.object(check, "_servers", lambda: [f"10.0.0.{i}" for i in range(len(servers))]), \
                    patch.object(check.link, "observe_tunnel", lambda: "tunnel" in case[0]):
                level, title, _ = check.judge(check.collect())
            levels.add(level)
            replies = [servers[int(server[-1])][1] for server in asked]
            if any(routes[server] != "tunnel" for server in asked) or len(asked) > 2 or "answered" in replies[:-1]:
                return f"asked {asked}"
            v4, v6 = set(case[0][:2]), set(case[0][2:])
            if (v4 | v6) & {"direct"}:
                return None if level == "bad" else f"a direct half is called {title}"
            covered = [v == {"tunnel"} for v in (v4, v6)]
            harmless = [v <= {"tunnel", "blocked", "none"} and v != {"tunnel", "none"} for v in (v4, v6)]
            if level == "good" and not (any(covered) and all(harmless) and "blocked" not in v4 and "answered" in replies):
                return f"{title} for {case}"
            if all(covered) and "answered" in replies and level != "good":
                return f"{title} although everything works"

        def generate(rng):
            kinds = ("tunnel",) * 14 + self.KINDS
            v4, v6 = [rng.choice(kinds) for _ in "ab"], [rng.choice(kinds + ("none",) * 9) for _ in "ab"]
            return [v4 + v6] + [(rng.choice(("tunnel", "tunnel", "direct")), rng.choice(("answered", "silent", "blocked")))
                                for _ in range(rng.randint(0, 3))]

        self.falsify(1500, generate, violates, keep=1)
        self.assertEqual(levels, {"good", "warn", "bad"})

    def test_route_errors_are_told_apart_for_every_code(self):
        """Windows reports its own code next to a mapped errno: the more specific one wins."""
        none = {"ENETUNREACH", "EHOSTUNREACH", "EADDRNOTAVAIL", "EAFNOSUPPORT"}
        cases = [(code, None, "none" if name in none else "blocked" if name in ("EACCES", "EPERM") else "unknown")
                 for code, name in errno.errorcode.items() if not name.startswith("WSA") and code < 10000]
        cases += [(errno.EACCES, code, "none") for code in (10047, 10049, 10051, 10065)] + [(errno.EACCES, 10013, "blocked")]
        for code, winerror, want in cases:
            error = OSError(code, "x")
            if winerror:
                error = type("WinError", (OSError,), {"errno": code, "winerror": winerror})()
            with self.subTest(code=code, winerror=winerror), patch.object(check.socket.socket, "connect", side_effect=error):
                self.assertEqual(check.path("1.1.1.1"), want)

    def test_only_a_matching_reply_counts_as_an_answer(self):
        """Any datagram or error: 'answered' needs our number and the reply bit, 'blocked' a local refusal."""
        def violates(script):
            sent, left = [], list(script)

            class Sock:
                __enter__ = lambda self: self
                __exit__ = lambda self, *_: False
                settimeout = connect = lambda self, _: None

                def act(self, stage):
                    if left and left[0][0] == stage:
                        raise left.pop(0)[1]

                def send(self, question):
                    sent.append(question)
                    self.act("send")

                def recv(self, _):
                    self.act("recv")
                    if not left:
                        raise TimeoutError
                    _, flip, flags, size = left.pop(0)
                    return (bytes([sent[-1][0] ^ flip]) + sent[-1][1:2] + bytes([flags]) + sent[-1][3:])[:size]

            with patch.object(check.socket, "socket", lambda *_: Sock()):
                got = check._ask("192.0.2.1")
            want = "silent"
            for step in script[:check.TRIES]:
                if step[0] in ("send", "recv"):
                    if step[1].errno in (errno.EACCES, errno.EPERM):
                        want = "blocked"
                        break
                elif not step[1] and step[2] & 128 and step[3] >= 12:
                    want = "answered"
                    break
            if got != want or len(sent) > check.TRIES:
                return f"{got}, expected {want} after {len(sent)} questions"

        def generate(rng):
            return [rng.choice((
                ("reply", rng.choice((0, 0, 1, 128)), rng.choice((1, 0x80, 0x81, 0x85)), rng.choice((0, 1, 11, 12, 30, 99))),
                (rng.choice(("send", "recv")), OSError(rng.choice((errno.EACCES, errno.EPERM, errno.ECONNREFUSED, errno.ENOBUFS)), "x"))))
                for _ in range(rng.randint(0, 3))]

        self.falsify(600, generate, violates)

    def test_only_usable_configured_servers_are_ever_asked(self):
        """A damaged resolv.conf gives fewer servers, never a crash, a duplicate or a local address."""
        good = ["192.168.1.1", "8.8.8.8", "198.18.0.2", "10.0.0.53"]
        bad = ["127.0.0.53", "0.0.0.0", "::1", "fe80::1%eth0", "8.8.8", "256.1.1.1", "8.8.8.8#53", "private", "\x00"]

        def violates(lines):
            text = "\n".join(lines)
            with patch.object(check.os, "name", "posix"), patch("builtins.open", lambda *_, **__: io.StringIO(text)):
                got = check._servers()
            named = [words[1] for words in map(str.split, lines) if len(words) > 1 and words[0] == "nameserver"]
            want = list(dict.fromkeys(name for name in named if name in good))
            return None if got == want else f"{got}, expected {want}"

        def generate(rng):
            return [rng.choice(("nameserver ", " nameserver\t", "nameserver ", "#nameserver ", "search ", "nameservers "))
                    + rng.choice(rng.choice((good, bad))) for _ in range(rng.randint(0, 9))]

        self.falsify(300, generate, violates)

    def test_damaged_route_output_is_unknown_never_direct_or_tunnel(self):
        """The adapter is named only when the system names exactly one."""
        known = {"tun0": "tunnel", "utun3": "tunnel", "eth0": "direct", "wlan0": "direct", "docker0": "other"}

        def violates(rows):
            links = json.dumps([{"ifname": name} for name in known]).encode()
            replies = iter((json.dumps(rows).encode() if rows is not None else None, links))
            names = {row["dev"] for row in rows or () if isinstance(row, dict) and isinstance(row.get("dev"), str)}
            whole = all(isinstance(row, dict) and "dev" in row for row in rows or ())
            try:
                with patch.object(check.platform, "system", lambda: "Linux"), \
                        patch.object(check.link, "_read", lambda *_: next(replies)):
                    got = check._unix_kind("1.1.1.1")
            except (AttributeError, KeyError, OSError, TypeError, ValueError):  # path() turns these into unknown
                got = "unknown"
            want = known[min(names)] if whole and len(names) == 1 else "unknown"
            return None if got == want else f"{got}, expected {want}"

        def generate(rng):
            return [rng.choice([{"dev": name} for name in known] * 3 + [{}, [], None, 7, "eth0", {"type": "blackhole"}])
                    for _ in range(rng.randint(0, 3))]

        self.falsify(500, generate, violates)

    def test_bug_a_tunnel_that_comes_up_during_the_check_is_called_broken(self):
        # BUG: the second look at the paths is skipped when the first one saw no tunnel. If the proxy connects in
        # between, the user is told to switch TUN off and on again, instead of "the network changed, try again".
        up = []
        with patch.object(check, "path", lambda a: "none" if ":" in a else "tunnel" if up else "direct"), \
                patch.object(check, "_refused", lambda _: False), patch.object(check, "_servers", lambda: []), \
                patch.object(check.link, "observe_tunnel", lambda: up.append(1) or True):
            self.assertEqual(check.judge(check.collect())[1], "检查途中网络变了")

    def test_rechecking_local_routes_does_not_repeat_network_probes(self):
        for up in (True, False, None):
            for blocked in (True, False):
                with self.subTest(up=up, blocked=blocked), patch.object(check, "path", return_value="direct"), \
                        patch.object(check, "_refused", return_value=blocked) as probe, \
                        patch.object(check.link, "observe_tunnel", return_value=up), \
                        patch.object(check, "_ask", side_effect=AssertionError):
                    seen = check.collect()
                    self.assertFalse(seen["changed"])
                    self.assertEqual(seen["ipv4"], "blocked" if blocked else "direct")
                    self.assertEqual(probe.call_count, len(check.DESTINATIONS))


if __name__ == "__main__":
    unittest.main()
