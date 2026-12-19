# Project Guidelines

Project-only rules below AIKit's principles; a guideline never overrides a principle (PRINCIPLE-000 R6, PRINCIPLE-001 R4).
Add one with `aikit guideline <name> "<rule>" --source <user|ADR-NNN|person>`, or by
hand as one line below in the form `- **G-NNN** (source): rule`; IDs are never reused.

## Rules
- **G-001** (user): core is pure (no os/net/time/rand/exec/syscall, clock, RNG); pure helpers (drives, attention, machine, hierarchy, ckernel, vectors, retrieval) never import core; deps shell->core acyclic.
- **G-002** (user): State changes are reduced events; shell never mutates folded state; reducer deterministic, COW collections; new state/events cover Clone, codec, reducer-delta, snapshot, fuzz; log-only events declared.
- **G-003** (user): Tick inputs + emitted events are one fsynced append group before effects; effect/terminal groups fsync immediately; append failure fatal, effect not run; boot reconciles artifacts by hash, never re-runs non-idempotent effects.
- **G-004** (user): Perceived input is untrusted data: no paths, recipients, budgets, text or effect types; closed effect allowlist, sanitized args, server IDs; post-open confinement; previews memory-only; caps -> quarantine/Halted{caps}; deny state/.git/config/secrets.
- **G-005** (user): Config validates before Hash, immutable, hashed in Genesis; new knobs need finite/non-negative/no -0 checks + ConfigHash bump; organism cannot widen bounds; adaptive State values clamp to config, change only via ParamTuned.
- **G-006** (user): Steady work stat-gated, expensive work cold/rare: no non-effect tick >100ms, median compute <1ms, wall <20ms; streaming hash, over-budget ticks BudgetTrip, no busy-spin; PERF.md before/after; never loosen liveness thresholds to pass.
- **G-007** (user): Logs append-only, hash-chained, contiguous; only LogTruncated cut; archives immutable; snapshots checksummed/versioned; persisted formats versioned, unsupported versions refused without modifying/quarantining, migrations explicit.
- **G-008** (user): ckernel allocation-free/I/O-free; formula changes keep cgo C and CGO_ENABLED=0 Go backends in 1e-12 parity under both builds.
- **G-009** (user): I/O/wall time only at shell/run/bootrec/cmd edges; core gets time/dt and I/O results as events, emits closed EffectRequested; failures are events; reducer pure, no hidden I/O/goroutines.
- **G-010** (user): Mode/stage transitions use ordered first-match tables (machine, hierarchy); drives/shell propose events, never mutate Mode/Stage; Halt blocks, exits only via Resume; Dead terminal; max-sleep watchdog mandatory; test all mode x trigger, hierarchy validation.
- **G-011** (user): Continuity is log-first: boot verifies chain, replays or snapshot+tail, reconciles effects, emits briefing; log is fact, narrative cited view; unknown outcomes surface as OutcomeUnknown/HaltUnknown, never guessed; restart reproduces folded state.
- **G-012** (user): status/tail/self/narrative/health give verdict + evidence; errors carry Why/Fix; diagnostics redacted, never mutate state or emit undeclared events, bounded/off-tick.
- **G-013** (user): Golden path executable: goldens for first-run/happy-wake/tire-and-wake/self-initiation/crash-in-flight; corpse-check passes live, fails dead/metronome, ablation >0.02; assert postconditions; changes need failing-first tests + aikit check buddy --strict.
- **G-014** (user): Self-repair evidence-based, bounded, idempotent, logged: orphan reconcile by hash, LogTruncated torn cut, corrupt snapshot quarantine + replay fallback, ladder auto-recovery, stale lock/lease reclaim; never fabricate outcomes, re-run non-idempotent effects or repair silently; crash/chaos tested.
- **G-015** (user): Records, rules, reducer and config never rewritten; growth/self-improvement only via logged events (ParamTuned/Degraded/Recovered) clamped to operator bounds and justified by measured windows; archives replace deletion; learning never widens governance or bypasses trust.
