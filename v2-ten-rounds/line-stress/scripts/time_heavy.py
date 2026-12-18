import sys, time
sys.path.insert(0, sys.argv[1])
import stress_ledger as s
from pathlib import Path
base = Path(sys.argv[2])
t0 = time.monotonic()
for r in range(50):
    s.heavy_integration_round(base, 99, s.BASE_SEED + r * 7919)
dt = time.monotonic() - t0
print(f"50 heavy rounds in {dt:.3f}s => {dt/50*1000:.1f} ms/round")
print(f"10000 rounds would take ~{dt/50*10000/60:.1f} min")
