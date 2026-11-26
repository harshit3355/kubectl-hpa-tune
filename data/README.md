# Data

`workloads.csv.gz` (7,603,289 bytes, 1,500 services × 2,340 minutes) is a compact
extract of the Alibaba microservices trace.

## Source

- Repository: https://github.com/alibaba/clusterdata, directory `cluster-trace-microservices-v2022`.
- Table: `MSMetricsUpdate_<n>.tar.gz`, per-container CPU and memory utilisation,
  one row per container per 60 s: `timestamp(ms), msname, msinstanceid, nodeid,
  cpu_utilization, memory_utilization`. File `n` holds minutes `[30n, 30n+30)` of
  a 13-day trace; each file is about 375 MB compressed and 1.1 GB of CSV.
- Used: files 0 to 77, the first 39 hours (2,340 one-minute samples per service).
  Only the CPU column is used. Files were fetched from
  `https://aliopentrace.oss-cn-beijing.aliyuncs.com/v2022MicroservicesTraces/MSMetricsUpdate/`
  into `./data/raw` (not committed, about 29 GB).
- Licence: the clusterdata repository states no licence file of its own; the trace
  README asks users to cite Luo et al., "The Power of Prediction: Microservice Auto
  Scaling via Workload Learning", SoCC 2022. Only a derived aggregate is built from it.
- Utilisation values are max-min normalised by the trace authors.

## Extract format

One line per service: `service,instances,d0,d1,...` where `instances` is the
median number of containers reporting, and `dN` is the demand in container-units for
minute N (the sum over the service's containers of normalised CPU utilisation, so
one fully busy container is 1.0). Empty means no sample that minute.

## Rebuild

```
go run ./cmd/dataset -in ./data/raw -out data/workloads.csv.gz
cd data && sha256sum workloads.csv.gz README.md > SHA256SUMS
```

## Filter and counts (built 2026-11-26)

Input: 78 files, 1,097,089,889 rows (78 skipped lines, the headers), 2,340 minutes,
28,282 services. Filters run in this order:

| step | rule | dropped | left |
|---|---|---:|---:|
| coverage | a sample in at least 95% of minutes | 278 | 28,004 |
| size | mean demand at least 1 container-unit | 21,269 | 6,735 |
| variation | std/mean at least 0.15 (flat services need no autoscaler) | 1,241 | 5,494 |
| cap | the 1,500 with the lowest SHA-256 of the service id | 3,994 | 1,500 |

The cap keeps an unbiased subset that doesn't depend on file or map order. Each gzip
stream's CRC-32 is checked while reading, so a corrupt download fails the build.
`SHA256SUMS` covers this file and the extract.
