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

## Status

Phase 1: simulator, tuner, CLI (file and Prometheus), the dataset extract and the
benchmark protocol. The benchmark has not been run, and there is no kind
end-to-end test against a real cluster yet. `--hpa ns/name` is not implemented.

## Limits so far

- The simulator is checked against hand-computed numbers, not against a real controller yet.
- Demand is a series of cores. Replayed history was shaped by the deployment that produced it: when pods were saturated, usage understates demand, so the replay is optimistic about saturated periods.
- Single metric (CPU Utilization), one metric window, a fixed pod start delay, immediate pod deletion, and no node-level effects (no autoscaler lag, no pending pods).
- The history must contain the bursts you care about; a few quiet days say little about a launch day.
- Under-provisioned minutes count any interval where demand exceeds ready capacity, however small the excess.

License: Apache-2.0.
