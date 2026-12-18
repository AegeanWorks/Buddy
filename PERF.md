# PERF — measured budgets & performance change log

Per plan §4: every performance change is logged with before/after measurements
(command, environment, numbers). Budgets are targets; the numbers below are the
evidence.

## Environment

- OS: Windows (amd64), CPU: Intel(R) Core(TM) i5-14400F, Go 1.27.5
- Filesystem: local SSD, temp dir

## Perceive: stat-first scan (the tick hot path)

**Problem.** `perceive.Sense()` (called every 500 ms tick) iterated the whole inbox,
ran `confine` + `hashFile` on EVERY entry and only then checked whether it had
already been seen. With 200 unchanged files that meant reading + SHA-256 of all 200
files every tick — ~176 ms per tick, 30,000 allocs: ~35% of the 500 ms heartbeat at
just 200 files, and proportionally larger on any real inbox (beyond roughly 570
files it exceeds the 500 ms work budget and trips the degradation ladder).
`FilesPerScan` counted *emissions*, so it never bounded the work.

**Change.** Stat-first: remember each file's `(size, mtime)` signature; if unchanged,
skip confine+open+hash entirely. `FilesPerScan` now bounds the number of entries
*examined*. Also: the inbox root is `EvalSymlinks`'d once in `New`, the hash buffer is
reused, and state for files that left the inbox is reaped.

**Benchmark:** `BenchmarkSenseUnchangedInbox` — 200 files × 16 KiB, all unchanged,
`FilesPerScan = 1000`.

```
go test -bench=BenchmarkSenseUnchangedInbox -benchmem -run=^$ -count=3 ./internal/shell/perceive/
```

| | ns/op (3 runs) | B/op | allocs/op |
|---|---|---|---|
| **Before** (6b667d5) | 176,667,300 / 174,800,850 / 176,429,383 | 8,847,938 | 30,429 |
| **After** (this change) | 94,422 / 100,282 / 95,990 | 42,612 | 418 |

**Result:** ~176 ms → ~0.095 ms per Sense (**~1,850×**), ~30,429 → 418 allocs
(**~73×** fewer), 8.8 MB → 42.6 KB per scan. Steady-state perceive is now well inside
the tick budget (was ~35% of the 500 ms heartbeat at 200 files).

## Budgets (plan §3B ledger, v1)

| Component | Budget | Current evidence |
|---|---|---|
| tick compute (reduce) | median < 1 ms | pure in-memory, no I/O (not separately benchmarked) |
| perceive steady-state Sense | ≤ 2 ms | ~0.1–0.2 ms @ 200 files × 16 KiB (bench above) |
| tick wall (incl. fsync only on effect ticks) | p50 < 20 ms | `go test` p95 gate <100 ms steady-state tick (~0.7 ms p95, ~2 ms worst) |
| boot replay | < 2 s | `go test` gate <2 s read+verify+decode+fold (~12 ms) at ~4k events (not near `MaxLogBytes`) |

## Perf regression gates (in `go test ./internal/run`)

| Gate | Test | Budget | Measured |
|---|---|---|---|
| steady-state tick (200 unchanged files × 16 KiB) | `TestPerceiveSteadyStateBudgetGate` | p95 non-effect tick < 100 ms (worst sample logged, not gated) | p95 ~0.7 ms, worst ~2.2 ms over 50 ticks |
| boot read+replay (~4k generated events) | `TestReplayBootBudgetGate` | < 2 s (read+verify+decode+fold) | ~12 ms |
| perceive steady-state Sense | `BenchmarkSenseUnchangedInbox` (benchmark only, not a gate) | ≤ 2 ms | ~0.1–0.2 ms |

## Known gaps (recorded, not yet done)

- No benchmark yet for: full `Reduce` tick in isolation, `store.AppendGroup` + fsync,
  `FromLog`/corpsecheck, and the cold-ingest (changed-file) path. `ParseMs` is declared
  but not enforced.
- `TestReplayBootBudgetGate` times read+verify+decode+fold (not `store.Open`/reconcile),
  and runs on ~4k events, not a log near `MaxLogBytes`.
- Degradation/terminal events add fsyncs outside the effect path; tick-wall wording
  "fsync only on effect ticks" ignores those.
- Event growth: calm runs are ~1 record/tick (`Tick` every 500 ms = 172,800 records/day),
  stimulated runs ~2–4 records/tick; `MaxLogBytes` (64 MiB) is reachable in about a day.
  Rotation (LAB Run 30) now archives the active segment at `snapshot_records`
  (default 200k) or `max_log_bytes` and continues from a checksummed snapshot, so
  the active segment stays bounded and the cap no longer halts a rotation-enabled
  run; with `snapshot_records=0` the old `HaltBudget` behavior remains. Archived
  segments are retained by default; setting `archive_keep` > 0 bounds them (Run 33),
  trading the genesis-rooted full-replay fallback for bounded disk (a corrupt
  snapshot with pruned archives fails closed). Long unattended runs without
  `archive_keep` still grow archived disk usage.
- A capped scan rotates a fair cursor so files past the first batch are eventually
  examined; `os.ReadDir` still reads/sorts the whole directory per scan, and the
  full-listing existence map is O(inbox size) per tick — the cap bounds examination,
  not listing cost.
- A successful effect tick does three sequential `Sync`s (main group, plan, done) plus
  the journal file fsync and a journal-dir fsync; effect-tick wall time is unmeasured
  (the p95<100 ms gate measures fsync-free idle ticks, while the ledger target is
  p50<20 ms).
- `Seen` LRU re-sight promotion is a linear scan over up to `SeenLRUCap` entries
  (default 256) per novel re-sight — O(cap), bounded and not a hot path; no map index
  is kept.
- `store.Open` / `ReadSequenced` slurp a whole segment into memory (`os.ReadFile`
  plus decoded `[]Sequenced`/`[]core.Event` copies); the snapshot keeps the active
  segment bounded by `snapshot_records`, but full-history views (`ReadAllSequenced`)
  still read every archived segment, and `LoadWrite` reads the whole active file.
  Record-by-record streaming and archive pruning remain open.
