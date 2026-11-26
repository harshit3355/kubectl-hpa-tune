# Held-out runs

Every run of the held-out set, in order. Earlier results are never replaced.

| # | date (IST) | commit | command | why | result |
|---|---|---|---|---|---|
| 1 | 2026-11-26 05:47:37 | `20c3396` (code identical to the freeze commit `014a138`; checked with `git diff --quiet 014a138 -- internal cmd data reports/PROTOCOL.md go.mod go.sum`) | `go run ./cmd/bench -set heldout` (Linux, Go 1.26.7) | the first held-out run after the freeze | `reports/bench-heldout.md`: 722 services; tuned beats default on 363 (50.3%); common practice beats default on 391 (54.2%) |
