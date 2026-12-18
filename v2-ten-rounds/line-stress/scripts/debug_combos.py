import sys
sys.path.insert(0, sys.argv[1])
import stress_ledger as s
bad = []
for state in s.STATES:
    for shape in s.SHAPES:
        for fault in s.FAULT_POINTS:
            for order in s.ORDERINGS:
                c = s.make_case(1, s.BASE_SEED + 1, shape, fault, order, state)
                x = s.Scenario(c)
                r = x.run()
                if r["failures"]:
                    bad.append((state, shape, fault, order, r["failures"]))
print("bad", len(bad))
for item in bad[:20]:
    print(item)
