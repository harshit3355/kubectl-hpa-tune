# Benchmark: design set

Input `data/workloads.csv.gz`, SHA-256 `21586a3300bc3ec19cb44b1108df7fe0c22e0290a4656ff2c9a3f7dd5d3b0230`. 778 services. Protocol: `reports/PROTOCOL.md`.

## Headline (evaluation part, last 30% of each service)

| | services |
|---|---|
| tuned beats default (under-provisioning no higher, replica-hours <= 1.10x, strictly fewer scale events) | 418 of 778 (53.7%) |
| tuned worse than default on under-provisioning or cost | 97 of 778 (12.5%) |
| tuning fell back to the default (no candidate qualified on the tuning part) | 0 of 778 (0.0%) |
| tuned beats common practice | 278 of 778 (35.7%) |
| tuned worse than common practice on under-provisioning or cost | 144 of 778 (18.5%) |
| for reference: common practice beats default | 442 of 778 (56.8%) |
| for reference: common practice worse than default on under-provisioning or cost | 41 of 778 (5.3%) |

## Pooled over services

| method | scale events/hour | under-provisioned min | replica-hours | median events ratio | median under ratio | median replica-hours ratio |
|---|---:|---:|---:|---:|---:|---:|
| default | 3.398 | 1730 | 314107 | 1.000 (n=778) | 1.000 (n=276) | 1.000 (n=778) |
| common practice | 2.523 | 1142 | 319459 | 0.891 (n=778) | 1.000 (n=276) | 1.014 (n=778) |
| tuned | 2.473 | 1603 | 317150 | 0.857 (n=778) | 1.000 (n=276) | 1.007 (n=778) |

Ratios are to the default, over the services where the default's value is above zero (n).

## Most chosen behaviors (services that did not fall back)

| behavior | services |
|---|---:|
| up 60s default / down 900s 10%/60s | 94 |
| up 60s default / down 600s 10%/60s | 65 |
| up 60s default / down 900s 25%/60s | 62 |
| up 60s default / down 300s 10%/60s | 50 |
| up 0s default / down 900s 25%/60s | 48 |
| up 0s default / down 900s 50%/60s | 39 |
| up 0s default / down 600s 50%/60s | 28 |
| up 0s default / down 900s 10%/60s | 28 |
| up 60s default / down 0s 10%/60s | 26 |
| up 60s default / down 600s 25%/60s | 23 |
