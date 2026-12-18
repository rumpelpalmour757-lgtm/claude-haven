import sys
sys.path.insert(0, sys.argv[1])
import stress_ledger as s
c = s.make_case(1, s.BASE_SEED + 1, "stale-write", "pause-after-apply", "fifo", "idle")
x = s.Scenario(c)
r = x.run()
print(r["failures"], c["id"])
for e in x.events:
    print(e)
