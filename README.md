# Buddy

A small autonomous software organism in Go. It wakes, knows itself, notices novel
items in its world, journals what it noticed and why, tires, sleeps, and wakes on a
schedule — and it survives restart by replaying its own event log to an identical state.

Buddy is the v1 (Tier A) of the Living Agent design in
[../../scratch/plan.md](../../scratch/plan.md): pure reducer core, append-only
hash-chained log, shell-owned effects, sandboxed world.

## Build & test

Go 1.27+ (see `go.mod`). If `go` is not on PATH on Windows:

```
$env:PATH = "$env:LOCALAPPDATA\Programs\go\bin;$env:PATH"
```

```
go build ./...
go test ./...
```

## Try it

```
go build -o buddy.exe ./cmd/buddy

buddy.exe init  -dir state -world world
echo "hello" > world\inbox\hello.txt
buddy.exe run   -dir state -world world -interval 500ms -ticks 50
buddy.exe status -dir state -world world
```

`world\journal\` will contain entries like:

```
2026-12-14T09:44:16Z | noticed 9f675a796225 | felt energy=0.00 curiosity=0.00 | chose noticed | because novel item
```

Idle with an empty inbox long enough and it self-initiates:

```
... | noticed self | felt energy=0.12 curiosity=0.30 | chose self | because idle
```

## Commands

| command | what |
|---------|------|
| `init` | create state dir, genesis event, world dirs |
| `run` | the living tick (`-ticks N` stops resumable; Ctrl-C seals Dead) |
| `resume` | operator exit from Halt (clears Halt/degradation; cannot revive sealed Dead) |
| `status` | liveness verdict + folded state (one human signal first) |
| `tail` | last N log records (`-n`, seq + kind + payload) |
| `self` | the deterministic self-record + forward forecast (no LLM) |
| `narrative` | citation-backed self-story: every claim cites a log `seq` |
| `simulate` | run N ticks with the real runner + fake clock (journals actually written) |
| `corpse-check` | 3-arm liveness gate: live must be ALIVE, dead & metronome must be ZOMBIE; also the drive-ablation gate (each drive must change the action mix); add `-log` to measure a real run from `-dir`'s log |

## Layout

```
cmd/buddy          CLI
internal/core      pure reducer + types + codec + forward forecast (no os/net/time/rand — enforced by test)
internal/config    configuration defaults, validation and hash (immutable per organism)
internal/health    liveness verdict (ALIVE/STALE/ZOMBIE/HALTED/ASLEEP/DEAD) and age/ETA
internal/drives    pure energy/curiosity physiology
internal/attention pure salience + novelty formulas
internal/machine   FSM transition table (Awake/Asleep/Halt)
internal/selfmodel deterministic self-record (identity, history, disposition, forecast)
internal/narrative citation-backed self-story over the verified log
internal/corpsecheck  liveness statistics + in-memory arms
internal/boot      orphan-effect reconciliation (crash recovery by hash)
internal/bootrec   wires boot reconciliation to the store
internal/session   Session.Advance seam (shared by loop and tests)
internal/run       shell wiring: perceive → reduce → govern → effect
internal/shell/*   clock, perceive (sandboxed), effect (idempotent journal), store, safety
```

## Status (plan §5)

- **A0–A3 complete:** skeleton, living tick, continuity/resume, corpse-check + tuning.
- **A-tier invariants done:** oracle-free replay-equality, reducer-delta, grid (NaN/Inf),
  composition cells, 10k-tick soak, crash-between-effect-and-append recovery, sandbox realpath.
- **B2 (lite) done:** citation-backed narrative; **prediction accountability** (forecast its own
  next action, verify it, report calibration `buddy self`); frozen idle window (forecast and
  behavior agree); seedable 5-seed robustness for the aliveness gate; **self-improvement**
  (bounded, logged self-tuning of `notice_thr` to hold its own tempo in the healthy band).
- **Hardening done (Runs 12–21):** max-sleep watchdog + log-size cap, `Dead` seal + `tail`,
  torn-tail recovery (`LogTruncated`; a complete final record missing only its newline is kept
  and its separator repaired), replay-equality + codec completeness, minimal ingest redaction
  (`sensitive_unclassified`, preview memory-only), degradation ladder
  (`BudgetTrip`/`Degraded`/`Recovered`), perf regression gates; topItem argmax/oldest tie-break,
  input caps (oversize file confined then moved to `world/quarantine/` + `Halted{caps}`),
  unavailable/linked inbox fails closed (`Halted{perceive}`), compare-and-remove lock reclaim,
  append-then-commit (`Session.Preview`/`Commit`), store poisoning on failed/short writes,
  copy-on-write reducer clone, CLI exit-code triad (exit 2 usage errors, per-command `-h` on
  stdout, halt exits write `ResumeNote`), health 1 s skew tolerance.
- **Deferred by trigger (per plan):** async effect protocol (not triggered — only one inline
  idempotent effect exists), snapshot/log compaction (boot is fast; capacity trigger near for a
  long-running log), LLM `think` (needs a model), commitment (needs more running data).

## Invariants (tested)

- **Replay equality** — folding the log reproduces state; incremental == batch.
- **Reducer-delta** — every state event type provably changes state (no dead events;
  `PredictionChecked` is a log-only audit record, exempt by design).
- **Purity gate** — `core/` may not import `os/net/time/math/rand/...`; helpers may not import core.
- **Corruption** — a `seq` gap or hash mismatch is detected on open.
- **Sandbox** — inbox reads refuse escapes/symlinks; journal writes confined to `world/journal/`.
- **Idempotent effect** — a journal whose hash already matches is not rewritten.
- **Aliveness** — `corpse-check` fails a dead and a metronome build, passes the live one.

## Design notes

- New lines are LF; `.gitattributes` pins `* text=auto eol=lf`, so checkout stays LF on every OS.
- No LLM, no C, no async effects in v1 (Tier A). Prediction accountability (forecast the next
  action, verify it, report calibration) is done; the commitment organ and the async effect
  protocol are Tier B, per the plan.
