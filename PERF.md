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
files every tick — ~176 ms per tick, 30,000 allocs: it blew the 500 ms heartbeat on its
own and tripped the stall detector. `FilesPerScan` counted *emissions*, so it never
bounded the work.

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
the tick budget (was 350× the 500 ms heartbeat).

## Budgets (plan §3B ledger, v1)

| Component | Budget | Current evidence |
|---|---|---|
| tick compute (reduce) | median < 1 ms | pure in-memory, no I/O (not separately benchmarked) |
| perceive steady-state Sense | ≤ 2 ms | ~0.095 ms @ 200 files × 16 KiB (bench above) |
| tick wall (incl. fsync only on effect ticks) | p50 < 20 ms | not gated in CI yet |
| boot replay | < 2 s | not gated in CI yet |

## Known gaps (recorded, not yet done)

- No CI perf regression gate yet (a committed baseline + threshold).
- No benchmark yet for: full `Reduce` tick, `store.AppendGroup` + fsync, boot replay
  from a large log, `FromLog`/corpsecheck.
- The log grows ~2–4 records/tick (~50–140 MB/day at 500 ms) → hits `MaxLogBytes`
  (64 MiB) in about a day; needs compaction/checkpoint (B-tier).
