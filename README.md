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

Manual behavior sandbox (ad-hoc, **not** part of `go test ./...` or the AIKit gates):

```
go test -tags sandbox ./sandbox -count=1 -v
```

`sandbox/` holds exploratory CLI and engine behavior tests in isolated temp worlds behind the
`sandbox` build tag. Normal builds, the canonical regression gate, and AIKit gates skip them;
run the command manually when analyzing behavior and looking for issues.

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
| `init` | create state dir, genesis event, world dirs, first-run notes (`--force` archives an existing log and adapter world state — add `-keep-world` to preserve adapter state; `--llm` enables the optional advisory think organ with `--llm-every-s`, `--llm-timeout-ms`, `--llm-allow-remote`; `--llm-action-loop` lets model advice choose closed actions/plans with `--llm`; `--habitat` enables the minimal deterministic habitat world; `--world-adapter workspace|http` enables an external world adapter, with `--world-allow-remote` and `--world-timeout-ms` for http) |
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

## Minimal habitat world (opt-in)

`buddy init -habitat` enables a small deterministic world folded into the event-sourced state. It has
two places (`den`, `grove`), a separate hunger drive, a grove that regrows up to two berries, and a
closed action loop: when hungry, Buddy moves to the grove, forages one berry, returns to the den, and
eats to reduce hunger. World rules live in pure `internal/habitat` with fixed constants; actions are
recorded as `HabitatAction` events and never mutate files outside the normal journal/outbox effects.

Habitat-enabled organisms expose the world through `buddy status` (`habitat = ...` and JSON state),
`buddy self` (`habitat:` line and next habitat action), `buddy narrative` (a cited habitat claim), and
`buddy simulate` (a `habitat` JSON summary). Habitat is an immutable organism config flag like LLM:
enabling it on an existing organism requires `--force` or a new `-dir`. Default organisms, existing
logs, ConfigHash, cognitive prediction, and corpse-check liveness bands remain unchanged. This first
slice is an in-state toy world: file-backed environments, LLM-controlled actions, habitat liveness
metrics, and tunable world constants are deferred (ADR-049).

## Workspace world adapter (opt-in)

`buddy init -world-adapter workspace` enables a confined, file-backed external world with a closed
observe → act → feedback loop. It is independent of the habitat and off by default (default
ConfigHash, logs and snapshots stay byte-identical). Layout under the world dir:

```text
world/workspace/
├── inbox/       external tasks: strict JSON {"schema":1,"id":"task-001","ref":"optional"}
├── requests/    Buddy's action artifacts: e-<16hex>.json {"schema":1,"kind":"workspace-request",
│                "id":"...","from":"...","task_hash":"<task file sha256>","ts":"<RFC3339>"}
├── results/     external feedback: strict JSON {"schema":1,"request_id":"e-...",
│                "task_hash":"<64hex>","ok":true,"code":"done"}
└── quarantine/  oversize / protocol-invalid envelopes moved out fail-closed
```

A valid `.json` task is hashed (only its SHA-256 is logged; task id/ref text never leaves the
organism) and perceived as an addressed stimulus: it enters a bounded addressed-task queue (cap 16)
promoted oldest-first ahead of ambient items whenever the notice slot is free, so it is noticed even
when ambient salience is low or another notice/halt is in the way (queue overflow surfaces as
`NovelIgnored`). Deliberating it emits the closed `world-request` effect, which the runner plans,
renders through the adapter, writes idempotently into `requests/`, and confirms with `EffectDone`
(the request id + task hash become a bounded pending entry, cap 16). An external worker answers by writing a result file; a
result folds into `State.World` only when request id and task hash match a pending entry (success
mildly satisfies curiosity, failure mildly raises it; unmatched/forged/duplicate results are state
no-ops). Successful requests are not journals.

The scanner mirrors the inbox confinement rules: channel roots are re-resolved against the pinned
world root every scan, symlinks/junctions/hard links/missing channels fail closed with
`Halted{perceive}`, oversize (> min(`MaxBytesPerFile`, 64 KiB)), parser-budget or malformed envelopes
are quarantined and raise `Halted{caps}`, `FilesPerScan` bounds work with fair rotation, and
non-`.json` temp files are ignored. `world-request` is accepted only when the workspace adapter is
configured (sink and governor both enforce this) and boot reconciliation verifies planned artifacts
in `world/workspace/requests/`.

Workspace organisms expose state via `buddy status` (`world = ...` and JSON `state.world`),
`buddy self` (`world:` line), `buddy narrative` (a cited world claim) and `buddy simulate` (a `world`
JSON summary). The adapter name is immutable organism config: enabling it on an existing organism
requires `--force` or a new `-dir`. `init --force` archives adapter-owned world state
(`world/workspace` → `world/workspace.sealed-<ts>`) transactionally alongside the old log, so a fresh
organism cannot fold or re-notice old tasks; pass `-keep-world` to preserve adapter state across
replacement (ADR-062). The adapter boundary (`internal/shell/worldadapter`: `Adapter` registry with
`FileAdapter`, `RemoteAdapter` and `ArtifactReconciler` capabilities) lets other protocols register;
the HTTP adapter is the first remote implementation (ADR-063).

## HTTP world adapter (opt-in)

`buddy init -world-adapter http` (with optional `-world-allow-remote` and `-world-timeout-ms`)
enables a remote pull-in / post-out world protocol. The endpoint and optional bearer token are
env-only (`BUDDY_WORLD_HTTP_URL`, `BUDDY_WORLD_HTTP_TOKEN`), resolved lazily at each call and never
stored in config, logs, prompts, status or error reasons. Loopback HTTP is the default; a
non-loopback endpoint requires `-world-allow-remote` **and** HTTPS; redirects are never followed, the
dialer is proxy-free and (unless remote is allowed) loopback-only, and every response body is capped
at 64 KiB with strict `DisallowUnknownFields` JSON that rejects duplicate keys, each poll has its
own timeout, and outbound timestamps must be RFC3339:

```text
GET  <base>/tasks                 → {"schema":1,"tasks":[{"schema":1,"id":"task-1","ref":"optional"}]}
POST <base>/requests/<effect-id>  ← {"schema":1,"kind":"http-request","id":"...","from":"...","task_hash":"<64hex>","ts":"..."}
                                     header Idempotency-Key: <effect-id>; 204 or 200 {"schema":1,"request_id":"<effect-id>"}
GET  <base>/results               → {"schema":1,"results":[{"schema":1,"request_id":"e-...","task_hash":"<64hex>","ok":true,"code":"done"}]}
```

Each poll (once per tick) returns validated `Perceived{Source:"http"}` tasks (hashed canonical
envelope; task id/ref text never leaves the organism) and `WorldResult` feedback; transport/status/
schema/cap/config failures fail closed with one `Halted` event and no partial events. HTTP
world-request effects use the existing async lease path (`EffectPlanned` with the synthetic
secret-free path `remote:http/<id>`, `EffectStarted`, off-tick POST, `EffectDone`), so network I/O
never blocks a tick; boot reconciliation classifies remote planned-only entries as orphaned and
started/leased entries as `OutcomeUnknown` (never guessed or retried). `buddy status` shows
`world = adapter=http ...`, `self`/`narrative` name the adapter, and `simulate` settles any in-flight
async effect before syncing.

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

## Optional LLM action loop (opt-in)

`buddy init -llm -llm-action-loop` turns the persisted model advice from an advisory note into a closed
action loop without giving the model any I/O, tool, or free-text control. It is immutable organism
config (requires `--llm`; enabling on an existing organism requires `--force` or a new `-dir`) and off
by default, so default and advisory-only organisms keep byte-identical ConfigHash, prompts, logs and
behavior (ADR-059).

When enabled, prompts use schema version 3 (`SystemPromptActionLoop`): the closed recommendation
vocabulary adds body actions (`move|forage|eat`), closed effect intents (`journal|reply|world_request`),
reasons `hunger|world_task`, and safe feature-derived context (`allowed_actions` computed from the
folded state — notice intents only with a compatible pending notice, `self` only without one, body
actions only with habitat, `plan` only without an active plan — plus `pending_notice_kind`,
`idle_window_elapsed`, validated habitat/world summaries, and `plan_active`/`plan_goal_id`/
`plan_remaining_steps`). Raw perceived content and untrusted task text still never enter a prompt.
Responses are strictly schema-3 JSON with optional `plan` (1-4 closed steps, never `abstain`) and
`goal_id` (an existing operator goal id); schema-1 advisory responses and action-loop fields in
schema-1 mode are rejected.

On the first quiet awake Tick after an accepted `ThinkCompleted`, the reducer applies the advice once
(`PolicyDecision{think_id, proposal, action, applied, reason, effect?}` is logged before the action it
governs):

| proposal | applied when | result | otherwise rejected as |
|---|---|---|---|
| `noticed` | a notice is pending | natural effect for the pending source (write-journal / write-message / world-request) | `no_pending_notice` |
| `journal` | a notice is pending | write-journal (consumes the pending notice) | `no_pending_notice` |
| `reply` | pending social notice with a peer | write-message to that peer | `no_pending_notice`, `wrong_notice_kind` |
| `world_request` | pending task from the configured world adapter | world-request effect (inline for workspace, async for http) | `no_pending_notice`, `wrong_notice_kind` |
| `self` | no notice is pending | self journal + self commitment | `notice_pending` |
| `rest` | awake | voluntary sleep via machine `TrigRest` (`Slept`, same fields as energy sleep) | — |
| `wait` | always | intentional idle tick; pending notice preserved | — |
| `abstain` | always | declined; deterministic policy runs | `abstained` |
| `move|forage|eat` | habitat enabled, legal from the post-input habitat state, quiet body tick | body action instead of `habitat.Decide` | `habitat_disabled`, `illegal_action`, `busy` |
| `plan` (via `plan`) | no active plan, 1-4 valid steps, goal exists | `PlanSet` adopted; steps execute oldest-first on later quiet ticks | `plan_invalid`, `unknown_goal` |

Advice is rejected as `stale` when older than 4 ticks and as `low_confidence` below 0.5 (abstain is
always honored). Every rejection falls back to deterministic policy, so liveness and addressed
workspace tasks are never reduced to the model. `PolicyDecision` is the authoritative state fold: it
consumes the matching think id exactly once, updates bounded counters and validated `effect`, and for
step decisions (`plan_id`/`step_index`) advances the plan (or clears it on a rejected step), so
full-log replay matches live state independent of batch boundaries; forged/foreign/duplicate decision
records are no-ops. New advice arriving while a plan is active is consumed as `plan_active` without
replacing it; a pending notice pauses non-notice steps; `halted`, `goal_retired`, `stale` (age >8 ticks
without progress), `completed`, `failed` and `superseded` clear the plan with a `PlanCleared` record.
`buddy status` shows a `plan = ...` line and JSON `state.plan` (invalid plans stripped with
`plan_invalid`), `buddy self` shows `plan:`/`policy:` lines (with `effect=`), and `buddy narrative`
emits cited plan claims. `simulate` still refuses LLM-enabled configs (offline contract).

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
│   ├── habitat/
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
├── sandbox/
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
- **Minimal habitat (opt-in):** `init -habitat` enables a deterministic two-place world (Den/Grove)
  with a separate hunger drive, grove regrowth, and closed `Move` / `Forage` / `Eat` actions folded
  through `HabitatAction` events. Visible in `status`, `self`, `narrative`, and `simulate`; default
  organisms and liveness calibration stay unchanged (ADR-049, Run 70).
- **Workspace world adapter (opt-in):** `init -world-adapter workspace` adds a confined file-backed
  observe → act → feedback loop (`Perceived{Source:"workspace"}` task → `world-request` effect artifact
  → matched `WorldResult` feedback folded into bounded `State.World`), with strict JSON protocol v1,
  scanner confinement/quarantine/caps, adapter registry, boot artifact reconciliation, and
  status/simulate/self/narrative surfaces; default organisms stay unchanged (ADR-058, Run 79).
- **HTTP world adapter (opt-in):** `init -world-adapter http` adds a remote pull-in/post-out protocol
  with env-only endpoint/token, loopback-by-default HTTPS gating, strict capped JSON, per-tick polls,
  async lease-based POSTs, and fail-closed halts; adapter-neutral world sources/results, force-init
  adapter-state archiving with `-keep-world`, and workspace scanner benchmarks/budget gate (ADR-062,
  ADR-063, Run 81).
- **Closed effect intents + bounded plans (opt-in action loop):** schema-3 prompts let model advice
  pick `journal`/`reply`/`world_request` intents and propose a goal-bound plan of 1-4 closed steps;
  `PlanSet`/`PlanCleared` fold `State.Plan` (stale/goal-retired/halt/step-failure rules), and
  `status`/`self`/`narrative` expose plan state (ADR-060, ADR-061, Run 81).
- **Hardening done (Runs 12-81):** max-sleep watchdog (max-halt watchdog remains a documented deviation) + log-size cap, `Dead` seal + `tail`,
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
  organ and persisted immutable organism config (ADR-037, Run 58), plus post-tick wait-based stall detection with a 2s cadence floor (ADR-038, Run 59), plus third-audit redaction/think/stall/parser/CLI hardening (ADR-039, Run 60), plus free-subagent follow-up fixes (ADR-040, Run 61), plus notice-latency test coverage (ADR-041, Run 62), plus loop-3 security/lock hardening (ADR-042, Run 63), plus loop-4 nooverwrite idempotency (ADR-043, Run 64), plus loop-5 lock/commitment/NaN/narrative fixes (ADR-044, Run 65), plus loop-6 boot/corpse/sensitivity/quarantine fixes (ADR-045, Run 66), plus loop-7 cross-provider review fixes and lock restore/grace hardening (ADR-046, Run 67), plus the manual build-tagged `sandbox` behavior suite (ADR-047, Run 68), plus loop-8 lock trash/grace hardening, trailing-Resume marker fix and sandbox suite strengthening (ADR-048, Run 69), plus the opt-in in-state minimal habitat world (ADR-049, Run 70), plus habitat subagent-review hardening (awake-only fold, negative-zero, tests/docs; ADR-050, Run 71), plus environment-review hardening (confined init/seed writes, snapshot/Tick invalid-state gates, batch fold parity, no-op pointer reuse, guarded rendering; ADR-051, Run 72), plus environment follow-up hardening (one body action per reducer batch, init seed/order durability, status JSON/self invalid guards, allocation-free filter fast path; ADR-052, Run 73), plus environment third-pass hardening (events-only init idempotency, atomic seed notes with rollback, force seed-before-archive, kill cleanup; ADR-053, Run 74), plus environment fourth-pass hardening (corrupt-log init fail-closed, LoadWrite snapshot-anchor preservation, force archive rollback; ADR-054, Run 75), plus environment fifth-pass hardening (flag-init corrupt-log validation, fallback diagnostics, kill preflight and force seed rollback; ADR-055, Run 76), plus environment sixth-pass hardening (fallback-cause parity, corpse-check corrupt-snapshot recovery, post-archive force-init rollback, fuzz emitted-fold/action coverage; ADR-056, Run 77), plus environment seventh-pass hardening (coherent post-input habitat body decisions, negative-zero/Apply/counter guards, init torn-tail repair and rollback diagnostics, pinned world-root scan cache, benchmark repair and durability evidence; ADR-057, Run 78), plus the opt-in workspace world adapter (confined file-backed observe → act → feedback protocol, adapter registry, boot reconciliation, surfaces; ADR-058, Run 79), plus the opt-in closed LLM action loop (`-llm-action-loop`, action prompts, `PolicyDecision` fold, `TrigRest`, bounded confidence/staleness/fallback rules; ADR-059, Run 80), plus schema-3 closed effect intents (`journal`/`reply`/`world_request`) and bounded goal-bound plans (`PlanSet`/`PlanCleared`, step decisions, stale/goal-retired/halt rules; ADR-060/061), HTTP world adapter v1 with async lease-based requests and lazy env-only endpoint/token (ADR-063), transactional `init --force` archiving of adapter world state with `-keep-world` (ADR-062), and workspace scanner benchmarks/budget gate (Run 81).
- **LLM boundary:** the optional LLM think organ is off by default (`init -llm` is advisory; `-llm-action-loop` opts into closed effect-intent selection and bounded 1-4 step plans, ADR-059/060/061); operator chat (trusted-channel design), untrusted-text reasoning, free-form tool execution, or open-ended effects remain deferred and need separate ADRs (ADR-064 is a gated design placeholder only). The max-halt watchdog deviation remains documented.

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
  (`Awake`/`Asleep`/`Halt`; `Dead` is a sealed flag, never a Mode) and all 21 mode×trigger
  pairs are exercised.
- **LLM advisory / closed action loop** - LLM-disabled default keeps ConfigHash/log compatibility;
  LLM-enabled organisms persist `config.json` and use strict schema/redacted prompts. Advisory mode
  never influences actions or effects; opt-in `llm_action_loop` lets validated advice choose among the
  closed effect intents and bounded goal-bound plans on a later Tick, with each choice/rejection
  logged as `PolicyDecision`/`PlanSet`/`PlanCleared` and deterministic fallback (ADR-059/060/061).
  Full-log replay matches live state independent of batch boundaries; forged/foreign/duplicate policy
  or plan records are state no-ops.

## Design notes

- New lines are LF; `.gitattributes` pins `* text=auto eol=lf`, so checkout stays LF on every OS.
- **LLM is optional; advisory by default, closed action loop by opt-in.** The Tier-A baseline and default config contain no LLM:
  every deterministic organ works offline and existing config hashes/logs stay compatible.
  `init -llm` opts an organism into persisted immutable LLM config (`state/config.json`) and an async
  advisory think organ (`ThinkRequested` / `ThinkCompleted` / `ThinkFailed` / `ThinkTimedOut`, new
  forward-incompatible event kinds). Model output is strict closed-schema data and never controls
  actions or effects in advisory mode; `-llm-action-loop` (ADR-059) opts into closed action selection
  through logged `PolicyDecision` records with deterministic fallback. Only bounded structural state
  plus sanitized operator goals/memories are sent (no raw world content/previews). Runtime failures/timeouts are soft, and shutdown cancels and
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
