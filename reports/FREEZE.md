# Freeze

Frozen on 2026-11-26 at commit `014a1384e7e3df22406d3d3cfe67f1db35ded166`, before the
first held-out run.

That commit contains everything `reports/PROTOCOL.md` says is fixed:
- the simulator (`internal/sim`);
- the grid and selection rule (`internal/tune`);
- the split and per-service setup (`cmd/bench`);
- the extract filters (`cmd/dataset`);
- the data (`data/workloads.csv.gz`, SHA-256 `21586a33…0230`);
- the protocol itself.

The design set of the real extract was run once at this commit
(`reports/bench-design.md`). Nothing was changed after looking at it, although on the
design set the fixed common-practice setting did as well as tuning (see the README).

Commits after this one only add reports. If any of the files above change, the change
and the reason are logged in `reports/RUNS.md`.
