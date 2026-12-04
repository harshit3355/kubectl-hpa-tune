# Data

The benchmark reads `data/workloads.csv.gz`: per-minute CPU demand for 1,500 services
(2,340 minutes each), extracted from Alibaba's public microservices trace. The extract
is **not stored in this repository**: the trace is published for research, without a
licence file, so it isn't clear that derived files may be redistributed. Rebuild it
from the public trace with `cmd/dataset` (below). The recorded results in the README
and in `reports/` were measured on that extract.

## Source

- Trace: [alibaba/clusterdata, `cluster-trace-microservices-v2022`](https://github.com/alibaba/clusterdata/tree/master/cluster-trace-microservices-v2022).
- Table: `MSMetricsUpdate_<n>.tar.gz`, per-container CPU and memory utilisation,
  one row per container per 60 s: `timestamp(ms), msname, msinstanceid, nodeid,
  cpu_utilization, memory_utilization`. File `n` holds minutes `[30n, 30n+30)` of
  a 13-day trace; each file is about 375 MB compressed and 1.1 GB of CSV.
- Used: files 0 to 77, the first 39 hours (2,340 one-minute samples per service).
  Only the CPU column is used.
- Terms: the clusterdata repository states no licence file of its own; the trace
  README asks users to cite Luo et al., "The Power of Prediction: Microservice Auto
  Scaling via Workload Learning", SoCC 2022.
- Utilisation values are max-min normalised by the trace authors.

## Rebuild

Download the 78 files (about 29 GB) into `./data/raw`, then build the extract (from
the repository root; `data/raw/` and the extract are git-ignored):

```sh
mkdir -p data/raw
for n in $(seq 0 77); do
  curl -fL -C - -o data/raw/MSMetricsUpdate_$n.tar.gz \
    https://aliopentrace.oss-cn-beijing.aliyuncs.com/v2022MicroservicesTraces/MSMetricsUpdate/MSMetricsUpdate_$n.tar.gz
done
go run ./cmd/dataset -in ./data/raw -out data/workloads.csv.gz
```

The trace's own `fetchData.sh` downloads the same files. Each gzip stream's CRC-32 is
checked while reading, so a corrupt download fails the build.

The extract the recorded runs used:

- `workloads.csv.gz`: 7,603,289 bytes, SHA-256
  `21586a3300bc3ec19cb44b1108df7fe0c22e0290a4656ff2c9a3f7dd5d3b0230`
  (`cd data && sha256sum -c SHA256SUMS`);
- the CSV inside it: 21,617,041 bytes, SHA-256
  `db1539f510fc19a9bbee7222c9b50dfb5c13884f165648d5ace298097cfaedca`
  (`gzip -dc data/workloads.csv.gz | sha256sum`). Compare this one if your Go version
  compresses differently.

Then `go run ./cmd/bench -set design` or `-set heldout` reruns the benchmark
(`reports/PROTOCOL.md`).

## Extract format

One line per service: `service,instances,d0,d1,...` where `instances` is the
median number of containers reporting, and `dN` is the demand in container-units for
minute N (the sum over the service's containers of normalised CPU utilisation, so
one fully busy container is 1.0). Empty means no sample that minute.

## Filter and counts (built 2026-11-26)

Input: 78 files, 1,097,089,889 rows (78 skipped lines, the headers), 2,340 minutes,
28,282 services. Filters run in this order:

| step | rule | dropped | left |
|---|---|---:|---:|
| coverage | a sample in at least 95% of minutes | 278 | 28,004 |
| size | mean demand at least 1 container-unit | 21,269 | 6,735 |
| variation | std/mean at least 0.15 (flat services need no autoscaler) | 1,241 | 5,494 |
| cap | the 1,500 with the lowest SHA-256 of the service id | 3,994 | 1,500 |

The cap keeps an unbiased subset that doesn't depend on file or map order.

## CI

CI has no copy of the trace. It runs `cmd/dataset` and `cmd/bench` end to end on a small
synthetic trace that the workflow generates (`.github/workflows/ci.yaml`), so the data
path is exercised without the real extract.
