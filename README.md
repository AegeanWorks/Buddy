# Buddy

<!-- aegean:media:start -->
<p align="center"><img src="assets/social-preview.svg" alt="Buddy social preview" width="100%"></p>
<p align="center"><a href="LICENSE"><img src="https://img.shields.io/badge/license-AL--1.1-2f9e44" alt="License"></a> <a href="https://github.com/AegeanWorks/AIKit"><img src="https://img.shields.io/badge/AIKit-integrated-6f42c1" alt="AIKit Integrated"></a></p>
<!-- aegean:media:end -->

A small autonomous software organism in Go. It wakes, knows itself, notices novel
items in its world, journals what it noticed and why, tires, sleeps, and wakes on a
schedule — and it survives restart by replaying its own event log to an identical state.

Buddy is the v1 (Tier A) of the Living Agent design: pure reducer core, append-only
hash-chained log, shell-owned effects, sandboxed world. [LAB.md](LAB.md) is the run
log and the accepted-deviations register.

## ⚡ Cold-Start Quick Reference

> Orientation contract: verified commands and prerequisites below.

- **Runtime Prerequisites**: Go 1.27+ (`go.mod`). On Windows, if `go` is not on
  PATH: `$env:PATH = "$env:LOCALAPPDATA\Programs\go\bin;$env:PATH"`.

**Canonical Regression Shield Gate**:
```bash
go test ./...
```

- **Start here**: [LAB.md](LAB.md) is the run log and the accepted-deviations
  register; [PERF.md](PERF.md) holds the measured perf gates. The shortest path to
  a live organism is `buddy init`, `buddy run`, `buddy status` (see [Try it](#try-it)).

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
2026-12-14T09:44:16Z | noticed 9f675a796225 | felt energy_deficit=0.00 curiosity_deficit=0.00 | chose noticed | because novel item
```

Idle with an empty inbox long enough and it self-initiates:

```
... | noticed self | felt energy_deficit=0.12 curiosity_deficit=0.30 | chose self | because idle
```

## Commands

| command | what |
|---------|------|
| `init` | create state dir, genesis event, world dirs, first-run notes (`--force` archives an existing log; `--llm` enables the optional advisory think organ with `--llm-every-s`, `--llm-timeout-ms`, `--llm-allow-remote`) |
| `run` | the living tick (`state/kill` or Ctrl-C seals Dead; `-ticks N` stops resumable; LLM-enabled organisms require `BUDDY_LLM_URL` + `BUDDY_LLM_MODEL` and optional `BUDDY_LLM_API_KEY`) |
| `resume` | operator exit from Halt (clears Halt/degradation; cannot revive sealed Dead) |
| `status` | liveness verdict + folded state (one human signal first) |
| `tail` | last N log records (`-n`, seq + kind + payload) |
| `self` | the deterministic self-record + forward forecast, plus recorded advisory think status (no live model call) |
| `narrative` | citation-backed self-story: every claim cites a log `seq` |
| `goal` | list / add / retire persistent operator goals (`-add`, `-retire`, `-id`, `-mutability`) |
| `memory` | list / remember / forget persistent operator memories (`-add`, `-forget`, `-id`) |
| `social` | list bounded peer records / queue an incoming peer message (`-from`, `-text`) |
| `recall` | rank world journal/notes/goals/memories by recency + substring + vector similarity (`-q`, `-n`) |
| `simulate` | run N ticks with the real runner + fake clock (journals actually written; refuses LLM-enabled configs so it stays offline) |
| `corpse-check` | 3-arm liveness gate: live must be ALIVE, dead & metronome must be ZOMBIE; also the drive-ablation gate (each drive must change the action mix); add `-log` to measure a real run from `-dir`'s log |

## Optional advisory LLM think organ

Off by default; existing organisms and their config hashes stay unchanged. `buddy init -llm` enables
an optional asynchronous adviser that runs only on quiet awake ticks and contributes structured advice
to `self` and `narrative`; it never changes actions or emits effects. Prompts contain bounded structured
state plus sanitized operator goals/memories, never raw inbox/social/notes/journal content, previews,
paths, or secrets. Model output must be strict JSON with closed enums and no free text; raw prompts,
responses and API keys are never logged. Runtime provider settings are env-only (`BUDDY_LLM_URL`,
`BUDDY_LLM_MODEL`, optional `BUDDY_LLM_API_KEY`): loopback is the default, while a non-loopback endpoint
requires `--llm-allow-remote` at init and HTTPS. LLM config is immutable after init: existing organisms refuse `init -llm` without `--force` (or a new `-dir`). Runtime failures/timeouts are soft `ThinkFailed`
records and never Halt; shutdown cancels and settles in-flight work before the terminal group. Enabling a remote endpoint transmits this bounded state and sanitized operator text to that endpoint. A crash after request submission may lose token accounting until timeout recovery; deadlines use Tick.Ts wall-clock timestamps and inherit existing clock-jump behavior.
## 📦 What's Inside

```text
Buddy/
├── .aikit/
├── .gitattributes
├── .gitignore
├── assets/
├── cmd/
│   └── buddy/
├── internal/
│   ├── attention/
│   ├── boot/
│   ├── bootrec/
│   ├── ckernel/
│   ├── config/
│   ├── core/
│   ├── corpsecheck/
│   ├── drives/
│   ├── health/
│   ├── hierarchy/
│   ├── machine/
│   ├── narrative/
│   ├── retrieval/
│   ├── run/
│   ├── selfmodel/
│   ├── session/
│   ├── shell/
│   └── vectors/
├── COMMERCIAL.md
├── go.mod
├── LAB.md
├── LICENSE
├── LICENSES/
├── PERF.md
├── README.md
└── REUSE.toml
```

## Status (plan §5)

- **A0–A3 complete:** skeleton, living tick, continuity/resume, corpse-check + tuning.
- **A-tier invariants done:** oracle-free replay-equality, reducer-delta, grid (NaN/Inf),
  composition cells, 10k-tick soak, crash-between-effect-and-append recovery, sandbox realpath.
- **B2 (lite) done:** citation-backed narrative; **prediction accountability** (forecast its own
  next action, verify it, report calibration `buddy self`); frozen idle window (forecast and
  behavior agree); seedable 5-seed robustness for the aliveness gate; **self-improvement**
  (bounded, logged self-tuning of `notice_thr` to hold its own tempo in the healthy band).
- **Hardening done (Runs 12-58):** max-sleep watchdog (max-halt watchdog remains a documented deviation) + log-size cap, `Dead` seal + `tail`,
  torn-tail recovery (`LogTruncated`; a complete final record missing only its newline is kept
  and its separator repaired), replay-equality + codec completeness, minimal ingest redaction
  (`sensitive_unclassified`, preview memory-only), degradation ladder
  (`BudgetTrip`/`Degraded`/`Recovered`), perf regression gates; topItem argmax/oldest tie-break,
  input caps (oversize file confined then moved to `world/quarantine/` + `Halted{caps}`),
  unavailable/linked inbox fails closed (`Halted{perceive}`), compare-and-remove lock reclaim,
  append-then-commit (`Session.Preview`/`Commit`), store poisoning on failed/short writes,
  copy-on-write reducer clone, CLI exit-code triad (exit 2 usage errors, per-command `-h` on
  stdout, halt exits write `ResumeNote`), health 1 s skew tolerance; mode transitions route
  through the explicit ordered table in `internal/machine`, `init` seeds `world/notes/` with
  `SeedNotes` notes + `self.md` (never `inbox/`), the four plan goldens assert semantic
  templates/postconditions, a boot-created orphan halt needs a second explicit `resume` (the
  first reports the orphaned effect and does not clear it), `init --force` archives a sealed
  log and starts a fresh organism, the run cadence is clamped by `tick_cap_per_sec`, ladder
  trips append their reaction as one group, lock records are framed `v1:<pid>`, effect-cap
  halts use `HaltEffects`, outputs label the drive deficits explicitly, and snapshot/log
  segment archival (`SegmentArchived`, checksummed `snapshot.json`, `archive/seg-*.log`)
  rotates the active segment at `snapshot_records` (default 200k) or `max_log_bytes`,
  loading boot from snapshot + tail with full-replay/quarantine fallback on a corrupt
  snapshot (Run 30; `snapshot_records=0` disables rotation and keeps the old cap halt),
  plus periodic/coma liveness gates (action-kind autocorrelation, spectral peakiness,
  identical `(action, template)` runs, 5-min awake gap, journal-hash repeats, and
  log-derived inbox notice latency; Run 31), and the voluntary commitment slot
  (`Committed`/`CommitmentKept`/`CommitmentBroken`, awake-clock deadline, kept/broken
  audit in self/narrative; Run 32), and bounded archive retention (`archive_keep`,
  snapshot archive-base anchor, pruned-chain read views/corpse-check config check;
  Run 33), and governance hardening (SIGTERM/Windows console close handling, polled
  `state/kill` graceful sealed shutdown with Dead reason, 75% log-cap warning; Run 34),
  plus ParseMs enforcement (quarantine/HaltCaps), cold-ingest regex prefilter (~15x faster),
  and perf gates/benchmarks for Reduce/soak/fsync/cold-ingest/FromLog (Run 35; PERF.md),
  plus fuzz/property targets (reducer events, codec, store bytes, inbox bytes, corpsecheck
  samples) and deterministic rotation/torn-tail chaos coverage (Run 36), and the B1 async
  delivery protocol (delivery classes, EffectStarted/OutcomeUnknown, reserve leases with
  boot reconcile, in-flight guard, crash-in-flight golden; Run 37), and the first C-tier
  memory slice: persistent operator goals (`GoalSet`/`GoalRetired`, `buddy goal`), deterministic
  hashed vectors, and recency+substring+vector retrieval (`buddy recall`; Run 38),
  plus C-tier dreaming (`Dreamed` asleep-time memory recombination, `dream_every_s`
  cadence, narrative/self surfaces; Run 39), and hierarchical states (generic HSM in
  `internal/hierarchy` + folded `State.Stage` life-stage tree: awake exploring/attending,
  asleep resting/dreaming, halted waiting, dead; Run 40), and the C kernel (native `kernel.c`
  scalar math under `internal/ckernel`, cgo backend with pure-Go parity fallback when
  `CGO_ENABLED=0`, wired through drives/attention; Run 41), and C-tier social (optional
  `world/social/inbox` peer channel with filename sender provenance normalized to safe ids,
  bounded `State.Peers` (cap 16) + received/sent counters, closed templated `write-message`
  reply effect to `world/social/outbox/`, `buddy social` queue/list, narrative/self surfaces;
  message text/preview is never logged; Run 42), and broader persistent state
  (`Remembered`/`Forgotten` events + bounded `State.Memories` cap 32, `buddy memory`,
  recall source `memory`, self/narrative surfaces, forgetting archived in the log;
  Run 43), plus the free-model swarm audit hardening (verified fixes across core/config/
  health/ckernel/corpsecheck/perceive/effect/lease/runner/store/CLI/selfmodel/narrative/
  safety/hierarchy, new invariant/confinement tests, and project guidelines G-001–G-015;
  Run 44), plus verification follow-ups (unsupported snapshot versions refused without
  quarantine, compare-and-remove lock release, lease-only recovery discovery, broader
  purity/fuzz/perf gates; Run 45), plus guideline expansion and enforcement follow-ups
  (7,160-char guidelines under 7.5k budget, helper banned-import gate, p50 perf
  assertion, bounded tail, archive-anchor verification; Run 46), plus ckernel
  dual-backend parity reference and broader secret/PII detectors (Run 47), plus
  cold-scan BudgetTrip tier and structured slog/CLI class diagnostics (Run 48),
  plus atomic no-clobber fallback and stable CLI error IDs (Run 49), plus
  in-Tick cancellation of in-flight async effects (Run 50), plus an automated
  CGO_ENABLED=0 ckernel parity gate (Run 51), plus operator-provenance fold
  enforcement and review regression tests (ADR-031, Run 52), plus second-pass
  fail-closed and trust-boundary hardening (ADR-032, Run 53), plus async
  single-flight guard, dream no-op guard, and PERF evidence fixes (ADR-033, Run 54),
  plus stale effect-temp sweep and final wording cleanup (ADR-034, Run 55), plus the
  sixth free-model function audit hardening across core/store/effect/perceive/health/
  narrative/corpsecheck/CLI (ADR-035, Run 56), plus lock-release/trash cleanup and
  narrative folded-state citation fixes (ADR-036, Run 57), plus the optional advisory LLM think
  organ and persisted immutable organism config (ADR-037, Run 58).
- **LLM boundary:** the optional advisory LLM think organ is off by default (`init -llm`); any
  action/effect influence, operator chat, untrusted-text reasoning or tool use remains deferred and
  needs a separate ADR. The max-halt watchdog deviation remains documented.

## Invariants (tested)

- **Replay equality** — folding the log reproduces state; incremental == batch.
- **Reducer-delta** — every state event type provably changes state (no dead events;
  `PredictionChecked` is a log-only audit record, exempt by design).
- **Purity gate** — `core/` may not import `os/net/time/math/rand/...`; helpers may not import core.
- **Corruption** — a `seq` gap or hash mismatch is detected on open.
- **Sandbox** — inbox/social reads refuse escapes/symlinks; journal and message-outbox writes
  confined to `world/journal/` and `world/social/outbox/`, with missing/unsafe optional social
  channel handling and path-component confinement.
- **Idempotent effect** — a journal/message whose hash already matches is not rewritten.
- **Aliveness** — `corpse-check` fails a dead and a metronome build, passes the live one,
  and rejects periodic/coma traces (autocorrelation, spectral peakiness, identical-template
  runs, 5-min awake gaps, repeated journal content hashes) plus minutes-late or never
  noticed inbox stimuli (log mode).
- **State machine** — every `Mode` change goes through `internal/machine`'s ordered table
  (`Awake`/`Asleep`/`Halt`; `Dead` is a sealed flag, never a Mode) and all 18 mode×trigger
  pairs are exercised.
- **LLM advisory** - LLM-disabled default keeps ConfigHash/log compatibility; LLM-enabled organisms
  persist `config.json`, use strict schema/redacted prompts, and cannot influence actions or effects.

## Design notes

- New lines are LF; `.gitattributes` pins `* text=auto eol=lf`, so checkout stays LF on every OS.
- **LLM is optional and advisory only.** The Tier-A baseline and default config contain no LLM:
  every deterministic organ works offline and existing config hashes/logs stay compatible.
  `init -llm` opts an organism into persisted immutable LLM config (`state/config.json`) and an async
  advisory think organ (`ThinkRequested` / `ThinkCompleted` / `ThinkFailed` / `ThinkTimedOut`, new
  forward-incompatible event kinds). Model output is strict closed-schema data and never controls
  actions or effects; only bounded structural state plus sanitized operator goals/memories are sent
  (no raw world content/previews). Runtime failures/timeouts are soft, and shutdown cancels and
  settles in-flight work before the terminal group and lock release.
- **Deterministic core additions remain tested:** cgo C scalar kernel with `CGO_ENABLED=0` parity
  fallback, async effect delivery with leases/reconciliation, social channel, persistent memories,
  hierarchical stages, dreaming, commitment slot, prediction accountability, narrative and self-model.

<!-- aegean:brand-assets:start -->
## 🎨 Brand Assets

> **AIKit-Generated Brand Artwork.** The banner and logo are **generated by AIKit** from procedural artwork. They are illustrative and may not literally depict every feature or the full project scope.
<!-- aegean:brand-assets:end -->

## 📜 License

<!-- aegean:license:start -->
Free for personal use under the Aegean License 1.1 (AL-1.1); see [LICENSE](LICENSE). Any commercial use needs the Aegean Commercial License 1.0 (ACL-1.0); see [COMMERCIAL.md](COMMERCIAL.md).
<!-- aegean:license:end -->
