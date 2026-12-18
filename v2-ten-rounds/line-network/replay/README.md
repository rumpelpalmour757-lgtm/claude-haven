# W25 parallel failure and matched serial success

## First failure sample

Command:

```bash
export PATH=<home>/node-v22.19.0-linux-x64/bin:/usr/local/go/bin:/usr/bin:/bin
bash <home>/v2-ten-rounds/line-network/scripts/run-timeline.sh cond-parallel2 w25 all 1 16384 20
```

Observed one failing subcase in the corrected controlled-parallel run:

- `vless-ws-tls_ready`
- `api.http-503`
- target request count increased during the window, but the counter is shared across parallel cases, so per-case target attribution is not available.

Evidence copied from `rounds/03/runs/cond-parallel2/w25-all-p1-fd16384-cpu20/` into `first-failure-parallel-w25/`.

## Matched success sample

Command:

```bash
export PATH=<home>/node-v22.19.0-linux-x64/bin:/usr/local/go/bin:/usr/bin:/bin
bash <home>/v2-ten-rounds/line-network/scripts/run-timeline.sh timeline-versions w25 all 0 16384 20
```

This serial run passed all 18 delay subcases and recorded 36 target requests. Evidence copied from `rounds/03/runs/timeline-versions/w25-all-p0-fd16384-cpu20/` into `matched-success-serial-w25/`.

## Notes

The first parallel attempt used a parent context that was cancelled before paused parallel subtests resumed. That harness defect was fixed before `cond-parallel2`; the fixed runner uses one context per subtest. The retained failure is from the corrected runner.
