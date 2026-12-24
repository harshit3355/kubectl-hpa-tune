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

Write-up on Medium: [31% Fewer HPA Scale Events, and a Fixed Setting Did About as Well](https://medium.com/@harshitnagila555/31-fewer-hpa-scale-events-and-a-fixed-setting-did-about-as-well-7de96bcb80cf)

## Usage

The code is public for reading; for permission to use it, open an issue.

```
go build -o kubectl-hpa-tune .

# CSV rows: unix-seconds,demand-cores
kubectl-hpa-tune --file history.csv --request 0.5 --target 70 --min 1 --max 50

# or from Prometheus (the query must return demand in cores as one series)
kubectl-hpa-tune --prometheus http://prometheus:9090 \
  --query 'sum(rate(container_cpu_usage_seconds_total{namespace="shop",pod=~"web-.*",container!=""}[2m]))' \
  --range 7d --step 1m --request 0.5 --target 70 --min 1 --max 50

# or let it read all of that from the cluster
kubectl-hpa-tune --prometheus http://prometheus:9090 --hpa shop/web
```

`--hpa namespace/name` runs `kubectl get` with your current context. It takes the
target, min and max from the HPA and the CPU request from its Deployment or
StatefulSet, summed the way the HPA controller does (the pod-level request, or
every container and sidecar). It also builds the query, and prints what it used.
Any flag you give wins. It only reads.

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

## Why behavior needs tuning

`spec.behavior` exists because people asked for control over HPA thrash, and the
knobs are still set by guesswork:

- [kubernetes/kubernetes#39090](https://github.com/kubernetes/kubernetes/issues/39090) "HPA should have scale down/up limits" (2016, 37 comments), [#65097](https://github.com/kubernetes/kubernetes/issues/65097) "Possible to limit scale down?" (2018) and [#69428](https://github.com/kubernetes/kubernetes/issues/69428) (2018) are the issues KEP-853 cites as its motivation. `spec.behavior` came out of them.
- [#116984](https://github.com/kubernetes/kubernetes/issues/116984) "Allow custom tolerance levels for horizontal pod autoscalers" (2023, 58 thumbs-up) led to KEP-4951: per-direction `tolerance` in `spec.behavior`, now stable.
- None of these tells you which values suit a given workload. That is the question this tool answers from the workload's own history.

## Benchmark: 1,500 services from the Alibaba trace

**Result:**
- Tuning on a workload's own history cut scale events by 31% against the Kubernetes default on unseen hours.
- A fixed common-practice setting did about as well: 25% fewer events, with far less under-provisioning.
- Per-workload tuning didn't beat a good fixed setting on this trace.

Setup:
- Data: per-minute CPU demand for 1,500 services from Alibaba's public 2022 microservices trace, 39 hours each. The results below were measured on that extract. It isn't stored in this repository; [`data/README.md`](data/README.md) rebuilds it from the trace and gives its checksum.
- Split: services are split by SHA-256 into a design set (778) and a held-out set (722).
- Tuning: each service is tuned on its first 70% of minutes and scored on the last 30%.
- Freeze: the protocol, grid and selection rule were fixed before any run (`reports/PROTOCOL.md`), the code was frozen before the held-out run (`reports/FREEZE.md`), and the held-out set was run once (`reports/RUNS.md`).

Held-out set, pooled over the 722 services' evaluation hours:

| behavior | scale events/hour | under-provisioned minutes | replica-hours |
|---|---:|---:|---:|
| Kubernetes default | 3.431 | 1,401 | 345,970 |
| common practice (scale-down 600 s, 50% per 60 s) | 2.567 (−25.2%) | 1,046 (−25.3%) | 351,805 (+1.7%) |
| tuned per service | 2.378 (−30.7%) | 1,300 (−7.2%) | 350,365 (+1.3%) |

Per service, against the default, on the criteria the tuner selects on:

| | tuned | common practice |
|---|---:|---:|
| better: under-provisioning no higher, replica-hours ≤ 1.10×, strictly fewer events | 363 of 722 (50.3%) | 391 of 722 (54.2%) |
| worse on under-provisioning or cost | 123 of 722 (17.0%) | 38 of 722 (5.3%) |

Tuned beat common practice on 238 services (33.0%) and was worse on 143 (19.8%). The design set gave the same picture (`reports/bench-design.md`):
- tuned better on 53.7%, worse on 12.5%;
- common practice better on 56.8%, worse on 5.3%.

**Why tuning lost.** This is an observation made after the held-out run, not part of the protocol:
- 507 of 722 services were tuned to a scale-up stabilization window of 30 or 60 s.
- Of the 103 services where tuning had more under-provisioning than the default, 99 had such a window.
- A scale-up delay looked free on the tuning hours, but it missed new bursts in the evaluation hours.
- Common practice leaves scale-up at the default.

So tuning scale-down from history held up out of sample; slowing scale-up didn't. A next version would keep scale-up at the default, or require a margin before slowing it, and would need fresh held-out data, since this held-out set has been used.

## Tested in a real cluster

`e2e/run.sh` (the `e2e` CI job) runs the real HPA controller on kind with
metrics-server. One workload (CPU request = limit = 200m, 20 ms of CPU per
request, target 70%, 1-15 replicas) gets the same 28-minute load twice, in
turn: bursts of 24 requests/s every 9 minutes over a 3 requests/s base. The
first HPA has no `spec.behavior`; the second gets the one this tool recommends
for that demand (scale-up window 60 s, scale-down window 600 s, 10% per 60 s).
Recorded e2e run (output in `reports/e2e-ci.md`):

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

Phase 1 is done:
- the simulator, tuner and CLI (file, Prometheus, and `--hpa` to read the settings from a cluster);
- the dataset builder (the extract is rebuilt from the public trace, not stored here);
- the benchmark protocol and its frozen held-out run (above);
- the kind end-to-end test.

CI runs the unit tests, then `cmd/dataset` and `cmd/bench` end to end on a small synthetic trace that the workflow generates, because the real extract isn't in the repository.

## Limits so far

- The simulator is checked against hand-computed numbers and one real-cluster run (above), not against many workloads.
- Demand is a series of cores. Replayed history was shaped by the deployment that produced it: when pods were saturated, usage understates demand, so the replay is optimistic about saturated periods.
- Single metric (CPU Utilization), one metric window, a fixed pod start delay, immediate pod deletion, and no node-level effects (no autoscaler lag, no pending pods).
- The history must contain the bursts you care about; a few quiet days say little about a launch day.
- Under-provisioned minutes count any interval where demand exceeds ready capacity, however small the excess.
- **The benchmark:**
  - It uses one trace: 39 hours of one company's services, at one-minute resolution, so bursts shorter than a minute are invisible to it.
  - The trace's CPU utilisation is max-min normalised by its authors, so container-units are relative, not cores.
  - Every service is simulated with the same request, target and pod start delay.
- **No fallback cases.** The tuner always found a qualifying candidate (0 fallbacks in both sets), so the keep-the-default path is tested only by unit tests.
- **Cost is under-counted.** In the one real-cluster run, real replica-minutes were 6–15% above the simulator's.
- **Tolerance isn't tuned.** Since KEP-4951 (now stable), `spec.behavior` can set a per-direction `tolerance`; the tuner keeps the 10% default.

License: all rights reserved; see [LICENSE](LICENSE). The benchmark extract is derived from the Alibaba trace and isn't distributed here; its source, terms and rebuild steps are in [`data/README.md`](data/README.md).
