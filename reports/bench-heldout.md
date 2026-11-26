# Benchmark: heldout set

Input `data/workloads.csv.gz`, SHA-256 `21586a3300bc3ec19cb44b1108df7fe0c22e0290a4656ff2c9a3f7dd5d3b0230`. 722 services. Protocol: `reports/PROTOCOL.md`.

## Headline (evaluation part, last 30% of each service)

| | services |
|---|---|
| tuned beats default (under-provisioning no higher, replica-hours <= 1.10x, strictly fewer scale events) | 363 of 722 (50.3%) |
| tuned worse than default on under-provisioning or cost | 123 of 722 (17.0%) |
| tuning fell back to the default (no candidate qualified on the tuning part) | 0 of 722 (0.0%) |
| tuned beats common practice | 238 of 722 (33.0%) |
| tuned worse than common practice on under-provisioning or cost | 143 of 722 (19.8%) |
| for reference: common practice beats default | 391 of 722 (54.2%) |
| for reference: common practice worse than default on under-provisioning or cost | 38 of 722 (5.3%) |

## Pooled over services

| method | scale events/hour | under-provisioned min | replica-hours | median events ratio | median under ratio | median replica-hours ratio |
|---|---:|---:|---:|---:|---:|---:|
| default | 3.431 | 1401 | 345970 | 1.000 (n=722) | 1.000 (n=240) | 1.000 (n=722) |
| common practice | 2.567 | 1046 | 351805 | 0.919 (n=722) | 1.000 (n=240) | 1.014 (n=722) |
| tuned | 2.378 | 1300 | 350365 | 0.875 (n=722) | 1.000 (n=240) | 1.009 (n=722) |

Ratios are to the default, over the services where the default's value is above zero (n).

## Most chosen behaviors (services that did not fall back)

| behavior | services |
|---|---:|
| up 60s default / down 900s 10%/60s | 96 |
| up 60s default / down 600s 10%/60s | 69 |
| up 60s default / down 300s 10%/60s | 60 |
| up 60s default / down 900s 25%/60s | 48 |
| up 0s default / down 900s 50%/60s | 43 |
| up 0s default / down 900s 25%/60s | 37 |
| up 60s default / down 0s 10%/60s | 32 |
| up 60s default / down 600s 25%/60s | 27 |
| up 0s default / down 600s 50%/60s | 23 |
| up 60s default / down 120s 10%/60s | 20 |
