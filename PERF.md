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

## Reduce: idle tick and 24h virtual soak (Run 35)

`BenchmarkReduceIdleTick` (pure reducer, idle `Tick{Dt:0}`):

```
go test -bench=BenchmarkReduceIdleTick -benchmem -count=3 ./internal/core/
```

| ns/op (3 runs) | B/op | allocs/op |
|---|---|---|
| 73,010 / 71,940 / 71,690 | 0 | 0 |

`TestReduceTickMedianBudget` measures the median across 1000 timed ticks (gate
< 1 ms). `TestSoak24hVirtualDay` folds one virtual day (172,800 ticks @ 500 ms,
emitted events and journal effects included): **~15.6 ms**, ticks=172800,
journals=451, sleeps=696; all bounded collections remain at their caps (gate
< 2 s).

### C kernel cgo overhead (Run 41)

Drives/attention scalar math now goes through the Tier-C C kernel when cgo is
enabled (pure-Go fallback with `CGO_ENABLED=0`). At these call rates the cgo
bridge costs more than the scalar math itself; recorded honestly:

| Metric | Go kernel before (Run 35) | C kernel via cgo (Run 41) |
|---|---|---|
| `BenchmarkReduceIdleTick` | 71.7–73.0 ns/op, 0 B/op, 0 allocs/op | 282.5 / 288.8 / 349.2 ns/op, 32 B/op, 2 allocs/op |
| `TestSoak24hVirtualDay` (172,800 ticks) | ~15.6 ms | ~62.8 ms |

Both remain far inside the budgets (idle compute median gate <1 ms; soak gate
<2 s). `CGO_ENABLED=0` uses `ckernel_pure.go` (the original Go formulas, same
parity tests). The C kernel is a Tier-C portability/parity core, not a speed
win at per-tick call counts; batching would require a tick-level C entrypoint
(recorded as a future optimization).

### Social channel steady-state tick (Run 42)

The optional social channel adds one `os.ReadDir(world/social/inbox)` per
non-degraded tick only when that directory exists; when absent `Sense` returns
quietly without a read. `TestPerceiveSteadyStateBudgetGate` (200 unchanged inbox
files + empty social channel):

- **Before (Run 35 gate):** p99 ~0.63 ms, worst ~0.63 ms, stalls 0, trips 0.
- **After (Run 42):** p50 0 s, p99 546.5 µs, worst 582.8 µs over 50 ticks,
  stalls 0, budget trips 0 (gate budget 100 ms).

Within run-to-run noise and far inside the tick budget; no regression.

### Persistent memories (Run 43)

No idle-tick hot-path work was added: `State.Memories` is cloned only on
mutating events (COW) and capped at 32 entries; read/list/recall paths stay
outside the tick loop. The existing idle/soak/perceive gates remain unchanged.

## AppendGroup + fsync (Run 35)

`BenchmarkAppendGroupFsync` (one record per fsynced group, temp SSD):

| ns/op (3 runs of 20 appends) | B/op | allocs/op |
|---|---|---|
| 1,552,450 / 2,046,555 / 1,255,670 | ~1,100 | 10 |

**Result:** ~1.26–2.05 ms per durable group append (within the ≤5 ms p50 fsync
ledger after the main-group write; three-sync effect ticks remain unmeasured).

## Cold ingest: regex prefilter before/after (Run 35)

`hashFile` scanned every changed chunk with seven regexes plus an email regex;
ordinary 64 KiB text paid ~7.5 ms and a full 1 MiB file would exceed the 50 ms
`ParseMs` budget. Added cheap byte precondition checks (`AKIA`, `PRIVATE KEY`,
`gh*_`, `sk-`, `=`/`:`, `github_pat_`, `ASIA`, `@`) before running each regex —
the regexes still validate full spans and the 4096-byte chunk overlap is kept.
Run 47 later added six extra secret rules (Slack, JWT, Google API, Stripe,
credentialed DB/broker URL, Bearer token) with their own byte preconditions
(`xox`, `eyJ`, `AIza`, `sk_`, `://`, case-folded `bearer`).

`BenchmarkHashFileCold` (isolated open+SHA-256+scan+sanitize, 64 KiB) and
`BenchmarkSenseColdIngest` (forced mtime bump + full Sense, 64 KiB):

| | ns/op (3 runs) | B/op | allocs/op |
|---|---|---|---|
| **hashFile before** | 7,475,893 / 7,606,108 / 7,652,603 | ~9,188 | 9 |
| **hashFile after** | 508,559 / 491,973 / 464,569 | ~9,152 | 9 |
| **Sense cold before** | 8,353,262 / 8,042,322 / 8,256,908 | ~16–17K | 96 |
| **Sense cold after** | 1,021,342 / 1,046,204 / 1,028,168 | ~16K | 96 |

**Result (Run 35, before cgo/Run 47 detectors):** ~15× faster hash path (~0.47–0.51 ms/64 KiB), Sense cold path
~1.0 ms/64 KiB; `TestSenseColdIngestBudgetGate` (10×64 KiB changed): p50
~9.8 ms, worst ~12.2 ms (budget ≤300 ms). `ParseMs` is now enforced in
`hashFile` (over-budget ingest is confined, quarantined and `Halted{caps}`).
Run 47 re-measured the expanded detectors below.

### Broader secret/PII detectors (Run 47)

The six added detector rules keep byte preconditions, so ordinary text only
pays extra `bytes.Contains` checks. Re-measured after adding them (same
benchmark commands, same host):

| | ns/op (3 runs) | B/op | allocs/op |
|---|---|---|---|
| **hashFile after Run 47** | 1,065,477 / 1,050,344 / 1,157,248 | ~9,822 | 14 |
| **Sense cold after Run 47** | 2,391,414 / 2,410,465 / 2,060,352 | ~17K | 101 |

`TestSenseColdIngestBudgetGate` (3 runs, `ParseMs` isolated to 0): p50
18.9–21.4 ms, worst 23.7–29.0 ms (budget ≤300 ms). The expanded detectors
remain well within the cold budget; the run-to-run variance is dominated by
host/filesystem load rather than the byte preconditions.

Run 56 widened the cross-chunk overlap from 256 to 4096 bytes for long
boundary-spanning tokens and made the Bearer prefilter case-folded:
`TestSenseColdIngestBudgetGate` measured p50 21.8 ms, worst 33.3 ms, still well
inside the ≤100 ms p50 / ≤300 ms worst budget.

### Cold-scan BudgetTrip tier and perf-test isolation (Runs 48/52)

- `Runner.coldScanBudget` (`100 ms`) logs a distinct `BudgetTrip` when a cold
  Sense of inbox+social exceeds the threshold; the trip is prepended to the same
  fsynced tick group and never counted as a stall. No steady-state hot-path cost
  was added (two clock reads around Sensing only).
- `TestPerceiveSteadyStateBudgetGate` compares BudgetTrips against the post-warm
  baseline so a legitimate warm cold scan can log the cold tier while steady
  ticks must add zero trips; both steady-state and cold-ingest perf gates set
  `ParseMs=0` to avoid timing-dependent parse-quarantine flukes under full-suite
  load (`ParseMs` enforcement is covered by `TestSenseParseBudgetQuarantines`).
- Run 49/50/52 changes (no-clobber move helper, in-Tick async cancellation on
  halt, operator-provenance fold checks, tail `-n` cap) are outside the steady
  tick path; the existing idle/steady/perf gates remain unchanged.

## FromLog / corpsecheck (Run 35)

`BenchmarkFromLog` / `BenchmarkEvaluate` on a generated 4000-tick log
(action records every 200 ticks, `Slept` every 900):

| Benchmark | ns/op | B/op | allocs/op |
|---|---|---|---|
| `BenchmarkFromLog` | 23,004 | 5,088 | 51 |
| `BenchmarkEvaluate` | 6,572 | 4,707 | 17 |

### Optional advisory LLM think organ (Run 58)

LLM is off by default and adds no hot-path work when disabled: default `ConfigHash` and legacy
snapshot JSON stay unchanged, and `BenchmarkReduceIdleTick` measured 550-722 ns/op, 32 B/op,
2 allocs/op (cgo default) on this host. Prompt construction happens only on a due quiet tick after the
append/commit, before a goroutine makes the HTTP call off-tick: `BenchmarkBuildPrompt` measured
40.7-43.2 us/op, ~6.2 KB/op, 313 allocs/op (state brief with typical goals/memories). Idle
`TestSenseColdIngestBudgetGate` measured p50 31.8 ms / worst 34.8 ms (gate <=100/<=300 ms).
Runner tests include a fake slow thinker proving Tick does not block and a shutdown test proving
`SettleAsync` cancels a long timeout promptly, and a 50-tick slow-thinker test asserts tick p99 <100ms; no network or timer waits are added to idle ticks.

## Budgets (plan §3B ledger, v1)

| Component | Budget | Current evidence |
|---|---|---|
| tick compute (reduce) | median < 1 ms | ~0.28–0.35 µs/op idle, 2 allocs (cgo default); ~0.07 µs/op, 0 allocs pure Go; median gate in `TestReduceTickMedianBudget` |
| perceive steady-state Sense | ≤ 2 ms | ~0.1–0.2 ms @ 200 files × 16 KiB (bench above) |
| perceive cold scan | ≤100 ms p50 / ≤300 ms p99 | 10×64 KiB changed p50 ~19–22 ms, worst ~24–33 ms after Run 47/56 detectors (gate ≤300 ms); cold Sense >100 ms logs BudgetTrip tier |
| tick wall (steady-state non-effect; effect-tick fsync wall in Known gaps) | p50 < 20 ms | `TestPerceiveSteadyStateBudgetGate` asserts p50 <20 ms plus p99/worst <100 ms (p50 0 s, p99 ~0.6–1.5 ms, worst ~0.6–1.5 ms, stalls 0, steady trips 0) |
| fsync (AppendGroup) | p50 ≤5 ms | ~1.3–2.0 ms mean on temp SSD (bench; p99 not separately sampled) |
| boot replay | < 2 s | gateway <2 s read+verify+decode+fold (~14 ms) at ~4k events; snapshot+tail bounds live boot |

## Perf regression gates (in `go test ./...`)

| Gate | Test | Budget | Measured |
|---|---|---|---|
| steady-state tick (200 unchanged files × 16 KiB) | `TestPerceiveSteadyStateBudgetGate` | p50 <20 ms; p99 **and worst** non-effect tick <100 ms; zero stalls/steady trips | p50 0 s, p99 ~0.6–1.5 ms, worst ~0.6–1.5 ms over 50 ticks |
| cold ingest (10 changed 64 KiB files) | `TestSenseColdIngestBudgetGate` | p50 ≤100 ms; worst ≤300 ms | p50 ~19–22 ms, worst ~24–33 ms |
| boot read+replay (~4k generated events) | `TestReplayBootBudgetGate` | < 2 s (read+verify+decode+fold) | ~14 ms |
| idle Reduce median (1000 ticks) | `TestReduceTickMedianBudget` | < 1 ms | ~0.3 µs/op cgo (2 allocs) / ~0.07 µs pure (0 allocs) |
| 24h virtual soak (172,800 ticks) | `TestSoak24hVirtualDay` | < 2 s, bounded state | ~63 ms cgo / ~15.6 ms pure |
| perceive steady-state Sense | `BenchmarkSenseUnchangedInbox` (benchmark only) | ≤ 2 ms | ~0.1–0.2 ms |
| full hash path / full tick / fsync / FromLog | `BenchmarkHashFileCold`, `BenchmarkReduceIdleTick`, `BenchmarkAppendGroupFsync`, `BenchmarkFromLog`, `BenchmarkEvaluate` | benchmark evidence | table above |

## Known gaps (recorded, not yet done)

- GC pause p99 is not separately measured/gated (low-alloc tick path: 0 allocs
  idle; soak bounded); fsync p99 is not sampled separately from the mean benchmark.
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
  (the p50<20 ms / p99<100 ms gate measures steady-state non-effect ticks; G-006
  records the effect-tick wall here).
- `Seen` LRU re-sight promotion is a linear scan over up to `SeenLRUCap` entries
  (default 256) per novel re-sight — O(cap), bounded and not a hot path; no map index
  is kept.
- `store.Open` / `ReadSequenced` slurp a whole segment into memory (`os.ReadFile`
  plus decoded `[]Sequenced`/`[]core.Event` copies); the snapshot keeps the active
  segment bounded by `snapshot_records`, and `archive_keep` bounds retained
  archives (Run 33), but full-history views (`ReadAllSequenced`) still read every
  retained archive and `LoadWrite` reads the whole active file. Record-by-record
  streaming remains open.
- Stale uncommitted temp files from a hard crash are swept for effect dirs at
  boot (`effect.SweepStaleTemps`, logged to stderr when non-zero); leftover
  `.snapshot-*.tmp`/`.lock-*` temp names in the state dir are not swept (harmless,
  never part of the committed log/snapshot).
