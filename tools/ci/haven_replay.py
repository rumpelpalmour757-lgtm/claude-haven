"""Replay synthetic local observations against the recovery policy, one virtual second at a time.

Run python -B tools/ci/haven_replay.py --days 7 --seed 1729 [--events].
No Windows worker, internet probe, UI action, or real-time wait is involved.
Requests are decisions only. An external stall deliberately looks healthy locally.
"""

import argparse
from collections import Counter
from itertools import zip_longest
import json
from pathlib import Path
import random
import sys
from time import perf_counter

if __name__ == "__main__" and not __package__:
    sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from v2rayn_recovery import RecoveryPolicy


SESSION = 2 * 3600
PID = 81


def _window(rng, mode, start):
    """Plan the inputs and the expected event times before any policy decision."""
    normal = {
        "sessionApps": [PID], "sessionCores": [82], "ownedCores": [82],
        "apps": [{"id": PID, "name": "v2rayn"}, {"id": 82, "name": "sing-box"}],
        "cards": [{"id": 1, "kind": "physical", "state": "Up"},
                  {"id": 7, "kind": "tun", "target": True, "state": "Up"}],
        "routes": [{"id": 1, "route": "v4"}, {"id": 7, "route": "lo4"}, {"id": 7, "route": "hi4"}],
        "proxy": "off",
    }
    faults = [
        dict(normal, sessionCores=[], ownedCores=[], apps=normal["apps"][:1]),
        dict(normal, cards=normal["cards"][:1]),
        dict(normal, routes=normal["routes"][:1]),
    ]
    rng.shuffle(faults)
    rows = [("normal", normal)] * SESSION
    fresh, expected = {}, []

    def place(case, at, length, reading):
        rows[at:at + length] = [(case, reading)] * length

    def expect(case, at, *actions):
        for action in actions:
            expected.append({"second": start + at, "case": case, "action": action})

    # Five non-overlapping ten-minute slots, with a healthy baseline between them.
    controls = ["jitter", "intermittent_unknown", "sleep_gap", "recovered_at_confirmation", "external_stall"]
    rng.shuffle(controls)
    for slot, case in enumerate(controls):
        at = slot * 600 + rng.randint(60, 250)
        fault = rng.choice(faults)
        if case == "jitter":
            place(case, at, 1, fault)
        elif case == "intermittent_unknown":
            # Twenty consecutive samples span only nineteen elapsed seconds.
            unknown = rng.choice([dict(normal, routes=None), dict(normal, ownedCores=None),
                                  {"samplingGap": True}, dict(normal, sessionApps=None)])
            place(case, at, 20, fault)
            place(case, at + 20, 1, unknown)
            place(case, at + 21, 20, fault)
        elif case == "sleep_gap":
            gap = rng.randint(15, 180)
            place(case, at, 20, fault)
            place(case, at + 20, gap, None)  # No sample, so time advances without an observation.
            place(case, at + 20 + gap, 20, fault)
        elif case == "recovered_at_confirmation":
            place(case, at, 21, fault)
            fresh[at + 20] = normal
            expect(case, at + 20, "confirm", "cancel")
        else:
            # A stalled website is not observable in a local process/adapter snapshot.
            place(case, at, rng.randint(30, 240), normal)

    # Rotate through zero, one and two eligible restarts per two-hour session.
    if mode:
        at = rng.randint(3300, 5400)
        # A single uninterrupted fault must not retry even after the cooldown.
        place("persistent", at, 400 if mode == 1 else 50, faults[0])
        expect("persistent", at + 20, "confirm", "request")
    if mode == 2:
        # A healthy stretch rearms recovery. The next fault matures before
        # the five-minute cooldown ends and remains present until after it.
        second = at + rng.randint(90, 240)
        place("cooldown", second, at + 360 - second, faults[1])
        expect("cooldown", at + 20 + 300, "confirm", "request")
        # The third eligible fault reaches the cap on the last second.
        place("attempt_limit", SESSION - 21, 21, faults[2])
        expect("attempt_limit", SESSION - 1, "stop")
    return rows, fresh, expected


def _compare(expected, actual):
    """A request must match the planned case and virtual second, not just the count."""
    def requests(events):
        return Counter((e["second"], e["case"]) for e in events if e["action"] == "request")

    wanted, sent = requests(expected), requests(actual)
    first = next(({"expected": a, "actual": b} for a, b in zip_longest(expected, actual) if a != b), None)
    summary = {
        "expected_requests": sum(wanted.values()), "actual_requests": sum(sent.values()),
        "false_restarts": sum((sent - wanted).values()), "missed_recoveries": sum((wanted - sent).values()),
        "sequence_matches": first is None, "first_mismatch": first,
    }
    for prefix, events in (("expected", expected), ("actual", actual)):
        counts = Counter(e["action"] for e in events)
        summary[prefix + "_confirmations"] = counts["confirm"]
        summary[prefix + "_cancellations"] = counts["cancel"]
        summary[prefix + "_stops"] = counts["stop"]
    return summary


def replay(days=7, seed=1729):
    """Return deterministic JSON data. All event offsets count from virtual second zero."""
    if type(days) is not int or days < 1 or type(seed) is not int:
        raise ValueError("days must be a positive integer and seed must be an integer")
    rng = random.Random(seed)
    sessions = days * 86400 // SESSION
    cases, expected, actual = {}, [], []
    observations = sleep_seconds = skipped = 0
    for session in range(sessions):
        start = session * SESSION
        rows, fresh, planned = _window(rng, session % 3, start)
        expected.extend(planned)
        policy = RecoveryPolicy(PID)
        stopped = False
        previous = None
        for offset, (case, reading) in enumerate(rows):
            if case != previous:
                stats = cases.setdefault(case, dict(segments=0, seconds=0, expected_requests=0, actual_requests=0))
                stats["segments"] += 1
                previous = case
            stats["seconds"] += 1
            if reading is None:
                sleep_seconds += 1
                continue
            if stopped:
                # Preserve the planned cases and missing requests on an early stop.
                skipped += 1
                continue
            now = start + offset
            observations += 1
            action = policy.observe(now, reading)
            if action == "wait":
                continue
            if action == "confirm":
                actual.append({"second": now, "case": case, "action": action})
                # A separate snapshot in the same second, without launching a reader.
                action = policy.observe(now, fresh.get(offset, reading), confirmed=True)
                if action == "wait":
                    action = "cancel"
            actual.append({"second": now, "case": case, "action": action})
            if action == "stop":
                stopped = True
    for events, key in ((expected, "expected_requests"), (actual, "actual_requests")):
        for event in events:
            if event["action"] == "request":
                cases[event["case"]][key] += 1
    return {
        "mode": "virtual_policy_only", "seed": seed, "days": days, "simulated_seconds": days * 86400,
        "sessions": sessions, "session_seconds": SESSION, "observations": observations,
        "sleep_seconds": sleep_seconds, "skipped_after_stop": skipped, "cases": cases,
        "expected_events": expected, "actual_events": actual, **_compare(expected, actual),
    }


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--days", type=int, default=7)
    parser.add_argument("--seed", type=lambda value: int(value, 0), default=1729)
    parser.add_argument("--events", action="store_true", help="Include the full expected and actual event sequences")
    args = parser.parse_args(argv)
    if args.days < 1:
        parser.error("--days must be positive")
    started = perf_counter()
    result = replay(args.days, args.seed)
    result["wall_seconds"] = round(perf_counter() - started, 3)
    if not args.events:
        del result["expected_events"], result["actual_events"]
    print(json.dumps(result, indent=2))
    return 0 if result["sequence_matches"] else 1


if __name__ == "__main__":
    raise SystemExit(main())
