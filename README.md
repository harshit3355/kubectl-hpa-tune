# kubectl-hpa-tune

A kubectl plugin that recommends an HPA `spec.behavior` for one workload: the
scale-up and scale-down stabilization windows and rate policies. It replays the
workload's own CPU-demand history through a simulator of the Kubernetes HPA
controller and trades three things off: scale events per hour (thrash),
minutes when demand exceeds ready capacity (under-provisioning), and
replica-hours (cost).

The simulator models the 15 s sync, the 10% tolerance, the Utilization rule with
unready pods, the 30 s metrics window, pod start delay, the stabilization
windows, and the `Pods` / `Percent` policy limits over `periodSeconds` using the
replica-change history, as the controller does. `selectPolicy` Max, Min and
Disabled are supported.

## Usage

```
go build -o kubectl-hpa-tune .

# CSV rows: unix-seconds,demand-cores
kubectl-hpa-tune --file history.csv --request 0.5 --target 70 --min 1 --max 50

# or from Prometheus (the query must return demand in cores as one series)
kubectl-hpa-tune --prometheus http://prometheus:9090 \
  --query 'sum(rate(container_cpu_usage_seconds_total{namespace="shop",pod=~"web-.*"}[2m]))' \
  --range 7d --step 1m --request 0.5 --target 70 --min 1 --max 50
```

Other flags: `--limit-factor` (a ready pod serves up to request x factor cores,
default 1) and `--pod-start` (seconds to ready, default 30).

Output is a `behavior:` YAML block and a table of the recommendation against the
Kubernetes default. The recommendation is the calmest of 144 candidates that is
no worse than the default on under-provisioned minutes and uses at most 10% more
replica-hours; if none qualifies it keeps the default. The grid and rule are in
`reports/PROTOCOL.md`.

## Prior art

Nothing here replaces these tools; they tune other things.

- [mercari/tortoise](https://github.com/mercari/tortoise) sets HPA bounds and targets and resource requests.
- [flipkart-incubator/ottoscalr](https://github.com/flipkart-incubator/ottoscalr) recommends HPA min, max and utilization threshold.
- [robusta-dev/krr](https://github.com/robusta-dev/krr) recommends CPU and memory requests from Prometheus data.
- [Goldilocks](https://github.com/FairwindsOps/goldilocks) recommends requests and limits through the VPA.

As far as I know none of them recommends `spec.behavior`.

## Tested in a real cluster

`e2e/run.sh` (the `e2e` CI job) runs the real HPA controller on kind with
metrics-server. One workload (CPU request = limit = 200m, 20 ms of CPU per
request, target 70%, 1-15 replicas) gets the same 28-minute load twice, in
turn: bursts of 24 requests/s every 9 minutes over a 3 requests/s base. The
first HPA has no `spec.behavior`; the second gets the one this tool recommends
for that demand (scale-up window 60 s, scale-down window 600 s, 10% per 60 s).
Run 45652717879 (details in `reports/e2e-ci.md`):

| behavior | real scale events | simulated | replica-minutes real / simulated | timed-out requests |
|---|---:|---:|---:|---:|
| default | 12 | 10 | 117.0 / 101.8 | 3667 of 20158 |
| tuned | 3 | 3 | 100.6 / 94.8 | 3874 of 20180 |

The tuned HPA scaled 3 times against 12 for the default, and the simulator
predicted 3 against 10. Replica-minutes were 6% (tuned) and 15% (default) above the
simulator's; I have not isolated the cause. Request timeouts were about the same in both runs: they come from the first
minutes of each burst, before any behavior can help. The first real run
exposed a bug: the controller truncates the scale-down percent limit and the
simulator rounded it up, so a 10% limit blocked scale-down at 4 pods in the
simulator only. It is fixed, with a test. One workload, one schedule, one run
per behavior, and the behavior was tuned on the same demand it was run on:
this checks the simulator against the controller, not the recommendation on
unseen load.

## Status

Phase 1: simulator, tuner, CLI (file and Prometheus), the dataset extract, the
benchmark protocol and the kind end-to-end test. The benchmark has not been run.
`--hpa ns/name` is not implemented.

## Limits so far

- The simulator is checked against hand-computed numbers and one real-cluster run (above), not against many workloads.
- Demand is a series of cores. Replayed history was shaped by the deployment that produced it: when pods were saturated, usage understates demand, so the replay is optimistic about saturated periods.
- Single metric (CPU Utilization), one metric window, a fixed pod start delay, immediate pod deletion, and no node-level effects (no autoscaler lag, no pending pods).
- The history must contain the bursts you care about; a few quiet days say little about a launch day.
- Under-provisioned minutes count any interval where demand exceeds ready capacity, however small the excess.

License: Apache-2.0.
