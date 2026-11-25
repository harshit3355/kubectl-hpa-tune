# Data

`workloads.csv.gz` (built once the extract finishes) is a compact extract of the
Alibaba microservices trace.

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

The filter, the counts it dropped and the size are listed below once the extract is built.
