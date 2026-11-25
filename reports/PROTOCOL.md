# Benchmark protocol

Written before any benchmark run. Phase 1 contains no benchmark results.

## Question

Does tuning `spec.behavior` on a workload's own earlier history give a calmer HPA
(fewer scale events per hour) than the Kubernetes default on the same workload's
later history, without more under-provisioning and without much more cost?

## Data

`data/workloads.csv.gz`, built by `cmd/dataset` from the Alibaba
cluster-trace-microservices-v2022 `MSMetricsUpdate` files (see `data/README.md`).
Per service, per minute: demand in container-units (the sum of the normalised
CPU utilisation of the service's instances; one fully busy container is 1.0).
N samples per service (N is fixed by the extract). Minutes with no sample
repeat the previous value (the first ones take the first sample).

## Split

1. Services. Compute SHA-256 of the service id (the UTF-8 string, e.g. `MS_123`).
   First byte even: **design** set. First byte odd: **held-out** set.
2. Within each service, in time order. Minutes `[0, floor(0.7 N))` are the
   **tuning** part. Minutes `[floor(0.7 N), N)` are the **evaluation** part.
   The fractions are 0.7 and 0.3 of N, rounded down for the cut, and are not changed.

## Per-service setup (same for every method)

- request 0.5 container-units per pod, target 70% Utilization, limit factor 1,
  pod start delay 30 s, sync 15 s, tolerance 10%, metrics window 30 s.
- minReplicas 1. maxReplicas = max(10, ceil(2 x peak tuning demand / (0.5 x 0.7))).
  The peak comes from the tuning part only.
- Each run starts with enough ready pods for its first sample and an empty
  stabilization history.

## Methods

- **default**: the Kubernetes default behavior (scaleUp window 0, Percent 100 per 15 s
  and Pods 4 per 15 s, selectPolicy Max; scaleDown window 300 s, Percent 100 per 15 s).
- **common practice**: scaleUp as default; scaleDown window 600 s, Percent 50 per 60 s.
- **tuned**: the grid below, scored on the tuning part, applied to the evaluation part.
  - scaleDown window in {0, 60, 120, 300, 600, 900} s
  - scaleDown Percent policy in {10, 25, 50, 100} per 60 s
  - scaleUp window in {0, 30, 60} s
  - scaleUp policies in {Percent 100/15 s + Pods 4/15 s, Percent 200/15 s + Pods 8/15 s}

  144 candidates. Selection rule (fixed now): among candidates whose
  under-provisioned minutes are at most the default's and whose replica-hours
  are at most 1.10 x the default's (both measured on the tuning part), pick the
  one with the fewest scale events per hour; ties go to fewer replica-hours,
  then to grid order. If none qualifies, recommend the default.

## Metrics

Measured on the evaluation part, per service and pooled over services:

- scale events per hour
- under-provisioned minutes (demand above ready capacity)
- replica-hours (pod-seconds from creation to deletion)

Pooled means total events over total hours, total under-provisioned minutes and
total replica-hours across services, plus the median over services of each
method's ratio to the default. Report design and held-out separately.

**Headline**: the share of held-out services where the tuned choice beats the
default on its own criteria in the evaluation part, meaning under-provisioned
minutes no higher, replica-hours at most 1.10 x the default's, and strictly fewer
scale events per hour. Report next to it the share where tuned is worse than the
default on under-provisioning or cost (the criteria it was chosen on), the share
where tuning fell back to the default, and the same three shares against the
common-practice baseline.

## Freeze before held-out

The design set may be run any number of times while building. Before the first
held-out run, the commit that contains the simulator, grid, selection rule,
per-service setup, filters and this protocol is recorded in
`reports/FREEZE.md` (commit SHA and date). The held-out set is run from that commit.
Nothing in those files changes after the freeze without a new disclosure entry.

## Disclosure of reruns

Every held-out run is logged in `reports/RUNS.md`: date, commit SHA, command,
and why it was run. A rerun after a change (bug fix, new setting) is reported
beside the earlier result, never in place of it, with the reason. Results are
reported whichever way they come out, including no improvement.
