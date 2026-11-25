GitHub Actions run 45652717879, commit e83b670669873a930881726867898cd693d77e24, on ubuntu-latest (2 vCPU), kind, Kubernetes HPA controller, metrics-server v0.7.2. Output of `e2e/run.sh`; the run is the `e2e` job of `.github/workflows/ci.yaml`.

# e2e: real HPA on kind, default behavior vs the behavior kubectl-hpa-tune recommends

Same load on both, one run after the other (1680 s: bursts of 24 requests/s over a 3 requests/s base, 20 ms CPU per request, pod CPU request = limit = 200m, HPA target 70%, 1-15 replicas). Scale events are changes of the HPA's desiredReplicas sampled every 5 s; the simulator ran on the same demand.

| behavior | real scale events | simulated scale events | SuccessfulRescale events | replica-minutes (real) | replica-minutes (simulated) | requests sent | timed out | failed | p95 latency (ms) |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| default | 12 | 10 | 12 | 117.0 | 101.8 | 20158 | 3667 | 3674 | 2000 |
| tuned | 3 | 3 | 3 | 100.6 | 94.8 | 20180 | 3874 | 3874 | 2000 |

Recommended behavior:

```yaml
behavior:
  scaleUp:
    stabilizationWindowSeconds: 60
    selectPolicy: Max
    policies:
    - type: Percent
      value: 100
      periodSeconds: 15
    - type: Pods
      value: 4
      periodSeconds: 15
  scaleDown:
    stabilizationWindowSeconds: 600
    selectPolicy: Max
    policies:
    - type: Percent
      value: 10
      periodSeconds: 60
```

A first real run found that the simulator rounded the scale-down percent limit up where the controller truncates (a 10% limit at 4 pods blocks scale-down in the simulator and allows one pod in the controller). That is fixed in `internal/sim`; the numbers above are from after the fix.

Limits of this run: one workload, one schedule, one run per behavior; the tuned behavior was chosen on the same demand it was then run on, so this checks the simulator against the controller, not the recommendation against unseen load. Timed-out requests (2 s limit) are mostly the first minutes of each burst while one pod waits for the HPA, in both runs; the two runs ran one after the other, not side by side.
